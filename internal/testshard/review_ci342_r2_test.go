package main

// Round 2 of the review of board ticket #342: what the fix round's new
// strictness does to a healthy run (a list, a verdicts file and a workflow
// that are in order have to pass), and whether the new matrix reader can
// say "whole" of a workflow that runs less than a whole split.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Every form a healthy list takes is read, and gives the names it has.
func TestReviewCI342R2HealthyListsAreRead(t *testing.T) {
	names := []string{"Test", "Test1", "Test9x", "Test_", "Test_under", "TestA", "TestÜber_1", "TestΩmega", "Test日本", "TestǅTitle", "TestA_b_C9",
		"Example", "Example_hello", "ExampleT", "ExampleT_Method", "ExampleT_Method_suffix", "FuzzParse", "Fuzz_x", "Fuzz"}
	body := strings.Join(names, "\n") + "\nBenchmark\nBenchmarkFrame\nBenchmark_x\n"
	for name, list := range map[string]string{
		"go test's ok line":        body + "ok  \tgithub.com/sushvibez/gfx/render\t0.412s\n",
		"a cached list":            body + "ok  \tgithub.com/sushvibez/gfx/render\t(cached)\n",
		"an ok line with a note":   body + "ok  \tgithub.com/sushvibez/gfx/render\t0.012s [no tests to run]\n",
		"an ok line with coverage": body + "ok  \tgithub.com/sushvibez/gfx/render\t0.012s\tcoverage: 0.0% of statements\n",
		"no ok line":               body,
		"no newline at the end":    strings.TrimSuffix(body, "\n"),
		"CRLF":                     strings.ReplaceAll(body+"ok  \tgithub.com/sushvibez/gfx/render\t0.412s\n", "\n", "\r\n"),
		"empty lines":              "\n" + strings.ReplaceAll(body, "\n", "\n\n") + "\nok  \tp\t0.1s\n\n",
	} {
		l, err := readList(strings.NewReader(list))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := strings.Join(l.tests, " "); got != strings.Join(names, " ") || l.benchmarks != 3 {
			t.Errorf("%s: the tests %q and %d benchmarks", name, got, l.benchmarks)
		}
		if out, errs, status := on(list, "-check", "3"); status != 0 {
			t.Errorf("%s: -check 3 is status %d: %s%s", name, status, out, errs)
		}
	}
}

const reviewR2Names = `package p

import "testing"

func Test(t *testing.T)        {}
func Test9x(t *testing.T)      {}
func Test_(t *testing.T)       {}
func TestΩmega(t *testing.T)   {}
func Test日本(t *testing.T)      {}
func TestǅTitle(t *testing.T)  {}
func TestA_b_C9(t *testing.T)  {}
func TestÜber(t *testing.T)    {}
func TestMain(m *testing.M)    { m.Run() }
func FuzzParse(f *testing.F)   { f.Fuzz(func(t *testing.T, b []byte) {}) }
func Fuzz_x(f *testing.F)      { f.Fuzz(func(t *testing.T, b []byte) {}) }
func Example()                 {
	// Output:
}
func ExampleT_suffix()         {
	// Output:
}
func Benchmark_x(b *testing.B) {}
`

// The names go test itself lists for a package with every kind of name the
// rule lets by: the strict reader takes the real list, and each listed name
// runs in exactly one shard of two. (A TestMain that calls m.Run and
// prints nothing is in order too.)
func TestReviewCI342R2EndToEndNamesOfEveryKind(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": reviewR2Names})
	if err := os.WriteFile(filepath.Join(dir, "p", "p.go"), []byte("package p\n\ntype T struct{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ranBy, red, list := reviewSplit(t, dir, report, 2)
	for i, why := range red {
		t.Errorf("shard %d of 2 did not pass: %s", i, why)
	}
	want := []string{"Test", "Test9x", "Test_", "TestΩmega", "Test日本", "TestǅTitle", "TestA_b_C9", "TestÜber", "FuzzParse", "Fuzz_x", "Example", "ExampleT_suffix"}
	for _, name := range want {
		if len(ranBy[name]) != 1 {
			t.Errorf("%s has a verdict in the shards %v, want in one\nthe list:\n%s", name, ranBy[name], list)
		}
	}
	if len(ranBy) != len(want) {
		t.Errorf("%d names have a verdict, want %d: %v", len(ranBy), len(want), ranBy)
	}
}

// The verdicts file as the report writes it, in each form a healthy run
// gives it, passes the stricter -ran: a skipped test, a failed one, a
// package that is "-" (the output ended with no result line), CRLF, an
// empty line.
func TestReviewCI342R2RanReadsWhatTheReportWrites(t *testing.T) {
	list := "TestA\nTestB\nTestC\nTestD\nok  \tp\t0.1s\n"
	names, _, _ := on(list, "-shard", "1/1", "-names")
	if names != "TestA\nTestB\nTestC\nTestD\n" {
		t.Fatalf("the names of 1/1: %q", names)
	}
	for name, text := range map[string]string{
		"plain":       "PASS 0.25 a/p TestA\nSKIP 0.00 a/p TestB\nPASS 1234.56 a/p TestC\nPASS 0.00 a/p TestD\n",
		"no package":  "PASS 0.25 - TestA\nSKIP 0.00 - TestB\nPASS 0.10 - TestC\nPASS 0.00 - TestD\n",
		"CRLF":        "PASS 0.25 a/p TestA\r\nSKIP 0.00 a/p TestB\r\nPASS 0.10 a/p TestC\r\nPASS 0.00 a/p TestD\r\n",
		"empty lines": "\nPASS 0.25 a/p TestA\n\nSKIP 0.00 a/p TestB\nPASS 0.10 a/p TestC\nPASS 0.00 a/p TestD\n\n",
		"a failure":   "PASS 0.25 a/p TestA\nFAIL 0.00 a/p TestB\nPASS 0.10 a/p TestC\nPASS 0.00 a/p TestD\n",
	} {
		f := filepath.Join(t.TempDir(), "ran")
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, errs, status := on(list, "-shard", "1/1", "-ran", f); status != 0 || !strings.Contains(out, "ran the 4 tests it was given and no other") {
			t.Errorf("%s: status %d, %q %q", name, status, out, errs)
		}
	}
}

// reviewR2Matrix is a workflow with the given lines as its matrix.
func reviewR2Matrix(lines ...string) string {
	return "jobs:\n  linux:\n    strategy:\n      fail-fast: false\n      matrix:\n" + strings.Join(lines, "\n") +
		"\n    steps:\n      - env:\n          GFX_TEST_SHARD: ${{ matrix.shard }}\n          GFX_TEST_SHARD_MATRIX: .github/workflows/check.yml\n        run: scripts/check.sh\n"
}

// The matrix reader is a scan of lines, not a YAML parser. What matters is
// the direction it errs in: a workflow whose matrix runs less than rest/n
// and 1/n to n/n is never called whole. A whole matrix written in a way
// the scan does not read is refused (a red run that says why), which is
// the safe side; those forms are listed here so that the next person who
// reformats the workflow knows.
func TestReviewCI342R2MatrixReader(t *testing.T) {
	list := "TestA\nTestB\nTestC\nok  \tp\t0.1s\n"
	check := func(yml string) (int, string) {
		f := filepath.Join(t.TempDir(), "check.yml")
		if err := os.WriteFile(f, []byte(yml), 0o644); err != nil {
			t.Fatal(err)
		}
		out, errs, status := on(list, "-check", "2", "-matrix", f)
		return status, out + errs
	}
	whole := []string{
		"        include:", "          - { part: rest, shard: rest/2, minutes: 35 }", "          - { part: a, shard: 1/2, minutes: 50 }", "          - { part: b, shard: 2/2, minutes: 50 }",
	}
	// Whole, and read as whole.
	for name, yml := range map[string]string{
		"flow entries, a line each": reviewR2Matrix(whole...),
		"CRLF":                      strings.ReplaceAll(reviewR2Matrix(whole...), "\n", "\r\n"),
		"double quotes":             reviewR2Matrix("        include:", `          - { part: rest, shard: "rest/2" }`, `          - { part: a, shard: "1/2" }`, `          - { part: b, shard: "2/2" }`),
		"single quotes":             reviewR2Matrix("        include:", `          - { part: rest, shard: 'rest/2' }`, `          - { part: a, shard: '1/2' }`, `          - { part: b, shard: '2/2' }`),
		"no space in the braces":    reviewR2Matrix("        include:", `          - {shard: rest/2, part: rest}`, `          - {part: a,shard: 1/2}`, `          - {part: b, shard: 2/2}`),
		"entries over several lines": reviewR2Matrix("        include:", "          - part: rest", "            shard: rest/2", "          - shard: 1/2", "            part: a",
			"          - part: b", "            shard:   2/2   # the last"),
		"a comment at a line's end":              reviewR2Matrix(whole[0], whole[1]+" # everything else", whole[2], whole[3]+"# six of them once"),
		"a comment that names a shard":           reviewR2Matrix(whole[0], "          # - { part: c, shard: 3/3 }", whole[1], whole[2], "#shard: 9/9", whole[3]),
		"a tab after the colon":                  reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, shard:\t2/2 }"),
		"the value used under a key named shard": reviewR2Matrix(whole...) + "        with:\n          shard: ${{ matrix.shard }}\n",
		"an exclude that names no shard":         reviewR2Matrix(whole[0], whole[1], whole[2], whole[3], "        exclude:", "          - part: none"),
	} {
		if status, out := check(yml); status != 0 {
			t.Errorf("%s: a whole matrix is refused (status %d): %s", name, status, out)
		}
	}
	// Not whole: GitHub runs less than the split (or other than it), and
	// the reader has to say so.
	for name, yml := range map[string]string{
		"a share missing":                        reviewR2Matrix(whole[0], whole[1], whole[2]),
		"the rest missing":                       reviewR2Matrix(whole[0], whole[2], whole[3]),
		"a share commented out":                  reviewR2Matrix(whole[0], whole[1], whole[2], "          # - { part: b, shard: 2/2 }"),
		"a share commented out, indented":        reviewR2Matrix(whole[0], whole[1], whole[2], "\t  #- { part: b, shard: 2/2 }"),
		"a share of another split":               reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, shard: 2/3 }"),
		"a share twice for another":              reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, shard: 1/2 }"),
		"a share with a typo":                    reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, shard: 2/2x }"),
		"a share that is quoted and wrong":       reviewR2Matrix(whole[0], whole[1], whole[2], `          - { part: b, shard: "2 /2" }`),
		"a share under another key":              reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, shards: 2/2 }"),
		"a share under a key that ends in shard": reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, test_shard: 2/2 }"),
		"a share in upper case":                  reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, SHARD: 2/2 }"),
		"an empty share":                         reviewR2Matrix(whole[0], whole[1], whole[2], "          - { part: b, shard: }"),
		"the matrix in an expression":            reviewR2Matrix("        include: ${{ fromJSON(needs.plan.outputs.matrix) }}"),
		"only the variable":                      "env:\n  GFX_TEST_SHARD: 1/2\n",
		"an empty file":                          "",
	} {
		if status, out := check(yml); status != 1 || !strings.Contains(out, "not one split in 2") {
			t.Errorf("%s: a matrix that is not whole: status %d: %s", name, status, out)
		}
	}
	// Whole in YAML, and not read by the scan: refused, which is the safe
	// side. Each is status 1 with the reason; none is status 0 by luck.
	for name, yml := range map[string]string{
		"all entries on one line":      reviewR2Matrix("        include: [{ part: rest, shard: rest/2 }, { part: a, shard: 1/2 }, { part: b, shard: 2/2 }]"),
		"a quoted key":                 reviewR2Matrix("        include:", `          - { part: rest, "shard": rest/2 }`, `          - { part: a, "shard": 1/2 }`, `          - { part: b, "shard": 2/2 }`),
		"the value on the next line":   reviewR2Matrix("        include:", "          - part: rest\n            shard:\n              rest/2", "          - { part: a, shard: 1/2 }", "          - { part: b, shard: 2/2 }"),
		"the shards as one dimension":  reviewR2Matrix("        shard: [rest/2, 1/2, 2/2]"),
		"the shards as a list":         reviewR2Matrix("        shard:", "          - rest/2", "          - 1/2", "          - 2/2"),
		"another job with a shard key": reviewR2Matrix(whole...) + "  windows:\n    strategy:\n      matrix:\n        include:\n          - { shard: 1/1 }\n",
		"an exclude that repeats one":  reviewR2Matrix(whole[0], whole[1], whole[2], whole[3], "        exclude:", "          - shard: 2/2"),
	} {
		status, out := check(yml)
		if status != 1 {
			t.Errorf("%s: status %d, want the refusal of what the scan cannot read: %s", name, status, out)
		}
	}
}

// What the matrix check cannot see, shown and not judged: the file's
// matrix is whole and a part of it does not run, or runs as another part.
// Each takes an edit that says what it does, so none is a finding above a
// nit; the test logs what the reader says and fails only if that changes.
func TestReviewCI342R2MatrixReaderLimits(t *testing.T) {
	list := "TestA\nTestB\nTestC\nok  \tp\t0.1s\n"
	whole := reviewR2Matrix("        include:", "          - { part: rest, shard: rest/2 }", "          - { part: a, shard: 1/2 }", "          - { part: b, shard: 2/2 }")
	for name, yml := range map[string]string{
		"a job-level if that skips a part":     strings.Replace(whole, "    steps:", "    if: matrix.shard != '2/2'\n    steps:", 1),
		"the variable not taken from the line": strings.Replace(whole, "${{ matrix.shard }}", "1/2", 1),
		"the last share in another job's matrix": strings.Replace(whole, "          - { part: b, shard: 2/2 }\n", "", 1) +
			"  windows:\n    strategy:\n      matrix:\n        include:\n          - { shard: 2/2 }\n",
		"a comment after the dash": strings.Replace(whole, "- { part: b, shard: 2/2 }", "- # { part: b, shard: 2/2 }", 1),
	} {
		f := filepath.Join(t.TempDir(), "check.yml")
		if err := os.WriteFile(f, []byte(yml), 0o644); err != nil {
			t.Fatal(err)
		}
		out, _, status := on(list, "-check", "2", "-matrix", f)
		t.Logf("%s: status %d: %s", name, status, strings.SplitN(out, "\n", 2)[0])
		if status != 0 {
			t.Errorf("%s: the reader now refuses it (status %d): take it out of the limits in the review note", name, status)
		}
	}
}

// The check is only made when the workflow hands its own file to
// check.sh and check.sh hands it on: neither has a test of its own, and
// with either line gone every job is green and unchecked, as before the
// fix. (TestMatrixIsOneSplit reads the same file, but it runs in the rest
// job alone, and not when the rest job's line is the one that is gone.)
func TestReviewCI342R2TheWorkflowHandsItsMatrixOn(t *testing.T) {
	yml, err := os.ReadFile("../../.github/workflows/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	sh, err := os.ReadFile("../../scripts/check.sh")
	if err != nil {
		t.Fatal(err)
	}
	var env []string
	for _, line := range strings.Split(string(yml), "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, "GFX_TEST_SHARD") {
			env = append(env, s)
		}
	}
	if got := strings.Join(env, " | "); got != "GFX_TEST_SHARD: ${{ matrix.shard }} | GFX_TEST_SHARD_MATRIX: .github/workflows/check.yml" {
		t.Errorf("the workflow's variables: %s", got)
	}
	if !strings.Contains(string(sh), `"$shardtool" -check "$SHARD_N" ${MATRIX:+-matrix "$MATRIX"} < "$shardlist"`) {
		t.Error("check.sh does not hand the matrix to testshard -check")
	}
	if !strings.Contains(string(sh), `MATRIX="${GFX_TEST_SHARD_MATRIX:-}"`) {
		t.Error("check.sh does not read GFX_TEST_SHARD_MATRIX")
	}
}

const reviewR2Hostile = `package p

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// Each of these prints something that reads as a line of go test's.
func TestEarlyOK(t *testing.T)   { fmt.Println("ok  \tinner/early\t0.1s") }
func TestQuotesOwn(t *testing.T) { t.Log("I expect --- FAIL: TestQuotesOwn (9.00s)") }
func TestPrintsOK(t *testing.T)  { fmt.Println("ok  \tinner/pkg\t0.1s") }
func TestParA(t *testing.T) {
	t.Parallel()
	time.Sleep(20 * time.Millisecond)
	t.Log("a logs")
}
func TestParB(t *testing.T) {
	t.Parallel()
	t.Run("sub", func(t *testing.T) { t.Parallel(); t.Log("--- FAIL: TestParB (0.00s)") })
}
func TestParC(t *testing.T) { t.Parallel(); fmt.Print("  ") }
func TestSubPrints(t *testing.T) {
	t.Run("s1", func(t *testing.T) { fmt.Print("  in the sub") })
	t.Run("s2", func(t *testing.T) { t.Log("--- PASS: TestSubPrints/s2 (0.00s)") })
}
func TestFails(t *testing.T) {
	t.Log("before it fails")
	if os.Getenv("RV_FAIL") != "" {
		t.Fatal("the real failure")
	}
}
func TestLast(t *testing.T) { fmt.Println("ok  \tinner/again\t0.1s") }
`

var reviewR2HostileNames = []string{"TestEarlyOK", "TestQuotesOwn", "TestPrintsOK", "TestParA", "TestParB", "TestParC", "TestSubPrints", "TestFails", "TestLast"}

// The fix round reads go test -v's text with two new rules of thumb (a
// verdict after an indented print; an "ok" line that a test printed). With
// the real go command, on a package whose tests print lines that look like
// go test's, run in parallel and have subtests: when every test passes,
// every shard of 1, 2 and 3 is green and each test has one verdict in one
// shard; no subtest is in the verdicts.
func TestReviewCI342R2EndToEndHostilePackagePasses(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	t.Setenv("RV_FAIL", "")
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": reviewR2Hostile})
	for n := 1; n <= 3; n++ {
		ranBy, red, _ := reviewSplit(t, dir, report, n)
		for i, why := range red {
			t.Errorf("shard %d of %d did not pass: %s", i, n, why)
		}
		for _, name := range reviewR2HostileNames {
			if len(ranBy[name]) != 1 {
				t.Errorf("in %d: %s has a verdict in the shards %v, want in one", n, name, ranBy[name])
			}
		}
		if len(ranBy) != len(reviewR2HostileNames) {
			t.Errorf("in %d: %d names have a verdict, want %d: %v", n, len(ranBy), len(reviewR2HostileNames), ranBy)
		}
	}
}

// And when one of them fails: go test's status is the run's, the report's
// own status is a failure too, -quiet passes the failing test's lines on,
// the summary names the test with the line it printed, and no line a test
// printed makes the failing package one that passed.
func TestReviewCI342R2EndToEndHostilePackageFails(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	t.Setenv("RV_FAIL", "1")
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": reviewR2Hostile})
	_, output, goStatus := reviewGo(t, dir, "test", "-v", "-count=1", "./p")
	if goStatus != 1 {
		t.Fatalf("go test's status is %d, want 1\n%s", goStatus, output)
	}
	tmp := t.TempDir()
	cmd := exec.Command(report, "-name", "run", "-quiet", "-times", "-tests", filepath.Join(tmp, "ran"), "-summary", filepath.Join(tmp, "sum.md"), "-gostatus", "1")
	cmd.Stdin = strings.NewReader(output)
	var passedOn bytes.Buffer
	cmd.Stdout = &passedOn
	err := cmd.Run()
	if err == nil {
		t.Errorf("the report's status is 0 on a run that failed")
	}
	md, _ := os.ReadFile(filepath.Join(tmp, "sum.md"))
	ran, _ := os.ReadFile(filepath.Join(tmp, "ran"))
	for _, want := range []string{"--- FAIL: TestFails", "the real failure", "before it fails", "FAIL\texample.test/m/p"} {
		if !strings.Contains(passedOn.String(), want) {
			t.Errorf("-quiet did not pass on %q", want)
		}
	}
	for _, want := range []string{"**`example.test/m/p`**", "- `TestFails` (", "the real failure", "before it fails"} {
		if !strings.Contains(string(md), want) {
			t.Errorf("the summary has no %q", want)
		}
	}
	if !strings.Contains(string(ran), " TestFails\n") || !strings.Contains(string(ran), "FAIL ") || strings.Count(string(ran), "FAIL ") != 1 {
		t.Errorf("the verdicts:\n%s", ran)
	}
	if strings.Contains(string(md), "inner/again") || strings.Contains(string(md), "inner/pkg") {
		t.Errorf("a line that a test printed after a failure is a package in the summary:\n%s", md)
	}
	if t.Failed() {
		t.Logf("go test printed:\n%s\n-quiet passed on:\n%s\nthe summary:\n%s", output, passedOn.String(), md)
	}
	// Shown, not judged (the rule needs a failure read before the line):
	t.Logf("the summary's heading: %s", strings.SplitN(string(md), "\n", 2)[0])
	if strings.Contains(string(md), "inner/early") {
		t.Logf("inner/early, printed by a test before any failure, is counted as a package that passed")
	}
	for _, name := range reviewR2HostileNames {
		if n := strings.Count(string(ran), " "+name+"\n"); n != 1 {
			t.Errorf("%s has %d verdicts in the file, want 1:\n%s", name, n, ran)
		}
	}
	if strings.Contains(string(ran), "/") && strings.Contains(string(ran), "TestSubPrints/") {
		t.Errorf("a subtest is in the verdicts:\n%s", ran)
	}
}

const reviewR2Glue = `package p

import (
	"fmt"
	"testing"
	"time"
)

func TestPlain(t *testing.T) {}

// A test that ran a subtest and then prints, with white space first and
// no newline last: its verdict is on that line.
func TestSubsThenPrint(t *testing.T) {
	t.Run("s1", func(t *testing.T) {})
	fmt.Print("  progress 99%")
}

// Parallel tests: what one prints last, another's verdict follows.
func TestParA(t *testing.T) {
	t.Parallel()
	time.Sleep(30 * time.Millisecond)
	fmt.Print("\ttick")
	time.Sleep(60 * time.Millisecond)
}
func TestParB(t *testing.T) { t.Parallel(); time.Sleep(60 * time.Millisecond) }
`

// Minor 3 of round 1 again, with the real go command: a verdict on the
// line of a print that started with white space is now read when the
// last "===" line named the test, and go test -v does not print such a
// line before a verdict (only before a log line), so the line is still
// unread when the test's own subtest ran last, or when the print was
// another test's, in parallel. The shard is then red on tests that all
// ran and passed ("without a verdict"), and the subtest whose "===" line
// came last is read as a test of its own ("run and not given to it").
// Red, not green: this is the safe side, and it stays a minor finding.
func TestReviewCI342R2EndToEndPrintBeforeAnotherTestsVerdict(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": reviewR2Glue})
	ranBy, red, _ := reviewSplit(t, dir, report, 1)
	for i, why := range red {
		t.Errorf("shard %d of 1 did not pass, and every test ran and passed: %s", i, why)
	}
	for _, name := range []string{"TestPlain", "TestSubsThenPrint", "TestParA", "TestParB"} {
		if len(red) == 0 && len(ranBy[name]) != 1 {
			t.Errorf("%s has a verdict in the shards %v, want in one", name, ranBy[name])
		}
	}
}
