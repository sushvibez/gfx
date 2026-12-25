package main

// Tests of what the report reads from go test -v: every test's time, a
// failing test's lines (which -v prints before the verdict, not after),
// and -quiet. testdata/verbose.txt is the output of go 1.27.4 on Windows
// (2026-12-25) for four scratch packages under go test -v -timeout 4s,
// with the paths renamed as the other fixtures have them:
//
//	bad   a passing test; TestFailsPlain (three lines, one of two rows);
//	      TestTable, whose subtest n2 fails and which logs a line itself
//	      after its subtests; TestParallelGroup, three parallel subtests
//	      of which b fails; a skip; TestPrintsDirectly, which prints to
//	      stdout and stderr and then a line with no newline before
//	      t.Error; TestDeepFail/outer/inner
//	boom  a failing test, then a write to a nil map
//	good  five passing tests that sleep (1.3 s; two subtests of 0.55 s;
//	      0.25 s and then a skip; 0.12 s)
//	hang  a test that sleeps an hour, ended by the timeout

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// linesOf is the lines the report lists for one failing test of p.
func linesOf(t *testing.T, p pkgResult, name string) []string {
	t.Helper()
	for _, f := range p.tests {
		if f.name == name {
			return f.lines
		}
	}
	t.Errorf("%s: %s is not listed as failing", p.path, name)
	return nil
}

// Under -v a failing test's lines are the ones printed under its mark,
// before its verdict: each test gets its own and no other's, parallel
// subtests and a parent that logs after its subtests included.
func TestVerboseFailingTestsHaveTheirLines(t *testing.T) {
	r, md := summarise(t, "verbose.txt")
	if got := names(r.failed); got != "example.test/verbose/bad example.test/verbose/boom example.test/verbose/hang" {
		t.Fatalf("failed packages: %s", got)
	}
	if got := names(r.passed); got != "example.test/verbose/good" {
		t.Errorf("passed packages: %s", got)
	}
	bad, boom, hang := r.failed[0], r.failed[1], r.failed[2]
	var listed []string
	for _, f := range bad.tests {
		listed = append(listed, f.name)
	}
	// TestParallelGroup and TestDeepFail failed through their subtests alone
	// and printed nothing; TestTable printed a line of its own.
	if got, want := strings.Join(listed, " "), "TestFailsPlain TestTable TestTable/n2 TestParallelGroup/b TestPrintsDirectly TestDeepFail/outer/inner"; got != want {
		t.Errorf("bad's failing tests: %s\nwant: %s", got, want)
	}
	for name, want := range map[string]string{
		"TestFailsPlain":           "a_test.go:16: first line|a_test.go:18: got 1, want 2|and a second line of the message|a_test.go:19: stopped here",
		"TestTable":                "a_test.go:31: the parent's own line, after its subtests",
		"TestTable/n2":             "a_test.go:25: case 2|a_test.go:27: got 2, want odd",
		"TestParallelGroup/b":      "a_test.go:39: b logs after the pause|a_test.go:41: b fails",
		"TestPrintsDirectly":       "printed to stdout by the test|printed to stderr by the test|progress 99%    a_test.go:55: after a print with no newline",
		"TestDeepFail/outer/inner": "a_test.go:61: deep",
	} {
		if got := strings.Join(linesOf(t, bad, name), "|"); got != want {
			t.Errorf("%s's lines: %q\nwant: %q", name, got, want)
		}
	}
	if len(boom.tests) != 2 || boom.tests[1].name != "TestBoom" || strings.Join(boom.tests[1].lines, "|") != "a_test.go:11: about to write to a nil map" ||
		len(boom.stopped) == 0 || !strings.HasPrefix(boom.stopped[0], "panic: assignment to entry in nil map") {
		t.Errorf("boom: tests %+v, stopped %q", boom.tests, boom.stopped)
	}
	if len(hang.tests) != 0 || len(hang.stopped) != 3 || !strings.Contains(hang.stopped[2], "TestHangs (4s)") {
		t.Errorf("hang: tests %+v, stopped %q", hang.tests, hang.stopped)
	}
	wantIn(t, md,
		"### verbose.txt: 3 of 4 packages failed",
		"- `TestParallelGroup/b` (0.01s)\n  ```\n  a_test.go:39: b logs after the pause\n  a_test.go:41: b fails\n  ```\n",
		"  panic: test timed out after 4s\n")
	// No test that passed or was skipped is named as failing, and no line
	// of one is in a failing test's.
	for _, not := range []string{"- `TestPasses`", "- `TestSkips`", "- `TestTable/n1`", "- `TestParallelGroup/a`", "a logs after the pause", "case 1", "a passing test's line", "not here"} {
		if strings.Contains(md, not) {
			t.Errorf("the summary has %q", not)
		}
	}
}

// The summary of a -v run ends with where the time went: how many tests
// ran, and the slowest with package, test and seconds, slowest first,
// those that failed or were skipped marked. Subtests are inside their
// test's time and have no row.
func TestVerboseSlowestTests(t *testing.T) {
	r, md := summarise(t, "verbose.txt")
	if !r.verbose || len(r.tests) != 17 {
		t.Fatalf("verbose %v, %d verdicts read, want 17", r.verbose, len(r.tests))
	}
	wantIn(t, md,
		"Tests: 15 ran and 2 were skipped, in 2.9s by their own times. The 7 slowest took 2.9s of it:\n\n"+
			"| Seconds | Package | Test |\n|---:|---|---|\n"+
			"| 1.30 | `example.test/verbose/good` | `TestSlowest` |\n"+
			"| 1.10 | `example.test/verbose/good` | `TestSlowWithSubtests` |\n"+
			"| 0.25 | `example.test/verbose/good` | `TestSkipsLate` (skipped) |\n"+
			"| 0.12 | `example.test/verbose/good` | `TestMiddling` |\n"+
			"| 0.04 | `example.test/verbose/hang` | `TestFine` |\n"+
			"| 0.03 | `example.test/verbose/bad` | `TestPasses` |\n"+
			"| 0.02 | `example.test/verbose/bad` | `TestFailsPlain` (failed) |\n\n")
	if strings.Contains(md, "TestSlowWithSubtests/a") || strings.Contains(md, "<details>") {
		t.Errorf("a subtest has a row, or two tests of a second or more a list of their own:\n%s", md)
	}
	if !strings.HasSuffix(md, "(failed) |\n\n") {
		t.Errorf("the tests' times are not the summary's last part:\n%s", md)
	}
}

// verboseRun is the output of go test -v for packages whose tests all
// pass: tests[i] seconds for the i-th test of each.
func verboseRun(pkgs int, tests []float64) string {
	var b strings.Builder
	for p := 0; p < pkgs; p++ {
		sum := 0.0
		for i, s := range tests {
			fmt.Fprintf(&b, "=== RUN   TestP%dN%d\n    a_test.go:3: a line of its own\n--- PASS: TestP%dN%d (%.2fs)\n", p, i, p, i, s)
			sum += s
		}
		fmt.Fprintf(&b, "PASS\nok  \ta/p%d\t%.3fs\n", p, sum+0.5)
	}
	return b.String()
}

// A passing run says where its time went too: the 25 slowest in the
// table, and folded under it every test of a second or more with its
// package, so that the sum of any set of tests can be worked out from the
// page. The list has a bound, and so has the summary.
func TestVerbosePassingRunListsItsTests(t *testing.T) {
	// Two packages of 40 tests: 0.00 s, 0.25 s, … 9.75 s.
	var secs []float64
	for i := 0; i < 40; i++ {
		secs = append(secs, float64(i)/4)
	}
	r, md := reportOf(verboseRun(2, secs))
	if len(r.failed) != 0 || len(r.tests) != 80 {
		t.Fatalf("%d failed packages, %d verdicts", len(r.failed), len(r.tests))
	}
	// 36 tests a package are of 1 s or more (4, 5, … 39 quarters): their sum
	// is 2 × (4+…+39)/4 = 387 s, and all 80 take 2 × (0+…+39)/4 = 390 s.
	// The 25 slowest are 9.75 twice, … 7.00 twice, and one 6.75.
	wantIn(t, md,
		"### run: 2 packages passed\n\n",
		"Tests: 80 ran and 0 were skipped, in 6m30s by their own times. The 25 slowest took 3m27s of it:\n\n| Seconds | Package | Test |\n|---:|---|---|\n| 9.75 | `a/p0` | `TestP0N39` |\n| 9.75 | `a/p1` | `TestP1N39` |\n| 9.50 | `a/p0` | `TestP0N38` |\n",
		"| 6.75 | `a/p0` | `TestP0N27` |\n\n<details><summary>Every test of 1 s or more: 72 tests, 6m27s; the other 8 took 3.0s</summary>\n\n```\n9.75 a/p0 TestP0N39\n9.75 a/p1 TestP1N39\n",
		"1.00 a/p0 TestP0N4\n1.00 a/p1 TestP1N4\n```\n\n</details>\n\n")
	if n := strings.Count(md, "` |\n"); n != 25 {
		t.Errorf("the table has %d rows, want 25", n)
	}
	if strings.Contains(md, "TestP0N3\n") || strings.Contains(md, "TestP1N26` |") {
		t.Errorf("a test under a second is in the list, or a 26th in the table:\n%s", md)
	}
	if strings.Contains(md, "a line of its own") {
		t.Error("a passing test's line is in the summary")
	}

	// 1,200 tests of two seconds: the list stops at its bound and says what
	// it left out, and the summary stays far under the megabyte a step's
	// summary may be on GitHub.
	long := make([]float64, 1200)
	for i := range long {
		long[i] = 2
	}
	_, md = reportOf(verboseRun(1, long))
	wantIn(t, md, "Every test of 1 s or more: 1200 tests, 40m00s; the other 0 took 0.0s", "\n… 200 more, in the log\n```\n")
	if n := strings.Count(md, "\n2.00 a/p0 "); n != listMax {
		t.Errorf("%d tests are listed, want %d", n, listMax)
	}
	if len(md) > 100<<10 {
		t.Errorf("a summary of %d bytes", len(md))
	}

	_, md = reportOf("=== RUN   TestS\n    a_test.go:3: no device\n--- SKIP: TestS (0.00s)\n=== RUN   TestA\n--- PASS: TestA (0.50s)\nPASS\nok  \ta/a\t0.6s\n")
	wantIn(t, md, "Tests: 1 ran and 1 was skipped, in 0.5s by their own times. The 1 slowest took 0.5s of it:\n")

	// Tests that take no time at all have no table.
	_, md = reportOf(verboseRun(1, []float64{0, 0}))
	if want := "### run: 1 package passed\n\nTests: 2 ran and 0 were skipped, in 0.0s by their own times. None took 0.01 s.\n\n"; md != want {
		t.Errorf("summary %q, want %q", md, want)
	}
}

// Without -v the only verdicts are the failing tests', and the slowest of
// those say nothing about where the time went: the summary is what it
// was.
func TestPlainOutputHasNoTestTimes(t *testing.T) {
	for _, file := range []string{"linux.txt", "windows.txt", "mixed.txt"} {
		r, md := summarise(t, file)
		if r.verbose || strings.Contains(md, "Tests: ") || strings.Contains(md, "| Seconds |") {
			t.Errorf("%s: verbose %v, and the summary has the tests' times:\n%s", file, r.verbose, md)
		}
	}
}

// Which lines are a test's verdict with its time: one at the start of a
// line or glued to a print without a newline; not a subtest's, not one a
// message quotes. A verdict with no result line after it has no package,
// and the table says so.
func TestVerboseVerdictLines(t *testing.T) {
	r, md := reportOf("=== RUN   TestA\n    a_test.go:3: quoting: --- PASS: TestGhostInLine (7.00s)\n        --- PASS: TestGhostIndented (8.00s)\n--- PASS: TestA (1.50s)\n" +
		"=== RUN   TestSub\n=== RUN   TestSub/one\n--- PASS: TestSub (0.50s)\n    --- PASS: TestSub/one (0.40s)\n" +
		"=== RUN   TestGlued\nprogress 99%--- PASS: TestGlued (0.25s)\nPASS\nok  \ta/a\t2.4s\n" +
		"=== RUN   TestCutOff\n--- PASS: TestCutOff (3.00s)\n=== RUN   TestRunning\n")
	var got []string
	for _, v := range r.tests {
		got = append(got, fmt.Sprintf("%s:%s:%s:%.2f", v.pkg, v.name, v.verdict, v.seconds))
	}
	if s, want := strings.Join(got, " "), "a/a:TestA:PASS:1.50 a/a:TestSub:PASS:0.50 a/a:TestGlued:PASS:0.25 :TestCutOff:PASS:3.00"; s != want {
		t.Errorf("verdicts read: %s\nwant: %s", s, want)
	}
	wantIn(t, md, "| 3.00 | (no result line) | `TestCutOff` |\n| 1.50 | `a/a` | `TestA` |\n")
}

// Under -v the verdicts of a test's subtests come straight after its own.
// An indented verdict under a later test's mark is a line that test
// logged, whatever it names: it is neither a failing test nor the end of
// the lines of the test that logged it.
func TestVerboseQuotedVerdictIsALine(t *testing.T) {
	r, md := reportOf("=== RUN   TestFirst\n=== RUN   TestFirst/sub\n    a_test.go:5: the real subtest fails\n--- FAIL: TestFirst (0.00s)\n    --- FAIL: TestFirst/sub (0.00s)\n" +
		"=== RUN   TestQuotes\n    a_test.go:9: another run said:\n        --- FAIL: TestFirst/ghost (0.00s)\n            ghost_test.go:1: ghost line\n    a_test.go:10: and a line after it\n--- FAIL: TestQuotes (0.00s)\n" +
		"FAIL\nFAIL\ta/b\t0.5s\nFAIL\n")
	var listed []string
	for _, f := range r.failed[0].tests {
		listed = append(listed, f.name)
	}
	if got := strings.Join(listed, " "); got != "TestFirst/sub TestQuotes" {
		t.Errorf("failing tests: %q\n%s", got, md)
	}
	if l := linesOf(t, r.failed[0], "TestQuotes"); len(l) != 4 || l[1] != "--- FAIL: TestFirst/ghost (0.00s)" || l[3] != "a_test.go:10: and a line after it" {
		t.Errorf("TestQuotes' lines: %q", l)
	}
}

// A parallel test that has paused prints nothing until it goes on: what is
// printed meanwhile, without a mark of its own, is not its line.
func TestVerbosePausedTestHasNoLines(t *testing.T) {
	r, md := reportOf("=== RUN   TestGroup\n=== RUN   TestGroup/a\n=== PAUSE TestGroup/a\nprinted by the loop that starts them\n" +
		"=== CONT  TestGroup/a\n    a_test.go:7: a fails\n--- FAIL: TestGroup (0.00s)\n    --- FAIL: TestGroup/a (0.00s)\nFAIL\nFAIL\ta/b\t0.5s\nFAIL\n")
	if l := linesOf(t, r.failed[0], "TestGroup/a"); len(l) != 1 || l[0] != "a_test.go:7: a fails" {
		t.Errorf("TestGroup/a's lines: %q\n%s", l, md)
	}
}

// quietOn is the command with -quiet on text, as main runs it: what it
// passed on, its exit status and the log.
func quietOn(t *testing.T, text string, chunk int) (out string, status int, log string) {
	t.Helper()
	dir := t.TempDir()
	var stdout, stderr strings.Builder
	// The filter is given the output in pieces of chunk bytes, to show that
	// where a write ends is of no account to it.
	q := &quiet{w: &stdout}
	status = run(strings.NewReader(text), &chunked{q, chunk}, &stderr, "run", dir+"/log.txt", "", "no test files", "")
	if err := q.end(); err != nil {
		t.Fatal(err)
	}
	l, _ := os.ReadFile(dir + "/log.txt")
	return stdout.String(), status, string(l)
}

// chunked hands what is written to it on in pieces of n bytes at most (0:
// whole).
type chunked struct {
	q *quiet
	n int
}

func (c *chunked) Write(p []byte) (int, error) {
	done := 0
	for len(p) > 0 {
		k := len(p)
		if c.n > 0 && k > c.n {
			k = c.n
		}
		if _, err := c.q.Write(p[:k]); err != nil {
			return done, err
		}
		done, p = done+k, p[k:]
	}
	return done, nil
}

func fixture(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// -quiet passes on, of a -v run, what go test prints without -v for a
// package that passes (its result line) and everything for one that
// fails, in the order it came; the log has every line. The status is the
// one without it.
func TestQuietHoldsBackAPassingPackagesTests(t *testing.T) {
	in := fixture(t, "verbose.txt")
	// good's 19 lines of tests, from its first "=== RUN" to its "PASS", are
	// all that is held back.
	start := strings.Index(in, "=== RUN   TestQuick\n")
	end := strings.Index(in, "ok  \texample.test/verbose/good\t")
	if start < 0 || end < start || strings.Count(in[start:end], "\n") != 19 {
		t.Fatalf("the fixture's passing package is not where it was: %d to %d", start, end)
	}
	want := in[:start] + in[end:]
	for _, chunk := range []int{0, 1, 7} {
		out, status, log := quietOn(t, in, chunk)
		if out != want {
			t.Errorf("pieces of %d: passed on %d bytes, want %d:\n%s", chunk, len(out), len(want), out)
		}
		if status != 1 || log != "== run\n"+in {
			t.Errorf("pieces of %d: status %d, and the log has %d bytes, want %d", chunk, status, len(log), len(in)+7)
		}
	}
}

// Output that is not -v's passes through -quiet as it came, whatever is in
// it: the runs of the other fixtures are passed on as they are without it.
func TestQuietLeavesPlainOutputAlone(t *testing.T) {
	for _, file := range []string{"linux.txt", "windows.txt", "mixed.txt"} {
		in := fixture(t, file)
		plain, plainStatus, _, _ := runOn(t, in, "no test files")
		out, status, _ := quietOn(t, in, 0)
		if out != plain || status != plainStatus {
			t.Errorf("%s: -quiet passed on %d bytes with status %d; without it %d bytes with status %d", file, len(out), status, len(plain), plainStatus)
		}
	}
}

func TestQuietCases(t *testing.T) {
	const tests = "=== RUN   TestA\n    a_test.go:3: a line\n--- PASS: TestA (0.10s)\n"
	cases := []struct{ name, in, want string }{
		{"a passing package is its result line", tests + "PASS\nok  \ta/a\t0.3s\n", "ok  \ta/a\t0.3s\n"},
		{"a failing package is everything", "=== RUN   TestA\n    a_test.go:3: bad\n--- FAIL: TestA (0.10s)\nFAIL\nFAIL\ta/a\t0.3s\nFAIL\n",
			"=== RUN   TestA\n    a_test.go:3: bad\n--- FAIL: TestA (0.10s)\nFAIL\nFAIL\ta/a\t0.3s\nFAIL\n"},
		// The compiler's lines and go's own come before any test's, and are
		// passed on at once, in their place.
		{"build output before the tests", "go: downloading a/z v1.0.0\n# a/b [a/b.test]\nb/a_test.go:5:2: undefined: x\n" + tests + "PASS\nok  \ta/a\t0.3s\nFAIL\ta/b [build failed]\nFAIL\n",
			"go: downloading a/z v1.0.0\n# a/b [a/b.test]\nb/a_test.go:5:2: undefined: x\nok  \ta/a\t0.3s\nFAIL\ta/b [build failed]\nFAIL\n"},
		// A package with test files and no test to run.
		{"no tests to run", "testing: warning: no tests to run\nPASS\nok  \ta/a\t0.3s [no tests to run]\n", "ok  \ta/a\t0.3s [no tests to run]\n"},
		// go test's line for a package with no test files is another
		// package's: it is hidden or passed on, and what is held stays held.
		{"a package with no test files", tests + "?   \ta/c\t[no test files]\n?   \ta/d\t[no tests here]\nPASS\nok  \ta/a\t0.3s\n", "?   \ta/d\t[no tests here]\nok  \ta/a\t0.3s\n"},
		// A run that is cut off in the middle of a package: what it had
		// printed is passed on when the input ends, a last line with no
		// newline too.
		{"cut off", "ok  \ta/a\t0.3s\n" + tests + "=== RUN   TestB\n    b_test.go:1: cut he", "ok  \ta/a\t0.3s\n" + tests + "=== RUN   TestB\n    b_test.go:1: cut he\n"},
		{"cut off in a panic", tests + "=== RUN   TestB\npanic: test timed out after 3s\n\trunning tests:\n\t\tTestB (3s)\n", tests + "=== RUN   TestB\npanic: test timed out after 3s\n\trunning tests:\n\t\tTestB (3s)\n"},
		// Two packages, one after the other: the first one's tests are not
		// passed on with the second's failure.
		{"a pass and then a failure", tests + "PASS\nok  \ta/a\t0.3s\n=== RUN   TestB\n    b_test.go:1: bad\n--- FAIL: TestB (0.00s)\nFAIL\nFAIL\ta/b\t0.2s\nFAIL\n",
			"ok  \ta/a\t0.3s\n=== RUN   TestB\n    b_test.go:1: bad\n--- FAIL: TestB (0.00s)\nFAIL\nFAIL\ta/b\t0.2s\nFAIL\n"},
		{"nothing", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, chunk := range []int{0, 1} {
				if out, _, log := quietOn(t, c.in, chunk); out != c.want {
					t.Errorf("pieces of %d: passed on %q, want %q", chunk, out, c.want)
				} else if in := c.in; in != "" && !strings.HasSuffix(log, strings.TrimSuffix(in, "\n")+"\n") {
					t.Errorf("the log lacks what was read: %q", log)
				}
			}
		})
	}
	// What is written with no newline after it is a line when the output
	// ends, and is held until then like the lines before it.
	var b strings.Builder
	q := &quiet{w: &b}
	io.WriteString(q, "=== RUN   TestA\n--- PASS: TestA (0.1")
	if b.Len() != 0 {
		t.Errorf("passed on before the result line: %q", b.String())
	}
	if err := q.end(); err != nil || b.String() != "=== RUN   TestA\n--- PASS: TestA (0.1\n" {
		t.Errorf("at the end: %q, %v", b.String(), err)
	}
}

// commandOn pipes input through the command itself, which the test binary
// is when reviewAsTool is set, and returns what it printed and its exit
// status.
func commandOn(t *testing.T, input string, args ...string) (stdout string, status int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), reviewAsTool+"=1")
	cmd.Stdin = strings.NewReader(input)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		status = ee.ExitCode()
	default:
		t.Fatal(err)
	}
	return out.String(), status
}

// The command itself with -quiet, as check.sh runs it: the terminal gets a
// passing package's result line, the log every line, the summary the
// tests' times, and the status is the run's.
func TestQuietCommand(t *testing.T) {
	dir := t.TempDir()
	in := fixture(t, "verbose.txt")
	for _, c := range []struct {
		name, in string
		status   int
		out, sum string
	}{
		{"failing", in, 1, "FAIL\texample.test/verbose/hang\t", "| 1.30 | `example.test/verbose/good` | `TestSlowest` |"},
		{"passing", verboseRun(2, []float64{0.5, 2}), 0, "ok  \ta/p0\t3.000s\nok  \ta/p1\t3.000s\n", "### passing: 2 packages passed\n\nTests: 4 ran and 0 were skipped, in 5.0s by their own times. The 4 slowest took 5.0s of it:"},
	} {
		sum, log := dir+"/"+c.name+".md", dir+"/"+c.name+".log"
		out, status := commandOn(t, c.in, "-quiet", "-name", c.name, "-summary", sum, "-log", log)
		s, _ := os.ReadFile(sum)
		l, _ := os.ReadFile(log)
		if status != c.status || !strings.Contains(out, c.out) || !strings.Contains(string(s), c.sum) || string(l) != "== "+c.name+"\n"+c.in {
			t.Errorf("%s: status %d, passed on %d bytes, a log of %d bytes for %d read, and the summary:\n%s", c.name, status, len(out), len(l), len(c.in), s)
		}
		if c.status == 0 && out != c.out {
			t.Errorf("%s: passed on %q, want the result lines alone", c.name, out)
		}
		if strings.Contains(out, "TestSlowWithSubtests") {
			t.Errorf("%s: a passing package's tests were passed on", c.name)
		}
	}
}

// -tests writes every test's verdict that was read, a line each: what a
// run of one shard of a package is held to (internal/testshard -ran).
// Tests and not subtests; a test whose package got no result line has "-"
// for it; the file is this run's alone, written anew.
func TestTestsFile(t *testing.T) {
	dir := t.TempDir()
	file := dir + "/tests.txt"
	if err := os.WriteFile(file, []byte("PASS 9.99 old/run TestOfAnEarlierRun\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := fixture(t, "verbose.txt") + "=== RUN   TestCutOff\n--- PASS: TestCutOff (3.00s)\n=== RUN   TestRunning\n"
	status := options{name: "run", testsPath: file}.run(strings.NewReader(in), io.Discard, io.Discard)
	b, _ := os.ReadFile(file)
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if status != 1 || len(lines) != 18 {
		t.Fatalf("status %d, %d lines:\n%s", status, len(lines), b)
	}
	if lines[0] != "PASS 0.03 example.test/verbose/bad TestPasses" || lines[1] != "FAIL 0.02 example.test/verbose/bad TestFailsPlain" || lines[17] != "PASS 3.00 - TestCutOff" {
		t.Errorf("the first two and the last: %q, %q, %q", lines[0], lines[1], lines[17])
	}
	wantIn(t, string(b), "SKIP 0.00 example.test/verbose/bad TestSkips\n", "SKIP 0.25 example.test/verbose/good TestSkipsLate\n", "PASS 1.10 example.test/verbose/good TestSlowWithSubtests\n")
	for _, not := range []string{"/n2", "TestSlowWithSubtests/a", "TestHangs", "TestRunning", "TestOfAnEarlierRun"} {
		if strings.Contains(string(b), not) {
			t.Errorf("the file has %q:\n%s", not, b)
		}
	}
	// Without -v the failing tests alone have verdicts, and a passing run
	// none: the file is then empty, which nothing takes for a run of tests.
	if status := (options{testsPath: file}).run(strings.NewReader("ok  \ta/a\t0.1s\n"), io.Discard, io.Discard); status != 0 {
		t.Errorf("status %d", status)
	}
	if b, err := os.ReadFile(file); err != nil || len(b) != 0 {
		t.Errorf("after a run without -v: %q, %v", b, err)
	}
	// A file that cannot be written is status 2, like a log or a summary.
	if status := (options{testsPath: dir + "/no such dir/x"}).run(strings.NewReader("ok  \ta/a\t0.1s\n"), io.Discard, io.Discard); status != 2 {
		t.Errorf("a file that cannot be written: status %d, want 2", status)
	}
	// The command's own flag.
	if _, status := commandOn(t, verboseRun(1, []float64{0.5, 2}), "-quiet", "-tests", file); status != 0 {
		t.Errorf("the command: status %d", status)
	}
	if b, _ := os.ReadFile(file); string(b) != "PASS 0.50 a/p0 TestP0N0\nPASS 2.00 a/p0 TestP0N1\n" {
		t.Errorf("the command wrote %q", b)
	}
}

// -times puts the tests' times on the terminal after the output, where a
// job's log keeps them: one list, slowest first, between two marker
// lines, every line of it "seconds package test". The log file, which is
// go test's output, does not get them.
func TestTimesOnTheTerminal(t *testing.T) {
	dir := t.TempDir()
	on := func(in string, o options) (string, string) {
		var out strings.Builder
		o.name, o.logPath, o.times = "tests (framework)", dir+"/log.txt", true
		os.Remove(o.logPath)
		q := &quiet{w: &out}
		o.run(strings.NewReader(in), q, io.Discard)
		if err := q.end(); err != nil {
			t.Fatal(err)
		}
		log, _ := os.ReadFile(o.logPath)
		return out.String(), string(log)
	}
	// The fixture: its seven tests that took any time are fewer than 25, and
	// the two of a second or more are among them.
	in := fixture(t, "verbose.txt")
	out, log := on(in, options{})
	want := "== test times (tests (framework))\n" +
		"Tests: 15 ran and 2 were skipped, in 2.9s by their own times. The 7 slowest took 2.9s of it (seconds, package, test):\n" +
		"1.30 example.test/verbose/good TestSlowest\n" +
		"1.10 example.test/verbose/good TestSlowWithSubtests\n" +
		"0.25 example.test/verbose/good TestSkipsLate (skipped)\n" +
		"0.12 example.test/verbose/good TestMiddling\n" +
		"0.04 example.test/verbose/hang TestFine\n" +
		"0.03 example.test/verbose/bad TestPasses\n" +
		"0.02 example.test/verbose/bad TestFailsPlain (failed)\n" +
		"== end of test times\n"
	if !strings.HasSuffix(out, "FAIL\texample.test/verbose/hang\t4.835s\nFAIL\n"+want) {
		t.Errorf("after the output:\n%s\nwant it to end with:\n%s", out[max(0, len(out)-900):], want)
	}
	if log != "== tests (framework)\n"+in {
		t.Errorf("the log has %d bytes, want go test's %d and the heading", len(log), len(in))
	}

	// A passing run of 80 tests: the result lines, then the 25 slowest and
	// after them the rest of the 72 of a second or more, in one list.
	out, _ = on(verboseRun(2, quarters(40)), options{})
	head := "ok  \ta/p0\t195.500s\nok  \ta/p1\t195.500s\n== test times (tests (framework))\n" +
		"Tests: 80 ran and 0 were skipped, in 6m30s by their own times. The 25 slowest took 3m27s of it. " +
		"Every test of 1 s or more, slowest first (seconds, package, test): 72 tests, 6m27s; the other 8 took 3.0s.\n" +
		"9.75 a/p0 TestP0N39\n9.75 a/p1 TestP1N39\n9.50 a/p0 TestP0N38\n"
	if !strings.HasPrefix(out, head) || !strings.HasSuffix(out, "1.00 a/p0 TestP0N4\n1.00 a/p1 TestP1N4\n== end of test times\n") {
		t.Errorf("a passing run:\n%s", out)
	}
	if got := timesBetweenMarkers(t, out); len(got) != 72 || got[24] != "6.75 a/p0 TestP0N27" {
		t.Errorf("%d tests between the markers, the 25th %q", len(got), got[min(24, len(got)-1)])
	}

	// On GitHub the same lines stand inside a group, which its page folds;
	// the markers are still what a search of the log finds.
	out, _ = on(verboseRun(1, []float64{0.5, 2}), options{group: true})
	if want := "ok  \ta/p0\t3.000s\n::group::== test times (tests (framework))\n" +
		"Tests: 2 ran and 0 were skipped, in 2.5s by their own times. The 2 slowest took 2.5s of it (seconds, package, test):\n" +
		"2.00 a/p0 TestP0N1\n0.50 a/p0 TestP0N0\n== end of test times\n::endgroup::\n"; out != want {
		t.Errorf("in a group: %q\nwant: %q", out, want)
	}

	// The list has the bound the summary's has.
	long := make([]float64, 1200)
	for i := range long {
		long[i] = 2
	}
	out, _ = on(verboseRun(1, long), options{})
	if got := timesBetweenMarkers(t, out); len(got) != listMax || !strings.Contains(out, "\n… 200 more of 1 s or more, in the log\n== end of test times\n") {
		t.Errorf("%d tests between the markers, want %d and a line for the 200 left out", len(got), listMax)
	}

	// Tests that took no time, and output without -v, whose only verdicts
	// are the failing tests': nothing to list, and for the second nothing
	// at all.
	out, _ = on(verboseRun(1, []float64{0, 0}), options{})
	if want := "ok  \ta/p0\t0.500s\n== test times (tests (framework))\nTests: 2 ran and 0 were skipped, in 0.0s by their own times. None took 0.01 s.\n== end of test times\n"; out != want {
		t.Errorf("no time at all: %q", out)
	}
	for _, file := range []string{"linux.txt", "mixed.txt"} {
		in := fixture(t, file)
		plain, _, _, _ := runOn(t, in, "")
		if out, _ := on(in, options{}); out != plain {
			t.Errorf("%s, which is not -v's: -times printed %d bytes where there were %d", file, len(out), len(plain))
		}
	}

	// The command's flag, as check.sh passes it.
	cmdOut, status := commandOn(t, verboseRun(1, []float64{0.5, 2}), "-quiet", "-times", "-name", "tests (examples)")
	if got := timesBetweenMarkers(t, cmdOut); status != 0 || len(got) != 2 || got[0] != "2.00 a/p0 TestP0N1" || !strings.Contains(cmdOut, "== test times (tests (examples))\n") {
		t.Errorf("the command: status %d, %q", status, cmdOut)
	}
}

// quarters is n times: 0, 0.25, 0.5 … seconds.
func quarters(n int) []float64 {
	var secs []float64
	for i := 0; i < n; i++ {
		secs = append(secs, float64(i)/4)
	}
	return secs
}

// timesBetweenMarkers reads the tests' times back from what was printed,
// as docs/headless-and-ci.md says to read them from a job's log: the
// lines between the two markers that are "seconds package test".
func timesBetweenMarkers(t *testing.T, out string) []string {
	t.Helper()
	_, rest, ok := strings.Cut(out, "== test times (")
	body, _, ok2 := strings.Cut(rest, "\n"+timesEnd+"\n")
	if !ok || !ok2 {
		t.Fatalf("no markers in %q", out)
	}
	var tests []string
	for _, line := range strings.Split(body, "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.HasPrefix(f[2], "Test") {
			continue
		}
		if _, err := fmt.Sscanf(f[0], "%f", new(float64)); err != nil {
			t.Errorf("a line of the list does not start with seconds: %q", line)
		}
		tests = append(tests, line)
	}
	return tests
}
