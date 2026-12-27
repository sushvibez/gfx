// Command testshard splits the tests of one package over several runs,
// so that a package too slow for one job is tested by a few jobs side by
// side: each job runs one shard, and the shards together run every test
// once. scripts/check.sh uses it for render under GFX_TEST_SHARD (render
// takes 40 minutes and more on CI's software Vulkan).
//
// It reads what `go test -list '.*' ./pkg` prints, a name a line, on its
// standard input, and says which of those names are a shard's:
//
//	go test -list '.*' ./render | testshard -shard 2/4          # the -run pattern of shard 2 of 4
//	go test -list '.*' ./render | testshard -shard 2/4 -names   # its tests, a line each
//	go test -list '.*' ./render | testshard -check 4            # the 4 shards hold every test once
//	go test -list '.*' ./render | testshard -shard 2/4 -ran f   # the tests named in f are shard 2's, all of them
//	go test -list '.*' ./render | testshard -check 4 -matrix w  # and the workflow w runs rest/4 and 1/4 to 4/4, each once
//
// The list is read strictly: a line is a name, go test's own "ok" line for
// the package, or empty, and anything else stops the command. A test binary
// that prints with no newline before it lists its names puts the first
// name at the end of that print's line, where it is no name and would be
// in no shard with nothing to show for it.
//
// A test's shard is a function of its name and of the number of shards,
// and of nothing else (shardOf): adding or removing a test moves no other
// test, two jobs that list the package at the same commit agree without
// talking to each other, and the shards are a partition by construction.
// What -check adds is that the patterns say the same as the names: it
// matches every name against every shard's pattern, as go test will.
//
// Tests, examples and fuzz targets are what -run chooses among, and each
// has a shard (a fuzz target's seeds run as its subtests, in its shard).
// Benchmarks have none: go test does not run them without -bench, in one
// run or in several. Subtests stay with their test, since a pattern has no
// "/" and so says nothing about them.
//
// -ran is the check after a shard's run: f holds the verdicts the run
// printed, as internal/testreport -tests writes them (verdict, seconds,
// package, name), and they have to be the shard's tests, each once and no
// other. A test that skipped itself has a verdict and counts as run; one
// that the pattern failed to choose has none.
//
// -matrix goes with -check, and is what makes the jobs of one run one
// split: each job checks its own n and cannot see the others, so a
// workflow with a shard's line missing, or with lines of two different n,
// would be green in every job with tests that no job ran. The file is the
// workflow, and its lines that give a matrix entry a shard ("shard: 3/6")
// have to be rest/n and 1/n to n/n, each once, for the n of -check.
//
// Exit status: 0; 1 when a check fails (-check, -matrix, -ran); 2 when it
// cannot say (a malformed -shard or -check, a list with a line that is not
// a name, no test in the list, a shard with no test, a name listed twice,
// a file that cannot be read or is not what it has to be), with the reason
// on standard error. It never prints a pattern that chooses nothing.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func main() {
	shard := flag.String("shard", "", "i/n: shard i of n, counted from 1")
	names := flag.Bool("names", false, "with -shard: print the shard's tests, a line each, in place of the pattern")
	ran := flag.String("ran", "", "with -shard: a file of the verdicts a run printed (testreport -tests); check that they are the shard's tests")
	check := flag.String("check", "", "n: check that the n shards hold every listed test exactly once")
	matrix := flag.String("matrix", "", "with -check: a workflow file; check that the shards its matrix names are rest/n and 1/n to n/n, each once")
	flag.Parse()
	os.Exit(run(os.Stdin, os.Stdout, os.Stderr, *shard, *names, *ran, *check, *matrix, flag.Args()))
}

// maxShards bounds n. A package split over more jobs than this is a
// mistake in a workflow, not a plan.
const maxShards = 64

// run is the command.
func run(stdin io.Reader, stdout, stderr io.Writer, shard string, names bool, ran, check, matrix string, rest []string) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "testshard: "+format+"\n", a...)
		return 2
	}
	switch {
	case len(rest) > 0:
		return fail("unexpected argument %q", rest[0])
	case (shard == "") == (check == ""):
		return fail("one of -shard i/n and -check n")
	case check != "" && (names || ran != ""):
		return fail("-names and -ran go with -shard")
	case names && ran != "":
		return fail("one of -names and -ran")
	case matrix != "" && check == "":
		return fail("-matrix goes with -check")
	}
	i, n := 0, 0
	var err error
	if check != "" {
		if n, err = count(check); err != nil {
			return fail("-check %q: %v", check, err)
		}
	} else if i, n, err = parseShard(shard); err != nil {
		return fail("-shard %q: %v", shard, err)
	}
	list, err := readList(stdin)
	if err != nil {
		return fail("%v", err)
	}
	if len(list.tests) == 0 {
		return fail("the list has no test (%d lines read): it has to be the output of go test -list '.*' for one package", list.lines)
	}
	if check != "" {
		status := 0
		if matrix != "" {
			b, err := os.ReadFile(matrix)
			if err != nil {
				return fail("%v", err)
			}
			status = checkMatrix(stdout, matrix, string(b), n)
		}
		return max(status, checkAll(stdout, list, n, pattern))
	}
	mine := shardNames(list.tests, i, n)
	if len(mine) == 0 {
		return fail("shard %d of %d has none of the %d tests: fewer shards", i, n, len(list.tests))
	}
	switch {
	case ran != "":
		f, err := os.Open(ran)
		if err != nil {
			return fail("%v", err)
		}
		defer f.Close()
		return checkRan(stdout, f, mine, i, n)
	case names:
		for _, name := range mine {
			fmt.Fprintln(stdout, name)
		}
	default:
		fmt.Fprintln(stdout, pattern(mine))
	}
	return 0
}

// shardOf is the shard, from 0, of the test called name when its package
// is split over n: the 32-bit FNV-1a hash of the name, modulo n. A function
// of the name and n alone, the same on every machine and in every version
// of this command: changing it moves tests between the jobs of a run that
// is under way, so it is not to change without the workflow's shard count.
func shardOf(name string, n int) int {
	h := uint32(2166136261)
	for k := 0; k < len(name); k++ {
		h ^= uint32(name[k])
		h *= 16777619
	}
	return int(h % uint32(n))
}

// shardNames is the tests of shard i of n (i from 1), in the list's order.
func shardNames(tests []string, i, n int) []string {
	var mine []string
	for _, name := range tests {
		if shardOf(name, n) == i-1 {
			mine = append(mine, name)
		}
	}
	return mine
}

// pattern is the -run pattern that chooses names and nothing else: go test
// matches it against a test's whole name unanchored, hence the ^ and $,
// and reads a "/" as the start of a subtest's pattern, which no name has.
func pattern(names []string) string {
	quoted := make([]string, len(names))
	for k, name := range names {
		quoted[k] = regexp.QuoteMeta(name)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// count reads a number of shards.
func count(s string) (int, error) {
	n, err := number(s)
	if err != nil {
		return 0, err
	}
	if n < 1 || n > maxShards {
		return 0, fmt.Errorf("the number of shards is 1 to %d", maxShards)
	}
	return n, nil
}

// number reads digits and nothing else: no sign, no space, no leading 0
// (which a shell would read as octal).
func number(s string) (int, error) {
	if s == "" || len(s) > 4 || s[0] == '0' && s != "0" {
		return 0, fmt.Errorf("%q is not a number", s)
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("%q is not a number", s)
		}
	}
	return strconv.Atoi(s)
}

// parseShard reads "i/n": shard i of n, 1 <= i <= n.
func parseShard(s string) (i, n int, err error) {
	a, b, ok := strings.Cut(s, "/")
	if !ok {
		return 0, 0, fmt.Errorf("want i/n, as in 2/4")
	}
	if i, err = number(a); err != nil {
		return 0, 0, err
	}
	if n, err = count(b); err != nil {
		return 0, 0, err
	}
	if i < 1 || i > n {
		return 0, 0, fmt.Errorf("shard %d is not one of 1 to %d", i, n)
	}
	return i, n, nil
}

// listed is what go test -list printed.
type listed struct {
	tests      []string // tests, examples and fuzz targets: what -run chooses among
	benchmarks int      // listed too, and never run without -bench
	lines      int
}

// A listed name is an identifier that starts as go test wants a test's, an
// example's, a fuzz target's or a benchmark's to start: the word, and
// after it nothing or what is not a lower-case letter (isName).
var listName = regexp.MustCompile(`^(Test|Example|Fuzz|Benchmark)([\pL\pN_]*)$`)

// listOK is go test's own line for the package, after the names.
var listOK = regexp.MustCompile(`^ok  \t\S+\t`)

// isName reports whether line is a name as go test -list prints one. The
// rule for what follows the word is go test's own (Testing is no test),
// and it is kept here because it is what stands between a name and most
// prints that run into one: "TestsTestA" and "BenchmarkingTestA" are not
// names.
func isName(line string) bool {
	m := listName.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	r, _ := utf8.DecodeRuneInString(m[2])
	return m[2] == "" || !unicode.IsLower(r)
}

// readList reads the names, and nothing else is let by: a line is a name,
// go test's "ok" line, or empty. Any other line is an error that names it.
// It is what the test binary printed while it started, and when such a
// print has no newline at its end the first name stands at the end of its
// line ("wgpu: software adapterTestA"): skipped, as it once was, that test
// was in no shard, every shard ran what it was given, and every job was
// green. A print that ends in a newline cannot hide a name, and stops the
// run all the same, since the two cannot be told apart from here: the
// answer to either is that nothing prints to standard output before the
// names. (What is not caught: a print with no newline that is itself the
// start of a name, "Test_" before "TestA". The name read then is no
// test's, its shard runs nothing for it, and the shard's ran check fails.)
//
// A name listed twice is an error too: the verdicts are counted by name
// and a -run pattern chooses by name, so two tests of one name cannot be
// told apart. One package's list has a name twice when a test of that name
// is in the package and in its external test package (package p and
// package p_test in one directory: legal, and both run); two packages'
// lists run together can have one as well.
func readList(r io.Reader) (listed, error) {
	var l listed
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		l.lines++
		name := strings.TrimRight(sc.Text(), "\r")
		switch {
		case isName(name):
		case name == "", listOK.MatchString(name):
			continue
		default:
			return l, fmt.Errorf("line %d of the list is neither a name nor go test's ok line: %q. Something printed to standard output before the names were listed; if it printed with no newline, a name stands at the end of that line and would be in no shard. Nothing is run on a list that cannot be read for certain", l.lines, clip(name))
		}
		if seen[name] {
			return l, fmt.Errorf("%s is listed twice: a test of that name is in the package and in its external test package (or the list is of two packages). Tests are chosen and counted by name, so the two cannot be told apart: rename one", name)
		}
		seen[name] = true
		if strings.HasPrefix(name, "Benchmark") {
			l.benchmarks++
		} else {
			l.tests = append(l.tests, name)
		}
	}
	return l, sc.Err()
}

// clip is s short enough for a message.
func clip(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// matrixShard is a matrix entry's shard in a workflow: "shard: 3/6" on a
// line that is not a comment, in an entry written on one line or on
// several. A value with a "$" in it is not an entry's: it is where the
// workflow uses the matrix's value.
var matrixShard = regexp.MustCompile(`(?:^|[\s{,])shard:\s*([^\s,}#]+)`)

// matrixShards is the shards a workflow's matrix names, in its order.
func matrixShards(yml string) []string {
	var shards []string
	for _, line := range strings.Split(yml, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if m := matrixShard.FindStringSubmatch(line); m != nil && !strings.Contains(m[1], "$") {
			shards = append(shards, strings.Trim(m[1], `"'`))
		}
	}
	return shards
}

// matrixFaults is what keeps shards from being one whole split in n:
// rest/n once and 1/n to n/n once each, and nothing else.
func matrixFaults(shards []string, n int) []string {
	if len(shards) == 0 {
		return []string{"it names no shard (no line \"shard: i/n\" that is not a comment)"}
	}
	seen := map[string]int{}
	var order []string
	for _, s := range shards {
		if seen[s]++; seen[s] == 1 {
			order = append(order, s)
		}
	}
	var faults []string
	want := map[string]bool{}
	for _, s := range append([]string{fmt.Sprintf("rest/%d", n)}, shardsOf(n)...) {
		want[s] = true
		switch seen[s] {
		case 1:
		case 0:
			faults = append(faults, s+" is not there, so no job runs it")
		default:
			faults = append(faults, fmt.Sprintf("%s is there %d times, want once", s, seen[s]))
		}
	}
	for _, s := range order {
		if !want[s] {
			faults = append(faults, fmt.Sprintf("%s is not a part of a split in %d", s, n))
		}
	}
	return faults
}

// shardsOf is "1/n" to "n/n".
func shardsOf(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%d/%d", i+1, n)
	}
	return out
}

// checkMatrix is -matrix: the workflow in yml runs one split in n.
func checkMatrix(out io.Writer, path, yml string, n int) int {
	shards := matrixShards(yml)
	faults := matrixFaults(shards, n)
	if len(faults) == 0 {
		fmt.Fprintf(out, "testshard: the matrix of %s is one split in %d: rest/%d and 1/%d to %d/%d, each once\n", path, n, n, n, n, n)
		return 0
	}
	fmt.Fprintf(out, "testshard: the matrix of %s (%s) is not one split in %d, so a green run would not mean that every test ran:\n", path, strings.Join(shards, " "), n)
	for _, f := range faults {
		fmt.Fprintf(out, "  %s\n", f)
	}
	return 1
}

// checkAll is -check: every test of the list is among the names of
// exactly one shard and is chosen by exactly one shard's pattern, the
// same one, with each shard worked out as -shard works it out. pat is
// pattern, and a parameter so that the check can be shown one that is
// wrong.
func checkAll(out io.Writer, l listed, n int, pat func([]string) string) int {
	type shard struct {
		names map[string]bool
		re    *regexp.Regexp
	}
	shards := make([]shard, n)
	sizes := make([]string, n)
	bad := 0
	for i := 1; i <= n; i++ {
		mine := shardNames(l.tests, i, n)
		sizes[i-1] = strconv.Itoa(len(mine))
		s := shard{names: map[string]bool{}}
		for _, name := range mine {
			s.names[name] = true
		}
		if len(mine) == 0 {
			fmt.Fprintf(out, "testshard: shard %d of %d has no test\n", i, n)
			bad++
		} else if s.re, _ = regexp.Compile(pat(mine)); s.re == nil {
			fmt.Fprintf(out, "testshard: the pattern of shard %d of %d is not a regular expression\n", i, n)
			bad++
		}
		shards[i-1] = s
	}
	for _, name := range l.tests {
		var byName, byPattern []string
		for i, s := range shards {
			if s.names[name] {
				byName = append(byName, strconv.Itoa(i+1))
			}
			if s.re != nil && s.re.MatchString(name) {
				byPattern = append(byPattern, strconv.Itoa(i+1))
			}
		}
		if len(byName) != 1 || len(byPattern) != 1 || byName[0] != byPattern[0] {
			if bad++; bad <= 20 {
				fmt.Fprintf(out, "testshard: %s is in %d shards by name (%s) and %d by pattern (%s), and has to be in one\n",
					name, len(byName), strings.Join(byName, " "), len(byPattern), strings.Join(byPattern, " "))
			}
		}
	}
	if bad > 0 {
		fmt.Fprintf(out, "testshard: the %d shards are not a partition of the %d tests: %d faults\n", n, len(l.tests), bad)
		return 1
	}
	fmt.Fprintf(out, "testshard: %d tests in %d shards, each test in one: %s", len(l.tests), n, strings.Join(sizes, " + "))
	if l.benchmarks > 0 {
		fmt.Fprintf(out, " (and %d benchmarks in none: go test runs them only under -bench)", l.benchmarks)
	}
	fmt.Fprintln(out)
	return 0
}

// checkRan is -ran: the verdicts in r are those of the tests in mine, one
// each. A line of r is "VERDICT seconds package name".
func checkRan(out io.Writer, r io.Reader, mine []string, i, n int) int {
	want := map[string]bool{}
	for _, name := range mine {
		want[name] = true
	}
	got := map[string]int{}
	skipped := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for line := 1; sc.Scan(); line++ {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		// A line that is not a verdict's is not passed over: the file is the
		// report's, every line of it is four words, and one that is not says
		// the file is something else, or was cut.
		if len(f) != 4 || f[0] != "PASS" && f[0] != "FAIL" && f[0] != "SKIP" {
			fmt.Fprintf(out, "testshard: line %d of the verdicts is not \"VERDICT seconds package name\": %q\n", line, clip(sc.Text()))
			return 2
		}
		got[f[3]]++
		if f[0] == "SKIP" {
			skipped++
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintf(out, "testshard: %v\n", err)
		return 2
	}
	var missing, extra, twice []string
	for _, name := range mine {
		switch got[name] {
		case 0:
			missing = append(missing, name)
		case 1:
		default:
			twice = append(twice, name)
		}
	}
	for name := range got {
		if !want[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	if len(missing)+len(extra)+len(twice) == 0 {
		fmt.Fprintf(out, "testshard: shard %d of %d ran the %d tests it was given and no other (%d of them skipped themselves)\n", i, n, len(mine), skipped)
		return 0
	}
	fmt.Fprintf(out, "testshard: shard %d of %d did not run what it was given, %d tests:\n", i, n, len(mine))
	say := func(what string, names []string) {
		if len(names) == 0 {
			return
		}
		fmt.Fprintf(out, "  %d %s:", len(names), what)
		for k, name := range names {
			if k == 20 {
				fmt.Fprintf(out, " … and %d more", len(names)-k)
				break
			}
			fmt.Fprintf(out, " %s", name)
		}
		fmt.Fprintln(out)
	}
	say("given to it and without a verdict (not run, or the run stopped before them)", missing)
	if len(missing) > 0 {
		// The report reads a verdict that go test glued to a print with no
		// newline, at the start of a line or after white space. What it cannot
		// read is a verdict after a print that also hid the test's own "===" line.
		fmt.Fprintln(out, "  (a verdict is read from the line go test -v prints it on; if one of these tests did run, look in the log for what else is on that line)")
	}
	say("run and not given to it", extra)
	say("with more than one verdict", twice)
	return 1
}
