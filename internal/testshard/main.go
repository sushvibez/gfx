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
// Exit status: 0; 1 when a check fails (-check, -ran); 2 when it cannot
// say (a malformed -shard or -check, no test in the list, a shard with no
// test, a file that cannot be read), with the reason on standard error.
// It never prints a pattern that chooses nothing.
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
)

func main() {
	shard := flag.String("shard", "", "i/n: shard i of n, counted from 1")
	names := flag.Bool("names", false, "with -shard: print the shard's tests, a line each, in place of the pattern")
	ran := flag.String("ran", "", "with -shard: a file of the verdicts a run printed (testreport -tests); check that they are the shard's tests")
	check := flag.String("check", "", "n: check that the n shards hold every listed test exactly once")
	flag.Parse()
	os.Exit(run(os.Stdin, os.Stdout, os.Stderr, *shard, *names, *ran, *check, flag.Args()))
}

// maxShards bounds n. A package split over more jobs than this is a
// mistake in a workflow, not a plan.
const maxShards = 64

// run is the command.
func run(stdin io.Reader, stdout, stderr io.Writer, shard string, names bool, ran, check string, rest []string) int {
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
		return checkAll(stdout, list, n, pattern)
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
// example's, a fuzz target's or a benchmark's to start. Every other line
// is not a name: go test's own "ok" line for the package, and whatever the
// test binary printed while it started.
var listName = regexp.MustCompile(`^(Test|Example|Fuzz|Benchmark)[\pL\pN_]*$`)

// readList reads the names. A name listed twice is an error: one package
// has each name once, so the input is two packages' lists, whose tests
// one -run pattern cannot tell apart.
func readList(r io.Reader) (listed, error) {
	var l listed
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		l.lines++
		name := strings.TrimRight(sc.Text(), "\r")
		if !listName.MatchString(name) {
			continue
		}
		if seen[name] {
			return l, fmt.Errorf("%s is listed twice: the list has to be one package's", name)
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
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 4 {
			continue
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
	say("run and not given to it", extra)
	say("with more than one verdict", twice)
	return 1
}
