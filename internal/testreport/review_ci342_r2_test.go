package main

// Round 2 of the review of board ticket #342: the two rules of thumb the
// fix round reads go test -v's text with (a verdict after an indented
// print, an "ok" line that a test printed), tried in the direction that
// matters (a failure read as a pass, a package's real result read as a
// print), and the bound of the summary on runs that fail in other ways
// than by failing tests.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// Output of go test -v for packages that pass, with what makes the new
// rules look twice: parallel tests, subtests, a log that quotes the test's
// own failing verdict, a test that prints a line like a package's result.
// Every package's "ok" line is its result: counted, passed on by -quiet,
// and nothing else is passed on.
func TestReviewCI342R2RealOKIsAResult(t *testing.T) {
	for name, c := range map[string]struct {
		in   string
		oks  []string
		runs int // verdicts in the file
	}{
		"parallel tests and a quoted failing verdict of the test's own": {
			"=== RUN   TestPar\n=== PAUSE TestPar\n=== RUN   TestQuotes\n    a_test.go:4: I expect --- FAIL: TestQuotes (9.00s)\n--- PASS: TestQuotes (0.00s)\n" +
				"=== CONT  TestPar\n--- PASS: TestPar (0.00s)\nPASS\nok  \ta/p\t0.2s\n", []string{"a/p"}, 2},
		"the quote in a parallel test, another running": {
			"=== RUN   TestA\n=== PAUSE TestA\n=== RUN   TestB\n=== PAUSE TestB\n=== CONT  TestA\n=== CONT  TestB\n    b_test.go:4: --- FAIL: TestB (1.00s)\n" +
				"=== NAME  TestA\n    a_test.go:4: a logs\n--- PASS: TestB (0.00s)\n--- PASS: TestA (0.01s)\nPASS\nok  \ta/p\t0.2s\n" +
				"=== RUN   TestC\n--- PASS: TestC (0.00s)\nPASS\nok  \ta/q\t0.1s\n", []string{"a/p", "a/q"}, 3},
		"subtests in parallel, their verdicts under the test's": {
			"=== RUN   TestT\n=== RUN   TestT/a\n=== PAUSE TestT/a\n=== RUN   TestT/b\n=== PAUSE TestT/b\n=== CONT  TestT/a\n=== CONT  TestT/b\n    t_test.go:9: b\n" +
				"--- PASS: TestT (0.00s)\n    --- PASS: TestT/a (0.00s)\n    --- PASS: TestT/b (0.00s)\nPASS\nok  \ta/p\t0.2s\n", []string{"a/p"}, 1},
		"a test with a subtest quotes its own failing verdict and passes": {
			"=== RUN   TestQ\n    q_test.go:4: I expect --- FAIL: TestQ (9.00s)\n=== RUN   TestQ/a\n=== RUN   TestQ/b\n=== PAUSE TestQ/b\n=== CONT  TestQ/b\n--- PASS: TestQ (0.00s)\n    --- PASS: TestQ/a (0.00s)\n    --- PASS: TestQ/b (0.00s)\n" +
				"=== RUN   TestR\n--- PASS: TestR (0.00s)\nPASS\nok  \ta/p\t0.2s\n", []string{"a/p"}, 2},
		"a package that failed with a test still running, then one that passed": {
			"=== RUN   TestF\n--- FAIL: TestF (0.00s)\n=== RUN   TestHangs\npanic: test timed out after 1s\n\trunning tests:\n\t\tTestHangs (1s)\n\nFAIL\ta/p\t1.0s\n" +
				"=== RUN   TestC\n--- PASS: TestC (0.00s)\nPASS\nok  \ta/q\t0.1s\n", []string{"a/q"}, 2},
		"a package that did not build, then one that passed": {
			"FAIL\ta/p [build failed]\n=== RUN   TestC\n--- PASS: TestC (0.00s)\nPASS\nok  \ta/q\t0.1s\n", []string{"a/q"}, 1},
		"a skipped test, a cached package, one with no tests": {
			"=== RUN   TestS\n    s_test.go:3: not here\n--- SKIP: TestS (0.00s)\nPASS\nok  \ta/p\t(cached)\ntesting: warning: no tests to run\nPASS\nok  \ta/q\t0.1s [no tests to run]\n", []string{"a/p", "a/q"}, 1},
	} {
		out, status, verdicts, _, r := reviewOn(t, c.in)
		var want []string
		for _, s := range strings.Split(c.in, "\n") {
			for _, p := range c.oks {
				if strings.HasPrefix(s, "ok  \t"+p+"\t") {
					want = append(want, p)
				}
			}
		}
		var got []string
		for _, p := range r.passed {
			got = append(got, p.path)
		}
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: the packages that passed are %v, want %v", name, got, want)
		}
		if len(r.failed) == 0 && (status != 0 || r.after != nil) {
			t.Errorf("%s: status %d, output after the last result %v", name, status, r.after != nil)
		}
		for _, p := range c.oks {
			if !strings.Contains(out, "ok  \t"+p+"\t") {
				t.Errorf("%s: -quiet did not pass on the result of %s: %q", name, p, out)
			}
		}
		if n := strings.Count(verdicts, "\n"); n != c.runs {
			t.Errorf("%s: %d verdicts, want %d:\n%s", name, n, c.runs, verdicts)
		}
		if len(r.failed) == 0 && strings.Contains(out, "===") {
			t.Errorf("%s: -quiet passed on a passing package's lines: %q", name, out)
		}
	}
}

// The other direction: a test that fails is a failure in the verdicts and
// is named in the summary, whatever its log quoted before, and a package
// that failed is never one that passed.
func TestReviewCI342R2AFailureIsNeverAPass(t *testing.T) {
	for name, c := range map[string]struct {
		in      string
		failing string // the test the summary has to name; "" when the binary stopped
		verdict string // the test's line in the file; "" for none
	}{
		"a quoted pass of its own, then the real failure": {
			"=== RUN   TestX\n    x_test.go:4: I expect --- PASS: TestX (9.00s)\n    x_test.go:5: and got 3\n--- FAIL: TestX (0.10s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
		"the same after white space, twice": {
			"=== RUN   TestX\n  --- PASS: TestX (9.00s)\n  --- PASS: TestX (8.00s)\n--- FAIL: TestX (0.10s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
		"the failure after a print with white space first": {
			"=== RUN   TestX\n    x_test.go:5: got 3\n  progress 99%--- FAIL: TestX (0.10s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
		"in parallel, the quote by the test that then fails": {
			"=== RUN   TestA\n=== PAUSE TestA\n=== RUN   TestX\n=== PAUSE TestX\n=== CONT  TestA\n=== CONT  TestX\n    x_test.go:4: --- PASS: TestX (9.00s)\n=== NAME  TestA\n    a_test.go:4: a\n" +
				"--- PASS: TestA (0.00s)\n=== NAME  TestX\n    x_test.go:9: broke\n--- FAIL: TestX (0.10s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
		"a subtest fails after its test quoted a pass": {
			"=== RUN   TestX\n    x_test.go:4: --- PASS: TestX (9.00s)\n=== RUN   TestX/sub\n    x_test.go:9: broke\n--- FAIL: TestX (0.10s)\n    --- FAIL: TestX/sub (0.00s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX/sub", "FAIL 0.10 a/p TestX"},
		"a printed ok line after the failure, by a test still running": {
			"=== RUN   TestX\n    x_test.go:9: broke\n--- FAIL: TestX (0.10s)\n=== RUN   TestRunsGo\nok  \ta/p\t0.1s\n--- PASS: TestRunsGo (0.00s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
		"the failure after white space, then a printed ok line by a test still running": {
			"=== RUN   TestX\n    x_test.go:9: broke\n\t--- FAIL: TestX (0.10s)\n=== RUN   TestRunsGo\nok  \tinner/pkg\t0.1s\n--- PASS: TestRunsGo (0.00s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
		"a printed ok line of the failing package's own name, by the test that fails": {
			"=== RUN   TestX\n    x_test.go:9: broke\nok  \ta/p\t0.1s\n--- FAIL: TestX (0.10s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n", "TestX", "FAIL 0.10 a/p TestX"},
	} {
		out, status, verdicts, md, r := reviewOn(t, c.in)
		if status != 1 {
			t.Errorf("%s: status %d, want 1", name, status)
		}
		if len(r.failed) != 1 || r.failed[0].path != "a/p" {
			t.Errorf("%s: the failing packages: %+v", name, r.failed)
			continue
		}
		if _, ok := reviewFailing(r)[c.failing]; !ok {
			t.Errorf("%s: %s is not named as failing: %v", name, c.failing, reviewFailing(r))
		}
		if !strings.Contains(verdicts, c.verdict+"\n") || strings.Contains(verdicts, "PASS 9.00") || strings.Contains(verdicts, "PASS 8.00") {
			t.Errorf("%s: the verdicts:\n%s", name, verdicts)
		}
		if !strings.Contains(out, "FAIL\ta/p\t0.2s\n") || !strings.Contains(out, "--- FAIL: TestX") {
			t.Errorf("%s: -quiet passed on %q", name, out)
		}
		if !strings.Contains(md, "1 of 1 packages failed") && name != "a printed ok line of the failing package's own name, by the test that fails" || !strings.Contains(md, "**`a/p`**") {
			t.Errorf("%s: the summary:\n%s", name, md)
		}
	}
}

// What go test -v really prints (these three are copied from runs of the
// go command, internal/testshard's TestReviewCI342R2EndToEnd…): it puts no
// "=== NAME" line before a verdict, so a verdict follows whatever was
// printed last, by the test itself after its subtests, or by another test
// in parallel. The rule added for Minor 3 reads the verdict only when the
// last "===" line at the start of a line named the test, so these are
// unread, and the subtest that was named last is read as a test.
func TestReviewCI342R2VerdictAfterAPrintThatIsNotTheNamedTests(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"the test printed after its subtest ran": {
			"=== RUN   TestSubsThenPrint\n=== RUN   TestSubsThenPrint/s1\n  progress 99%--- PASS: TestSubsThenPrint (0.00s)\n    --- PASS: TestSubsThenPrint/s1 (0.00s)\nPASS\nok  \ta/p\t0.8s\n",
			"PASS 0.00 a/p TestSubsThenPrint\n"},
		"a parallel subtest of another test printed last": {
			"=== RUN   TestParB\n=== PAUSE TestParB\n=== RUN   TestParC\n=== PAUSE TestParC\n=== CONT  TestParB\n=== CONT  TestParC\n=== RUN   TestParB/sub\n=== PAUSE TestParB/sub\n=== CONT  TestParB/sub\n" +
				"\ttock--- PASS: TestParC (0.00s)\n--- PASS: TestParB (0.00s)\n    --- PASS: TestParB/sub (0.00s)\nPASS\nok  \ta/p\t0.8s\n",
			"PASS 0.00 a/p TestParC\nPASS 0.00 a/p TestParB\n"},
		"the mark of the test is on another test's print": {
			"=== RUN   TestParA\n=== PAUSE TestParA\n=== RUN   TestParC\n=== PAUSE TestParC\n=== CONT  TestParA\n  tick=== CONT  TestParC\n  --- PASS: TestParC (0.00s)\n=== NAME  TestParA\n    a_test.go:18: a logs\n--- PASS: TestParA (0.02s)\nPASS\nok  \ta/p\t0.8s\n",
			"PASS 0.00 a/p TestParC\nPASS 0.02 a/p TestParA\n"},
	} {
		_, status, verdicts, _, _ := reviewOn(t, c.in)
		if status != 0 || verdicts != c.want {
			t.Errorf("%s: status %d, the verdicts are\n%swant\n%s", name, status, verdicts, c.want)
		}
	}
	// And when that test fails, it is not named.
	in := "=== RUN   TestSubsThenPrint\n=== RUN   TestSubsThenPrint/s1\n    a_test.go:9: broke\n  progress 99%--- FAIL: TestSubsThenPrint (0.00s)\n    --- FAIL: TestSubsThenPrint/s1 (0.00s)\nFAIL\nFAIL\ta/p\t0.8s\nFAIL\n"
	_, status, verdicts, md, r := reviewOn(t, in)
	if _, ok := reviewFailing(r)["TestSubsThenPrint"]; !ok || status != 1 || !strings.Contains(verdicts, "FAIL 0.00 a/p TestSubsThenPrint\n") {
		t.Errorf("the failing test after its subtest: status %d, named failing %v, the verdicts %q, the summary:\n%s", status, reviewFailing(r), verdicts, md)
	}
}

// Shown, not judged: what stays of Minor 4 and what the rules cost. Each
// takes a test that prints go test's own lines to standard output.
func TestReviewCI342R2WhatThePrintedOKRuleLeaves(t *testing.T) {
	// A printed "ok" line before any failure was read: it is a result, as it
	// was, a package that passed is counted that does not exist, and -quiet
	// drops what the failing package printed before it.
	in := "=== RUN   TestF\n=== PAUSE TestF\n=== RUN   TestRunsGo\nok  \tinner/pkg\t0.1s\n--- PASS: TestRunsGo (0.00s)\n=== CONT  TestF\n    f_test.go:5: the real failure\n--- FAIL: TestF (0.00s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n"
	out, status, _, md, r := reviewOn(t, in)
	if _, ok := reviewFailing(r)["TestF"]; !ok || status != 1 || !strings.Contains(out, "the real failure") {
		t.Errorf("the failing test is not named or its line not passed on: status %d, %v, %q", status, reviewFailing(r), out)
	}
	t.Logf("a printed ok line before the failure: %s; -quiet passed on %q", strings.SplitN(md, "\n", 2)[0], out)

	// Two printed lines, a failing verdict and a "=== RUN" that never ends,
	// in a package that passes: its real "ok" is taken for a print. The run
	// is then red (no result line), never green with less in it.
	in = "=== RUN   TestPrints\n--- FAIL: TestGhost (0.00s)\n=== RUN   TestGhost2\n--- PASS: TestPrints (0.00s)\nPASS\nok  \ta/p\t0.2s\n"
	out, status, _, md, r = reviewOn(t, in)
	t.Logf("two printed lines in a passing package: status %d, %d passed, after the last result: %v; -quiet passed on %q; %s", status, len(r.passed), r.after != nil, out, strings.SplitN(md, "\n", 2)[0])
	if status == 0 && len(r.passed) == 0 {
		t.Errorf("a package whose result was taken for a print leaves the report green with no package: %s", md)
	}
}

// reviewR2BadRun is a run that fails in every way but by failing tests
// alone: packages that panic with a long trace, packages that do not build
// with a long compiler output, failing tests with long names and long
// lines of several bytes a rune, and output after the last result.
func reviewR2BadRun(pkgs, tests, lines, width int) string {
	var b strings.Builder
	long := strings.Repeat("é", width)
	for p := 0; p < pkgs; p++ {
		path := fmt.Sprintf("github.com/sushvibez/gfx/a/rather/long/path/of/packages/number%d", p)
		switch p % 3 {
		case 0:
			for i := 0; i < tests; i++ {
				fmt.Fprintf(&b, "=== RUN   TestWithALongName_%s_%d\n", strings.Repeat("N", 150), i)
				for l := 0; l < lines; l++ {
					fmt.Fprintf(&b, "    a_test.go:%d: %s\n", l, long)
				}
				fmt.Fprintf(&b, "--- FAIL: TestWithALongName_%s_%d (2.00s)\n", strings.Repeat("N", 150), i)
			}
			fmt.Fprintf(&b, "FAIL\nFAIL\t%s\t6.5s\n", path)
		case 1:
			fmt.Fprintf(&b, "=== RUN   TestPanics\npanic: %s\n\ngoroutine 7 [running]:\n", long)
			for l := 0; l < 10*lines; l++ {
				fmt.Fprintf(&b, "main.frame%d(%s)\n\t/home/runner/work/gfx/gfx/render/file.go:%d +0x1d\n", l, long, l)
			}
			fmt.Fprintf(&b, "exit status 2\nFAIL\t%s\t0.5s\n", path)
		default:
			fmt.Fprintf(&b, "# %s [%s.test]\n", path, path)
			for l := 0; l < 8*lines; l++ {
				fmt.Fprintf(&b, "./a_test.go:%d:5: undefined: %s\n", l, long)
			}
			fmt.Fprintf(&b, "FAIL\t%s [build failed]\n", path)
		}
	}
	for l := 0; l < 400; l++ {
		fmt.Fprintf(&b, "loose output %d %s\n", l, long)
	}
	return b.String() + "FAIL\n"
}

// The bound holds for those runs too, whatever the file already holds
// (nothing, 890 KB of another run's summary, 2 MB), three reports written
// one after another to one file stay under GitHub's 1 MiB when the file
// began under the bound, the text is whole runes and whole code blocks,
// every failing package is named unless the page says it was cut off, and
// the note says what was cut.
func TestReviewCI342R2SummaryBoundOnOtherFailures(t *testing.T) {
	if testing.Short() {
		t.Skip("reads some 100 MB of made-up output")
	}
	const github = 1 << 20
	for _, c := range []struct{ pkgs, tests, lines, width int }{{3, 45, 25, 500}, {30, 45, 12, 200}, {300, 20, 3, 60}, {12000, 1, 1, 10}} {
		pkgs := c.pkgs
		in := reviewR2BadRun(c.pkgs, c.tests, c.lines, c.width)
		whole := 0
		if r, _ := reportOf(in); r != nil {
			whole = len(r.markdownAt("tests (framework)", details[0]))
		}
		for _, there := range []int{0, 890 << 10, 2 << 20} {
			sum := filepath.Join(t.TempDir(), "summary.md")
			if err := os.WriteFile(sum, []byte(strings.Repeat("x", there)), 0o644); err != nil {
				t.Fatal(err)
			}
			size := there
			for i, part := range []string{"tests (framework)", "tests (examples)", "cut off"} {
				if st := (options{name: part, sumPath: sum}).run(strings.NewReader(in), io.Discard, io.Discard); st != 1 {
					t.Fatalf("status %d", st)
				}
				b, err := os.ReadFile(sum)
				if err != nil {
					t.Fatal(err)
				}
				added := string(b[size:])
				room := max(summaryLeast, summaryMax-size)
				size = len(b)
				what := fmt.Sprintf("%d packages, %d bytes there, report %d", pkgs, there, i+1)
				if len(added) > room {
					t.Errorf("%s: %d bytes added, room for %d", what, len(added), room)
				}
				if there < summaryMax && size > github {
					t.Errorf("%s: the file is %d bytes, past GitHub's %d", what, size, github)
				}
				if !utf8.ValidString(added) {
					t.Errorf("%s: a rune is cut", what)
				}
				if strings.Count(added, "```")%2 != 0 {
					t.Errorf("%s: a code block is left open", what)
				}
				if !strings.HasPrefix(added, fmt.Sprintf("### %s: %d of %d packages failed\n\n", part, pkgs, pkgs)) {
					t.Errorf("%s: it starts %q", what, added[:min(len(added), 120)])
				}
				cutOff := strings.Contains(added, "… cut off here")
				named := strings.Count(added, "**`github.com/sushvibez/gfx/a/rather/long/path/of/packages/number")
				if !cutOff && named != pkgs {
					t.Errorf("%s: %d of the %d failing packages are named, and the page does not say it was cut off", what, named, pkgs)
				}
				if cutOff && named == 0 {
					t.Errorf("%s: cut off with no package named", what)
				}
				if cutOff {
					// The page ends on a whole line: the one before the note is a
					// line of the last step as it stands elsewhere, not a piece of one.
					body, _, _ := strings.Cut(added, "\n… cut off here")
					last := body[strings.LastIndexByte(body, '\n')+1:]
					if last != "" && !strings.HasSuffix(last, " lines, in the log") && !strings.HasSuffix(last, ", in the log") && !strings.HasSuffix(last, ":") && !strings.HasSuffix(last, "s)") && !strings.HasSuffix(last, "failed]") && !strings.HasSuffix(last, "|") && !strings.HasSuffix(last, ".") {
						t.Errorf("%s: the page is cut inside a line: %q", what, last)
					}
				}
				short := strings.Contains(added, "**Shortened**")
				if i == 0 && (whole > room) != short {
					t.Errorf("%s: the page says it was shortened: %v, and the whole of it is %d bytes for a room of %d", what, short, whole, room)
				}
			}
		}
	}
}

// What the note says was cut is what was cut, at each step: the number of
// lines of a failing test, of a panic and of build output, the number of
// tests named, the folded list.
func TestReviewCI342R2TheNoteIsTrue(t *testing.T) {
	in := verboseRun(1, quarters(200)) + reviewR2BadRun(6, 45, 25, 500)
	r, _ := reportOf(in)
	for i, d := range details {
		md := r.markdownAt("run", d)
		// The longest run of lines inside one code block that belongs to a test.
		testLinesSeen, otherSeen, tests := 0, 0, 0
		var inTest bool
		n := 0
		for _, line := range strings.Split(md, "\n") {
			switch {
			case strings.HasPrefix(line, "- `Test"):
				inTest, n = true, 0
				tests++
			case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "**`"):
				inTest, n = false, 0
			case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "  ```") && !strings.HasPrefix(line, "  … ") && !strings.Contains(line, "lines, in the log") && !strings.Contains(line, "more line"):
				n++
				if inTest {
					testLinesSeen = max(testLinesSeen, n)
				} else {
					otherSeen = max(otherSeen, n)
				}
			}
		}
		if testLinesSeen > d.testLines {
			t.Errorf("step %d (%q): a failing test has %d lines, the step allows %d", i, d.cut, testLinesSeen, d.testLines)
		}
		if d.otherLines >= 0 && otherSeen > d.otherLines {
			t.Errorf("step %d (%q): a panic or build output has %d lines, the step allows %d", i, d.cut, otherSeen, d.otherLines)
		}
		if perPkg := 45; tests > 2*min(d.maxTests, perPkg) {
			t.Errorf("step %d (%q): %d tests named in 2 packages of %d failing tests, the step allows %d each", i, d.cut, tests, perPkg, d.maxTests)
		}
		if strings.Contains(md, "<details>") != d.list {
			t.Errorf("step %d (%q): the folded list is there: %v", i, d.cut, strings.Contains(md, "<details>"))
		}
		for p := 0; p < 6; p++ {
			if !strings.Contains(md, fmt.Sprintf("packages/number%d`**", p)) {
				t.Errorf("step %d (%q): package %d is not named", i, d.cut, p)
			}
		}
		if i > 0 && len(md) > len(r.markdownAt("run", details[i-1])) {
			t.Errorf("step %d (%q) is %d bytes, longer than the step before it", i, d.cut, len(md))
		}
		t.Logf("step %d: %d bytes; a test's lines %d, other blocks' %d, tests named %d", i, len(md), testLinesSeen, otherSeen, tests)
	}
}
