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
// It reads the output a person reads, with -v or without. Without, a test
// that passes prints nothing, so the summary can say how long each package
// took and no more. With -v every test has a line with its time, and the
// summary, of a passing run as of a failing one, ends with the slowest
// tests: which is how a run that nears its timeout says where the time
// went. -v prints a great deal (each test's name twice and everything a
// passing test logs), and -quiet keeps that off the terminal:
//
//	go test -v ./... 2>&1 | testreport -quiet -log out/test.log -summary out.md
//
// passes on what go test would have printed without -v for a package that
// passes (its "ok" line) and everything for one that fails; the log has
// every line either way. (-json has the same times, turns on -v too, and
// is a second format to read; the plain text is also what a log read back
// holds.)
//
// -times prints the tests' times after the output as well, as plain text
// between the lines "== test times (name)" and "== end of test times":
// GitHub keeps a step's summary on the run's web page and nowhere a
// terminal reads, and a job's log is one command away (gh run view --log).
//
// -tests file writes every test's verdict that was read, a line each, as
// "VERDICT seconds package name" ("PASS 1.30 example.test/a TestX"; "-"
// for the package of a test whose package got no result line): under -v
// that is every test that ran or skipped itself, which is what a run of
// one shard of a package is checked against (internal/testshard -ran).
//
// The log is written line by line as the input arrives, so a run that is
// killed leaves what it had printed; the summary is written when the input
// ends. A run that was cut off is summarised afterwards by reading its log
// the same way: testreport -name "cut off" -summary out.md < out/test.log
//
// The summary file is kept under what GitHub shows of a step's summary
// (1 MiB; a larger one is not shown at all): a run that fails so badly
// that its summary would pass 900 KB, with what the file already holds,
// shows less of each failure, the failing tests' lines first, and says
// under its heading what was cut. The log has everything.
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
// 0; 2 when the log, the summary or the file of -tests could not be
// written.
package main

import (
	"bufio"
	"bytes"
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
	quietFlag := flag.Bool("quiet", false, "for go test -v: pass on a package's verbose output only when the package fails; one that passes is its \"ok\" line, as without -v. The log has every line")
	testsPath := flag.String("tests", "", "write every test's verdict read to this file when the input ends: \"VERDICT seconds package name\", a line each")
	times := flag.Bool("times", false, "for go test -v: after the output, print the tests' times as plain text between \"== test times (name)\" and \"== end of test times\": the slowest, and every test of 1 s or more. On GitHub (GITHUB_ACTIONS=true) inside a ::group::, which its page folds")
	flag.Parse()
	o := options{name: *name, logPath: *logPath, sumPath: *sumPath, hide: *hide, goStatus: *goStatus, testsPath: *testsPath,
		times: *times, group: os.Getenv("GITHUB_ACTIONS") == "true"}
	if !*quietFlag {
		os.Exit(o.run(os.Stdin, os.Stdout, os.Stderr))
	}
	q := &quiet{w: os.Stdout}
	status := o.run(os.Stdin, q, os.Stderr)
	if err := q.end(); err != nil {
		fmt.Fprintln(os.Stderr, "testreport:", err)
		status = 2
	}
	os.Exit(status)
}

// quiet is the standard output under -quiet. What go test -v prints for a
// package starts at its first "=== RUN" line and ends at the package's
// result line; quiet holds those lines back until the result is read. A
// package that passed is then its "ok" line alone, which is all go test
// prints for it without -v, and one that failed is everything it printed.
// Lines outside a package's verbose output (the compiler's, go's own, a
// package's "?" line) go straight through, so output that is not -v's
// passes unchanged, and so does the order of the lines that are passed.
// What is held when the input ends had no result line and is passed on
// by end.
type quiet struct {
	w       io.Writer
	part    []byte   // the start of a line whose end has not been written yet
	held    []string // a package's verbose output so far
	holding bool
	st      pkgState // what the held lines say of the package's tests
}

// verboseStart is the first line of a package's output under -v: its first
// test, or, for a package none of whose tests were chosen, the lines go
// test -v prints in their place.
var verboseStart = regexp.MustCompile(`^(=== RUN\s|PASS$|testing: warning: no tests to run$)`)

func (q *quiet) Write(p []byte) (int, error) {
	n := len(p)
	for {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			q.part = append(q.part, p...)
			return n, nil
		}
		line := string(append(q.part, p[:i]...))
		q.part, p = q.part[:0], p[i+1:]
		if err := q.line(line); err != nil {
			return 0, err
		}
	}
}

// line takes one line, without its newline.
func (q *quiet) line(s string) error {
	q.st.see(s)
	switch {
	case okLine.MatchString(s) && !q.st.printedOK():
		q.held, q.holding = q.held[:0], false
		q.st = pkgState{}
	case failLine.MatchString(s):
		if err := q.flush(); err != nil {
			return err
		}
	case skipLine.MatchString(s):
		// Another package's, with nothing of the one that is held: it is
		// passed on, and what is held stays held.
	case q.holding || verboseStart.MatchString(s):
		q.held, q.holding = append(q.held, s), true
		return nil
	}
	_, err := io.WriteString(q.w, s+"\n")
	return err
}

// flush passes on what is held.
func (q *quiet) flush() error {
	for _, s := range q.held {
		if _, err := io.WriteString(q.w, s+"\n"); err != nil {
			return err
		}
	}
	q.held, q.holding = q.held[:0], false
	q.st = pkgState{}
	return nil
}

// end passes on what is still held when the input has ended: the output
// of a package that never got its result line.
func (q *quiet) end() error {
	if err := q.flush(); err != nil {
		return err
	}
	if len(q.part) == 0 {
		return nil
	}
	_, err := q.w.Write(append(q.part, '\n'))
	q.part = nil
	return err
}

// options are the command's flags, but -quiet, which is a filter on its
// standard output.
type options struct {
	name, logPath, sumPath, hide, goStatus, testsPath string
	times                                             bool // -times: the tests' times after the output
	group                                             bool // and inside GitHub's "::group::"
}

// run is the command without -tests, as most of its tests call it.
func run(stdin io.Reader, stdout, stderr io.Writer, name, logPath, sumPath, hide, goStatus string) int {
	return options{name: name, logPath: logPath, sumPath: sumPath, hide: hide, goStatus: goStatus}.run(stdin, stdout, stderr)
}

// run is the command: it copies in to out and to the log, and returns the
// exit status.
func (o options) run(stdin io.Reader, stdout, stderr io.Writer) int {
	name, logPath, sumPath, hide, goStatus := o.name, o.logPath, o.sumPath, o.hide, o.goStatus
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
	// The tests' times follow the output they were read from. They are not
	// go test's lines, and the log, which is those, does not get them.
	if o.times {
		out.WriteString(rep.timesText(name, o.group))
		out.Flush()
	}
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
		// The file is one step's, and other runs have written to it: this one
		// takes what they left of summaryMax.
		limit := summaryMax
		if fi, err := os.Stat(sumPath); err == nil {
			limit = max(summaryLeast, summaryMax-int(fi.Size()))
		}
		f, err := os.OpenFile(sumPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = io.WriteString(f, rep.markdownWithin(name, limit))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			fmt.Fprintln(stderr, "testreport:", err)
			status = 2
		}
	}
	if o.testsPath != "" {
		if err := os.WriteFile(o.testsPath, []byte(rep.verdicts()), 0o644); err != nil {
			fmt.Fprintln(stderr, "testreport:", err)
			status = 2
		}
	}
	return status
}

// verdicts is the file of -tests: every test's verdict read, in the order
// read.
func (r *report) verdicts() string {
	var b strings.Builder
	for _, t := range r.tests {
		pkg := t.pkg
		if pkg == "" {
			pkg = "-"
		}
		fmt.Fprintf(&b, "%s %.2f %s %s\n", t.verdict, t.seconds, pkg, t.name)
	}
	return b.String()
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

// timed is one test's verdict line: what the test ended as and how long it
// ran, by go test's own count. Tests have one each under -v (without it
// only the failing ones do); their subtests' verdicts are indented, are
// not read, and their time is inside the test's.
type timed struct {
	pkg, name string
	verdict   string // PASS, FAIL or SKIP
	seconds   float64
	glued     bool // read after a print that started with white space (verdictOf): it stands unless the test has another
}

// pkgState is what the lines read since the last package's result say of
// that package's tests, in output of go test -v: which test the lines are
// now, which tests have started and have no verdict yet, and whether one
// has failed. The report and the -quiet filter each keep one.
type pkgState struct {
	now    string          // the test the last "===" line named; "" after its verdict
	open   map[string]bool // tests (not subtests) with a "=== RUN" line and no verdict yet
	failed bool            // a test's FAIL verdict has been read
}

// verdictAtEnd is a verdict and nothing after it.
var verdictAtEnd = regexp.MustCompile(`^--- (PASS|FAIL|SKIP): (\S+) \((\d+(?:\.\d+)?)s\)\s*$`)

// verdictOf reads s as a test's verdict, where now is the test the last
// "===" line named. Three forms are a verdict:
//
//	--- PASS: TestX (0.00s)                   at the start of the line
//	progress 99%--- PASS: TestX (0.00s)       after a print that had no newline
//	  progress 99%--- PASS: TestX (0.00s)     the same, the print starting with white space
//
// The third looks like a line of a test's log that quotes another run
// ("    a_test.go:4: --- FAIL: TestGhost (1.00s)"), and like a subtest's
// verdict under its test's, so it is taken only when it names the test
// whose lines these are (go test -v prints "=== NAME" before a verdict
// whose test is not the one that printed last; a subtest's verdict comes
// after its test's, when the lines are nobody's), and then as glued: a
// test that quotes a verdict of its own name in its log gets its real
// verdict afterwards, and the quoted one is dropped for it (timed.glued,
// gluedVerdicts). The print can be white space and nothing else.
func verdictOf(s, now string) (verdict, name, secs string, glued, ok bool) {
	if m := testTime.FindStringSubmatch(s); m != nil {
		return m[1], m[2], m[3], false, true
	}
	if now == "" || s == "" || s[0] != ' ' && s[0] != '\t' {
		return
	}
	i := strings.LastIndex(s, "--- ")
	if i < 0 {
		return
	}
	if m := verdictAtEnd.FindStringSubmatch(s[i:]); m != nil && m[2] == now {
		return m[1], m[2], m[3], true, true
	}
	return
}

// see takes one line, and returns the verdict it is, if it is one.
func (st *pkgState) see(s string) (t timed, ok bool) {
	if strings.HasPrefix(s, "=== ") {
		if m := testMark.FindStringSubmatch(s); m != nil {
			st.now = m[2]
			switch {
			case m[1] == "PAUSE":
				st.now = ""
			case m[1] == "RUN" && !strings.Contains(m[2], "/"):
				if st.open == nil {
					st.open = map[string]bool{}
				}
				st.open[m[2]] = true
			}
		}
		return
	}
	if !strings.Contains(s, "--- ") {
		return
	}
	verdict, name, secs, glued, ok := verdictOf(s, st.now)
	if !ok {
		return
	}
	// After its verdict a test prints nothing more. A glued one may yet be
	// a line of the test's log, and the lines go on being the test's.
	if !glued {
		st.now = ""
	}
	delete(st.open, name)
	if verdict == "FAIL" {
		st.failed = true
	}
	sec, _ := strconv.ParseFloat(secs, 64)
	return timed{name: name, verdict: verdict, seconds: sec, glued: glued}, true
}

// printedOK reports whether a line that reads as a package's "ok" line is
// something a test printed (a test that runs go test and passes its output
// on). Go test prints a package's "ok" line when the test binary has
// ended and no test failed; so with a test's FAIL read and another test
// started and not yet ended, the line is not go test's. Both are asked
// for, so that one line that only looks like go test's (a quoted "=== RUN"
// or a quoted verdict, printed and not logged) cannot make a real "ok" line
// pass for a print. Taken for a result, as it was, it threw away what was
// read of the failing test: -quiet did not pass its lines on and the
// summary did not name it.
func (st *pkgState) printedOK() bool {
	return st.failed && len(st.open) > 0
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

	// The tests' own times. verbose says the output is go test -v's (it has
	// a "=== RUN" line), so every test that ran has a verdict line and the
	// slowest of them mean something; without -v the only verdicts are the
	// failing tests'.
	verbose bool
	pending []timed // verdicts since the last package's result line
	tests   []timed // every verdict read, with the package whose result line followed
	st      pkgState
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
	// testMark is the line go test -v prints when a test starts, pauses or
	// goes on, and when the lines after it are another test's than the
	// lines before ("=== NAME"): what follows it, up to the next mark or
	// verdict, is what the test it names printed.
	testMark = regexp.MustCompile(`^=== (RUN|PAUSE|CONT|NAME)\s+(\S+)\s*$`)
	// testTime is a test's verdict with its time: at the start of a line,
	// or glued to a print that had no newline. An indented one is a
	// subtest's, or a line of a message.
	testTime = regexp.MustCompile(`^(?:\S.*)?--- (PASS|FAIL|SKIP): (\S+) \((\d+(?:\.\d+)?)s\)\s*$`)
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
	if strings.HasPrefix(s, "=== ") && testMark.MatchString(s) {
		r.verbose = true
	}
	if t, ok := r.st.see(s); ok {
		r.pending = append(r.pending, t)
	}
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
	if m := okLine.FindStringSubmatch(s); m != nil && !r.st.printedOK() {
		r.inBuild = ""
		r.results++
		r.passed = append(r.passed, pkgResult{path: m[1], seconds: seconds(m[2])})
		r.block = r.block[:0]
		r.settle(m[1])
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
		r.settle(m[1])
		return
	}
	if skipLine.MatchString(s) {
		r.inBuild = ""
		r.results++
		r.block = r.block[:0]
		r.st = pkgState{}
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

// settle gives the verdicts read since the last result line their
// package: the one whose result line has just been read, or none ("")
// when the output ended without one.
func (r *report) settle(pkg string) {
	// A verdict read after a print that started with white space stands
	// only as its test's one verdict: the test's real one, or the last of
	// its kind, replaces it (verdictOf).
	real, last := map[string]bool{}, map[string]int{}
	for i, t := range r.pending {
		if t.glued {
			last[t.name] = i
		} else {
			real[t.name] = true
		}
	}
	for i, t := range r.pending {
		if t.glued && (real[t.name] || last[t.name] != i) {
			continue
		}
		t.pkg = pkg
		r.tests = append(r.tests, t)
	}
	r.pending = r.pending[:0]
	r.st = pkgState{}
}

// gluedVerdicts is the lines of a package's output that are a test's
// verdict after a print that started with white space, by their place in
// block: the ones settle keeps, found the same way.
func gluedVerdicts(block []string) map[int]timed {
	var st pkgState
	real, last := map[string]bool{}, map[string]int{}
	found := map[int]timed{}
	for i, s := range block {
		t, ok := st.see(s)
		switch {
		case !ok:
		case t.glued:
			found[i], last[t.name] = t, i
		default:
			real[t.name] = true
		}
	}
	for i, t := range found {
		if real[t.name] || last[t.name] != i {
			delete(found, i)
		}
	}
	return found
}

// end gives the packages that did not build their compiler output, and
// reads what came after the last package's result line.
func (r *report) end() {
	r.settle("")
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

// verboseLines is what each test printed before its verdict, by name, in
// output of go test -v: there a test's lines come as it prints them, under
// the mark that names it, and not after its verdict. Everything from a
// mark to the next mark or verdict is the named test's, a line the test
// printed itself (not through t.Log) included, since nothing else says
// whose it is and a message can be glued to such a print. Output without
// marks (no -v) gives nothing.
func verboseLines(block []string, glued map[int]timed) map[string][]string {
	var said map[string][]string
	now := "" // the test whose lines these are
	for i, s := range block {
		if strings.HasPrefix(s, "=== ") {
			if m := testMark.FindStringSubmatch(s); m != nil {
				now = m[2]
				if m[1] == "PAUSE" {
					now = ""
				}
				continue
			}
		}
		if now == "" {
			continue
		}
		// A verdict that is not indented ends the test's lines (under -v the
		// subtests' verdicts come after it, and an indented one before it is
		// a line of a message); so does whatever ends the binary.
		_, isGlued := glued[i]
		if s == "FAIL" || s == "PASS" || strings.HasPrefix(s, "panic: ") || strings.HasPrefix(s, "fatal error: ") ||
			strings.Contains(s, "--- ") && testTime.MatchString(s) || isGlued {
			now = ""
			continue
		}
		if t := strings.TrimSpace(s); t != "" {
			if said == nil {
				said = map[string][]string{}
			}
			said[now] = append(said[now], t)
		}
	}
	return said
}

// read finds the failing tests, and a panic or timeout, in the lines a
// failing package printed.
func (p *pkgResult) read(block []string) {
	glued := gluedVerdicts(block)
	said := verboseLines(block, glued)
	cur := -1 // the test whose lines are being read
	top := "" // the last failing test whose verdict was not indented
	for i := 0; i < len(block); i++ {
		s := block[i]
		// A verdict after a print that started with white space is the
		// test's own (verdictOf), and the parent of the indented ones after it.
		if g, ok := glued[i]; ok {
			cur = -1
			if g.verdict == "FAIL" {
				top = g.name
				p.tests = append(p.tests, failed{name: g.name, took: fmt.Sprintf("%.2fs", g.seconds), lines: said[g.name]})
				cur = len(p.tests) - 1
			}
			continue
		}
		// An indented verdict is a subtest's, under its parent's and named
		// after it. One that is not is a line of a message that quotes
		// another run, and stays with the test that printed it.
		if m := testFail.FindStringSubmatch(s); m != nil && (m[1] == "" || top != "" && strings.HasPrefix(m[2], top+"/")) {
			if m[1] == "" {
				top = m[2]
			}
			p.tests = append(p.tests, failed{name: m[2], took: m[3], lines: said[m[2]]})
			cur = len(p.tests) - 1
			continue
		}
		// A verdict glued to a print that had no newline is at the end of
		// a line that does not start with a space: the test's own, and the
		// parent of the indented ones after it. (A message that quotes a
		// verdict is a test's log line, and those are indented.)
		if m := testGlued.FindStringSubmatch(s); m != nil {
			top = m[1]
			p.tests = append(p.tests, failed{name: m[1], took: m[2], lines: said[m[1]]})
			cur = len(p.tests) - 1
			continue
		}
		if testOther.MatchString(s) {
			cur = -1
			// Under -v a test's subtests have their verdicts straight after
			// its own: past the next test's mark an indented verdict is a line
			// of a message again, whatever it names.
			if strings.HasPrefix(s, "=== ") {
				top = ""
			}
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

// GitHub shows a step's summary up to 1 MiB and nothing of one that is
// larger, and the summary that gets there is the one of the run that
// failed worst. summaryMax is what one summary file is kept under: every
// run that writes to it (both modules, a job's cut-off step) measures the
// file first and takes what is left, summaryLeast at least, so that a
// later run can still say what it is. The rest up to 1 MiB is for what
// else writes there (check.sh, for a stage that failed).
const (
	summaryMax   = 900 << 10
	summaryLeast = 8 << 10
)

// detail is how much of a failing run a summary shows. The first of
// details is everything, bounded a package and a test at a time as it
// always was; each one after it shows less, and markdownWithin takes the
// first that fits. What goes first is what there is most of and what the
// log has anyway, the lines the failing tests printed; the names of what
// failed go last.
type detail struct {
	testLines  int    // lines of one failing test
	maxTests   int    // failing tests named for one package
	otherLines int    // lines of a package's panic, build output or last lines; -1 for all that are shown in full
	list       bool   // the folded list of every test of a second or more
	cut        string // what is missing against the first, for the page
}

var details = []detail{
	{testLines, maxTests, -1, true, ""},
	{8, maxTests, -1, true, "each failing test has its first 8 lines"},
	{3, maxTests, -1, true, "each failing test has its first 3 lines"},
	{1, maxTests, -1, true, "each failing test has its first line"},
	{0, maxTests, 5, true, "the failing tests are named without the lines they printed, and a panic, build output or a package's last lines are cut to 5 lines"},
	{0, 10, 5, false, "a failing package has its first 10 failing tests named, without the lines they printed; a panic, build output or a package's last lines are cut to 5 lines; the list of every test of 1 s or more is left out"},
	{0, 0, 0, false, "a failing package has its name and the number of its failing tests, and nothing it printed; the list of every test of 1 s or more is left out"},
}

// lines is the bound for a block that is otherwise shown up to full lines.
func (d detail) lines(full int) int {
	if d.otherLines >= 0 && d.otherLines < full {
		return d.otherLines
	}
	return full
}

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
func (p *pkgResult) write(b *strings.Builder, loose bool, d detail) {
	for i, t := range p.tests {
		if i == d.maxTests {
			if i == 0 {
				fmt.Fprintf(b, "- failing tests: %d, in the log\n", len(p.tests))
			} else {
				fmt.Fprintf(b, "- and %d more failing tests, in the log\n", len(p.tests)-d.maxTests)
			}
			break
		}
		fmt.Fprintf(b, "- `%s` (%s)\n", t.name, t.took)
		if d.testLines > 0 {
			fence(b, t.lines, d.testLines)
		}
	}
	if p.stopped != nil {
		b.WriteString("- the test binary stopped, so the tests after this did not run:\n")
		fence(b, p.stopped, d.lines(len(p.stopped)))
	}
	if p.build != nil {
		b.WriteString("- it did not build:\n")
		fence(b, p.build, d.lines(testLines))
	}
	switch {
	case p.tail != nil && p.build == nil && loose:
		b.WriteString("- the last lines of the output:\n")
		fence(b, p.tail, d.lines(tailLines))
	case p.tail != nil && p.build == nil:
		b.WriteString("- no failing test is named; the last lines it printed:\n")
		fence(b, p.tail, d.lines(tailLines))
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
// with the slowest packages, and a -v run with its slowest tests under
// them (writeTests), which is where to look when a run nears its timeout.
// It is at most summaryMax bytes (markdownWithin).
func (r *report) markdown(name string) string {
	return r.markdownWithin(name, summaryMax)
}

// markdownWithin is the summary in at most limit bytes: with everything,
// when that fits, and else with the most that does (details), under a
// line that says what was cut and that the log has it. A run with more
// failing packages than even their names have room for is cut off at the
// end of a line, and says so.
func (r *report) markdownWithin(name string, limit int) string {
	const note = "**Shortened**, to stay within what GitHub shows of a step's summary (1 MiB): %s. The log, which is the job's artifact, has every line.\n\n"
	var md string
	for _, d := range details {
		md = r.markdownAt(name, d)
		if d.cut != "" {
			// Under the heading, which is the summary's first line.
			head, rest, _ := strings.Cut(md, "\n\n")
			md = head + "\n\n" + fmt.Sprintf(note, d.cut) + rest
		}
		if len(md) <= limit {
			return md
		}
	}
	// Nothing in the last of details is a code block, so any line can be
	// the last one.
	const end = "\n… cut off here: there is more than the page has room for, and the log has all of it.\n"
	md = md[:max(0, min(len(md), limit-len(end)))]
	if i := strings.LastIndexByte(md, '\n'); i >= 0 {
		md = md[:i]
	} else {
		md = ""
	}
	return md + end
}

// markdownAt is the summary with as much of a failing run as d says.
func (r *report) markdownAt(name string, d detail) string {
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
		p.write(&b, false, d)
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
		r.after.write(&b, true, d)
	}
	if len(r.other) > 0 {
		b.WriteString("Build output with no package result:\n\n")
		fence(&b, r.other, d.lines(2*testLines))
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
	r.writeTests(&b, d.list)
	return b.String()
}

const (
	slowTests = 25   // tests in the summary's table
	listFrom  = 1.0  // a test of this many seconds or more is in the list under the table
	listMax   = 1000 // lines of that list
)

// testTimes is where the time went, test by test, for output of go test
// -v: the tests slowest first, and what the summary and the terminal say
// of them. The times are go test's own, of tests and not of their
// subtests; a package's time is more than its tests' sum by what it does
// outside them.
type testTimes struct {
	all          []timed // every verdict, slowest first
	ran, skipped int
	sum          float64 // seconds, of all
	n            int     // the slowest that are shown whatever they took: slowTests at most, none of 0.00 s
	top          float64 // seconds, of those n
	listed       int     // tests of listFrom seconds or more
	listedSum    float64
}

// times is the tests' times, or nil for output without -v, which has the
// failing tests' verdicts alone.
func (r *report) times() *testTimes {
	if !r.verbose || len(r.tests) == 0 {
		return nil
	}
	tt := &testTimes{all: append([]timed{}, r.tests...)}
	sort.SliceStable(tt.all, func(i, j int) bool { return tt.all[i].seconds > tt.all[j].seconds })
	for _, t := range tt.all {
		if t.verdict == "SKIP" {
			tt.skipped++
		} else {
			tt.ran++
		}
		tt.sum += t.seconds
		if t.seconds >= listFrom {
			tt.listed++
			tt.listedSum += t.seconds
		}
	}
	for tt.n < len(tt.all) && tt.n < slowTests && tt.all[tt.n].seconds > 0 {
		tt.top += tt.all[tt.n].seconds
		tt.n++
	}
	return tt
}

// count is the sentence both forms start with.
func (tt *testTimes) count() string {
	were := "were"
	if tt.skipped == 1 {
		were = "was"
	}
	return fmt.Sprintf("Tests: %d ran and %d %s skipped, in %s by their own times.", tt.ran, tt.skipped, were, took(tt.sum))
}

// line is one test as "seconds package test", the form a list of tests is
// read back in: by a person, and by whatever adds up the tests of a shard.
func (t timed) line() string {
	pkg := t.pkg
	if pkg == "" {
		pkg = "-"
	}
	return fmt.Sprintf("%.2f %s %s%s", t.seconds, pkg, t.name, verdictNote(t.verdict))
}

// writeTests is the tests' times in the summary: how many tests ran, the
// slowest of them in a table, and under it, folded, every test of
// listFrom seconds or more as "seconds package test" lines, which is what
// a split of a package over several jobs is worked out from. Without list
// the table stands alone (a summary that has to be short: the same lines
// are printed under -times).
func (r *report) writeTests(b *strings.Builder, list bool) {
	tt := r.times()
	if tt == nil {
		return
	}
	b.WriteString(tt.count())
	if tt.n == 0 {
		b.WriteString(" None took 0.01 s.\n\n")
		return
	}
	fmt.Fprintf(b, " The %d slowest took %s of it:\n\n| Seconds | Package | Test |\n|---:|---|---|\n", tt.n, took(tt.top))
	for _, t := range tt.all[:tt.n] {
		fmt.Fprintf(b, "| %.2f | %s | `%s`%s |\n", t.seconds, pkgCell(t.pkg), t.name, verdictNote(t.verdict))
	}
	b.WriteString("\n")
	if tt.listed <= tt.n {
		return // the table has them all
	}
	if !list {
		fmt.Fprintf(b, "And %d more tests of %g s or more, in the log.\n\n", tt.listed-tt.n, listFrom)
		return
	}
	fmt.Fprintf(b, "<details><summary>Every test of %g s or more: %d tests, %s; the other %d took %s</summary>\n\n```\n",
		listFrom, tt.listed, took(tt.listedSum), len(tt.all)-tt.listed, took(tt.sum-tt.listedSum))
	for i, t := range tt.all[:tt.listed] {
		if i == listMax {
			fmt.Fprintf(b, "… %d more, in the log\n", tt.listed-listMax)
			break
		}
		b.WriteString(t.line() + "\n")
	}
	b.WriteString("```\n\n</details>\n\n")
}

// The lines the tests' times stand between on the terminal: what reads a
// job's log back looks for them.
const (
	timesStart = "== test times (%s)"
	timesEnd   = "== end of test times"
)

// timesText is the tests' times as plain text, for the terminal and so
// for a job's log (-times): the summary page is the one place GitHub keeps
// a step's summary, and nothing reads it from a terminal, where a job's
// log is one command away. One list, slowest first, of "seconds package
// test" lines: the slowTests slowest, and after them every other test of
// listFrom seconds or more, listMax lines at most. It stands between two
// marker lines, and with group inside the "::group::" that makes GitHub's
// page fold it. Output without -v gives nothing.
func (r *report) timesText(name string, group bool) string {
	tt := r.times()
	if tt == nil {
		return ""
	}
	var b strings.Builder
	if group {
		b.WriteString("::group::")
	}
	fmt.Fprintf(&b, timesStart+"\n%s", name, tt.count())
	lines := max(tt.n, min(tt.listed, listMax))
	switch {
	case tt.n == 0:
		b.WriteString(" None took 0.01 s.\n")
	case tt.listed <= tt.n:
		fmt.Fprintf(&b, " The %d slowest took %s of it (seconds, package, test):\n", tt.n, took(tt.top))
	default:
		fmt.Fprintf(&b, " The %d slowest took %s of it. Every test of %g s or more, slowest first (seconds, package, test): %d tests, %s; the other %d took %s.\n",
			tt.n, took(tt.top), listFrom, tt.listed, took(tt.listedSum), len(tt.all)-tt.listed, took(tt.sum-tt.listedSum))
	}
	for _, t := range tt.all[:lines] {
		b.WriteString(t.line() + "\n")
	}
	if tt.listed > lines {
		fmt.Fprintf(&b, "… %d more of %g s or more, in the log\n", tt.listed-lines, listFrom)
	}
	b.WriteString(timesEnd + "\n")
	if group {
		b.WriteString("::endgroup::\n")
	}
	return b.String()
}

// pkgCell is a package in the table: its path, or what a test whose
// package never got a result line is filed under.
func pkgCell(pkg string) string {
	if pkg == "" {
		return "(no result line)"
	}
	return "`" + pkg + "`"
}

// verdictNote marks a test in the lists that did not pass.
func verdictNote(v string) string {
	switch v {
	case "FAIL":
		return " (failed)"
	case "SKIP":
		return " (skipped)"
	}
	return ""
}

func took(s float64) string {
	if s >= 60 {
		return fmt.Sprintf("%dm%02ds", int(s)/60, int(s)%60)
	}
	return fmt.Sprintf("%.1fs", s)
}

// fence writes lines as a code block inside a list item, at most max of
// them, each cut to lineWidth. With max 0 it says how many there are, and
// writes no block.
func fence(b *strings.Builder, lines []string, max int) {
	if len(lines) == 0 {
		return
	}
	if max <= 0 {
		fmt.Fprintf(b, "  %d lines, in the log\n", len(lines))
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
