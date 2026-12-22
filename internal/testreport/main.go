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
// Exit status: 0 when no package failed, 1 when one did, 2 when the log or
// the summary could not be written. The status of `go test` itself is the
// caller's to keep (pipefail, or PIPESTATUS): a run can fail without a
// line this command recognises.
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
	logPath := flag.String("log", "", "append the whole output to this file")
	sumPath := flag.String("summary", "", "append the Markdown summary to this file")
	hide := flag.String("hide", "", "do not pass on lines containing this (they still reach the log)")
	flag.Parse()

	var logw io.Writer
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fmt.Fprintln(os.Stderr, "testreport:", err)
			os.Exit(2)
		}
		defer f.Close()
		fmt.Fprintf(f, "== %s\n", *name)
		logw = f
	}
	out := bufio.NewWriter(os.Stdout)
	var rep report
	in := bufio.NewReaderSize(os.Stdin, 1<<16)
	for {
		line, err := in.ReadString('\n')
		if line != "" {
			if logw != nil {
				io.WriteString(logw, line)
				if !strings.HasSuffix(line, "\n") {
					io.WriteString(logw, "\n")
				}
			}
			text := strings.TrimRight(line, "\r\n")
			if *hide == "" || !strings.Contains(text, *hide) {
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
	status := 0
	if len(rep.failed) > 0 {
		status = 1
	}
	if *sumPath != "" {
		f, err := os.OpenFile(*sumPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = io.WriteString(f, rep.markdown(*name))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "testreport:", err)
			status = 2
		}
	}
	os.Exit(status)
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
	passed  []pkgResult
	failed  []pkgResult
	other   []string // build output of packages that never got a result line
}

var (
	okLine    = regexp.MustCompile(`^ok  \t(\S+)\t(\S+)`)
	failLine  = regexp.MustCompile(`^FAIL\t(\S+)(?:\t| )?(.*)$`)
	skipLine  = regexp.MustCompile(`^\?   \t(\S+)\t`)
	buildHead = regexp.MustCompile(`^# ([\w./~+-]+)( \[[^\]]*\])?$`)
	testFail  = regexp.MustCompile(`^(\s*)--- FAIL: (\S+) \(([^)]*)\)`)
	testOther = regexp.MustCompile(`^\s*(--- (PASS|SKIP|BENCH): |=== )`)
)

// line takes one line of go test's output.
func (r *report) line(s string) {
	if m := buildHead.FindStringSubmatch(s); m != nil {
		r.inBuild = m[1]
		if r.build == nil {
			r.build = map[string][]string{}
		}
		return
	}
	if m := okLine.FindStringSubmatch(s); m != nil {
		r.inBuild = ""
		r.passed = append(r.passed, pkgResult{path: m[1], seconds: seconds(m[2])})
		r.block = r.block[:0]
		return
	}
	if m := failLine.FindStringSubmatch(s); m != nil {
		r.inBuild = ""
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
		r.block = r.block[:0]
		return
	}
	if r.inBuild != "" {
		// The compiler's lines name a file or continue the line before; the
		// first line of anything else ends them.
		if s != "FAIL" && !strings.HasPrefix(s, "--- ") && !strings.HasPrefix(s, "=== ") && !strings.HasPrefix(s, "panic:") {
			r.build[r.inBuild] = append(r.build[r.inBuild], s)
			return
		}
		r.inBuild = ""
	}
	r.block = append(r.block, s)
}

// end gives the packages that did not build their compiler output.
func (r *report) end() {
	for i := range r.failed {
		p := &r.failed[i]
		if b, ok := r.build[p.path]; ok {
			p.build = b
			delete(r.build, p.path)
		}
	}
	// Build output with no FAIL line of its own: `go vet`, or a package
	// that go test gave up on before it printed one.
	var rest []string
	for path := range r.build {
		rest = append(rest, path)
	}
	sort.Strings(rest)
	for _, path := range rest {
		r.other = append(r.other, "# "+path)
		r.other = append(r.other, r.build[path]...)
	}
}

// read finds the failing tests, and a panic or timeout, in the lines a
// failing package printed.
func (p *pkgResult) read(block []string) {
	cur := -1 // the test whose lines are being read
	for i := 0; i < len(block); i++ {
		s := block[i]
		if m := testFail.FindStringSubmatch(s); m != nil {
			p.tests = append(p.tests, failed{name: m[2], took: m[3]})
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

// markdown is the summary: one line when everything passed, and for a
// failing run each failing package with its tests and their lines. Both
// end with the slowest packages, which is where to look when a run nears
// its timeout.
func (r *report) markdown(name string) string {
	var b strings.Builder
	total := len(r.passed) + len(r.failed)
	switch {
	case len(r.failed) == 0 && len(r.other) == 0:
		fmt.Fprintf(&b, "### %s: %d packages passed\n\n", name, total)
	case len(r.failed) == 0:
		fmt.Fprintf(&b, "### %s: build output, and no failing package\n\n", name)
	default:
		fmt.Fprintf(&b, "### %s: %d of %d packages failed\n\n", name, len(r.failed), total)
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
		for i, t := range p.tests {
			if i == maxTests {
				fmt.Fprintf(&b, "- and %d more failing tests, in the log\n", len(p.tests)-maxTests)
				break
			}
			fmt.Fprintf(&b, "- `%s` (%s)\n", t.name, t.took)
			fence(&b, t.lines, testLines)
		}
		if p.stopped != nil {
			b.WriteString("- the test binary stopped, so the tests after this did not run:\n")
			fence(&b, p.stopped, len(p.stopped))
		}
		if p.build != nil {
			b.WriteString("- it did not build:\n")
			fence(&b, p.build, testLines)
		}
		if p.tail != nil && p.build == nil {
			b.WriteString("- no failing test is named; the last lines it printed:\n")
			fence(&b, p.tail, tailLines)
		}
		if len(p.tests) == 0 && p.stopped == nil && p.build == nil && p.tail == nil {
			b.WriteString("- it printed nothing: see the log\n")
		}
		b.WriteString("\n")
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
