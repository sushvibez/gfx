package main

// Reviewer's tests for board ticket #334 (round 1). The first group holds
// what the review checked and found right: the tool's exit status on every
// input a run can end in. The second group (names ending in Finding) fails
// today: each shows one place where the summary misleads, though in none
// of them is the exit status wrong.

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The test binary run with reviewAsTool set is the command itself, so its
// exit status and its files are tested as the workflow uses them, with no
// second binary to build.
const reviewAsTool = "REVIEW_CI334_AS_TOOL"

func TestMain(m *testing.M) {
	if os.Getenv(reviewAsTool) == "1" {
		main() // exits
	}
	os.Exit(m.Run())
}

// reviewTool pipes input through the command and returns what it printed,
// its exit status, and the summary and the log it wrote.
func reviewTool(t *testing.T, input string, hide string) (stdout string, status int, summary, log string) {
	t.Helper()
	dir := t.TempDir()
	sum, lg := filepath.Join(dir, "sum mary.md"), filepath.Join(dir, "the log.txt")
	args := []string{"-name", "review", "-summary", sum, "-log", lg}
	if hide != "" {
		args = append(args, "-hide", hide)
	}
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
	s, _ := os.ReadFile(sum)
	l, _ := os.ReadFile(lg)
	return out.String(), status, string(s), string(l)
}

// reviewReport reads text as the command does, without the process.
func reviewReport(text string) (*report, string) {
	var r report
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		r.line(strings.TrimRight(line, "\r"))
	}
	r.end()
	return &r, r.markdown("review")
}

// The status is 1 for every way a package can fail, 0 for every way a run
// can pass, whatever else is in the output. Each input is what go 1.27
// printed for a scratch package of that kind (2026-12-23, windows/amd64),
// cut down.
func TestReviewCI334ExitStatus(t *testing.T) {
	long := strings.Repeat("x", 3<<20)
	cases := []struct {
		name, in string
		status   int
		summary  []string // each must be in the summary
	}{
		{"nothing at all", "", 0, nil},
		{"all passed", "ok  \ta/b\t0.100s\n?   \ta/c\t[no test files]\nok  \ta/d\t0.2s [no tests to run]\n", 0, []string{"2 packages passed"}},
		{"a failing test", "--- FAIL: TestX (0.01s)\n    x_test.go:5: bad\nFAIL\nFAIL\ta/b\t0.200s\nFAIL\n", 1, []string{"1 of 1 packages failed", "`TestX`", "x_test.go:5: bad"}},
		{"did not build", "# a/b [a/b.test]\nb\\a_test.go:5:28: undefined: undefinedThing\nFAIL\ta/b [build failed]\nFAIL\n", 1, []string{"[build failed]", "undefined: undefinedThing"}},
		{"vet", "# a/b\n# [a/b]\nb\\a_test.go:5:36: (*testing.common).Logf format %d has arg \"x\" of wrong type string\nok  \ta/a\t0.1s\nFAIL\ta/b [build failed]\nFAIL\n", 1, []string{"1 of 2 packages failed", "wrong type string"}},
		{"setup failed", "# a/b\nb\\a_test.go:6:2: no required module provides package a/nothere; to add it:\n\tgo get a/nothere\nFAIL\ta/b [setup failed]\nFAIL\n", 1, []string{"[setup failed]", "no required module"}},
		{"timed out", "--- FAIL: TestQuick (0.00s)\n    a_test.go:8: quick\npanic: test timed out after 3s\n\trunning tests:\n\t\tTestSleeps (3s)\n\ngoroutine 20 [running]:\ntesting.(*M).startAlarm.func1()\n\tx.go:1 +0x1\nFAIL\ta/b\t4.178s\nFAIL\n", 1, []string{"`TestQuick`", "panic: test timed out after 3s", "TestSleeps (3s)"}},
		{"deadlock", "fatal error: all goroutines are asleep - deadlock!\n\ngoroutine 1 [select (no cases)]:\na/b.TestMain(...)\n\ta_test.go:6\nFAIL\ta/b\t1.954s\nFAIL\n", 1, []string{"fatal error: all goroutines are asleep", "a_test.go:6"}},
		{"FAIL and no test named", "exit status 3\nFAIL\ta/b\t1.001s\nFAIL\n", 1, []string{"no failing test is named", "exit status 3"}},
		{"FAIL and nothing printed", "FAIL\ta/b\t1.001s\n", 1, []string{"it printed nothing"}},
		{"no newline at the end", "ok  \ta/a\t0.1s\nFAIL\ta/b\t0.2s", 1, []string{"1 of 2 packages failed"}},
		{"cut off after the package", "ok  \ta/a\t0.1s\nFAIL\ta/b", 1, []string{"1 of 2 packages failed"}},
		{"CRLF", "ok  \ta/a\t0.1s\r\n--- FAIL: TestX (0.01s)\r\n    x_test.go:5: bad\r\nFAIL\r\nFAIL\ta/b\t0.2s\r\n", 1, []string{"`TestX`", "x_test.go:5: bad\n"}},
		{"a line of 3 MB", "--- FAIL: TestLong (0.04s)\n    a_test.go:9: " + long + "\nFAIL\nFAIL\ta/b\t1.1s\nFAIL\n", 1, []string{"`TestLong`", "a_test.go:9: xxx"}},
		// Under -v a passing package prints its tests; none of it is a failure.
		// (Adapted in the fix round: the summary wanted here was "1 packages
		// passed", the wording finding 11 of this review asked to change.)
		{"-v, passing, with skips and quoted failures", "=== RUN   TestA\n    a_test.go:3: quoting: --- FAIL: TestGhost (0.00s)\n--- PASS: TestA (0.00s)\n=== RUN   TestS\n    a_test.go:9: not here\n--- SKIP: TestS (0.00s)\nPASS\nok  \ta/b\t0.1s\n", 0, []string{"1 package passed"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, status, sum, log := reviewTool(t, c.in, "no test files")
			if status != c.status {
				t.Errorf("status %d, want %d", status, c.status)
			}
			for _, want := range c.summary {
				if !strings.Contains(sum, want) {
					t.Errorf("the summary lacks %q:\n%s", want, clip(sum))
				}
			}
			// Everything read is passed on but the hidden lines, and all of
			// it is in the log, under the run's heading.
			wantOut, wantLog := "", "== review\n"
			if c.in != "" {
				for _, l := range strings.Split(strings.TrimSuffix(c.in, "\n"), "\n") {
					wantLog += l + "\n"
					if !strings.Contains(l, "no test files") {
						wantOut += strings.TrimRight(l, "\r") + "\n"
					}
				}
			}
			if out != wantOut {
				t.Errorf("passed on %d bytes, want %d", len(out), len(wantOut))
			}
			if log != wantLog {
				t.Errorf("the log has %d bytes, want %d", len(log), len(wantLog))
			}
			if len(sum) > 64<<10 {
				t.Errorf("a summary of %d bytes", len(sum))
			}
		})
	}
}

func clip(s string) string {
	if len(s) > 1500 {
		return s[:1500] + " …"
	}
	return s
}

// A summary that cannot be written is status 2, and so is a log: neither
// is a silent pass.
func TestReviewCI334UnwritableIsNotGreen(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no such dir", "x")
	for _, flag := range []string{"-summary", "-log"} {
		cmd := exec.Command(os.Args[0], flag, missing)
		cmd.Env = append(os.Environ(), reviewAsTool+"=1")
		cmd.Stdin = strings.NewReader("ok  \ta/b\t0.1s\n")
		err := cmd.Run()
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 2 {
			t.Errorf("%s to a path that cannot be made: %v, want exit status 2", flag, err)
		}
	}
}

// A skipped test and a passing test are not listed as failures when the
// package fails for another test (-v prints them all), and the counts are
// those of the result lines.
func TestReviewCI334SkipIsNotAFailure(t *testing.T) {
	r, md := reviewReport("=== RUN   TestSkipped\n    a_test.go:8: skipped: no device\n--- SKIP: TestSkipped (0.00s)\n" +
		"=== RUN   TestReal\n=== RUN   TestReal/passes\n=== RUN   TestReal/skips\n    a_test.go:14: skipping this one\n=== RUN   TestReal/fails\n    a_test.go:15: the real failure\n" +
		"--- FAIL: TestReal (0.00s)\n    --- PASS: TestReal/passes (0.00s)\n    --- SKIP: TestReal/skips (0.00s)\n    --- FAIL: TestReal/fails (0.00s)\n" +
		"=== RUN   TestPassesAfter\n    a_test.go:19: fine\n--- PASS: TestPassesAfter (0.00s)\nFAIL\nFAIL\ta/b\t1.5s\nok  \ta/c\t0.1s\n?   \ta/d\t[no test files]\nFAIL\n")
	if len(r.failed) != 1 || len(r.passed) != 1 || !strings.Contains(md, "1 of 2 packages failed") {
		t.Errorf("%d failed, %d passed:\n%s", len(r.failed), len(r.passed), md)
	}
	var names []string
	for _, f := range r.failed[0].tests {
		names = append(names, f.name)
	}
	if got := strings.Join(names, " "); got != "TestReal/fails" {
		t.Errorf("failing tests listed: %q, want only TestReal/fails", got)
	}
	for _, not := range []string{"TestSkipped", "TestPassesAfter", "TestReal/skips", "TestReal/passes"} {
		if strings.Contains(md, not) {
			t.Errorf("the summary names %s, which did not fail", not)
		}
	}
}

// Finding (minor). go test can fail without one "FAIL<tab>package" line:
// a go.mod it cannot read, a toolchain it cannot fetch, or being killed
// after a test's verdict and before the package's. The step is red, by
// go test's own status (pipefail, PIPESTATUS), and the summary of that red
// step reads "0 packages passed" with none of what go test said.
func TestReviewCI334NoResultLineFinding(t *testing.T) {
	t.Run("go.mod", func(t *testing.T) {
		_, _, sum, _ := reviewTool(t, "go: errors parsing go.mod:\ngo.mod:4: unknown directive: bogus\n", "")
		if strings.Contains(sum, "packages passed") || !strings.Contains(sum, "unknown directive") {
			t.Errorf("go test failed before any package ran, and the summary is:\n%s", sum)
		}
	})
	t.Run("cut off after a verdict", func(t *testing.T) {
		_, status, sum, _ := reviewTool(t, "ok  \ta/a\t0.1s\n--- FAIL: TestX (0.00s)\n    x_test.go:1: bad\nFAIL\n", "")
		// (Adapted in the fix round: "1 packages passed" is "1 package
		// passed" since finding 11, so the heading is looked for in its new
		// spelling; the condition is otherwise the reviewer's.)
		if status == 0 || strings.Contains(sum, "1 package passed\n") && !strings.Contains(sum, "TestX") {
			t.Errorf("the output ended after a failing test's verdict: status %d, and the summary is:\n%s", status, sum)
		}
	})
}

// Finding (nit). A line that looks like a verdict inside a failing test's
// message (a test that quotes another run's output, as this package's own
// tests do) or printed by the test becomes a failing test of its own, and
// the real test loses the lines after it. Real output of go 1.27 for:
//
//	fmt.Println("--- FAIL: TestPrintedGhost (0.00s)")
//	t.Error("the real failure, which quotes another run:\n--- FAIL: TestLoggedGhost (0.00s)\n    ghost_test.go:1: ghost line")
func TestReviewCI334QuotedVerdictFinding(t *testing.T) {
	r, md := reviewReport("--- FAIL: TestPrintedGhost (0.00s)\n--- FAIL: TestReal (0.00s)\n    a_test.go:16: the real failure, which quotes another run:\n" +
		"        --- FAIL: TestLoggedGhost (0.00s)\n            ghost_test.go:1: ghost line\nFAIL\nFAIL\texample.test/hostile/fakefail\t1.510s\nFAIL\n")
	var names []string
	for _, f := range r.failed[0].tests {
		names = append(names, f.name)
	}
	// TestPrintedGhost cannot be told from a real verdict in plain output;
	// TestLoggedGhost can: it is indented under TestReal and is not a
	// subtest of it.
	if got := strings.Join(names, " "); strings.Contains(got, "TestLoggedGhost") {
		t.Errorf("failing tests listed: %q; TestLoggedGhost is a line of TestReal's message:\n%s", got, md)
	}
}

// Finding (nit). A one-word line starting with "# " that a test binary
// prints is read as the compiler's heading for a package, and takes every
// line after it: the package that failed then "printed nothing", and what
// it printed is under "Build output with no package result". Real output
// of go 1.27 for a TestMain that prints two lines and exits 3.
func TestReviewCI334HeadingLikeLineFinding(t *testing.T) {
	_, md := reviewReport("# Title\nthe reason this package failed: no device\nFAIL\texample.test/hostile/heading\t1.228s\nFAIL\n")
	if strings.Contains(md, "it printed nothing") || strings.Contains(md, "Build output with no package result") {
		t.Errorf("the package printed its reason, and the summary is:\n%s", md)
	}
}

// Finding (nit). Build and vet output arrives between two packages'
// results, and the lines the next package's tests printed (anything not
// starting "--- ", "=== ", "panic:" or "FAIL") are filed under the package
// that did not build. Real output of go 1.27: vetfail's vet finding came
// just before failnonl's output, whose only line it took.
func TestReviewCI334BuildOutputTakesTheNextPackagesLinesFinding(t *testing.T) {
	r, md := reviewReport("# example.test/hostile/vetfail\n# [example.test/hostile/vetfail]\nvetfail\\a_test.go:5:36: (*testing.common).Logf format %d has arg \"x\" of wrong type string\n" +
		"connecting to the device\nno newline before the verdict--- FAIL: TestPrintsNoNewline (0.00s)\nFAIL\nFAIL\texample.test/hostile/failnonl\t1.832s\n" +
		"FAIL\texample.test/hostile/vetfail [build failed]\nFAIL\n")
	if len(r.failed) != 2 {
		t.Fatalf("%d packages failed, want 2", len(r.failed))
	}
	failnonl, vetfail := r.failed[0], r.failed[1]
	if got := strings.Join(vetfail.build, "\n"); strings.Contains(got, "connecting to the device") || strings.Contains(got, "TestPrintsNoNewline") {
		t.Errorf("vetfail's build output has failnonl's lines:\n%s", md)
	}
	if len(failnonl.tests) == 0 && len(failnonl.tail) == 0 {
		t.Errorf("failnonl is left with nothing it printed:\n%s", md)
	}
}

// Round 2 (the fix round: 792b7e9, 225a4e2). The command is now run(), so
// these call it without a process.

// reviewRun2 is the command on input, with go test's status in a file
// when gostatus is not "" ("missing" names a file that is not there).
func reviewRun2(t *testing.T, input, hide, gostatus string) (stdout string, status int, summary string) {
	t.Helper()
	dir := t.TempDir()
	sum, st := filepath.Join(dir, "sum.md"), ""
	switch gostatus {
	case "":
	case "missing":
		st = filepath.Join(dir, "no such file")
	default:
		st = filepath.Join(dir, "status")
		if err := os.WriteFile(st, []byte(gostatus), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var out, errs bytes.Buffer
	status = run(strings.NewReader(input), &out, &errs, "review", "", sum, hide, st)
	s, _ := os.ReadFile(sum)
	return out.String(), status, string(s)
}

// The changed exit statuses: a run that passed is never red, a run that
// failed never green, with and without go test's own status. Passes today.
func TestReviewCI334R2ExitStatus(t *testing.T) {
	const ok = "ok  \ta/a\t0.100s\n?   \ta/c\t[no test files]\nok  \ta/b\t0.200s\n"
	cases := []struct {
		name, in, gostatus string
		status             int
		heading            string // the summary's first line has this
	}{
		{"passed, no status file", ok, "", 0, "2 packages passed"},
		{"passed, status 0", ok, "0\n", 0, "2 packages passed"},
		{"passed, status file missing", ok, "missing", 0, "2 packages passed"},
		{"passed, status file empty", ok, "\n", 0, "2 packages passed"},
		{"passed, status file is not a number", ok, "exit status 1\n", 0, "2 packages passed"},
		// A linker's warning after the last result is build output, and a
		// notice of go's own is a line with no result: neither is a failure.
		{"passed, then a linker warning", ok + "# a/z.test\nld: warning: -no_pie is deprecated when targeting new OS versions\n", "0", 0, "build output, and no failing package"},
		{"passed, then a notice", ok + "go: some notice of its own\n", "0", 0, "2 packages passed, and the output goes on"},
		{"passed, then a heading-like line and no more", ok + "# Title\n", "", 0, "2 packages passed, and the output goes on"},
		{"passed by its lines, go test failed", ok, "1\n", 1, "go test failed (exit status 1)"},
		{"passed by its lines, go test killed", ok, "137", 1, "go test failed (exit status 137)"},
		{"nothing read, go test failed", "", "2", 1, "go test failed (exit status 2)"},
		{"nothing read, no status", "", "", 0, "0 packages passed"},
		{"a FAIL line, status 0", ok + "FAIL\ta/d\t0.1s\nFAIL\n", "0", 1, "1 of 3 packages failed"},
		{"a FAIL line, status file missing", "FAIL\ta/d [build failed]\nFAIL\n", "missing", 1, "1 of 1 packages failed"},
		{"go test's closing FAIL alone", ok + "FAIL\n", "", 1, "failed without a package's result line"},
		{"a verdict and no result line", ok + "--- FAIL: TestX (0.00s)\n    x_test.go:1: bad\n", "", 1, "failed without a package's result line"},
		{"a panic and no result line", ok + "panic: test timed out after 5m0s\n\trunning tests:\n\t\tTestSleeps (5m0s)\n", "", 1, "failed without a package's result line"},
		{"a go.mod that does not parse, no status", "go: errors parsing go.mod:\ngo.mod:4: unknown directive: bogus\n", "", 0, "no package has a result line"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, status, sum := reviewRun2(t, c.in, "no test files", c.gostatus)
			first, _, _ := strings.Cut(sum, "\n")
			if status != c.status || !strings.Contains(first, c.heading) {
				t.Errorf("status %d and %q, want %d and %q", status, first, c.status, c.heading)
			}
			// No summary of a run that is red says only that packages passed.
			if status != 0 && strings.HasSuffix(first, "passed") {
				t.Errorf("status %d under the heading %q", status, first)
			}
		})
	}
}

// -hide takes go test's own "?" lines and nothing a test printed. Passes
// today.
func TestReviewCI334R2Hide(t *testing.T) {
	in := "?   \ta/c\t[no test files]\n--- FAIL: TestScan (0.00s)\n    scan_test.go:9: the directory has no test files\nno test files here either\nFAIL\nFAIL\ta/b\t0.1s\nFAIL\n"
	out, status, _ := reviewRun2(t, in, "no test files", "")
	if status != 1 || strings.Contains(out, "a/c") || !strings.Contains(out, "scan_test.go:9: the directory has no test files") || !strings.Contains(out, "no test files here either") {
		t.Errorf("status %d, passed on:\n%s", status, out)
	}
}

// reviewNames is the failing tests the report lists for the one failing
// package of text.
func reviewNames(t *testing.T, text string) (string, string) {
	t.Helper()
	r, md := reviewReport(text)
	if len(r.failed) != 1 {
		t.Fatalf("%d failing packages, want 1:\n%s", len(r.failed), md)
	}
	var names []string
	for _, f := range r.failed[0].tests {
		names = append(names, f.name)
	}
	return strings.Join(names, " "), md
}

// The narrowed rule for an indented verdict still takes every real
// subtest: four levels deep, names with spaces, parentheses, slashes,
// accents, an empty name and a repeated one, parallel subtests finishing
// out of order, parallel tests, a test whose name starts with another's, a
// fuzz seed and an example. Real output of go 1.27.4 (2026-12-23). Passes
// today.
func TestReviewCI334R2RealSubtestsAreKept(t *testing.T) {
	got, md := reviewNames(t, `--- FAIL: TestTop (0.00s)
    --- FAIL: TestTop/has_spaces_and_(parens) (0.00s)
        a_test.go:9: spaces
    --- FAIL: TestTop/a/b/c (0.00s)
        --- FAIL: TestTop/a/b/c/deep_one (0.00s)
            --- FAIL: TestTop/a/b/c/deep_one/#00 (0.00s)
                a_test.go:12: empty name, four levels down
    --- FAIL: TestTop/ünï/cödé (0.00s)
        a_test.go:15: unicode
    --- FAIL: TestTop/dup (0.00s)
        a_test.go:17: first dup
    --- FAIL: TestTop/dup#01 (0.00s)
        a_test.go:18: second dup
--- FAIL: TestParallel (0.00s)
    --- FAIL: TestParallel/p0 (0.00s)
        a_test.go:26: parallel 0 fails
    --- FAIL: TestParallel/p4 (0.00s)
        a_test.go:26: parallel 4 fails
    --- FAIL: TestParallel/p2 (0.00s)
        a_test.go:26: parallel 2 fails
--- FAIL: TestPrefix (0.00s)
    a_test.go:35: TestPrefix itself
--- FAIL: TestPrefixLonger (0.00s)
    --- FAIL: TestPrefixLonger/sub (0.00s)
        a_test.go:36: under TestPrefixLonger
--- FAIL: TestParTopA (0.00s)
    --- FAIL: TestParTopA/x (0.00s)
        a_test.go:32: A/x
--- FAIL: TestParTopB (0.00s)
    --- FAIL: TestParTopB/x (0.00s)
        a_test.go:33: B/x
--- FAIL: FuzzThing (0.00s)
    --- FAIL: FuzzThing/seed#0 (0.00s)
        a_test.go:40: fuzz seed fails
--- FAIL: Example (0.00s)
got:
got this
want:
wanted that
FAIL
FAIL	example.test/hostile/nested	1.060s
FAIL
`)
	want := "TestTop/has_spaces_and_(parens) TestTop/a/b/c/deep_one/#00 TestTop/ünï/cödé TestTop/dup TestTop/dup#01 " +
		"TestParallel/p0 TestParallel/p4 TestParallel/p2 TestPrefix TestPrefixLonger/sub TestParTopA/x TestParTopB/x FuzzThing/seed#0 Example"
	if got != want {
		t.Errorf("failing tests listed:\n%s\nwant:\n%s\n%s", got, want, md)
	}
	for _, line := range []string{"empty name, four levels down", "second dup", "parallel 2 fails", "under TestPrefixLonger", "fuzz seed fails"} {
		if !strings.Contains(md, line) {
			t.Errorf("the summary lacks the message %q", line)
		}
	}
}

// The narrowed rule for the compiler's heading still files real build
// output under its package, and what it does not know as the compiler's
// (an import cycle, two packages in a directory) stays with the package
// whose result line follows. Real output of go 1.27.4. Passes today.
func TestReviewCI334R2RealBuildOutputIsKept(t *testing.T) {
	r, md := reviewReport(`# example.test/hostile/cyclea
package example.test/hostile/cyclea
	imports example.test/hostile/cycleb from a.go
	imports example.test/hostile/cyclea from b.go: import cycle not allowed
FAIL	example.test/hostile/cyclea [setup failed]
# example.test/hostile/twopkgs
found packages one (a.go) and two (b.go) in C:\temp\hostile\twopkgs
FAIL	example.test/hostile/twopkgs [setup failed]
# example.test/hostile/linkbad [example.test/hostile/linkbad.test]
linkbad\a.go:3:6: missing function body
# example.test/hostile/manyerrs [example.test/hostile/manyerrs.test]
manyerrs\a_test.go:14:2: undefined: undefined9
manyerrs\a_test.go:15:2: too many errors
# example.test/hostile/vetcopy
# [example.test/hostile/vetcopy]
vetcopy\a_test.go:12:12: (*testing.common).Errorf format %d has arg "x" of wrong type string
# example.test/hostile/asmbad
# [example.test/hostile/asmbad]
asmbad\a_amd64.s:4: unrecognized instruction "BOGUSOP"
asm: assembly of asmbad\a_amd64.s failed
FAIL	example.test/hostile/asmbad [build failed]
FAIL	example.test/hostile/linkbad [build failed]
FAIL	example.test/hostile/manyerrs [build failed]
ok  	example.test/hostile/okplain	0.757s
FAIL	example.test/hostile/vetcopy [build failed]
FAIL
`)
	if len(r.failed) != 6 || len(r.passed) != 1 || len(r.other) != 0 {
		t.Fatalf("%d failed, %d passed, %d lines of build output with no package:\n%s", len(r.failed), len(r.passed), len(r.other), md)
	}
	want := map[string]string{
		"cyclea": "import cycle not allowed", "twopkgs": "found packages one (a.go) and two (b.go)", "linkbad": "missing function body",
		"manyerrs": "too many errors", "vetcopy": "wrong type string", "asmbad": "asm: assembly of",
	}
	for _, p := range r.failed {
		name := p.path[strings.LastIndex(p.path, "/")+1:]
		all := strings.Join(append(append([]string{}, p.build...), p.tail...), "\n")
		if !strings.Contains(all, want[name]) {
			t.Errorf("%s is left without %q:\n%s", name, want[name], md)
		}
	}
}

// Finding (nit, new in the fix round). An indented verdict now counts
// only under a parent whose own verdict started a line. A test that
// prints without a newline just before it ends has its verdict glued to
// that print, and then its failing subtests are real and are not listed:
// with another failing test before it, the summary names that test alone.
// Real output of go 1.27.4 for
//
//	func TestGlued(t *testing.T) {
//		t.Run("sub", func(t *testing.T) { t.Error("the real failure in a subtest") })
//		fmt.Print("progress 99%")
//	}
//
// At 21d7481 TestGlued/sub was listed. Failed at 82ad7e9; passes since
// the report reads a glued verdict as the test's own (after round 2).
func TestReviewCI334R2GluedVerdictLosesItsSubtestFinding(t *testing.T) {
	got, md := reviewNames(t, "--- FAIL: TestFirst (0.00s)\n    a_test.go:8: first fails properly\nprogress 99%--- FAIL: TestGlued (0.00s)\n"+
		"    --- FAIL: TestGlued/sub (0.00s)\n        a_test.go:13: the real failure in a subtest\nFAIL\nFAIL\texample.test/hostile/glued\t0.912s\nFAIL\n")
	if !strings.Contains(got, "TestGlued/sub") && !strings.Contains(md, "the real failure in a subtest") {
		t.Errorf("failing tests listed: %q; TestGlued/sub failed too, and nothing of it is in the summary:\n%s", got, md)
	}
}
