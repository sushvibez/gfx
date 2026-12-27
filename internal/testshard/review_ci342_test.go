package main

// The reviewer's tests of board ticket #342 (render's tests as shards on
// CI). They ask one question of the chain go test -list, testshard, the
// -run pattern, go test, testreport -tests, testshard -ran: can every stage
// be green while a test of the package ran in no shard?
//
// TestReviewCI342EndToEnd drives the real go command on a scratch module in
// the test's temporary directory (it is skipped under -short, and where the
// go command cannot build there). The others are in process.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// A print with no newline at its end, made before go test -list prints the
// names (an init of the package or of one it imports, a TestMain before
// m.Run), is on one line with the first name. That line is not a name, so
// the test it ends with is in no shard, and no stage notices: -check
// counts one test fewer, every shard runs what it was given. A list that
// cannot be read for certain has to fail (check.sh: "nothing is run on a
// guess").
func TestReviewCI342GluedNameIsNotDropped(t *testing.T) {
	const list = "wgpu: software adapterTestA\nTestB\nTestC\nTestD\nok  \texample.test/p\t0.2s\n"
	out, errs, status := on(list, "-check", "2")
	if status == 0 && !strings.Contains(out, "4 tests") {
		t.Errorf("TestA, glued to a print with no newline, is in no shard and -check passes: %q %q", out, errs)
	}
	in := 0
	for i := 1; i <= 2; i++ {
		names, _, st := on(list, "-shard", fmt.Sprintf("%d/2", i), "-names")
		if st == 0 && strings.Contains("\n"+names, "\nTestA\n") {
			in++
		}
	}
	if status == 0 && in != 1 {
		t.Errorf("TestA is in %d of the 2 shards, and nothing failed", in)
	}
}

// The scratch package of the end-to-end test: names that start with one
// another, the shortest name go test takes, one that is not ASCII, a test
// with parallel subtests (one named like a test, one with a slash), a
// skip, parallel tests, prints with no newline to both streams, an example
// that runs and one that does not (no Output comment), a fuzz target with
// a seed, a benchmark, and a test of the external test package.
const reviewPkgTests = `package p

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestA(t *testing.T)   {}
func TestAB(t *testing.T)  {}
func TestABC(t *testing.T) { t.Log("quoting a run: --- PASS: TestGhost (9.00s)\n--- FAIL: TestGhost2 (9.00s)") }
func Test(t *testing.T)    {}

func TestÜber_1(t *testing.T) {}
func Test_under(t *testing.T)  {}

func TestSubs(t *testing.T) {
	for _, n := range []string{"x", "y/z", "TestA"} {
		t.Run(n, func(t *testing.T) { t.Parallel(); time.Sleep(10 * time.Millisecond) })
	}
}
func TestSkips(t *testing.T) { t.Skip("not here") }
func TestPar1(t *testing.T) {
	t.Parallel()
	fmt.Println("a line printed by par1")
	time.Sleep(20 * time.Millisecond)
}
func TestPar2(t *testing.T)   { t.Parallel(); t.Log("par2 logs"); time.Sleep(10 * time.Millisecond) }
func TestPar3(t *testing.T)   { t.Parallel() }
func TestGlue(t *testing.T)   { fmt.Print("progress 99%") }
func TestStderr(t *testing.T) { fmt.Fprint(os.Stderr, "to stderr, no newline") }

func Example_hello() {
	fmt.Println("hello")
	// Output: hello
}
func Example_silent() {}

func FuzzThing(f *testing.F) {
	f.Add("seed")
	f.Fuzz(func(t *testing.T, s string) {})
}

func BenchmarkX(b *testing.B) {
	for i := 0; i < b.N; i++ {
	}
}
`

const reviewPkgExternal = `package p_test

import "testing"

func TestExternal(t *testing.T) {}
`

// reviewPkgNames is what go test -list has to print for the scratch
// package, benchmark aside.
var reviewPkgNames = []string{"TestA", "TestAB", "TestABC", "Test", "TestÜber_1", "Test_under", "TestSubs", "TestSkips",
	"TestPar1", "TestPar2", "TestPar3", "TestGlue", "TestStderr", "TestExternal", "FuzzThing", "Example_hello"}

// reviewGo runs the go command in dir: its standard output alone, both
// streams as one (2>&1), and its exit status.
func reviewGo(t *testing.T, dir string, args ...string) (stdout, both string, status int) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	// Two writers that share a lock: os/exec copies each stream on its own
	// goroutine, and a bytes.Buffer given to it directly reads from the pipe
	// itself (ReadFrom), over what the other goroutine wrote meanwhile.
	var so, all bytes.Buffer
	var mu sync.Mutex
	cmd.Stdout = &tee{&mu, []*bytes.Buffer{&so, &all}}
	cmd.Stderr = &tee{&mu, []*bytes.Buffer{&all}}
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		status = ee.ExitCode()
	default:
		t.Skipf("the go command does not run here: %v", err)
	}
	return so.String(), all.String(), status
}

type tee struct {
	mu *sync.Mutex
	to []*bytes.Buffer
}

func (w *tee) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, b := range w.to {
		b.Write(p)
	}
	return len(p), nil
}

// reviewModule writes a scratch module with one package, p, and returns
// its directory.
func reviewModule(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.test/m\n\ngo 1.21\n")
	write("p/p.go", "package p\n")
	for name, text := range files {
		write("p/"+name, text)
	}
	return dir
}

// reviewSplit is what scripts/check.sh does under GFX_TEST_SHARD=i/n for
// i = 1 to n, on the package p of the module in dir: the list, the check,
// the pattern, the run under -v through testreport (-quiet -times -tests),
// the ran check. ranBy is, for each test with a verdict in a shard whose
// stages all passed, those shards; red is what stopped each shard that did
// not pass.
func reviewSplit(t *testing.T, dir, report string, n int) (ranBy map[string][]int, red map[int]string, list string) {
	t.Helper()
	ranBy, red = map[string][]int{}, map[int]string{}
	list, both, status := reviewGo(t, dir, "test", "-list", ".*", "./p")
	if status != 0 {
		for i := 1; i <= n; i++ {
			red[i] = "go test -list: " + both
		}
		return
	}
	if out, errs, st := on(list, "-check", strconv.Itoa(n)); st != 0 {
		for i := 1; i <= n; i++ {
			red[i] = "testshard -check: " + out + errs
		}
		return
	}
	for i := 1; i <= n; i++ {
		sh := fmt.Sprintf("%d/%d", i, n)
		pat, errs, st := on(list, "-shard", sh)
		if st != 0 {
			red[i] = "testshard -shard: " + errs
			continue
		}
		_, output, goStatus := reviewGo(t, dir, "test", "-v", "-count=1", "-run", strings.TrimSuffix(pat, "\n"), "./p")
		verdicts := filepath.Join(t.TempDir(), "ran")
		cmd := exec.Command(report, "-quiet", "-times", "-tests", verdicts)
		cmd.Stdin = strings.NewReader(output)
		var passedOn bytes.Buffer
		cmd.Stdout = &passedOn
		err := cmd.Run()
		if goStatus != 0 || err != nil {
			red[i] = fmt.Sprintf("the tests: go test's status %d, the report: %v\n%s", goStatus, err, output)
			continue
		}
		if out, _, st := on(list, "-shard", sh, "-ran", verdicts); st != 0 {
			red[i] = "testshard -ran: " + out + "go test printed:\n" + output
			continue
		}
		b, err := os.ReadFile(verdicts)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if f := strings.Fields(line); len(f) == 4 {
				ranBy[f[3]] = append(ranBy[f[3]], i)
			}
		}
	}
	return
}

// reviewReport builds internal/testreport for the end-to-end test.
func reviewReport(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "testreport.exe")
	if out, err := exec.Command("go", "build", "-o", exe, "../testreport").CombinedOutput(); err != nil {
		t.Skipf("internal/testreport does not build here: %v\n%s", err, out)
	}
	if err := exec.Command(exe).Run(); err != nil {
		t.Skipf("the built report does not run here: %v", err)
	}
	return exe
}

// The chain on a real package with the real go command: for 1, 2 and 3
// shards every stage of every shard passes, and each test, example and
// fuzz target has a verdict in exactly one shard; the benchmark and the
// example with no Output comment in none; subtests in none of their own.
func TestReviewCI342EndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command a dozen times")
	}
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": reviewPkgTests, "x_test.go": reviewPkgExternal})
	for _, n := range []int{1, 2, 3} {
		ranBy, red, list := reviewSplit(t, dir, report, n)
		if n == 1 {
			l, err := readList(strings.NewReader(list))
			if err != nil || strings.Join(l.tests, " ") != strings.Join(reviewPkgNames, " ") || l.benchmarks != 1 {
				t.Fatalf("go test -list printed %q, read as %q and %d benchmarks (%v); want %q and 1", list, l.tests, l.benchmarks, err, reviewPkgNames)
			}
		}
		for i, why := range red {
			t.Errorf("n=%d: shard %d did not pass: %s", n, i, why)
		}
		for _, name := range reviewPkgNames {
			if len(ranBy[name]) != 1 {
				t.Errorf("n=%d: %s has a verdict in shards %v, want one shard", n, name, ranBy[name])
			}
		}
		for name := range ranBy {
			if strings.Contains(name, "/") || strings.HasPrefix(name, "Benchmark") || name == "Example_silent" || strings.Contains(name, "Ghost") {
				t.Errorf("n=%d: %s has a verdict of its own", n, name)
			}
		}
		if len(ranBy) != len(reviewPkgNames) {
			t.Errorf("n=%d: %d names have verdicts, want %d", n, len(ranBy), len(reviewPkgNames))
		}
	}
}

// The same chain when something prints with no newline before the names
// are listed. Whatever the stages do, they must not all pass with a test
// that ran in no shard.
func TestReviewCI342EndToEndPrintBeforeTheList(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": reviewPkgTests, "x_test.go": reviewPkgExternal,
		"init_test.go": "package p\n\nimport \"fmt\"\n\nfunc init() { fmt.Print(\"wgpu: software adapter\") }\n"})
	ranBy, red, list := reviewSplit(t, dir, report, 2)
	t.Logf("go test -list printed:\n%s", list)
	if len(red) > 0 {
		t.Logf("a shard did not pass, which is an answer: %v", red)
		return
	}
	var never []string
	for _, name := range reviewPkgNames {
		if len(ranBy[name]) == 0 {
			never = append(never, name)
		}
	}
	if len(never) > 0 {
		t.Errorf("both shards passed every stage, and %v ran in neither: its name was glued to a print in the list", never)
	}
}

// A test whose last print has no newline and starts with a space: go test
// glues the verdict to it, the report does not read that line as a verdict,
// and the shard is said not to have run a test that ran and passed. (The
// safe direction: a red run where a green one was due.)
func TestReviewCI342EndToEndIndentedPrintBeforeAVerdict(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": "package p\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n)\n\n" +
		"func TestA(t *testing.T) {}\n\nfunc TestIndented(t *testing.T) { fmt.Print(\"  progress 99%\") }\n"})
	_, red, _ := reviewSplit(t, dir, report, 1)
	for _, why := range red {
		t.Errorf("every test ran and passed, and the shard did not pass: %s", why)
	}
}

// Two tests of one name, one in the package and one in its external test
// package, are legal Go. The list then has the name twice.
func TestReviewCI342EndToEndOneNameTwice(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go command")
	}
	report := reviewReport(t)
	dir := reviewModule(t, map[string]string{"a_test.go": "package p\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n\nfunc TestB(t *testing.T) {}\n",
		"x_test.go": "package p_test\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n"})
	ranBy, red, list := reviewSplit(t, dir, report, 1)
	t.Logf("go test -list printed %q; red: %v; ran: %v", list, red, ranBy)
	if len(red) == 0 && (len(ranBy["TestA"]) != 1 || len(ranBy["TestB"]) != 1) {
		t.Errorf("the shard passed, and the verdicts are %v", ranBy)
	}
	for _, why := range red {
		if !strings.Contains(why, "listed twice") {
			t.Errorf("stopped for another reason: %s", why)
		} else if strings.Contains(why, "one package's") {
			t.Logf("the reason given is that the list is two packages', which it is not: %s", strings.TrimSpace(why))
		}
	}
}

// reviewMatrixFaults reads the shard values of a workflow's matrix (lines
// that are not comments) and says what keeps them from being one whole
// split: rest/n once and 1/n to n/n once each, for one n.
func reviewMatrixFaults(yml string) (faults []string, shards []string) {
	re := regexp.MustCompile(`\bshard:\s*([^\s,}]+)`)
	for _, line := range strings.Split(yml, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if m := re.FindStringSubmatch(line); m != nil && !strings.Contains(m[1], "$") {
			shards = append(shards, m[1])
		}
	}
	if len(shards) == 0 {
		return []string{"no shard in the matrix"}, nil
	}
	ns := map[string]bool{}
	seen := map[string]int{}
	for _, s := range shards {
		_, n, ok := strings.Cut(s, "/")
		if !ok {
			faults = append(faults, s+" is not i/n")
			continue
		}
		ns[n] = true
		seen[s]++
	}
	if len(ns) != 1 {
		var all []string
		for n := range ns {
			all = append(all, n)
		}
		sort.Strings(all)
		return append(faults, "the lines do not agree on n: "+strings.Join(all, ", ")), shards
	}
	var n int
	for s := range ns {
		n, _ = strconv.Atoi(s)
	}
	want := []string{fmt.Sprintf("rest/%d", n)}
	for i := 1; i <= n; i++ {
		want = append(want, fmt.Sprintf("%d/%d", i, n))
	}
	for _, w := range want {
		if seen[w] != 1 {
			faults = append(faults, fmt.Sprintf("%s is there %d times, want once", w, seen[w]))
		}
		delete(seen, w)
	}
	for s := range seen {
		faults = append(faults, s+" is not a part of a split in "+strconv.Itoa(n))
	}
	sort.Strings(faults)
	return faults, shards
}

// Every job checks the split for its own n and cannot see the other jobs:
// a matrix with a line missing, or with lines that do not agree on n, runs
// green with tests that no job ran. Nothing in the tree reads the matrix,
// so this test does: the workflow's shard values are rest/n and 1/n to
// n/n, each once. It passes today; it is the guard the split has not got.
func TestReviewCI342WorkflowMatrixIsOneSplit(t *testing.T) {
	b, err := os.ReadFile("../../.github/workflows/check.yml")
	if err != nil {
		t.Fatal(err)
	}
	yml := string(b)
	faults, shards := reviewMatrixFaults(yml)
	if len(faults) > 0 {
		t.Errorf("the workflow's matrix %v is not one split: %s", shards, strings.Join(faults, "; "))
	}
	// What each job's own checks let through, on the real list of render's
	// tests: the matrix with its last line gone, and with one line of another n.
	names := renderList(t)
	list := strings.Join(names, "\n") + "\n"
	for what, edit := range map[string]func(string) string{
		"the last share's line removed": func(s string) string {
			return regexp.MustCompile(`(?m)^.*shard: 6/6.*\n`).ReplaceAllString(s, "")
		},
		"one line still of five": func(s string) string { return strings.Replace(s, "shard: 6/6", "shard: 5/5", 1) },
		"one share twice":        func(s string) string { return strings.Replace(s, "shard: 6/6", "shard: 5/6", 1) },
	} {
		broken := edit(yml)
		f, sh := reviewMatrixFaults(broken)
		if broken == yml || len(f) == 0 {
			t.Errorf("%s: the matrix %v is taken for whole", what, sh)
			continue
		}
		// Every job of that matrix passes its own check, and tests are left over.
		ran := map[string]bool{}
		for _, s := range sh {
			i, n, _ := strings.Cut(s, "/")
			if out, errs, st := on(list, "-check", n); st != 0 {
				t.Fatalf("%s: -check %s: %s%s", what, n, out, errs)
			}
			if i == "rest" {
				continue
			}
			mine, errs, st := on(list, "-shard", s, "-names")
			if st != 0 {
				t.Fatalf("%s: -shard %s: %s", what, s, errs)
			}
			for _, name := range strings.Fields(mine) {
				ran[name] = true
			}
		}
		left := 0
		for _, name := range names {
			if !strings.HasPrefix(name, "Benchmark") && !ran[name] {
				left++
			}
		}
		t.Logf("%s (%v): every job's own check passes, %d of render's tests run in no job; the faults a reader of the matrix finds: %s", what, sh, left, strings.Join(f, "; "))
	}
}
