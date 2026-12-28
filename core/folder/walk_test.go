package folder

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// tree makes files below a folder of the test's: "a/b" with something in it,
// "a/b=text" with that, and a folder with "a/".
func tree(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		n, text, ok := strings.Cut(n, "=")
		if !ok {
			text = "x"
		}
		p := filepath.Join(dir, filepath.FromSlash(n))
		var err error
		if strings.HasSuffix(n, "/") {
			err = os.MkdirAll(p, 0o755)
		} else if err = os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
			err = os.WriteFile(p, []byte(text), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func walked(t *testing.T, dir string, o Options) ([]string, Report) {
	t.Helper()
	var out []string
	r, err := Walk(context.Background(), dir, o, func(p string) bool { out = append(out, p); return true })
	if err != nil {
		t.Fatal(err)
	}
	return out, r
}

func TestGlob(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"a", "a", true}, {"a", "b", false}, {"a?c", "abc", true}, {"a?c", "a/c", false},
		{"*.go", "x.go", true}, {"*.go", ".go", true}, {"*.go", "x.got", false},
		{"a*c*e", "abcde", true}, {"a*c", "a/c", false}, {"a*", "a", true},
		{"**/b", "b", true}, {"**/b", "a/x/b", true}, {"**/b", "a/xb", false},
		{"a/**", "a/b/c", true}, {"a/**", "a", false}, {"a/**/b", "a/b", true}, {"a/**/b", "a/x/y/b", true}, {"a/**/b", "ab", false}, {"a/**/b", "a/xb", false},
		{"a**b", "axxb", true}, {"a**b", "a/b", false}, {"**", "a/b", true}, {"a/**/**/b", "a/b", true},
		{"[a-c]x", "bx", true}, {"[!a-c]x", "bx", false}, {"[^a-c]x", "dx", true}, {"[]a]", "]", true}, {"[a-]", "-", true}, {"[[:digit:]_]", "7", true},
		{"[!a]", "/", false}, {`\*`, "*", true}, {`\*`, "a", false}, {`[\]]`, "]", true}, {`a\\b`, `a\b`, true},
		{"?", "é", true}, {strings.Repeat("a*", 60) + "b", strings.Repeat("a", 3000), false},
	} {
		g, err := compile(c.pattern, false, false)
		if err != nil {
			t.Errorf("%s: %v", c.pattern, err)
		} else if g.match(c.path) != c.want {
			t.Errorf("%.40s fits %.40s: %v", c.pattern, c.path, !c.want)
		}
	}
	for _, bad := range []string{"[a", `a\`, "[[:no:]]", "["} {
		if _, err := compile(bad, false, false); err == nil {
			t.Errorf("%s is a pattern", bad)
		}
	}
}

func TestFilter(t *testing.T) {
	for _, c := range []struct{ filter, yes, no string }{
		{"", "a x/y.z", ""},
		{"*.go", "a.go x/B.GO", "a.md go"},
		{"*.go, *.md !*_test.go", "a.go b.md", "a_test.go c.c"},
		{"src/", "src/a a/src/b/c", "srcs/a a.src"},
		{"/src", "src/a", "a/src/b"},
		{"src/*.{c,h}", "src/a.c src/b.h", "src/x/a.c src/a.go"},
		{"!vendor", "a", "vendor/x a/vendor/b"},
		{`src\**\*.h`, "src/a.h src/x/y/a.h", "a.h"},
	} {
		f, err := ParseFilter(c.filter)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range strings.Fields(c.yes) {
			if !f.Match(p) {
				t.Errorf("%q leaves %s out", c.filter, p)
			}
		}
		for _, p := range strings.Fields(c.no) {
			if f.Match(p) {
				t.Errorf("%q has %s", c.filter, p)
			}
		}
	}
	for _, bad := range []string{"{a", "[a", "{a,{b}}", strings.Repeat("{a,b}", 12)} {
		if _, err := ParseFilter(bad); err == nil {
			t.Errorf("%s is a filter", bad)
		}
	}
}

func TestWalk(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, ".git/info/exclude=*.secret\n", ".git/HEAD", ".gitignore=*.log\n!keep.log\n/out/\ndeep/*.tmp\n", "a.go", "a.log", "keep.log", "x.secret",
		"out/a", "sub/out/a", "deep/a.tmp", "deep/x/a.tmp", "sub/.gitignore=!*.log\nkeep.log\n", "sub/b.log", "sub/keep.log",
		"other/.git/info/exclude=c\n", "other/c", "other/d.log", "empty/")
	got, r := walked(t, dir, Options{})
	want := []string{".gitignore", "a.go", "deep/x/a.tmp", "keep.log", "other/d.log", "sub/.gitignore", "sub/b.log", "sub/out/a"}
	if !slices.Equal(got, want) || r.Files != len(want) || r.Limited {
		t.Errorf("%q\nwant %q", got, want)
	}

	// From a folder in it, the rules above still hold.
	if got, _ := walked(t, filepath.Join(dir, "deep"), Options{}); !slices.Equal(got, []string{"x/a.tmp"}) {
		t.Errorf("from below: %q", got)
	}
	f, _ := ParseFilter("*.log !other")
	if got, _ := walked(t, dir, Options{Filter: f, Ignored: true}); !slices.Equal(got, []string{"a.log", "keep.log", "sub/b.log", "sub/keep.log"}) {
		t.Errorf("logs: %q", got)
	}
	if got, r := walked(t, dir, Options{Max: 2}); len(got) != 2 || !r.Limited {
		t.Errorf("at most two: %q %+v", got, r)
	}
	if _, r := walked(t, dir, Options{Max: len(want)}); r.Limited {
		t.Error("limited, and there are no more")
	}

	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	if _, err := Walk(ctx, dir, Options{}, func(string) bool { n++; cancel(); return true }); !errors.Is(err, context.Canceled) || n > 7 {
		t.Errorf("cancelled: %v after %d", err, n)
	}
	if _, err := Walk(context.Background(), filepath.Join(dir, "none"), Options{}, nil); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no folder: %v", err)
	}
}

// TestWorktree: the exclude file of a second work tree is the repository's.
func TestWorktree(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "main/.git/info/exclude=no\n", "main/.git/worktrees/two/commondir=../..\n", "two/no", "two/yes",
		"two/.git=gitdir: "+filepath.ToSlash(filepath.Join(dir, "main/.git/worktrees/two"))+"\n")
	if got, _ := walked(t, filepath.Join(dir, "two"), Options{}); !slices.Equal(got, []string{"yes"}) {
		t.Errorf("%q", got)
	}
}

func TestLinks(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "in/a", "out/secret")
	link := filepath.Join(dir, "in", "link")
	if err := os.Symlink(filepath.Join(dir, "out"), link); err != nil {
		// A junction needs no privilege.
		if e := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(dir, "out")).Run(); e != nil {
			t.Skip(err)
		}
	}
	if got, r := walked(t, filepath.Join(dir, "in"), Options{}); !slices.Equal(got, []string{"a"}) || r.Links != 1 {
		t.Errorf("%q, %+v", got, r)
	}
}

// looseStars finds the lines about which Git's versions differ: two stars
// with something else than a "/" before them, and no sign before that.
var looseStars = regexp.MustCompile(`(?m)^!?[^*?\[\\\n]*[^*?\[\\\n/!]\*\*`)

// TestLooseStars: they are one star, as in Git 2.53 and its documentation.
func TestLooseStars(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, "bar.txt", "b/f", "bx/f", "bx/y/x", "c")
	all := []string{"b/f", "bar.txt", "bx/f", "bx/y/x", "c"}
	for _, c := range []struct {
		rule string
		want []string
	}{
		{"/b**/*\n", []string{"bar.txt", "c"}},
		{"/b**/*\r\n", []string{"bar.txt", "c"}},
		{"b**/*\n", []string{"bar.txt", "c"}},
		{"/b**/x\n", all}, // and not bx/y/x
		{"/b**/f\n", []string{"bar.txt", "bx/y/x", "c"}},
		{"/b**\n", []string{"c"}},
	} {
		if !looseStars.MatchString(c.rule) {
			t.Errorf("%q would be asked of Git", c.rule)
		}
		tree(t, dir, ".gitignore="+c.rule)
		got, _ := walked(t, dir, Options{})
		got = slices.DeleteFunc(got, func(p string) bool { return p == ".gitignore" })
		if !slices.Equal(got, c.want) {
			t.Errorf("%q leaves %q, not %q", c.rule, got, c.want)
		}
	}
	for _, rule := range []string{"**/a\n", "!**/a\n", "/a/**\n", "a/**/b\n", "?**/a\n", "a*b\n"} {
		if looseStars.MatchString(rule) {
			t.Errorf("%q would not be asked of Git", rule)
		}
	}
}

// TestAgainstGit asks Git about random rules and files.
func TestAgainstGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	home := t.TempDir()
	git := func(in string, args ...string) (string, error) {
		c := exec.Command("git", args...)
		c.Dir, c.Stdin = dir, strings.NewReader(in)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+filepath.Join(home, "none"), "GIT_CONFIG_NOSYSTEM=1", "XDG_CONFIG_HOME="+home, "HOME="+home, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
		out, err := c.Output()
		return string(out), err
	}
	if _, err := git("", "init", "-q"); err != nil {
		t.Skip("git init: ", err)
	}
	dirs := []string{"", "a/", "b/", "a/b/", "a/b/c/", "b/a/", "foo/", "foo/a/"}
	names := []string{"a", "b", "foo", "bar.txt", "foo.txt", "x y", "a.b.c", "#h", "!n", "sp ", "é"}
	for _, d := range dirs {
		for _, n := range names {
			if os.PathSeparator == '\\' && strings.HasSuffix(n, " ") {
				continue // Windows has no such names
			}
			if !slices.Contains(dirs, d+n+"/") {
				tree(t, dir, d+n)
			}
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	bits := []string{"a", "b", "c", "foo", "*", "**", "?", "[ab]", "[!a]", ".txt", "bar", "*.b", "/", "/", "/", "/**/", "**/", "/*", `\#h`, `\!n`, `x\ y`, "é", "[[:alpha:]]", " ", `\ `, "é?"}
	file := func() string {
		var b strings.Builder
		for range 1 + r.IntN(6) {
			if r.IntN(3) == 0 {
				b.WriteString("!")
			}
			for range 1 + r.IntN(4) {
				b.WriteString(bits[r.IntN(len(bits))])
			}
			b.WriteString([]string{"\n", "\r\n", " \n", "/\n"}[r.IntN(4)])
		}
		var keep []string
		for line := range strings.Lines(b.String()) {
			if !looseStars.MatchString(line) {
				keep = append(keep, line)
			}
		}
		return strings.Join(keep, "")
	}
	rounds := 60
	if testing.Short() {
		rounds = 10
	}
	for range rounds {
		at := map[string]string{".git/info/exclude": file()}
		for _, d := range dirs {
			os.Remove(filepath.Join(dir, d, ".gitignore"))
			if r.IntN(3) == 0 {
				at[d+".gitignore"] = file()
			}
		}
		for n, text := range at {
			tree(t, dir, n+"="+text)
		}
		all, _ := walked(t, dir, Options{Ignored: true})
		// Git reports a file too when only its folder is ignored.
		out, err := git(strings.Join(all, "\x00")+"\x00", "check-ignore", "--stdin", "-z", "--no-index")
		if x := new(exec.ExitError); err != nil && (!errors.As(err, &x) || x.ExitCode() != 1) {
			t.Skip("git check-ignore: ", err)
		}
		var want []string
		no := strings.Split(out, "\x00")
		for _, p := range all {
			if !slices.Contains(no, p) {
				want = append(want, p)
			}
		}
		if got, _ := walked(t, dir, Options{}); !slices.Equal(got, want) {
			for n, text := range at {
				t.Logf("%s: %q", n, text)
			}
			for _, p := range all {
				if a, b := slices.Contains(got, p), slices.Contains(want, p); a != b {
					why, _ := git("", "check-ignore", "-v", "-n", "--no-index", p)
					t.Errorf("%s: here %v, by Git %v: %s", p, a, b, why)
				}
			}
			t.FailNow()
		}
	}
}

func FuzzGlob(f *testing.F) {
	f.Add("a/**/[!b]*", "a/x/y")
	f.Add(`**/*?\*[]-a]`, "é/*")
	f.Fuzz(func(t *testing.T, p, s string) {
		if g, err := compile(p, true, len(p)%2 == 0); err == nil {
			g.match(s)
		}
		parseRules(p)
		if f, err := ParseFilter(p); err == nil {
			f.Match(s)
		}
	})
}

func BenchmarkWalk(b *testing.B) {
	dir := b.TempDir()
	for i := range 2000 {
		p := filepath.Join(dir, fmt.Sprint(i/50))
		os.MkdirAll(p, 0o755)
		os.WriteFile(filepath.Join(p, fmt.Sprint(i, ".go")), nil, 0o644)
	}
	for b.Loop() {
		if _, err := Walk(context.Background(), dir, Options{}, func(string) bool { return true }); err != nil {
			b.Fatal(err)
		}
	}
}
