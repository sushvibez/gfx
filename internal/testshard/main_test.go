package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// on is the command on a list: what it printed, what it said on standard
// error, and its exit status.
func on(list string, args ...string) (out, errs string, status int) {
	var shard, ran, check, matrix string
	names := false
	var rest []string
	for k := 0; k < len(args); k++ {
		switch args[k] {
		case "-shard":
			k++
			shard = args[k]
		case "-check":
			k++
			check = args[k]
		case "-ran":
			k++
			ran = args[k]
		case "-matrix":
			k++
			matrix = args[k]
		case "-names":
			names = true
		default:
			rest = append(rest, args[k])
		}
	}
	var o, e strings.Builder
	status = run(strings.NewReader(list), &o, &e, shard, names, ran, check, matrix, rest)
	return o.String(), e.String(), status
}

// renderList is the tests of ../../render as go test -list prints them,
// read from the source: every function at the top of a _test.go file
// whose name go test takes for a test, a benchmark, an example or a fuzz
// target. It is the list of every platform at once (a file behind a build
// tag is read too), so it holds whatever go test -list prints on any one
// of them; scripts/check.sh checks the list go test itself prints, in
// every run under GFX_TEST_SHARD.
func renderList(t *testing.T) (names []string) {
	t.Helper()
	files, err := filepath.Glob("../../render/*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("render's test files: %d, %v", len(files), err)
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	for _, file := range files {
		f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			for _, prefix := range []string{"Test", "Benchmark", "Example", "Fuzz"} {
				rest, ok := strings.CutPrefix(fn.Name.Name, prefix)
				if !ok {
					continue
				}
				// go test's rule: what follows the prefix does not start with a
				// lower-case letter (TestMain is the package's own, and not a test).
				if r, _ := utf8.DecodeRuneInString(rest); rest != "" && unicode.IsLower(r) || fn.Name.Name == "TestMain" {
					continue
				}
				if !seen[fn.Name.Name] {
					seen[fn.Name.Name] = true
					names = append(names, fn.Name.Name)
				}
			}
		}
	}
	return names
}

// The hash is FNV-1a of the name, and stays it: these are the function's
// published test values, and the standard library's own answer for every
// test of render.
func TestShardOfIsFNV1a(t *testing.T) {
	for name, want := range map[string]uint32{"": 0x811c9dc5, "a": 0xe40c292c, "foobar": 0xbf9cf968} {
		for _, n := range []int{1, 2, 4, 5, 6, 64} {
			if got := shardOf(name, n); got != int(want%uint32(n)) {
				t.Errorf("shardOf(%q, %d) = %d, want %d", name, n, got, want%uint32(n))
			}
		}
	}
	for _, name := range renderList(t) {
		h := fnv.New32a()
		h.Write([]byte(name))
		for _, n := range []int{3, 4, 7} {
			if got, want := shardOf(name, n), int(h.Sum32()%uint32(n)); got != want {
				t.Fatalf("shardOf(%q, %d) = %d, want %d", name, n, got, want)
			}
		}
	}
}

// For the real list of render's tests and every number of shards a
// workflow could ask for, each test is in exactly one shard: by name, and
// by what the shards' -run patterns choose, which is what go test goes
// by. The command's own -check says the same, and -names and the pattern
// agree with shardNames.
func TestRenderListIsPartitioned(t *testing.T) {
	names := renderList(t)
	var tests []string
	benchmarks := 0
	for _, name := range names {
		if strings.HasPrefix(name, "Benchmark") {
			benchmarks++
		} else {
			tests = append(tests, name)
		}
	}
	if len(tests) < 600 || benchmarks < 30 {
		t.Fatalf("render has %d tests and %d benchmarks by its source; it had 683 and 34 on 2026-12-25", len(tests), benchmarks)
	}
	list := strings.Join(names, "\n") + "\nok  \tgithub.com/sushvibez/gfx/render\t0.412s\n"
	for _, n := range []int{1, 2, 3, 4, 5, 6, 8, 16} {
		in := map[string]int{}       // the shard a test is in by name
		chosen := map[string]int{}   // how many patterns choose it
		chosenBy := map[string]int{} // the last shard whose pattern chose it
		total := 0
		for i := 1; i <= n; i++ {
			sh := fmt.Sprintf("%d/%d", i, n)
			out, errs, status := on(list, "-shard", sh, "-names")
			if status != 0 {
				t.Fatalf("-shard %s -names: status %d: %s", sh, status, errs)
			}
			mine := strings.Fields(out)
			if len(mine) == 0 {
				t.Fatalf("shard %s is empty", sh)
			}
			total += len(mine)
			for _, name := range mine {
				if was, dup := in[name]; dup {
					t.Errorf("n=%d: %s is in shards %d and %d", n, name, was, i)
				}
				in[name] = i
			}
			pat, errs, status := on(list, "-shard", sh)
			if status != 0 || strings.Count(pat, "\n") != 1 {
				t.Fatalf("-shard %s: status %d, %q: %s", sh, status, pat, errs)
			}
			pat = strings.TrimSuffix(pat, "\n")
			if strings.ContainsAny(pat, "/ \t") {
				t.Errorf("the pattern of shard %s has a slash or a space, which go test or a shell reads otherwise", sh)
			}
			re, err := regexp.Compile(pat)
			if err != nil {
				t.Fatalf("the pattern of shard %s: %v", sh, err)
			}
			// Every listed name is tried, the benchmarks too: a pattern must
			// not choose what is not its shard's.
			for _, name := range names {
				if re.MatchString(name) {
					chosen[name]++
					chosenBy[name] = i
				}
			}
		}
		if total != len(tests) || len(in) != len(tests) {
			t.Errorf("n=%d: the shards hold %d names, %d different, of %d tests", n, total, len(in), len(tests))
		}
		for _, name := range tests {
			if in[name] == 0 || chosen[name] != 1 || chosenBy[name] != in[name] {
				t.Errorf("n=%d: %s is in shard %d by name, and chosen by %d patterns (shard %d's)", n, name, in[name], chosen[name], chosenBy[name])
			}
		}
		for _, name := range names {
			if strings.HasPrefix(name, "Benchmark") && (in[name] != 0 || chosen[name] != 0) {
				t.Errorf("n=%d: the benchmark %s is in a shard", n, name)
			}
		}
		out, errs, status := on(list, "-check", fmt.Sprint(n))
		if status != 0 || !strings.Contains(out, fmt.Sprintf("%d tests in %d shards, each test in one: ", len(tests), n)) ||
			!strings.Contains(out, fmt.Sprintf("(and %d benchmarks in none", benchmarks)) {
			t.Errorf("-check %d: status %d, %q %q", n, status, out, errs)
		}
	}
}

// A test's shard depends on its name and the count alone: a test that is
// added or taken away moves no other, and the order of the list is of no
// account.
func TestAddingATestMovesNoOther(t *testing.T) {
	names := renderList(t)
	more := append([]string{"TestBrandNewA"}, names...)
	more = append(more, "TestBrandNewB", "ExampleBrandNew", "FuzzBrandNew")
	less := names[:len(names)/2]
	back := append([]string{}, names...)
	sort.Sort(sort.Reverse(sort.StringSlice(back)))
	for _, n := range []int{4, 5, 6} {
		for i := 1; i <= n; i++ {
			sh := fmt.Sprintf("%d/%d", i, n)
			base, _, _ := on(strings.Join(names, "\n"), "-shard", sh, "-names")
			want := map[string]bool{}
			for _, name := range strings.Fields(base) {
				want[name] = true
			}
			for what, other := range map[string][]string{"with four more": more, "with half": less, "backwards": back} {
				out, _, status := on(strings.Join(other, "\n"), "-shard", sh, "-names")
				if status != 0 {
					t.Fatalf("%s, shard %s: status %d", what, sh, status)
				}
				listed := map[string]bool{}
				for _, name := range other {
					listed[name] = true
				}
				got := map[string]bool{}
				for _, name := range strings.Fields(out) {
					got[name] = true
					if !want[name] && !strings.Contains(name, "BrandNew") {
						t.Errorf("%s: %s moved into shard %s", what, name, sh)
					}
				}
				for name := range want {
					if listed[name] && !got[name] {
						t.Errorf("%s: %s moved out of shard %s", what, name, sh)
					}
				}
			}
		}
	}
	// The new ones have a shard too, examples and fuzz targets like tests.
	for _, name := range []string{"TestBrandNewA", "TestBrandNewB", "ExampleBrandNew", "FuzzBrandNew"} {
		sh := fmt.Sprintf("%d/4", shardOf(name, 4)+1)
		if out, _, _ := on(strings.Join(more, "\n"), "-shard", sh, "-names"); !strings.Contains("\n"+out, "\n"+name+"\n") {
			t.Errorf("%s is not in shard %s", name, sh)
		}
	}
}

// What go test -list prints is names, then its own line for the package.
// Those are read, tests, examples and fuzz targets to share out and
// benchmarks to count, and nothing else is passed over: a line that is
// neither stops the command and is named, because a print with no newline
// before the names puts the first name at the end of its own line, where
// it once was skipped and the test was in no shard.
func TestReadList(t *testing.T) {
	l, err := readList(strings.NewReader("TestA\r\nTestÜber_1\nBenchmarkFrame\nExample\nExampleRenderer_Draw\nExample_hello\nFuzzParse\nTest_under\nTest9\nTest\n" +
		"ok  \tgithub.com/sushvibez/gfx/render\t0.412s\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(l.tests, " "); got != "TestA TestÜber_1 Example ExampleRenderer_Draw Example_hello FuzzParse Test_under Test9 Test" || l.benchmarks != 1 {
		t.Errorf("tests %q, %d benchmarks", got, l.benchmarks)
	}
	// Each of these, as a line of its own among names, is not let by. The
	// first group is prints that ran into a name; the second, lines that are
	// nobody's name: go test's rule for what follows the word is kept (a
	// lower-case letter there makes it no test), which is what catches a
	// print that is itself letters.
	for _, line := range []string{
		"wgpu: software adapterTestA", "loading...TestA", "TestsTestA", "BenchmarkingTestA", "ExamplesTestA", "FuzzyTestA", "doneok  \tpkg\t0.1s", "TestA TestB",
		"wgpu: using the software adapter", "Testing", "Testing the device", "Tests:", "Test-it", " TestIndented", "TestA ", "PASS", "FAIL", "FAIL\tpkg [build failed]", "ok", "?   \tpkg\t[no test files]",
	} {
		list := "TestB\n" + line + "\nTestC\nok  \tpkg\t0.1s\n"
		_, err := readList(strings.NewReader(list))
		if err == nil || !strings.Contains(err.Error(), "line 2 of the list is neither a name nor go test's ok line") || !strings.Contains(err.Error(), fmt.Sprintf("%q", line)) {
			t.Errorf("%q in the list: %v; want an error that names line 2 and quotes it", line, err)
		}
		// And the command: status 2, nothing printed, whatever was asked.
		for _, args := range [][]string{{"-check", "2"}, {"-shard", "1/2"}, {"-shard", "1/2", "-names"}} {
			if out, errs, status := on(list, args...); status != 2 || out != "" || !strings.Contains(errs, "neither a name") {
				t.Errorf("%q in the list, %v: status %d, printed %q, said %q", line, args, status, out, errs)
			}
		}
	}
	// A name twice is one package's list too (a test in the package and one
	// of the same name in its external test package), and the reason says so.
	_, err = readList(strings.NewReader("TestA\nTestB\nTestA\n"))
	if err == nil || !strings.Contains(err.Error(), "TestA is listed twice") || !strings.Contains(err.Error(), "external test package") || strings.Contains(err.Error(), "one package's") {
		t.Errorf("a name listed twice: %v", err)
	}
}

// The jobs of a run are one split only if the workflow's matrix says so,
// and each job sees its own line alone. -check n -matrix file reads the
// workflow: its shards have to be rest/n and 1/n to n/n, each once. The
// real workflow passes, with the n it has; each way of breaking it that
// leaves every job's own check green is refused, and says what is wrong.
func TestMatrixIsOneSplit(t *testing.T) {
	const workflow = "../../.github/workflows/check.yml"
	b, err := os.ReadFile(workflow)
	if err != nil {
		t.Fatal(err)
	}
	yml := string(b)
	shards := matrixShards(yml)
	if len(shards) < 3 || !strings.HasPrefix(shards[0], "rest/") {
		t.Fatalf("the workflow's shards: %q", shards)
	}
	n := strings.TrimPrefix(shards[0], "rest/")
	list := strings.Join(renderList(t), "\n") + "\n"
	out, errs, status := on(list, "-check", n, "-matrix", workflow)
	if status != 0 || !strings.Contains(out, "is one split in "+n+": rest/"+n+" and 1/"+n+" to "+n+"/"+n+", each once\n") || !strings.Contains(out, "each test in one") {
		t.Errorf("the real workflow: status %d, %q %q", status, out, errs)
	}
	last := n + "/" + n
	file := func(text string) string {
		p := filepath.Join(t.TempDir(), "check.yml")
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	lineOf := regexp.MustCompile(`(?m)^.*shard: ` + last + `.*\n`)
	cases := []struct {
		name, yml, n, want string
	}{
		{"the last share's line removed", lineOf.ReplaceAllString(yml, ""), n, last + " is not there, so no job runs it"},
		{"one line of another count", strings.Replace(yml, "shard: "+last, "shard: 5/5", 1), n, "5/5 is not a part of a split in " + n},
		{"one share twice", strings.Replace(yml, "shard: "+last, "shard: 1/"+n, 1), n, "1/" + n + " is there 2 times, want once"},
		{"no line for the rest", regexp.MustCompile(`(?m)^.*shard: rest/.*\n`).ReplaceAllString(yml, ""), n, "rest/" + n + " is not there"},
		{"a share's line commented out", lineOf.ReplaceAllStringFunc(yml, func(l string) string { return "# " + l }), n, last + " is not there"},
		{"a job of another count than the matrix", yml, "4", "rest/4 is not there"},
		{"an entry over several lines, one missing", "matrix:\n  include:\n    - part: rest\n      shard: rest/2\n    - part: a\n      shard: \"1/2\"\nenv:\n  GFX_TEST_SHARD: ${{ matrix.shard }}\n", "2", "2/2 is not there"},
		{"no matrix", "jobs:\n  linux:\n    env:\n      GFX_TEST_SHARD: ${{ matrix.shard }}\n", "2", "it names no shard"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.yml == yml && c.n == n {
				t.Fatal("the edit changed nothing")
			}
			out, errs, status := on(list, "-check", c.n, "-matrix", file(c.yml))
			if status != 1 || !strings.Contains(out, "is not one split in "+c.n) || !strings.Contains(out, c.want) {
				t.Errorf("status %d, %q %q; want status 1 and %q", status, out, errs, c.want)
			}
			// The partition of the list is checked and reported as before.
			if !strings.Contains(out, "each test in one") {
				t.Errorf("the list's own check is not in %q", out)
			}
		})
	}
	// An entry over several lines that is whole is read like one on a line.
	if out, _, status := on(list, "-check", "2", "-matrix", file("- part: rest\n  shard: rest/2\n- part: a\n  shard: '1/2'\n- {part: b, shard: 2/2}\n")); status != 0 {
		t.Errorf("a whole matrix written over several lines: status %d, %q", status, out)
	}
	// It goes with -check, and its file has to be there.
	if _, errs, status := on(list, "-shard", "1/2", "-matrix", workflow); status != 2 || !strings.Contains(errs, "-matrix goes with -check") {
		t.Errorf("-matrix with -shard: status %d, %q", status, errs)
	}
	if out, errs, status := on(list, "-check", "2", "-matrix", filepath.Join(t.TempDir(), "none.yml")); status != 2 || out != "" || !strings.Contains(errs, "none.yml") {
		t.Errorf("a workflow that is not there: status %d, %q %q", status, out, errs)
	}
}

// A pattern chooses its names and nothing else, as go test applies it: to
// the whole name, so a test whose name starts or ends with another's is
// not taken with it.
func TestPatternIsAnchored(t *testing.T) {
	pat := pattern([]string{"TestPost", "TestTAA"})
	if pat != "^(TestPost|TestTAA)$" {
		t.Errorf("pattern %q", pat)
	}
	re := regexp.MustCompile(pat)
	for name, want := range map[string]bool{"TestPost": true, "TestTAA": true, "TestPostTAA": false, "TestPostWarm": false, "XTestPost": false, "TestTA": false} {
		if re.MatchString(name) != want {
			t.Errorf("%q chooses %s: %v, want %v", pat, name, !want, want)
		}
	}
}

// -check goes by what the patterns choose, not by the names alone: shown
// patterns that are not anchored, or not regular expressions, it says
// which test more than one shard would run, and fails.
func TestCheckTriesThePatterns(t *testing.T) {
	// Six tests of which each name starts with the one before, so that an
	// unanchored pattern of any shard but the first one's chooses others'.
	l := listed{tests: []string{"TestA", "TestAB", "TestABC", "TestABCD", "TestABCDE", "TestABCDEF"}}
	var out strings.Builder
	if status := checkAll(&out, l, 2, pattern); status != 0 {
		t.Fatalf("the real patterns: status %d: %s", status, out.String())
	}
	out.Reset()
	loose := func(names []string) string { return "(" + strings.Join(names, "|") + ")" }
	if status := checkAll(&out, l, 2, loose); status != 1 || !strings.Contains(out.String(), "by pattern (1 2), and has to be in one") || !strings.Contains(out.String(), "are not a partition of the 6 tests") {
		t.Errorf("patterns that are not anchored: status %d: %s", status, out.String())
	}
	out.Reset()
	broken := func(names []string) string { return "^(" + strings.Join(names, "|") }
	if status := checkAll(&out, l, 2, broken); status != 1 || !strings.Contains(out.String(), "is not a regular expression") {
		t.Errorf("patterns that do not compile: status %d: %s", status, out.String())
	}
}

// Anything it cannot make sense of is status 2 with the reason on
// standard error and nothing on standard output: no pattern that a go
// test could run with, least of all one that chooses nothing.
func TestMalformedIsLoudAndPrintsNoPattern(t *testing.T) {
	const list = "TestA\nTestB\nTestC\nBenchmarkX\n"
	cases := []struct {
		name, list string
		args       []string
		reason     string
	}{
		{"no flag", list, nil, "one of -shard i/n and -check n"},
		{"both", list, []string{"-shard", "1/2", "-check", "2"}, "one of -shard i/n and -check n"},
		{"an argument", list, []string{"-shard", "1/2", "render"}, "unexpected argument"},
		{"-names with -check", list, []string{"-check", "2", "-names"}, "go with -shard"},
		{"-names with -ran", list, []string{"-shard", "1/2", "-names", "-ran", "x"}, "one of -names and -ran"},
		{"no slash", list, []string{"-shard", "2"}, "want i/n"},
		{"shard 0", list, []string{"-shard", "0/4"}, "not one of 1 to 4"},
		{"shard past the count", list, []string{"-shard", "5/4"}, "not one of 1 to 4"},
		{"no shards", list, []string{"-shard", "1/0"}, "1 to 64"},
		{"too many shards", list, []string{"-shard", "1/65"}, "1 to 64"},
		{"a sign", list, []string{"-shard", "-1/4"}, "not a number"},
		{"a plus", list, []string{"-shard", "+1/4"}, "not a number"},
		{"a space before", list, []string{"-shard", " 1/4"}, "not a number"},
		{"a space after", list, []string{"-shard", "1/4 "}, "not a number"},
		{"a leading zero", list, []string{"-shard", "01/4"}, "not a number"},
		{"a leading zero in the count", list, []string{"-shard", "1/04"}, "not a number"},
		{"a fraction", list, []string{"-shard", "1.0/4"}, "not a number"},
		{"words", list, []string{"-shard", "one/four"}, "not a number"},
		{"rest, which is check.sh's word", list, []string{"-shard", "rest/4"}, "not a number"},
		{"three parts", list, []string{"-shard", "1/4/2"}, "not a number"},
		{"empty parts", list, []string{"-shard", "/"}, "not a number"},
		{"a number too long", list, []string{"-shard", "1/99999999999999999999"}, "not a number"},
		{"-check 0", list, []string{"-check", "0"}, "1 to 64"},
		{"-check with a word", list, []string{"-check", "four"}, "not a number"},
		{"-check i/n", list, []string{"-check", "1/4"}, "not a number"},
		{"an empty list", "", []string{"-shard", "1/2"}, "the list has no test (0 lines read)"},
		{"a list that is go test's failure", "FAIL\tgithub.com/sushvibez/gfx/render [build failed]\nFAIL\n", []string{"-shard", "1/2"}, "line 1 of the list is neither a name nor go test's ok line"},
		{"a list with no name in it", "\nok  \tgithub.com/sushvibez/gfx/render\t0.012s\n", []string{"-shard", "1/2"}, "the list has no test (2 lines read)"},
		{"benchmarks alone", "BenchmarkA\nBenchmarkB\n", []string{"-check", "2"}, "the list has no test"},
		{"two packages' lists", "TestA\nTestB\nTestA\n", []string{"-shard", "1/2"}, "listed twice"},
		{"a -ran file that is not there", list, []string{"-shard", "1/1", "-ran", filepath.Join(t.TempDir(), "none")}, "none"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, errs, status := on(c.list, c.args...)
			if status != 2 || out != "" || !strings.HasPrefix(errs, "testshard: ") || !strings.Contains(errs, c.reason) {
				t.Errorf("status %d, printed %q, said %q; want status 2, nothing printed, and %q", status, out, errs, c.reason)
			}
		})
	}
	// A shard that would have no test: with three tests over 64 shards most
	// have none, and none of those prints a pattern. -check fails for it.
	empty := 0
	for i := 1; i <= 64; i++ {
		out, errs, status := on(list, "-shard", fmt.Sprintf("%d/64", i))
		switch {
		case status == 0 && strings.HasPrefix(out, "^(Test") && !strings.Contains(out, "()"):
		case status == 2 && out == "" && strings.Contains(errs, "has none of the 3 tests"):
			empty++
		default:
			t.Errorf("shard %d of 64: status %d, %q, %q", i, status, out, errs)
		}
	}
	if empty < 61 {
		t.Errorf("%d of 64 shards of three tests are empty", empty)
	}
	if out, _, status := on(list, "-check", "64"); status != 1 || !strings.Contains(out, "has no test") || !strings.Contains(out, "are not a partition") {
		t.Errorf("-check 64 on three tests: status %d, %q", status, out)
	}
}

// -ran holds a run to its shard: the verdicts testreport wrote are the
// shard's tests, each once and no other. A skip is a verdict.
func TestRan(t *testing.T) {
	const list = "TestA\nTestB\nTestC\nTestD\nTestE\nTestF\nBenchmarkX\n"
	mine, _, _ := on(list, "-shard", "1/2", "-names")
	names := strings.Fields(mine)
	other, _, _ := on(list, "-shard", "2/2", "-names")
	if len(names) < 2 || len(strings.Fields(other)) < 1 {
		t.Fatalf("the shards of the six: %q and %q", mine, other)
	}
	stranger := strings.Fields(other)[0]
	file := func(lines ...string) string {
		p := filepath.Join(t.TempDir(), "tests.txt")
		if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var all []string
	for k, name := range names {
		verdict := "PASS"
		if k == 0 {
			verdict = "SKIP"
		}
		all = append(all, verdict+" 0.25 github.com/sushvibez/gfx/render "+name)
	}
	out, _, status := on(list, "-shard", "1/2", "-ran", file(all...))
	if want := fmt.Sprintf("testshard: shard 1 of 2 ran the %d tests it was given and no other (1 of them skipped themselves)\n", len(names)); status != 0 || out != want {
		t.Errorf("what it was given: status %d, %q, want %q", status, out, want)
	}
	var others []string
	for _, name := range strings.Fields(other) {
		others = append(others, "FAIL 1.00 github.com/sushvibez/gfx/render "+name)
	}
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"one did not run", all[1:], "1 given to it and without a verdict (not run, or the run stopped before them): " + names[0] + "\n"},
		{"nothing ran", []string{""}, fmt.Sprintf("%d given to it and without a verdict", len(names))},
		{"another shard's test ran", append([]string{"PASS 0.10 github.com/sushvibez/gfx/render " + stranger}, all...), "1 run and not given to it: " + stranger + "\n"},
		{"a test ran twice", append([]string{all[1]}, all...), "1 with more than one verdict: " + names[1] + "\n"},
		{"the whole package ran", append(others, all...), fmt.Sprintf("%d run and not given to it: ", len(others))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, _, status := on(list, "-shard", "1/2", "-ran", file(c.lines...))
			if status != 1 || !strings.Contains(out, "shard 1 of 2 did not run what it was given") || !strings.Contains(out, c.want) {
				t.Errorf("status %d, %q; want status 1 and %q", status, out, c.want)
			}
		})
	}
	// The file is the report's, four words a line. A line that is not is
	// not passed over, whether a word more would have made the count come
	// out right (the first: every test of the shard, one of them with a word
	// too many) or wrong: the command cannot say, and says which line.
	for name, lines := range map[string][]string{
		"a word too many":     append([]string{all[0] + " again"}, all[1:]...),
		"a word too few":      append([]string{"PASS 0.25 " + names[0]}, all[1:]...),
		"a stranger's, long":  append([]string{"PASS 0.10 github.com/sushvibez/gfx/render " + stranger + " (cached)"}, all...),
		"not a verdict":       append([]string{"ok 0.25 github.com/sushvibez/gfx/render " + names[0]}, all[1:]...),
		"go test's own lines": append([]string{"--- PASS: " + names[0] + " (0.25s)"}, all[1:]...),
	} {
		out, _, status := on(list, "-shard", "1/2", "-ran", file(lines...))
		if status != 2 || !strings.Contains(out, "line 1 of the verdicts is not \"VERDICT seconds package name\"") || strings.Contains(out, "ran the") {
			t.Errorf("%s: status %d, %q; want status 2 and the line named", name, status, out)
		}
	}
	// What a shard that lacks a verdict is told: where to look if the test did run.
	if out, _, _ := on(list, "-shard", "1/2", "-ran", file(all[1:]...)); !strings.Contains(out, "look in the log for what else is on that line") {
		t.Errorf("a test without a verdict: %q", out)
	}
}
