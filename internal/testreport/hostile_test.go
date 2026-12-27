package main

// What the report makes of lines that only look like go test's, and how
// large its summary can get: the findings of the review of board ticket
// #342, each with the cases around it that have to stay as they were.

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// verdictsOf is the -tests file and the failing tests the summary names
// for text.
func verdictsOf(t *testing.T, text string) (verdicts string, failing map[string]string, r *report) {
	t.Helper()
	r, _ = reportOf(text)
	failing = map[string]string{}
	ps := append([]pkgResult{}, r.failed...)
	if r.after != nil {
		ps = append(ps, *r.after)
	}
	for _, p := range ps {
		for _, f := range p.tests {
			failing[f.name] = strings.Join(f.lines, "|")
		}
	}
	return r.verdicts(), failing, r
}

// A test whose last print had no newline has its verdict on that print's
// line. When the print started with white space the line looks like a line
// of a log that quotes a verdict, and is the test's verdict only when it
// names the test whose lines these are; a test that does quote its own
// verdict in its log has its real one afterwards, and then has that one
// alone.
func TestVerdictAfterAnIndentedPrint(t *testing.T) {
	const ok = "PASS\nok  \ta/p\t0.2s\n"
	const failed = "FAIL\nFAIL\ta/p\t0.2s\nFAIL\n"
	cases := []struct {
		name, in string
		verdicts string
		failing  map[string]string
	}{
		{"a passing test",
			"=== RUN   TestA\n--- PASS: TestA (0.00s)\n=== RUN   TestIndented\n  progress 99%--- PASS: TestIndented (0.25s)\n" + ok,
			"PASS 0.00 a/p TestA\nPASS 0.25 a/p TestIndented\n", nil},
		{"white space and nothing else",
			"=== RUN   TestIndented\n  --- PASS: TestIndented (0.25s)\n=== RUN   TestB\n \t--- FAIL: TestB (0.50s)\n" + failed,
			"PASS 0.25 a/p TestIndented\nFAIL 0.50 a/p TestB\n", map[string]string{"TestB": ""}},
		{"a tab, and a skip",
			"=== RUN   TestIndented\n\tno device--- SKIP: TestIndented (0.00s)\n" + ok,
			"SKIP 0.00 a/p TestIndented\n", nil},
		// What the test logged before the print is its lines; the print is
		// on the verdict's line and is not one of them, as for a print that
		// starts at the margin.
		{"a failing test, with its lines and its subtest",
			"=== RUN   TestIndented\n    a_test.go:3: it broke\n=== RUN   TestIndented/sub\n    a_test.go:9: in the subtest\n=== NAME  TestIndented\n" +
				"  progress 99%--- FAIL: TestIndented (0.10s)\n    --- FAIL: TestIndented/sub (0.05s)\n=== RUN   TestB\n--- PASS: TestB (0.00s)\n" + failed,
			"FAIL 0.10 a/p TestIndented\nPASS 0.00 a/p TestB\n",
			map[string]string{"TestIndented": "a_test.go:3: it broke", "TestIndented/sub": "a_test.go:9: in the subtest"}},
		// A log line that quotes a verdict: of another test, and of the test
		// itself. Neither is a verdict; the test has the one go test gave it.
		{"a log that quotes another test's verdict after text",
			"=== RUN   TestQuotes\n    a_test.go:4: said: --- FAIL: TestGhost (1.00s)\n    a_test.go:5: --- PASS: TestGhost2 (1.00s)\n--- PASS: TestQuotes (0.10s)\n" + ok,
			"PASS 0.10 a/p TestQuotes\n", nil},
		{"a log that quotes the test's own verdict",
			"=== RUN   TestQuotes\n    a_test.go:4: I expect --- FAIL: TestQuotes (9.00s)\n    a_test.go:5: or --- PASS: TestQuotes (8.00s)\n--- PASS: TestQuotes (0.10s)\n" + ok,
			"PASS 0.10 a/p TestQuotes\n", nil},
		{"a failing test that quotes its own verdict keeps the quote as a line",
			"=== RUN   TestQuotes\n    a_test.go:4: I expect --- PASS: TestQuotes (9.00s)\n--- FAIL: TestQuotes (0.10s)\n" + failed,
			"FAIL 0.10 a/p TestQuotes\n", map[string]string{"TestQuotes": "a_test.go:4: I expect --- PASS: TestQuotes (9.00s)"}},
		// Quoted, and then the verdict itself after an indented print: the
		// last of the two is the test's.
		{"a quote and then the verdict, both after white space",
			"=== RUN   TestQuotes\n    a_test.go:4: I expect --- FAIL: TestQuotes (9.00s)\n  done--- PASS: TestQuotes (0.10s)\n" + ok,
			"PASS 0.10 a/p TestQuotes\n", nil},
		{"the same in a failing test: the quote is a line of it",
			"=== RUN   TestQuotes\n    a_test.go:4: I expect --- FAIL: TestQuotes (9.00s)\n  done--- FAIL: TestQuotes (0.10s)\n" + failed,
			"FAIL 0.10 a/p TestQuotes\n", map[string]string{"TestQuotes": "a_test.go:4: I expect --- FAIL: TestQuotes (9.00s)"}},
		// Without the test's "===" line nothing says whose the line is.
		{"no line names the test",
			"    a_test.go:4: said: --- PASS: TestGhost (1.00s)\n" + ok, "", nil},
		{"the test named is paused",
			"=== RUN   TestP\n=== PAUSE TestP\n  x--- PASS: TestP (1.00s)\n=== CONT  TestP\n--- PASS: TestP (0.10s)\n" + ok,
			"PASS 0.10 a/p TestP\n", nil},
		// A subtest's verdict is not a test's, whatever the last "===" line
		// named; nor is a quoted one in a line that goes on from the line
		// before, which has white space alone before it.
		{"indented verdicts that are not the test's",
			"=== RUN   TestSub\n=== RUN   TestSub/a\n=== NAME  TestSub\n    a_test.go:3: expecting\n        --- FAIL: TestSub (7.00s)\n--- PASS: TestSub (1.10s)\n    --- PASS: TestSub/a (0.55s)\n" +
				"=== RUN   TestT\n=== RUN   TestT/a\n--- FAIL: TestT (0.20s)\n    --- FAIL: TestT/a (0.10s)\n" + failed,
			"PASS 1.10 a/p TestSub\nFAIL 0.20 a/p TestT\n", map[string]string{"TestT/a": ""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			verdicts, failing, r := verdictsOf(t, c.in)
			if verdicts != c.verdicts {
				t.Errorf("the verdicts: %q, want %q", verdicts, c.verdicts)
			}
			named := 0
			for _, p := range r.failed {
				named += len(p.tests)
			}
			if len(failing) != len(c.failing) || named != len(c.failing) {
				t.Errorf("failing tests %v (%d named), want %v", failing, named, c.failing)
			}
			for name, lines := range c.failing {
				if got, ok := failing[name]; !ok || got != lines {
					t.Errorf("%s: named %v with %q, want %q", name, ok, got, lines)
				}
			}
			if wantFailed := strings.HasSuffix(c.in, failed); (len(r.failed) == 1) != wantFailed {
				t.Errorf("%d failing packages", len(r.failed))
			}
		})
	}
}

// A line that reads as a package's "ok" line is a test's print, and not
// the end of the package, when a test has failed and another has started
// and not ended: go test prints "ok" for a package none of whose tests
// failed, when its binary has ended. Taken for a result it threw away the
// failing test: -quiet did not pass its lines on, and the summary did not
// name it. Each condition alone leaves the line a result, so that one
// printed line that looks like go test's cannot make a real "ok" pass for
// a print.
func TestPrintedOKLineIsNotAResult(t *testing.T) {
	const real = "=== RUN   TestReal\n    a_test.go:5: the real failure\n--- FAIL: TestReal (0.00s)\n"
	const inner = "=== RUN   TestRunsGoTest\nok  \tinner/pkg\t0.1s\n--- PASS: TestRunsGoTest (0.00s)\n"
	const end = "FAIL\nFAIL\ta/p\t0.2s\nFAIL\n"
	for name, in := range map[string]string{"the failure first": real + inner + end, "after other packages": "=== RUN   TestZ\n--- PASS: TestZ (0.00s)\nPASS\nok  \ta/z\t0.1s\n" + real + inner + end} {
		out, status, _ := quietOn(t, in, 0)
		r, md := reportOf(in)
		wantOut := real + inner + end
		if name == "after other packages" {
			wantOut = "ok  \ta/z\t0.1s\n" + wantOut
		}
		if status != 1 || out != wantOut {
			t.Errorf("%s: status %d, -quiet passed on %q, want %q", name, status, out, wantOut)
		}
		if len(r.failed) != 1 || r.failed[0].path != "a/p" || len(r.failed[0].tests) != 1 || r.failed[0].tests[0].name != "TestReal" ||
			strings.Join(r.failed[0].tests[0].lines, "|") != "a_test.go:5: the real failure" {
			t.Errorf("%s: the failing packages: %+v", name, r.failed)
		}
		for _, p := range r.passed {
			if p.path == "inner/pkg" {
				t.Errorf("%s: inner/pkg is counted as a package that passed:\n%s", name, md)
			}
		}
		if got := r.verdicts(); !strings.HasSuffix(got, "FAIL 0.00 a/p TestReal\nPASS 0.00 a/p TestRunsGoTest\n") {
			t.Errorf("%s: the verdicts: %q", name, got)
		}
	}

	// One condition alone, and the line is a package's result as before.
	// A real "ok" after a printed line that reads as a failing verdict:
	in := "=== RUN   TestA\n--- FAIL: TestGhost (0.00s)\n--- PASS: TestA (0.00s)\nPASS\nok  \ta/p\t0.2s\n"
	if out, status, _ := quietOn(t, in, 0); status != 0 || out != "ok  \ta/p\t0.2s\n" {
		t.Errorf("a printed FAIL verdict and a real ok: status %d, passed on %q", status, out)
	}
	if r, _ := reportOf(in); len(r.passed) != 1 || r.after != nil {
		t.Errorf("a printed FAIL verdict and a real ok: %d passed, after %v", len(r.passed), r.after)
	}
	// And a real "ok" after a printed "=== RUN" of a test that never ends:
	in = "=== RUN   TestA\n=== RUN   TestGhost\n--- PASS: TestA (0.00s)\nPASS\nok  \ta/p\t0.2s\n=== RUN   TestB\n--- PASS: TestB (0.00s)\nPASS\nok  \ta/q\t0.2s\n"
	if out, status, _ := quietOn(t, in, 0); status != 0 || out != "ok  \ta/p\t0.2s\nok  \ta/q\t0.2s\n" {
		t.Errorf("a printed === RUN and a real ok: status %d, passed on %q", status, out)
	}
	if r, _ := reportOf(in); len(r.passed) != 2 || r.after != nil {
		t.Errorf("a printed === RUN and a real ok: %d passed, after %v", len(r.passed), r.after)
	}
	// What one package's tests did is not carried into the next: a failure
	// in the first, and the second's "ok" is its own, whatever is running.
	in = real + "FAIL\nFAIL\ta/p\t0.2s\n=== RUN   TestB\n=== RUN   TestB/sub\n--- PASS: TestB (0.00s)\n    --- PASS: TestB/sub (0.00s)\n=== RUN   TestOpen\nok  \ta/q\t0.2s\nFAIL\n"
	if r, _ := reportOf(in); len(r.passed) != 1 || len(r.failed) != 1 {
		t.Errorf("a failing package and then a passing one: %d passed, %d failed", len(r.passed), len(r.failed))
	}
	if out, _, _ := quietOn(t, in, 0); out != real+"FAIL\nFAIL\ta/p\t0.2s\nok  \ta/q\t0.2s\nFAIL\n" {
		t.Errorf("a failing package and then a passing one: -quiet passed on %q", out)
	}
}

// go test's line for a package with no test files comes between other
// packages' output, and under -quiet it is passed on (or hidden) where it
// stands: it does not end what is held. The passing package's case is in
// TestQuietCases; in a failing one, ending the hold there loses the lines
// before it, or passes them on out of their place.
func TestQuietHoldsAcrossANoTestFilesLine(t *testing.T) {
	const before = "=== RUN   TestA\n    a_test.go:3: bad\n"
	const after = "--- FAIL: TestA (0.10s)\nFAIL\nFAIL\ta/a\t0.3s\nFAIL\n"
	const none = "?   \ta/d\t[no tests here]\n"
	for _, chunk := range []int{0, 1} {
		if out, status, _ := quietOn(t, before+none+after, chunk); status != 1 || out != none+before+after {
			t.Errorf("pieces of %d: status %d, passed on %q, want %q", chunk, status, out, none+before+after)
		}
		// The line that is hidden (-hide "no test files") changes nothing.
		if out, _, _ := quietOn(t, before+"?   \ta/c\t[no test files]\n"+after, chunk); out != before+after {
			t.Errorf("pieces of %d, a hidden line: passed on %q", chunk, out)
		}
	}
}

// badRun is go test -v's output for a run that fails as badly as one can:
// pkgs packages, each with tests failing tests of lines lines of width
// bytes.
func badRun(pkgs, tests, lines, width int) string {
	var b strings.Builder
	for p := 0; p < pkgs; p++ {
		for i := 0; i < tests; i++ {
			fmt.Fprintf(&b, "=== RUN   TestP%dN%d\n", p, i)
			for l := 0; l < lines; l++ {
				fmt.Fprintf(&b, "    a_test.go:%d: %s\n", l, strings.Repeat("e", width))
			}
			fmt.Fprintf(&b, "--- FAIL: TestP%dN%d (2.00s)\n", p, i)
		}
		fmt.Fprintf(&b, "FAIL\nFAIL\tgithub.com/sushvibez/gfx/p%d\t6.5s\n", p)
	}
	return b.String() + "FAIL\n"
}

// The summary is kept under what GitHub shows of a step's summary, by
// showing less of a run the more of it failed: first fewer lines of each
// failing test, then no lines, then fewer tests, and at last the packages
// alone. The page says what was cut and that the log has it; every failing
// package is named at every size; and a run that fits is written as it
// always was.
func TestSummaryIsCutToFit(t *testing.T) {
	const limit = 1 << 20
	small := badRun(2, 3, 4, 50)
	r, md := reportOf(small)
	if strings.Contains(md, "Shortened") || md != r.markdownAt("run", details[0]) || !strings.Contains(md, "a_test.go:3: "+strings.Repeat("e", 50)) {
		t.Errorf("a run that fits is not written whole:\n%s", md)
	}
	// Runs of growing size: each summary within the bound, each with every
	// package, and each cut the least that makes it fit.
	seen := map[int]bool{}
	const cutOff = "\n… cut off here: there is more than the page has room for, and the log has all of it.\n"
	for _, c := range []struct{ pkgs, tests, lines, width int }{
		{4, 40, 20, 380}, {8, 40, 20, 380}, {30, 40, 20, 380}, {50, 60, 12, 200}, {200, 60, 12, 200}, {1100, 40, 1, 10}, {3000, 11, 1, 10}, {14000, 1, 1, 10},
	} {
		in := badRun(c.pkgs, c.tests, c.lines, c.width)
		r, md := reportOf(in)
		if len(md) > summaryMax || summaryMax > limit-(100<<10) {
			t.Errorf("%d packages: a summary of %d bytes, past %d", c.pkgs, len(md), summaryMax)
		}
		heading := fmt.Sprintf("### run: %d of %d packages failed\n\n", c.pkgs, c.pkgs)
		const note = "**Shortened**, to stay within what GitHub shows of a step's summary (1 MiB): "
		if !strings.HasPrefix(md, heading+note) {
			t.Errorf("%d packages: the summary starts %q", c.pkgs, md[:min(len(md), 200)])
			continue
		}
		level := 0
		for i, d := range details {
			if i > 0 && strings.HasPrefix(md[len(heading)+len(note):], d.cut+". The log, which is the job's artifact, has every line.\n\n") {
				level = i
			}
		}
		if level == 0 {
			t.Errorf("%d packages: what was cut is not said: %q", c.pkgs, md[len(heading):min(len(md), len(heading)+300)])
			continue
		}
		d := details[level]
		// The cut before this one did not fit, and this one is the whole of
		// what it shows, unless nothing fits and the page ends where it must.
		if less := len(r.markdownAt("run", details[level-1])); less <= summaryMax {
			t.Errorf("%d packages: %q, where the cut before it makes %d bytes", c.pkgs, d.cut, less)
		}
		if whole := r.markdownAt("run", d); level < len(details)-1 || len(whole) < summaryMax-1000 {
			if strings.HasSuffix(md, cutOff) || len(md) < len(whole) {
				t.Errorf("%d packages: %d bytes of the %d of %q", c.pkgs, len(md), len(whole), d.cut)
			}
			for p := 0; p < c.pkgs; p += max(1, c.pkgs/50) {
				if !strings.Contains(md, fmt.Sprintf("**`github.com/sushvibez/gfx/p%d`**", p)) {
					t.Errorf("%d packages: p%d is not named", c.pkgs, p)
					break
				}
			}
			seen[level] = true
		} else {
			// More packages than their names have room for.
			if !strings.HasSuffix(md, cutOff) || len(md) < summaryMax-1000 || !strings.Contains(md, "**`github.com/sushvibez/gfx/p5000`**") {
				t.Errorf("%d packages: the end of a summary that is cut off: %q", c.pkgs, md[len(md)-200:])
			}
			seen[len(details)] = true
		}
		// What each cut keeps: the tests' names while tests are named, their
		// first line while they have lines.
		name, line := strings.Contains(md, "- `TestP0N0` (2.00s)\n"), strings.Contains(md, "a_test.go:0: "+strings.Repeat("e", c.width)+"\n")
		if name != (d.maxTests > 0) || line != (d.testLines > 0) {
			t.Errorf("%d packages, %q: the first test named %v, its first line there %v", c.pkgs, d.cut, name, line)
		}
		if d.testLines > 0 && strings.Contains(md, fmt.Sprintf("a_test.go:%d: ", d.testLines)) {
			t.Errorf("%d packages, %q: a test has more lines than that", c.pkgs, d.cut)
		}
		if d.maxTests == 0 && !strings.Contains(md, fmt.Sprintf("**`github.com/sushvibez/gfx/p0`** (6.5s)\n\n- failing tests: %d, in the log\n", c.tests)) {
			t.Errorf("%d packages: the number of failing tests is not there: %q", c.pkgs, md[:min(len(md), 700)])
		}
		if strings.Count(md, "```")%2 != 0 {
			t.Errorf("%d packages: a code block is left open", c.pkgs)
		}
		// The slowest tests stay, as a table, unless the page ends before
		// them; the folded list goes with the later cuts.
		if !strings.Contains(md, "| Seconds | Package | Test |") && !strings.HasSuffix(md, cutOff) {
			t.Errorf("%d packages: no table of the slowest tests", c.pkgs)
		}
		if strings.Contains(md, "<details>") != (d.list && c.pkgs*c.tests > slowTests) {
			t.Errorf("%d packages, %q: the folded list there: %v", c.pkgs, d.cut, strings.Contains(md, "<details>"))
		}
	}
	if len(seen) != len(details) {
		t.Errorf("the runs tried %d of the %d ways to cut and the cut-off: %v", len(seen), len(details), seen)
	}

	// One file is one step's, and every run that writes to it takes what
	// the others left of the bound, and the least when nothing is left: a
	// run still says what it is, and the file stays under the limit.
	in := badRun(50, 60, 12, 200)
	for _, there := range []int{0, summaryMax - 3*summaryLeast, summaryMax - summaryLeast/2, summaryMax + 50<<10} {
		sum := filepath.Join(t.TempDir(), "summary.md")
		if err := os.WriteFile(sum, []byte(strings.Repeat("x", there)), 0o644); err != nil {
			t.Fatal(err)
		}
		if st := (options{name: "tests (examples)", sumPath: sum}).run(strings.NewReader(in), io.Discard, io.Discard); st != 1 {
			t.Fatalf("status %d", st)
		}
		b, err := os.ReadFile(sum)
		if err != nil {
			t.Fatal(err)
		}
		added := string(b[there:])
		room := max(summaryLeast, summaryMax-there)
		if len(added) > room || len(b) > limit {
			t.Errorf("with %d bytes there: %d more, and room for %d; %d in all", there, len(added), room, len(b))
		}
		if !strings.HasPrefix(added, "### tests (examples): 50 of 50 packages failed\n\n**Shortened**") || !strings.Contains(added, "**`github.com/sushvibez/gfx/p49`**") {
			t.Errorf("with %d bytes there, what was added starts %q", there, added[:min(len(added), 200)])
		}
		// With room it shows more than with the least: the tests' names.
		if named := strings.Contains(added, "- `TestP0N0` (2.00s)\n"); named != (room > summaryLeast) {
			t.Errorf("with %d bytes there and room for %d: the tests are named: %v", there, room, named)
		}
	}
}
