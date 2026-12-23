// Command testreport reads the output of `go test` (the plain text, not
// -json) on its standard input, passes it on, and keeps a record of what
// failed: the whole output in a log file, and a short Markdown summary
// naming each failing package and test with the lines the test printed.
// scripts/check.sh and the GitHub workflow pipe every test run through it,
// so a failing run's summary page says what failed without the log being
// read, and the log is there as an artifact when it has to be.
//
//	go test ./... 2>&1 | testreport -name "linux: framework" -log out/test.log -summary "$GITHUB_STEP_SUMMARY"
//
// It reads the output a person reads, so the tests run exactly as they do
// by hand: -json would turn on -v, and some tests do more under -v.
//
// The log is written line by line as the input arrives, so a run that is
// killed leaves what it had printed; the summary is written when the input
// ends. A run that was cut off is summarised afterwards by reading its log
// the same way: testreport -name "cut off" -summary out.md < out/test.log
//
// go test can fail without a line this command recognises: a go.mod it
// cannot read, a kill between two packages. Its exit status is the
// caller's to keep (pipefail, or PIPESTATUS), and the caller can hand it
// over as well, in a file written when go test returns, which is before
// the input ends:
//
//	(s=0; go test ./... 2>&1 || s=$?; echo "$s" > st; exit "$s") | testreport -gostatus st -summary out.md
//
// A summary is then never packages that passed over a go test that
// failed. Without the file the summary still says when the output ends
// with no package's result line, and shows its last lines.
//
// Exit status: 0 when no package failed, 1 when one did, or the output
// ends in a failing test, a panic or go test's closing FAIL with no
// package's result line after it, or -gostatus holds a status that is not
// 0; 2 when the log or the summary could not be written.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func main() {
	name := flag.String("name", "tests", "what this run is, for the summary's heading")
	logPath := flag.String("log", "", "append the whole output to this file, line by line as it arrives")
	sumPath := flag.String("summary", "", "append the Markdown summary to this file when the input ends")
	hide := flag.String("hide", "", "do not pass on go test's own \"?\" lines (a package with no tests) containing this; they still reach the log, and a line a test printed is never hidden")
	goStatus := flag.String("gostatus", "", "a file that holds go test's exit status by the time the input ends")
	flag.Parse()
	os.Exit(run(os.Stdin, os.Stdout, os.Stderr, *name, *logPath, *sumPath, *hide, *goStatus))
}

// run is the command: it copies in to out and to the log, and returns the
// exit status.
func run(stdin io.Reader, stdout, stderr io.Writer, name, logPath, sumPath, hide, goStatus string) int {
	var logw *os.File
	var logErr error
	if logPath != "" {
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintln(stderr, "testreport:", err)
			return 2
		}
		defer f.Close()
		_, logErr = fmt.Fprintf(f, "== %s\n", name)
		logw = f
	}
	out := bufio.NewWriter(stdout)
	var rep report
	in := bufio.NewReaderSize(stdin, 1<<16)
	for {
		line, err := in.ReadString('\n')
		if line != "" {
			// The log gets each line as it is read, with nothing held back:
			// a run that is killed leaves everything it had printed.
			if logw != nil {
				if !strings.HasSuffix(line, "\n") {
					line += "\n"
				}
				if _, werr := io.WriteString(logw, line); werr != nil && logErr == nil {
					logErr = werr
				}
			}
			text := strings.TrimRight(line, "\r\n")
			// Only go test's own line for a package with nothing to run is
			// hidden: a failing test whose message has the same words is
			// passed on like any other.
			if hide == "" || !skipLine.MatchString(text) || !strings.Contains(text, hide) {
				out.WriteString(text)
				out.WriteByte('\n')
				out.Flush()
			}
			rep.line(text)
		}
		if err != nil {
			break
		}
	}
	rep.end()
	// go test has returned when its output ends, so its status is there to
	// be read. A file that is missing or holds no number says nothing.
	if goStatus != "" {
		if b, err := os.ReadFile(goStatus); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				rep.goStatus = n
			}
		}
	}
	status := 0
	if len(rep.failed) > 0 || rep.afterFailed || rep.goStatus != 0 {
		status = 1
	}
	if logErr != nil {
		fmt.Fprintln(stderr, "testreport:", logErr)
		status = 2
	}
	if sumPath != "" {
		f, err := os.OpenFile(sumPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = io.WriteString(f, rep.markdown(name))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			fmt.Fprintln(stderr, "testreport:", err)
			status = 2
		}
	}
	return status
}

// pkgResult is one package's line in the output and what came before it.
type pkgResult struct {
	path    string
	seconds float64  // how long its tests ran; 0 when the line gives no time
	note    string   // the rest of a FAIL line that is not a time: "[build failed]"
	tests   []failed // the tests that failed, in the order printed
	stopped []string // the panic or timeout that ended the test binary, if one did
	build   []string // the compiler's or vet's lines, for a package that did not build
	tail    []string // the last lines printed, when nothing above explains the failure
}

// failed is one failing test and the lines it printed.
type failed struct {
	name, took string
	lines      []string
}

type report struct {
	block   []string            // lines since the last package's result line
	build   map[string][]string // lines under a "# package" heading, by package
	inBuild string              // the package whose build output is being read
	held    []string            // a "# package" heading not yet known to be the compiler's
	results int                 // result lines read: ok, FAIL and "?" (no test files)
	passed  []pkgResult
	failed  []pkgResult
	other   []string // build output of packages that never got a result line

	// What came after the last package's result line, when that is more
	// than go test's closing "FAIL" after a failing package: the output of
	// a run that stopped with no result line (a go.mod go test cannot
	// read, a kill in the middle of a package). afterFailed says it holds
	// a failure: a failing test, a panic, or "FAIL" with no failing package.
	after       *pkgResult
	afterFailed bool

	goStatus int // go test's own exit status, when the caller gave it; else 0
}

var (
	okLine    = regexp.MustCompile(`^ok  \t(\S+)\t(\S+)`)
	failLine  = regexp.MustCompile(`^FAIL\t(\S+)(?:\t| )?(.*)$`)
	skipLine  = regexp.MustCompile(`^\?   \t(\S+)\t`)
	buildHead = regexp.MustCompile(`^# ([\w./~+-]+)( \[[^\]]*\])?$`)
	vetHead   = regexp.MustCompile(`^# \[[^\]]+\]$`) // vet's second heading, under the package's
	position  = regexp.MustCompile(`:\d+(:\d+)?:( |$)`)
	testFail  = regexp.MustCompile(`^(\s*)--- FAIL: (\S+) \(([^)]*)\)`)
	testOther = regexp.MustCompile(`^\s*(--- (PASS|SKIP|BENCH): |=== )`)
	// testGlued is a test's own verdict after something the test printed
	// without a newline ("progress 99%--- FAIL: TestX (0.00s)").
	testGlued = regexp.MustCompile(`^\S.*--- FAIL: (\S+) \(([^)]*)\)\s*$`)
)

// compilerLine reports whether s can be a line of build or vet output
// under a "# package" heading: a continuation (indented), a line whose
// first word ends a file position or names the tool ("a_test.go:5:28:",
// "vet:", "/usr/bin/ld:"), or one with a file position further in (a path
// with a space). What a test binary prints first is rarely any of these,
// and go test's own lines never are.
func compilerLine(s string) bool {
	switch {
	case s == "", s == "FAIL", strings.HasPrefix(s, "--- "), strings.HasPrefix(s, "=== "),
		strings.HasPrefix(s, "panic:"), strings.HasPrefix(s, "fatal error:"):
		return false
	case s[0] == ' ' || s[0] == '\t', s == "too many errors":
		return true
	}
	word, _, _ := strings.Cut(s, " ")
	word, _, _ = strings.Cut(word, "\t")
	return strings.Contains(word, ":") || position.MatchString(s)
}

// line takes one line of go test's output.
func (r *report) line(s string) {
	if r.held != nil {
		// A heading is the compiler's when the compiler's lines follow it. A
		// test binary can print "# Title" too, and that line is its own.
		if vetHead.MatchString(s) {
			r.held = append(r.held, s)
			return
		}
		if compilerLine(s) {
			r.inBuild = buildHead.FindStringSubmatch(r.held[0])[1]
			if r.build == nil {
				r.build = map[string][]string{}
			}
		} else {
			r.block = append(r.block, r.held...)
		}
		r.held = nil
	}
	if buildHead.MatchString(s) {
		r.inBuild = ""
		r.held = []string{s}
		return
	}
	if m := okLine.FindStringSubmatch(s); m != nil {
		r.inBuild = ""
		r.results++
		r.passed = append(r.passed, pkgResult{path: m[1], seconds: seconds(m[2])})
		r.block = r.block[:0]
		return
	}
	if m := failLine.FindStringSubmatch(s); m != nil {
		r.inBuild = ""
		r.results++
		p := pkgResult{path: m[1], seconds: seconds(m[2])}
		if p.seconds == 0 {
			p.note = strings.TrimSpace(m[2])
		}
		p.read(r.block)
		r.failed = append(r.failed, p)
		r.block = r.block[:0]
		return
	}
	if skipLine.MatchString(s) {
		r.inBuild = ""
		r.results++
		r.block = r.block[:0]
		return
	}
	if r.inBuild != "" {
		// The compiler's lines name a file or continue the line before; the
		// first line of anything else ends them, and is the next package's.
		if compilerLine(s) {
			r.build[r.inBuild] = append(r.build[r.inBuild], s)
			return
		}
		r.inBuild = ""
	}
	r.block = append(r.block, s)
}

// end gives the packages that did not build their compiler output, and
// reads what came after the last package's result line.
func (r *report) end() {
	r.block = append(r.block, r.held...)
	r.held = nil
	// go test ends a failing run with the line "FAIL". Anything else after
	// the last result line belongs to no package; so does that "FAIL" when
	// no package failed.
	closing, rest := false, false
	for _, s := range r.block {
		if s == "FAIL" {
			closing = true
		} else if strings.TrimSpace(s) != "" {
			rest = true
		}
	}
	if rest || (closing && len(r.failed) == 0) {
		r.after = &pkgResult{}
		r.after.read(r.block)
		r.afterFailed = closing || len(r.after.tests) > 0 || r.after.stopped != nil
	}
	r.block = nil
	for i := range r.failed {
		p := &r.failed[i]
		if b, ok := r.build[p.path]; ok {
			p.build = b
			delete(r.build, p.path)
		}
	}
	// Build output with no FAIL line of its own: `go vet`, or a package
	// that go test gave up on before it printed one.
	var paths []string
	for path := range r.build {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		r.other = append(r.other, "# "+path)
		r.other = append(r.other, r.build[path]...)
	}
}

// read finds the failing tests, and a panic or timeout, in the lines a
// failing package printed.
func (p *pkgResult) read(block []string) {
	cur := -1 // the test whose lines are being read
	top := "" // the last failing test whose verdict was not indented
	for i := 0; i < len(block); i++ {
		s := block[i]
		// An indented verdict is a subtest's, under its parent's and named
		// after it. One that is not is a line of a message that quotes
		// another run, and stays with the test that printed it.
		if m := testFail.FindStringSubmatch(s); m != nil && (m[1] == "" || top != "" && strings.HasPrefix(m[2], top+"/")) {
			if m[1] == "" {
				top = m[2]
			}
			p.tests = append(p.tests, failed{name: m[2], took: m[3]})
			cur = len(p.tests) - 1
			continue
		}
		// A verdict glued to a print that had no newline is at the end of
		// a line that does not start with a space: the test's own, and the
		// parent of the indented ones after it. (A message that quotes a
		// verdict is a test's log line, and those are indented.)
		if m := testGlued.FindStringSubmatch(s); m != nil {
			top = m[1]
			p.tests = append(p.tests, failed{name: m[1], took: m[2]})
			cur = len(p.tests) - 1
			continue
		}
		if testOther.MatchString(s) {
			cur = -1
			continue
		}
		if strings.HasPrefix(s, "panic: ") || strings.HasPrefix(s, "fatal error: ") {
			cur = -1
			if p.stopped == nil {
				p.stopped = stoppedLines(block[i:])
			}
			continue
		}
		if s == "" || (s[0] != ' ' && s[0] != '\t') {
			cur = -1 // not a test's own line: something printed it directly
			continue
		}
		if cur >= 0 {
			p.tests[cur].lines = append(p.tests[cur].lines, strings.TrimSpace(s))
		}
	}
	// A test that failed only through its subtests printed nothing itself.
	kept := p.tests[:0]
	for i, t := range p.tests {
		if len(t.lines) == 0 && i+1 < len(p.tests) && strings.HasPrefix(p.tests[i+1].name, t.name+"/") {
			continue
		}
		kept = append(kept, t)
	}
	p.tests = kept
	if len(p.tests) == 0 && p.stopped == nil {
		for _, s := range block {
			if strings.TrimSpace(s) != "" && s != "FAIL" {
				p.tail = append(p.tail, s)
			}
		}
		if len(p.tail) > tailLines {
			p.tail = p.tail[len(p.tail)-tailLines:]
		}
	}
}

const (
	tailLines  = 15  // of a package that failed without naming a test
	testLines  = 20  // of one failing test
	traceLines = 14  // of the goroutine that panicked
	lineWidth  = 400 // characters of one line
	maxTests   = 40  // failing tests listed for one package
)

// stoppedLines is what a panic says: its message (for a timeout, the
// tests that were running), and for anything but a timeout the start of
// the first goroutine's trace, which is the one that panicked.
func stoppedLines(block []string) []string {
	var out []string
	i := 0
	for ; i < len(block) && block[i] != ""; i++ {
		out = append(out, block[i])
	}
	if strings.Contains(block[0], "test timed out") {
		return out
	}
	for i < len(block) && block[i] == "" {
		i++
	}
	for n := 0; i < len(block) && block[i] != "" && n < traceLines; i, n = i+1, n+1 {
		out = append(out, block[i])
	}
	return out
}

// seconds reads "1.637s"; anything else ("(cached)", "[build failed]") is 0.
func seconds(s string) float64 {
	if !strings.HasSuffix(s, "s") {
		return 0
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, "s"), 64)
	if err != nil {
		return 0
	}
	return v
}

// packages is "1 package", "3 packages".
func packages(n int) string {
	if n == 1 {
		return "1 package"
	}
	return fmt.Sprintf("%d packages", n)
}

// write lists what a failing package printed: its failing tests with their
// lines, the panic or timeout that stopped it, the compiler's lines, or
// its last lines when none of those says why it failed. loose is for the
// output after the last package's result, which is no package's.
func (p *pkgResult) write(b *strings.Builder, loose bool) {
	for i, t := range p.tests {
		if i == maxTests {
			fmt.Fprintf(b, "- and %d more failing tests, in the log\n", len(p.tests)-maxTests)
			break
		}
		fmt.Fprintf(b, "- `%s` (%s)\n", t.name, t.took)
		fence(b, t.lines, testLines)
	}
	if p.stopped != nil {
		b.WriteString("- the test binary stopped, so the tests after this did not run:\n")
		fence(b, p.stopped, len(p.stopped))
	}
	if p.build != nil {
		b.WriteString("- it did not build:\n")
		fence(b, p.build, testLines)
	}
	switch {
	case p.tail != nil && p.build == nil && loose:
		b.WriteString("- the last lines of the output:\n")
		fence(b, p.tail, tailLines)
	case p.tail != nil && p.build == nil:
		b.WriteString("- no failing test is named; the last lines it printed:\n")
		fence(b, p.tail, tailLines)
	case len(p.tests) == 0 && p.stopped == nil && p.build == nil && loose:
		b.WriteString("- `go test` ended with `FAIL` and nothing else: see the log\n")
	case len(p.tests) == 0 && p.stopped == nil && p.build == nil:
		b.WriteString("- it printed nothing: see the log\n")
	}
	b.WriteString("\n")
}

// markdown is the summary: one line when everything passed, and for a
// failing run each failing package with its tests and their lines. A run
// whose output ends with no package's result line, or whose go test is
// known to have failed, is never summed up as packages that passed: the
// heading says which, and the last lines of the output follow. All end
// with the slowest packages, which is where to look when a run nears its
// timeout.
func (r *report) markdown(name string) string {
	var b strings.Builder
	total := len(r.passed) + len(r.failed)
	switch {
	case len(r.failed) > 0:
		fmt.Fprintf(&b, "### %s: %d of %d packages failed\n\n", name, len(r.failed), total)
	case r.after != nil && r.afterFailed:
		fmt.Fprintf(&b, "### %s: failed without a package's result line\n\n", name)
	case r.goStatus != 0:
		fmt.Fprintf(&b, "### %s: go test failed (exit status %d), and no package's result line says FAIL\n\n", name, r.goStatus)
	case r.after != nil && r.results == 0:
		fmt.Fprintf(&b, "### %s: no package has a result line, so nothing was tested\n\n", name)
	case r.after != nil:
		fmt.Fprintf(&b, "### %s: %s passed, and the output goes on with no result line\n\n", name, packages(total))
	case len(r.other) > 0:
		fmt.Fprintf(&b, "### %s: build output, and no failing package\n\n", name)
	default:
		fmt.Fprintf(&b, "### %s: %s passed\n\n", name, packages(total))
	}
	for _, p := range r.failed {
		fmt.Fprintf(&b, "**`%s`**", p.path)
		if p.seconds > 0 {
			fmt.Fprintf(&b, " (%s)", took(p.seconds))
		}
		if p.note != "" {
			fmt.Fprintf(&b, " %s", p.note)
		}
		b.WriteString("\n\n")
		p.write(&b, false)
	}
	if len(r.failed) == 0 && !r.afterFailed && r.goStatus != 0 {
		// The caller's word that go test failed, and nothing read says where.
		if total > 0 {
			fmt.Fprintf(&b, "%s passed by their result lines, and `go test` failed all the same: outside the tests, or it was stopped between two packages.", packages(total))
		} else {
			b.WriteString("`go test` failed before it printed an `ok` or `FAIL` line for any package (a `go.mod` it cannot read, a toolchain it cannot fetch), so nothing was tested.")
		}
		if r.after == nil {
			b.WriteString(" It printed nothing after the last result line: see the log.")
		}
		b.WriteString("\n\n")
	}
	if r.after != nil {
		switch {
		case len(r.failed) > 0:
			b.WriteString("After the last package's result the output goes on with no result line: the run stopped there, or was stopped.\n\n")
		case r.afterFailed:
			fmt.Fprintf(&b, "The output ends in a failure with no `FAIL` line naming its package: `go test` stopped, or was stopped, before it got there (%s had passed).\n\n", packages(total))
		case r.goStatus != 0:
			// Said above.
		case r.results == 0:
			b.WriteString("`go test` printed no `ok` or `FAIL` line for any package: it stopped before the first test (a `go.mod` it cannot read, a toolchain it cannot fetch, no package to test) or was stopped. A step that failed failed here.\n\n")
		default:
			b.WriteString("The output after the last package's result has no result line of its own: the run stopped there, or was stopped. A step that failed failed here.\n\n")
		}
		r.after.write(&b, true)
	}
	if len(r.other) > 0 {
		b.WriteString("Build output with no package result:\n\n")
		fence(&b, r.other, 2*testLines)
		b.WriteString("\n")
	}
	all := append(append([]pkgResult{}, r.passed...), r.failed...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].seconds > all[j].seconds })
	var slow []string
	for _, p := range all {
		if len(slow) == 5 || p.seconds < 10 {
			break
		}
		slow = append(slow, fmt.Sprintf("`%s` %s", p.path, took(p.seconds)))
	}
	if len(slow) > 0 {
		fmt.Fprintf(&b, "Slowest: %s\n\n", strings.Join(slow, ", "))
	}
	return b.String()
}

func took(s float64) string {
	if s >= 60 {
		return fmt.Sprintf("%dm%02ds", int(s)/60, int(s)%60)
	}
	return fmt.Sprintf("%.1fs", s)
}

// fence writes lines as a code block inside a list item, at most max of
// them, each cut to lineWidth.
func fence(b *strings.Builder, lines []string, max int) {
	if len(lines) == 0 {
		return
	}
	b.WriteString("  ```\n")
	for i, s := range lines {
		if i == max {
			fmt.Fprintf(b, "  … %d more lines, in the log\n", len(lines)-max)
			break
		}
		if r := []rune(s); len(r) > lineWidth {
			s = string(r[:lineWidth]) + " …"
		}
		// A line cannot close the block it is in.
		s = strings.ReplaceAll(s, "```", "` ` `")
		b.WriteString("  " + s + "\n")
	}
	b.WriteString("  ```\n")
}
