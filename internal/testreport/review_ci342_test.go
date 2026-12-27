package main

// The reviewer's tests of board ticket #342: what the report makes of
// hostile go test -v output. For each input: is the status the run's (a
// failing run never 0, a passing run never 1), is each failing test named
// with its own lines, does -quiet pass on a failing package's output, are
// the verdicts written for a shard's ran check the tests' and no other,
// and is what it writes bounded.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// reviewOn is the command as check.sh runs it for a shard (-quiet -times
// -tests) on text: what the terminal got, the status, the verdicts file,
// the summary, and the report read the same way for its fields.
func reviewOn(t *testing.T, text string) (out string, status int, verdicts, md string, r *report) {
	t.Helper()
	dir := t.TempDir()
	var stdout strings.Builder
	q := &quiet{w: &stdout}
	o := options{name: "run", sumPath: filepath.Join(dir, "sum.md"), testsPath: filepath.Join(dir, "ran"), times: true}
	status = o.run(strings.NewReader(text), q, io.Discard)
	if err := q.end(); err != nil {
		t.Fatal(err)
	}
	v, _ := os.ReadFile(o.testsPath)
	s, _ := os.ReadFile(o.sumPath)
	r, _ = reportOf(text)
	return stdout.String(), status, string(v), string(s), r
}

// reviewFailing is the failing tests the report names, in every failing
// package and after the last result line, as "name: line|line".
func reviewFailing(r *report) map[string]string {
	got := map[string]string{}
	ps := append([]pkgResult{}, r.failed...)
	if r.after != nil {
		ps = append(ps, *r.after)
	}
	for _, p := range ps {
		for _, f := range p.tests {
			got[f.name] = strings.Join(f.lines, "|")
		}
	}
	return got
}

func TestReviewCI342HostileVerbose(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	cases := []struct {
		name, in string
		status   int
		failing  map[string]string // each is named, with these lines
		verdicts string            // the -tests file
		passedOn []string          // each is in what -quiet passed on
		held     []string          // none is
	}{
		{"parallel tests whose lines are interleaved",
			"=== RUN   TestP1\n=== PAUSE TestP1\n=== RUN   TestP2\n=== PAUSE TestP2\n=== CONT  TestP1\n=== CONT  TestP2\n    p_test.go:9: p2 says\n" +
				"=== NAME  TestP1\n    p_test.go:5: p1 says\n=== NAME  TestP2\n    p_test.go:10: p2 fails\n--- FAIL: TestP2 (0.01s)\n" +
				"=== NAME  TestP1\n    p_test.go:6: p1 again\n--- PASS: TestP1 (0.02s)\nFAIL\nFAIL\ta/p\t0.1s\nFAIL\n",
			1, map[string]string{"TestP2": "p_test.go:9: p2 says|p_test.go:10: p2 fails"},
			"FAIL 0.01 a/p TestP2\nPASS 0.02 a/p TestP1\n", []string{"p_test.go:10: p2 fails", "FAIL\ta/p\t0.1s"}, nil},
		{"a passing test logs verdicts and result lines",
			"=== RUN   TestQuotes\n    a_test.go:3: another run said:\n        --- FAIL: TestGhost (0.00s)\n        FAIL\tghost/pkg\t0.1s\n        ok  \tghost/ok\t0.1s\n" +
				"        panic: test timed out after 3s\n    a_test.go:4: --- FAIL: TestGhost2 (1.00s)\n--- PASS: TestQuotes (0.10s)\nPASS\nok  \ta/p\t0.2s\n",
			0, nil, "PASS 0.10 a/p TestQuotes\n", []string{"ok  \ta/p\t0.2s"}, []string{"TestGhost", "ghost/pkg"}},
		{"a failing test whose verdict is glued to a print that starts with a space",
			"=== RUN   TestIndented\n  progress 99%--- FAIL: TestIndented (0.00s)\nFAIL\nFAIL\ta/p\t0.1s\nFAIL\n",
			1, map[string]string{"TestIndented": ""}, "FAIL 0.00 a/p TestIndented\n", []string{"progress 99%--- FAIL: TestIndented"}, nil},
		{"CRLF",
			"=== RUN   TestA\r\n    a_test.go:3: bad\r\n--- FAIL: TestA (0.10s)\r\n=== RUN   TestB\r\n--- PASS: TestB (0.20s)\r\nFAIL\r\nFAIL\ta/p\t0.4s\r\nFAIL\r\n",
			1, map[string]string{"TestA": "a_test.go:3: bad"}, "FAIL 0.10 a/p TestA\nPASS 0.20 a/p TestB\n", []string{"--- FAIL: TestA (0.10s)"}, nil},
		{"bytes that are not UTF-8, and a line of a megabyte",
			"=== RUN   TestBytes\n    a_test.go:3: got \xff\xfe\x80 and " + long + "\n--- FAIL: TestBytes (0.00s)\nFAIL\nFAIL\ta/p\t0.1s\nFAIL\n",
			1, nil, "FAIL 0.00 a/p TestBytes\n", []string{"--- FAIL: TestBytes"}, nil},
		{"a package none of whose tests were chosen",
			"testing: warning: no tests to run\nPASS\nok  \ta/p\t0.3s [no tests to run]\n",
			0, nil, "", []string{"ok  \ta/p\t0.3s [no tests to run]"}, []string{"warning"}},
		{"a timeout in the middle of the tests",
			"=== RUN   TestFine\n--- PASS: TestFine (0.04s)\n=== RUN   TestHangs\n    a_test.go:9: starting\npanic: test timed out after 4s\n\trunning tests:\n\t\tTestHangs (4s)\n\n" +
				"goroutine 21 [running]:\ntesting.(*M).startAlarm.func1()\n\t/go/src/testing/testing.go:2484 +0x394\nFAIL\ta/p\t4.8s\nFAIL\n",
			1, nil, "PASS 0.04 a/p TestFine\n", []string{"TestHangs (4s)", "a_test.go:9: starting", "FAIL\ta/p\t4.8s"}, nil},
		{"a package that does not build beside one that passes",
			"# a/b [a/b.test]\nb/a_test.go:5:2: undefined: x\n=== RUN   TestA\n--- PASS: TestA (0.10s)\nPASS\nok  \ta/a\t0.3s\nFAIL\ta/b [build failed]\nFAIL\n",
			1, nil, "PASS 0.10 a/a TestA\n", []string{"b/a_test.go:5:2: undefined: x", "FAIL\ta/b [build failed]"}, []string{"=== RUN   TestA"}},
		{"a cached package's verbose output",
			"=== RUN   TestA\n--- PASS: TestA (0.10s)\n=== RUN   TestS\n    a_test.go:3: no device\n--- SKIP: TestS (0.00s)\nPASS\nok  \ta/a\t(cached)\n",
			0, nil, "PASS 0.10 a/a TestA\nSKIP 0.00 a/a TestS\n", []string{"ok  \ta/a\t(cached)"}, []string{"TestS"}},
		{"benchmarks",
			"goos: linux\ngoarch: amd64\npkg: a/a\ncpu: some\n=== RUN   TestA\n--- PASS: TestA (0.10s)\nBenchmarkX\nBenchmarkX-4   \t 1000\t 123 ns/op\nPASS\nok  \ta/a\t1.2s\n",
			0, nil, "PASS 0.10 a/a TestA\n", []string{"ok  \ta/a\t1.2s"}, nil},
		{"subtests' times are inside their test's",
			"=== RUN   TestSub\n=== RUN   TestSub/a\n=== RUN   TestSub/b\n--- PASS: TestSub (1.10s)\n    --- PASS: TestSub/a (0.55s)\n    --- PASS: TestSub/b (0.55s)\nPASS\nok  \ta/a\t1.3s\n",
			0, nil, "PASS 1.10 a/a TestSub\n", nil, nil},
		{"the binary exits in a test",
			"=== RUN   TestA\n--- PASS: TestA (0.10s)\n=== RUN   TestExits\nexit status 3\nFAIL\ta/p\t0.2s\nFAIL\n",
			1, nil, "PASS 0.10 a/p TestA\n", []string{"=== RUN   TestExits", "exit status 3"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, status, verdicts, md, r := reviewOn(t, c.in)
			if status != c.status {
				t.Errorf("status %d, want %d", status, c.status)
			}
			if verdicts != c.verdicts {
				t.Errorf("the verdicts written: %q, want %q", verdicts, c.verdicts)
			}
			got := reviewFailing(r)
			for name, lines := range c.failing {
				if l, ok := got[name]; !ok {
					t.Errorf("%s is not named as failing (named: %v)", name, got)
				} else if l != lines {
					t.Errorf("%s's lines: %q, want %q", name, l, lines)
				}
			}
			if c.status == 0 && (len(r.failed) > 0 || len(got) > 0 || strings.Contains(md, "failed")) {
				t.Errorf("a passing run with %d failing packages, failing tests %v:\n%s", len(r.failed), got, md)
			}
			for _, s := range c.passedOn {
				if !strings.Contains(out, s) {
					t.Errorf("-quiet did not pass on %q:\n%s", s, cut(out))
				}
			}
			for _, s := range c.held {
				if strings.Contains(strings.Split(out, "== test times (")[0], s) {
					t.Errorf("-quiet passed on %q:\n%s", s, cut(out))
				}
			}
			if !utf8.ValidString(md) {
				t.Error("the summary is not UTF-8")
			}
			if len(md) > 64<<10 {
				t.Errorf("a summary of %d bytes", len(md))
			}
			// The times stand between their two lines whatever was read.
			if strings.Count(out, "== test times (") != strings.Count(out, "\n"+timesEnd+"\n") {
				t.Errorf("the tests' times are not closed:\n%s", cut(out))
			}
		})
	}
}

func cut(s string) string {
	if len(s) > 1500 {
		return s[:700] + "\n…\n" + s[len(s)-700:]
	}
	return s
}

// A failing package one of whose tests prints a line that reads as a
// package's "ok" line (a test that runs go test itself and passes its
// output on, say). The status is the run's either way; the question is
// what the terminal and the summary keep of the test that failed before
// that line.
func TestReviewCI342QuietKeepsAFailingPackageWhole(t *testing.T) {
	in := "=== RUN   TestReal\n    a_test.go:5: the real failure\n--- FAIL: TestReal (0.00s)\n" +
		"=== RUN   TestRunsGoTest\nok  \tinner/pkg\t0.1s\n--- PASS: TestRunsGoTest (0.00s)\nFAIL\nFAIL\ta/p\t0.2s\nFAIL\n"
	out, status, _, md, r := reviewOn(t, in)
	if status != 1 {
		t.Fatalf("status %d, want 1", status)
	}
	if !strings.Contains(out, "the real failure") {
		t.Errorf("-quiet passed on a failing package without its failing test's lines:\n%s", out)
	}
	if _, ok := reviewFailing(r)["TestReal"]; !ok {
		t.Errorf("the summary does not name TestReal:\n%s", md)
	}
}

// A run cut off in the middle of a package (go test killed): what -quiet
// held is passed on, and the times that were read stand closed after it,
// in their group on GitHub.
func TestReviewCI342TimesAreClosedWhenCutOff(t *testing.T) {
	in := "=== RUN   TestA\n--- PASS: TestA (2.00s)\n=== RUN   TestB\n    b_test.go:1: half a li"
	var stdout strings.Builder
	q := &quiet{w: &stdout}
	status := options{name: "tests (render, shard 3 of 6)", times: true, group: true}.run(strings.NewReader(in), q, io.Discard)
	if err := q.end(); err != nil {
		t.Fatal(err)
	}
	out := stdout.String()
	want := "=== RUN   TestA\n--- PASS: TestA (2.00s)\n=== RUN   TestB\n    b_test.go:1: half a li\n" +
		"::group::== test times (tests (render, shard 3 of 6))\nTests: 1 ran and 0 were skipped, in 2.0s by their own times. The 1 slowest took 2.0s of it (seconds, package, test):\n" +
		"2.00 - TestA\n== end of test times\n::endgroup::\n"
	if out != want {
		t.Errorf("passed on %q\nwant %q", out, want)
	}
	// Nothing in the output says the run failed, and the status is 0: it is
	// go test's own status (PIPESTATUS, -gostatus) that fails such a run.
	t.Logf("status %d for a run cut off in the middle of a passing test", status)
}

// How large the summary of one module can get. GitHub takes 1 MiB a step,
// and check.sh's one step writes both modules' summaries and a failing
// stage's last lines to the same file; past the limit the step's summary
// is not shown at all.
func TestReviewCI342SummaryIsBounded(t *testing.T) {
	const limit = 1 << 20
	// The tests' times: 1,200 tests of a second or more, with names as long
	// as the tree's longest are (a package path of 60 bytes, a name of 70).
	var b strings.Builder
	pkg := "github.com/sushvibez/gfx/" + strings.Repeat("p", 35)
	for i := 0; i < 1200; i++ {
		name := fmt.Sprintf("TestReview%04d%s", i, strings.Repeat("N", 56))
		fmt.Fprintf(&b, "=== RUN   %s\n--- PASS: %s (2.00s)\n", name, name)
	}
	fmt.Fprintf(&b, "PASS\nok  \t%s\t2400.5s\n", pkg)
	_, md := reportOf(b.String())
	t.Logf("a passing module, 1,200 tests of 2 s with long names: a summary of %d KB", len(md)>>10)
	if len(md) > limit/4 {
		t.Errorf("the tests' times alone are %d bytes", len(md))
	}

	// A run that fails badly: what breaks every test of every package (no
	// device, a panic in a shared helper). 50 packages, 60 failing tests
	// each, each with 12 lines of 200 bytes.
	b.Reset()
	for p := 0; p < 50; p++ {
		for i := 0; i < 60; i++ {
			fmt.Fprintf(&b, "=== RUN   TestP%dN%d\n", p, i)
			for l := 0; l < 12; l++ {
				fmt.Fprintf(&b, "    a_test.go:%d: %s\n", l, strings.Repeat("e", 200))
			}
			fmt.Fprintf(&b, "--- FAIL: TestP%dN%d (0.10s)\n", p, i)
		}
		fmt.Fprintf(&b, "FAIL\nFAIL\tgithub.com/sushvibez/gfx/p%d\t6.5s\n", p)
	}
	b.WriteString("FAIL\n")
	r, md := reportOf(b.String())
	t.Logf("50 failing packages of 60 failing tests with 12 lines each: a summary of %d KB (%d failing packages listed)", len(md)>>10, len(r.failed))
	if len(md) > limit {
		t.Errorf("the summary of a run that fails badly is %d bytes, past the %d GitHub shows: the page then has nothing of the run that most needs it", len(md), limit)
	}
}
