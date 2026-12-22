package main

import (
	"os"
	"strings"
	"testing"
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
