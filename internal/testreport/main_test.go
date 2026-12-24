package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// summarise reads a recorded go test output as the command does.
func summarise(t *testing.T, file string) (*report, string) {
	t.Helper()
	b, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var r report
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		r.line(strings.TrimRight(line, "\r"))
	}
	r.end()
	md := r.markdown(file)
	t.Logf("\n%s", md)
	return &r, md
}

func names(ps []pkgResult) string {
	var s []string
	for _, p := range ps {
		s = append(s, p.path)
	}
	return strings.Join(s, " ")
}

func wantIn(t *testing.T, md string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(md, p) {
			t.Errorf("the summary lacks %q", p)
		}
	}
}

// The Linux job of the run that had failed for weeks (2026-12-14): six
// allocation guards, then the package's timeout, which names the test
// that was running and hides every test after it.
func TestLinuxRunTimedOut(t *testing.T) {
	r, md := summarise(t, "linux.txt")
	if got := names(r.failed); got != "github.com/sushvibez/gfx/render" {
		t.Fatalf("failed packages: %s", got)
	}
	if len(r.passed) != 41 {
		t.Errorf("%d packages passed, want 41", len(r.passed))
	}
	p := r.failed[0]
	if len(p.tests) != 6 || p.tests[0].name != "TestAllocsFrame3D" || p.tests[5].name != "TestAllocsFrame2D" {
		t.Errorf("failing tests: %+v", p.tests)
	}
	if len(p.tests[4].lines) != 2 || p.tests[4].lines[1] != "allocs_test.go:242: View3D frame through Post: 18 allocs, budget 2" {
		t.Errorf("TestAllocsFrameView3DPost's lines: %q", p.tests[4].lines)
	}
	if len(p.stopped) != 3 || !strings.Contains(p.stopped[2], "TestBuildModelOptimized") {
		t.Errorf("the timeout: %q", p.stopped)
	}
	wantIn(t, md,
		"### linux.txt: 1 of 42 packages failed",
		"**`github.com/sushvibez/gfx/render`** (5m00s)",
		"- `TestAllocsFrame2D` (0.06s)",
		"  allocs_test.go:314: 2D frame: 3 allocs, budget 0",
		"- the test binary stopped, so the tests after this did not run:",
		"  panic: test timed out after 5m0s",
		"Slowest: `github.com/sushvibez/gfx/render` 5m00s")
	if strings.Contains(md, "goroutine") {
		t.Error("a timeout's goroutine dump is in the summary")
	}
}

// The Windows job of the same run: one test, and lines other tests
// printed straight to the console after its message, which are not its.
func TestWindowsRunOneTest(t *testing.T) {
	r, md := summarise(t, "windows.txt")
	if got := names(r.failed); got != "github.com/sushvibez/gfx/audio" {
		t.Fatalf("failed packages: %s", got)
	}
	ts := r.failed[0].tests
	if len(ts) != 1 || ts[0].name != "TestStats" || len(ts[0].lines) != 1 || !strings.HasPrefix(ts[0].lines[0], "audio_test.go:125: stats {Chunks:93") {
		t.Errorf("failing tests: %+v", ts)
	}
	wantIn(t, md, "1 of 42 packages failed", "- `TestStats` (0.50s)")
	if strings.Contains(md, "waveOutReset") {
		t.Error("a line printed outside the test is listed as its message")
	}
}

// What else a run can end in: a package that does not build, a panic, a
// test binary that exits by itself, subtests, and a test that prints a
// line looking like the compiler's heading.
func TestMixedFailures(t *testing.T) {
	r, md := summarise(t, "mixed.txt")
	if got := names(r.failed); got != "example.test/sample/boom example.test/sample/broken example.test/sample/quiet example.test/sample/subs" {
		t.Fatalf("failed packages: %s", got)
	}
	if got := names(r.passed); got != "example.test/sample/good" {
		t.Errorf("passed packages: %s", got)
	}
	boom, broken, quiet, subs := r.failed[0], r.failed[1], r.failed[2], r.failed[3]
	if len(boom.tests) != 2 || boom.tests[0].name != "TestBefore" || len(boom.tests[0].lines) != 2 || boom.tests[1].name != "TestBoom" {
		t.Errorf("boom's tests: %+v", boom.tests)
	}
	if len(boom.stopped) == 0 || !strings.HasPrefix(boom.stopped[0], "panic: assignment to entry in nil map") ||
		!strings.Contains(strings.Join(boom.stopped, "\n"), "boom/a_test.go:9") {
		t.Errorf("boom's panic: %q", boom.stopped)
	}
	if broken.note != "[build failed]" || len(broken.build) != 1 || !strings.Contains(broken.build[0], "undefined: undefinedThing") {
		t.Errorf("broken: %+v", broken)
	}
	if len(quiet.tests) != 0 || len(quiet.tail) != 1 || quiet.tail[0] != "exit status 3" {
		t.Errorf("quiet: %+v", quiet)
	}
	if len(subs.tests) != 2 || subs.tests[0].name != "TestTable/n2" || subs.tests[1].name != "TestPrints" || len(subs.tests[1].lines) != 1 {
		t.Errorf("subs' tests: %+v", subs.tests)
	}
	wantIn(t, md,
		"### mixed.txt: 4 of 5 packages failed",
		"**`example.test/sample/broken`** [build failed]",
		"- it did not build:",
		"- no failing test is named; the last lines it printed:",
		"- `TestTable/n2` (0.00s)",
		"  a_test.go:12: got 2, want odd")
}

// A run with nothing wrong is one line and the slow packages.
func TestAllPassed(t *testing.T) {
	var r report
	for _, s := range []string{"ok  \texample.test/a\t0.004s", "?   \texample.test/b\t[no test files]", "ok  \texample.test/c\t75.5s", "ok  \texample.test/d\t(cached)"} {
		r.line(s)
	}
	r.end()
	if got, want := r.markdown("all"), "### all: 3 packages passed\n\nSlowest: `example.test/c` 1m15s\n\n"; got != want {
		t.Errorf("summary %q, want %q", got, want)
	}
}

// A fence inside a message does not end the summary's code block, and a
// long message is cut.
func TestFence(t *testing.T) {
	var b strings.Builder
	fence(&b, []string{"a ``` b", strings.Repeat("x", 500), "third"}, 2)
	got := b.String()
	if strings.Count(got, "```") != 2 || !strings.Contains(got, "… 1 more lines") || strings.Contains(got, strings.Repeat("x", 401)) {
		t.Errorf("fence: %q", got)
	}
}

// reportOf reads text as the command does.
func reportOf(text string) (*report, string) {
	var r report
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		r.line(strings.TrimRight(line, "\r"))
	}
	r.end()
	return &r, r.markdown("run")
}

// runOn is the command on text, in this process: what it passed on, its
// exit status, the summary and the log.
func runOn(t *testing.T, text, hide string) (out string, status int, summary, log string) {
	t.Helper()
	dir := t.TempDir()
	var stdout, stderr strings.Builder
	status = run(strings.NewReader(text), &stdout, &stderr, "run", dir+"/log.txt", dir+"/summary.md", hide, "")
	s, _ := os.ReadFile(dir + "/summary.md")
	l, _ := os.ReadFile(dir + "/log.txt")
	return stdout.String(), status, string(s), string(l)
}

// go test can fail with no "FAIL<tab>package" line: before the first test
// (a go.mod it cannot read) or killed in the middle of a package. The
// caller's step is red by go test's own status, and the summary of that
// step must not read as packages that passed: it says a result line is
// missing and shows the last lines.
func TestNoResultLine(t *testing.T) {
	cases := []struct {
		name, in string
		status   int
		want     []string // each is in the summary
		not      []string // none is
	}{
		{"nothing was tested", "go: errors parsing go.mod:\ngo.mod:4: unknown directive: bogus\n", 0,
			[]string{"### run: no package has a result line, so nothing was tested\n", "A step that failed failed here.", "- the last lines of the output:\n", "  go.mod:4: unknown directive: bogus\n"},
			[]string{"passed"}},
		{"cut off after a test's verdict", "ok  \ta/a\t0.1s\n--- FAIL: TestX (0.00s)\n    x_test.go:1: bad\nFAIL\n", 1,
			[]string{"### run: failed without a package's result line\n", "(1 package had passed)", "- `TestX` (0.00s)\n", "  x_test.go:1: bad\n"},
			[]string{"package passed", "packages passed"}},
		{"cut off in a panic", "ok  \ta/a\t0.1s\nok  \ta/b\t0.1s\npanic: test timed out after 3s\n\trunning tests:\n\t\tTestSleeps (3s)\n", 1,
			[]string{"### run: failed without a package's result line\n", "(2 packages had passed)", "  panic: test timed out after 3s\n", "TestSleeps (3s)"},
			[]string{"packages passed"}},
		{"go test's closing FAIL and no failing package", "ok  \ta/a\t0.1s\nFAIL\n", 1,
			[]string{"### run: failed without a package's result line\n", "- `go test` ended with `FAIL` and nothing else: see the log\n"},
			[]string{"package passed"}},
		{"cut off while a passing package printed", "ok  \ta/a\t0.1s\nconnecting to the device\n", 0,
			[]string{"### run: 1 package passed, and the output goes on with no result line\n", "  connecting to the device\n"},
			[]string{"### run: 1 package passed\n"}},
		{"a failing package, then output with no result", "FAIL\ta/a\t0.1s\nok  \ta/b\t0.1s\n--- FAIL: TestLate (0.00s)\n    l_test.go:2: late\n", 1,
			[]string{"### run: 1 of 2 packages failed\n", "After the last package's result the output goes on with no result line", "- `TestLate` (0.00s)\n"},
			nil},
		// What every failing run ends with is not output without a result.
		{"a failing run", "ok  \ta/a\t0.1s\n--- FAIL: TestX (0.00s)\n    x_test.go:1: bad\nFAIL\nFAIL\ta/b\t0.2s\nFAIL\n", 1,
			[]string{"### run: 1 of 2 packages failed\n"},
			[]string{"no result line", "A step that failed"}},
		{"a passing run", "ok  \ta/a\t0.1s\n?   \ta/c\t[no test files]\n", 0,
			[]string{"### run: 1 package passed\n"},
			[]string{"no result line"}},
		{"no input", "", 0, []string{"### run: 0 packages passed\n"}, []string{"no result line"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, status, sum, _ := runOn(t, c.in, "")
			if status != c.status {
				t.Errorf("status %d, want %d", status, c.status)
			}
			for _, w := range c.want {
				if !strings.Contains(sum, w) {
					t.Errorf("the summary lacks %q:\n%s", w, sum)
				}
			}
			for _, n := range c.not {
				if strings.Contains(sum, n) {
					t.Errorf("the summary has %q:\n%s", n, sum)
				}
			}
		})
	}
}

// A "# word" line is the compiler's heading only when the compiler's lines
// follow it; one a test binary prints stays with the package that printed
// it.
func TestHeadingOnlyBeforeCompilerLines(t *testing.T) {
	r, md := reportOf("# Title\nthe reason this package failed: no device\nFAIL\texample.test/heading\t1.228s\nFAIL\n")
	if p := r.failed[0]; len(p.tail) != 2 || p.tail[0] != "# Title" || p.build != nil || len(r.other) != 0 {
		t.Errorf("a printed heading: tail %q, build %q, other %q\n%s", p.tail, p.build, r.other, md)
	}
	// Followed by nothing, or by the package's own result.
	r, md = reportOf("ok  \ta/a\t0.1s\n# Title\nFAIL\texample.test/heading\t1.228s\n# Last\n")
	if p := r.failed[0]; len(p.tail) != 1 || p.tail[0] != "# Title" || r.after == nil || r.after.tail[0] != "# Last" || r.afterFailed {
		t.Errorf("a heading before a result line, and one at the end: %+v, after %+v\n%s", p, r.after, md)
	}
	// The compiler's and vet's: file positions, indented continuations, and
	// vet's second heading, which is not a line of the output.
	r, md = reportOf("# a/b\n# [a/b]\nb\\a_test.go:6:2: no required module provides package a/nothere; to add it:\n\tgo get a/nothere\n" +
		"# a/c [a/c.test]\n/work dir/c/a_test.go:5:28: undefined: undefinedThing\nvet: c/x.go:1:1: bad\ntoo many errors\n" +
		"FAIL\ta/b [setup failed]\nFAIL\ta/c [build failed]\nFAIL\n")
	b, c := r.failed[0], r.failed[1]
	if len(b.build) != 2 || b.build[1] != "\tgo get a/nothere" || len(c.build) != 3 || c.build[2] != "too many errors" || r.after != nil {
		t.Errorf("build output: a/b %q, a/c %q, after %+v\n%s", b.build, c.build, r.after, md)
	}
}

// Build output ends at the first line that is not the compiler's: what the
// next package printed is that package's.
func TestBuildOutputEndsAtTheNextPackagesLines(t *testing.T) {
	r, md := reportOf("# a/vetfail\n# [a/vetfail]\nvetfail\\a_test.go:5:36: Logf format %d has arg \"x\" of wrong type string\n" +
		"connecting to the device\n    indented, and still the next package's\nexit status 3\nFAIL\ta/next\t1.832s\nFAIL\ta/vetfail [build failed]\nFAIL\n")
	next, vetfail := r.failed[0], r.failed[1]
	if len(vetfail.build) != 1 || !strings.HasPrefix(vetfail.build[0], "vetfail\\a_test.go:5:36:") {
		t.Errorf("vetfail's build output: %q\n%s", vetfail.build, md)
	}
	if len(next.tail) != 3 || next.tail[0] != "connecting to the device" || next.tail[2] != "exit status 3" {
		t.Errorf("the next package's lines: %q\n%s", next.tail, md)
	}
}

// A verdict line inside a failing test's message is a line of the message;
// a subtest's verdict, at any depth, is still a failing test.
func TestQuotedVerdictIsALine(t *testing.T) {
	r, md := reportOf("--- FAIL: TestReal (0.00s)\n    a_test.go:16: quoting another run:\n        --- FAIL: TestGhost (0.00s)\n            ghost_test.go:1: ghost line\n" +
		"    a_test.go:17: and a line after it\n" +
		"--- FAIL: TestTable (0.00s)\n    --- FAIL: TestTable/a (0.00s)\n        --- FAIL: TestTable/a/deep (0.00s)\n            t_test.go:9: deep\n" +
		"        --- FAIL: TestTableau/other (0.00s)\nFAIL\nFAIL\ta/b\t1.5s\nFAIL\n")
	var got []string
	for _, f := range r.failed[0].tests {
		got = append(got, f.name)
	}
	if s := strings.Join(got, " "); s != "TestReal TestTable/a/deep" {
		t.Errorf("failing tests: %q\n%s", s, md)
	}
	if l := r.failed[0].tests[0].lines; len(l) != 4 || l[1] != "--- FAIL: TestGhost (0.00s)" || l[3] != "a_test.go:17: and a line after it" {
		t.Errorf("TestReal's lines: %q", l)
	}
	if l := r.failed[0].tests[1].lines; len(l) != 2 || l[1] != "--- FAIL: TestTableau/other (0.00s)" {
		t.Errorf("TestTable/a/deep's lines: %q", l)
	}
}

// -hide drops go test's own line for a package with no tests, and nothing
// a test printed: a failing test's message with the same words is passed
// on. The log has every line.
func TestHideOnlyGoTestsOwnLine(t *testing.T) {
	in := "?   \ta/c\t[no test files]\n--- FAIL: TestX (0.00s)\n    x_test.go:5: go list said: no test files\nFAIL\nFAIL\ta/b\t0.2s\nFAIL\n"
	out, status, sum, log := runOn(t, in, "no test files")
	if want := strings.TrimPrefix(in, "?   \ta/c\t[no test files]\n"); out != want {
		t.Errorf("passed on %q, want %q", out, want)
	}
	if log != "== run\n"+in {
		t.Errorf("the log: %q", log)
	}
	if status != 1 || !strings.Contains(sum, "  x_test.go:5: go list said: no test files\n") {
		t.Errorf("status %d, summary:\n%s", status, sum)
	}
}

// The log has each line as soon as it is read, before the input ends: a
// run that is killed leaves what it printed. The summary waits for the end.
func TestLogWrittenAsTheInputArrives(t *testing.T) {
	dir := t.TempDir()
	logPath, sumPath := dir+"/log.txt", dir+"/summary.md"
	pr, pw := io.Pipe()
	done := make(chan int)
	go func() { done <- run(pr, io.Discard, io.Discard, "run", logPath, sumPath, "", "") }()
	// A line with no newline yet is not a line; the one before it is.
	io.WriteString(pw, "ok  \ta/a\t0.1s\n--- FAIL: TestX (0.00s)\n    x_test.go:1: cut he")
	want := "== run\nok  \ta/a\t0.1s\n--- FAIL: TestX (0.00s)\n"
	var got []byte
	for i := 0; i < 500; i++ {
		if got, _ = os.ReadFile(logPath); string(got) == want {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if string(got) != want {
		t.Errorf("the log while the input is open: %q, want %q", got, want)
	}
	if _, err := os.Stat(sumPath); err == nil {
		t.Error("the summary was written before the input ended")
	}
	pw.Close()
	if status := <-done; status != 1 {
		t.Errorf("status %d, want 1", status)
	}
	if got, _ := os.ReadFile(logPath); string(got) != want+"    x_test.go:1: cut he\n" {
		t.Errorf("the log at the end: %q", got)
	}
	if sum, _ := os.ReadFile(sumPath); !strings.Contains(string(sum), "failed without a package's result line") {
		t.Errorf("the summary of the cut input:\n%s", sum)
	}
}

// A log or a summary that cannot be written is status 2 whatever was read.
func TestUnwritableIsStatus2(t *testing.T) {
	missing := t.TempDir() + "/no such dir/x"
	in := "ok  \ta/b\t0.1s\n"
	if st := run(strings.NewReader(in), io.Discard, io.Discard, "run", missing, "", "", ""); st != 2 {
		t.Errorf("a log that cannot be opened: status %d, want 2", st)
	}
	if st := run(strings.NewReader(in), io.Discard, io.Discard, "run", "", missing, "", ""); st != 2 {
		t.Errorf("a summary that cannot be opened: status %d, want 2", st)
	}
}

// -gostatus is go test's own exit status, in a file the caller writes
// when go test returns. With it a summary is never packages that passed
// over a go test that failed, whatever the output looked like, and the
// command's status is 1. A status of 0, a missing file and a file with no
// number in it change nothing.
func TestGoStatus(t *testing.T) {
	passing := "ok  \ta/a\t0.1s\nok  \ta/b\t0.1s\n"
	cases := []struct {
		name, in, file string
		status         int
		want, not      []string
	}{
		{"go test failed and every package passed", passing, "1\n", 1,
			[]string{"### run: go test failed (exit status 1), and no package's result line says FAIL\n", "2 packages passed by their result lines, and `go test` failed all the same", "It printed nothing after the last result line"},
			[]string{"packages passed\n"}},
		{"go test failed before any package", "go: errors parsing go.mod:\ngo.mod:4: unknown directive: bogus\n", "1\r\n", 1,
			[]string{"### run: go test failed (exit status 1), and no package's result line says FAIL\n", "so nothing was tested.\n", "- the last lines of the output:\n", "  go.mod:4: unknown directive: bogus\n"},
			[]string{"passed", "A step that failed"}},
		{"go test was killed", passing + "connecting to the device\n", "137", 1,
			[]string{"(exit status 137)", "  connecting to the device\n"},
			[]string{"packages passed\n", "packages passed, and"}},
		{"a failing package is still the heading", "FAIL\ta/a\t0.1s\nok  \ta/b\t0.1s\nFAIL\n", "1", 1,
			[]string{"### run: 1 of 2 packages failed\n"}, []string{"exit status"}},
		{"go test passed", passing, "0\n", 0, []string{"### run: 2 packages passed\n"}, []string{"exit status"}},
		{"no file", passing, "", 0, []string{"### run: 2 packages passed\n"}, []string{"exit status"}},
		{"no number", passing, "killed\n", 0, []string{"### run: 2 packages passed\n"}, []string{"exit status"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if c.file != "" {
				if err := os.WriteFile(dir+"/status", []byte(c.file), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			status := run(strings.NewReader(c.in), io.Discard, io.Discard, "run", "", dir+"/summary.md", "", dir+"/status")
			if status != c.status {
				t.Errorf("status %d, want %d", status, c.status)
			}
			b, _ := os.ReadFile(dir + "/summary.md")
			sum := string(b)
			for _, w := range c.want {
				if !strings.Contains(sum, w) {
					t.Errorf("the summary lacks %q:\n%s", w, sum)
				}
			}
			for _, n := range c.not {
				if strings.Contains(sum, n) {
					t.Errorf("the summary has %q:\n%s", n, sum)
				}
			}
		})
	}
}
