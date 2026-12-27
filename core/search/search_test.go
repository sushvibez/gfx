package search

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core/folder"
	"github.com/sushvibez/gfx/core/textbuf"
)

func tree(t testing.TB, dir string, texts map[string]string) {
	t.Helper()
	for n, text := range texts {
		p := filepath.Join(dir, filepath.FromSlash(n))
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o755), os.WriteFile(p, []byte(text), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

func holds(t *testing.T, dir, name, want string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
		t.Errorf("%s has %q (%v), want %q", name, b, err, want)
	}
}

func pattern(t testing.TB, q string, o Options) *Pattern {
	t.Helper()
	p, err := Compile(q, o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func run(t testing.TB, r Request) ([]File, Summary) {
	t.Helper()
	var out []File
	s, err := Run(context.Background(), r, func(f File) { out = append(out, f) })
	if err != nil {
		t.Fatal(err)
	}
	return out, s
}

// told is the results in short.
func told(list []File) string {
	var b strings.Builder
	for _, f := range list {
		fmt.Fprintf(&b, "%s:", f.Path)
		for _, m := range f.Matches {
			cut := [2]string{}
			if m.CutBefore {
				cut[0] = "~"
			}
			if m.CutAfter {
				cut[1] = "~"
			}
			fmt.Fprintf(&b, " %d,%d %s%s<%s>%s%s", m.Line, m.Column, cut[0], m.Text[:m.Mark[0]], m.Text[m.Mark[0]:m.Mark[1]], m.Text[m.Mark[1]:], cut[1])
			if m.New != "" {
				fmt.Fprintf(&b, "=%s", m.New)
			}
		}
		if f.More > 0 {
			fmt.Fprintf(&b, " +%d", f.More)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	long := strings.Repeat("é", 100)
	tree(t, dir, map[string]string{
		".git/a": "word", ".gitignore": "no*\n", "none": "word",
		"a.txt":    "one\r\n\tä Word, word\r\nswords",
		"b/bin":    "word\x00",
		"b/ansi":   "caf\xe9 word",
		"b/wide":   "\xff\xfew\x00o\x00r\x00d\x00\n\x00",
		"b/long":   long + "word" + long,
		"b/x":      "nothing",
		"c/broken": "\xff\xff word é é é",
	})
	r := Request{Root: dir, Pattern: pattern(t, "word", Options{})}
	got, s := run(t, r)
	want := "a.txt: 2,4 ä <Word>, word 2,10 ä Word, <word> 3,2 s<word>s\nb/ansi: 1,6 café <word>\n" +
		"b/long: 1,101 ~" + strings.Repeat("é", 30) + "<word>" + strings.Repeat("é", 78) + "~\nb/wide: 1,1 <word>\nc/broken: 1,4 \xff\xff <word> é é é\n"
	if told(got) != want {
		t.Errorf("%q\nwant %q", told(got), want)
	}
	if s.Files != 5 || s.Matches != 7 || s.Searched != 7 || s.Binary != 1 || s.Walk.Files != 8 || s.Limited {
		t.Errorf("%+v", s)
	}
	text := "caf\u00e9 word"
	if m := got[1].Matches[0]; text[m.From:m.To] != "word" {
		t.Errorf("%d..%d is not the place in the text", m.From, m.To)
	}

	r.Pattern = pattern(t, `(\w)ord$`, Options{Regexp: true, Case: true, Words: true})
	repl := `$1`
	r.Replace = &repl
	r.Files.Filter, _ = folder.ParseFilter("*.txt ansi")
	if got, _ := run(t, r); told(got) != "a.txt: 2,10 ä Word, <word>=w\nb/ansi: 1,6 café <word>=w\n" {
		t.Errorf("%q", told(got))
	}
	r.Current = func(p string) (string, bool) { return "sword word", filepath.Base(p) == "a.txt" }
	if got, _ := run(t, r); told(got[:1]) != "a.txt: 1,7 sword <word>=w\n" || !got[0].Open || got[1].Open {
		t.Errorf("open: %q", told(got))
	}
}

func TestLimits(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a": "x x x x", "b": "x", "c": strings.Repeat("x", 100), "d": "x x"})
	r := Request{Root: dir, Pattern: pattern(t, "x", Options{}), MaxPerFile: 3, MaxSize: 50}
	got, s := run(t, r)
	if len(got) != 3 || got[0].More != 1 || s.Large != 1 || !s.Limited || s.Matches != 6 {
		t.Errorf("%q %+v", told(got), s)
	}
	r.MaxPerFile, r.MaxMatches = 0, 6
	if got, s = run(t, r); s.Matches != 6 || !s.Limited || got[2].More != 1 {
		t.Errorf("%q %+v", told(got), s)
	}
	r.MaxMatches = 7
	if _, s = run(t, r); s.Matches != 7 || s.Limited {
		t.Errorf("all of them: %+v", s)
	}
}

// TestCancel: Run ends with its context, though a file takes for ever, and
// gives nothing afterwards.
func TestCancel(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a": "x", "b": "x", "c": "x"})
	block := make(chan struct{})
	defer close(block)
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	r := Request{Root: dir, Pattern: pattern(t, "x", Options{}), Current: func(p string) (string, bool) {
		if filepath.Base(p) == "b" {
			cancel()
			<-block
		}
		return "", false
	}}
	start := time.Now()
	_, err := Run(ctx, r, func(File) { n++ })
	if !errors.Is(err, context.Canceled) || n > 1 || time.Since(start) > 5*time.Second {
		t.Errorf("%v, %d files, after %v", err, n, time.Since(start))
	}
}

func TestApply(t *testing.T) {
	dir := t.TempDir()
	repl := "new"
	request := func() Request {
		return Request{Root: dir, Pattern: pattern(t, "old", Options{}), Replace: &repl}
	}
	tree(t, dir, map[string]string{"crlf": "\xef\xbb\xbfold\r\nOld \xffold\n", "ansi": "caf\xe9 old", "changed": "old", "gone": "old", "open": "", "skipped": "old", "some": "old old old",
		"wide": "\xff\xfeo\x00l\x00d\x00", "stop": "old"})
	r := request()
	mine := "old mine"
	r.Current = func(p string) (string, bool) { return mine, filepath.Base(p) == "open" }
	list, _ := run(t, r)
	for i := range list {
		for k := range list[i].Matches {
			if m := &list[i].Matches[k]; list[i].Path == "skipped" || list[i].Path == "some" && k == 1 {
				m.Skip = true
			}
		}
	}
	tree(t, dir, map[string]string{"changed": "old and more"})
	os.Remove(filepath.Join(dir, "gone"))
	os.Chmod(filepath.Join(dir, "stop"), 0o444)
	defer os.Chmod(filepath.Join(dir, "stop"), 0o644)
	out := Apply(context.Background(), r, list)
	if fmt.Sprint(out.Written) != "[{ansi 1} {crlf 3} {some 2} {wide 1}]" {
		t.Errorf("written: %v", out.Written)
	}
	holds(t, dir, "crlf", "\xef\xbb\xbfnew\r\nnew \xffnew\n")
	holds(t, dir, "ansi", "caf\xe9 new")
	holds(t, dir, "some", "new old new")
	holds(t, dir, "wide", "\xff\xfen\x00e\x00w\x00")
	holds(t, dir, "changed", "old and more")
	holds(t, dir, "skipped", "old")
	holds(t, dir, "open", "")
	if len(out.Failed) != 3 || !errors.Is(out.Failed[0].Err, ErrStale) || !errors.Is(out.Failed[1].Err, ErrStale) || !errors.Is(out.Failed[2].Err, fs.ErrPermission) {
		t.Errorf("failed: %v", out.Failed)
	}
	if len(out.Open) != 1 || !out.Open[0].Fits(mine) || out.Open[0].Fits("old mine!") {
		t.Fatalf("open: %+v", out.Open)
	}
	b := textbuf.New(mine)
	b.Edit(textbuf.Other, nil, nil, out.Open[0].Edits...)
	if b.Text().String() != "new mine" {
		t.Errorf("open: %q", b.Text().String())
	}

	// A letter that the file's encoding has not.
	repl = "日"
	r = request()
	r.Files.Filter, _ = folder.ParseFilter("ansi")
	r.Pattern = pattern(t, "new", Options{})
	list, _ = run(t, r)
	var letter *textbuf.LetterError
	if out := Apply(context.Background(), r, list); len(out.Failed) != 1 || !errors.As(out.Failed[0].Err, &letter) {
		t.Errorf("%+v", out)
	}
	holds(t, dir, "ansi", "caf\xe9 new")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if out := Apply(ctx, r, list); len(out.Failed) != 1 || !errors.Is(out.Failed[0].Err, context.Canceled) {
		t.Errorf("cancelled: %+v", out)
	}
}

// TestApplyLink: a folder that has become a link meanwhile is not written to.
func TestApplyLink(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"in/a/f": "old", "out/f": "old"})
	repl := "new"
	r := Request{Root: filepath.Join(dir, "in"), Pattern: pattern(t, "old", Options{}), Replace: &repl}
	list, _ := run(t, r)
	a, out := filepath.Join(dir, "in", "a"), filepath.Join(dir, "out")
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, a); err != nil {
		if e := exec.Command("cmd", "/c", "mklink", "/J", a, out).Run(); e != nil {
			t.Skip(err)
		}
	}
	if o := Apply(context.Background(), r, list); len(o.Failed) != 1 || !errors.Is(o.Failed[0].Err, ErrStale) {
		t.Errorf("%+v", o)
	}
	holds(t, dir, "out/f", "old")
}

// TestAgainstRegexp: all replaced is what the standard library gives.
func TestAgainstRegexp(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	dir := t.TempDir()
	for round := range 60 {
		text := ""
		for range r.IntN(40) {
			text += []string{"a", "B", "ab", "é", " ", "\n", "\r\n", "x_"}[r.IntN(8)]
		}
		tree(t, dir, map[string]string{"f": text})
		q := []string{"a", "ab", "b", "é", "a+b?", `(\w)b`, "^", "x*"}[round%8]
		repl := []string{"", "ab", "<$0>"}[r.IntN(3)]
		o := Options{Regexp: true}
		if regexp.QuoteMeta(q) == q {
			o.Regexp, repl = false, strings.ReplaceAll(repl, "$0", "")
		}
		req := Request{Root: dir, Pattern: pattern(t, q, o), Replace: &repl}
		list, _ := run(t, req)
		Apply(context.Background(), req, list)
		var want []string
		for _, line := range strings.SplitAfter(text, "\n") {
			s := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if !strings.HasSuffix(line, "\n") {
				s = line
			}
			want = append(want, regexp.MustCompile("(?i)"+q).ReplaceAllString(s, repl)+line[len(s):])
		}
		holds(t, dir, "f", strings.Join(want, ""))
	}
}

func TestCompile(t *testing.T) {
	if _, err := Compile("", Options{}); err != ErrEmpty {
		t.Error(err)
	}
	if _, err := Compile("a(", Options{Regexp: true}); err == nil || strings.Contains(err.Error(), "parsing") {
		t.Error(err)
	}
	var at []int
	pattern(t, "a", Options{Words: true}).Each("a ba a_ a", func(m []int) bool { at = append(at, m[0]); return true })
	if !slices.Equal(at, []int{0, 8}) {
		t.Errorf("words at %v", at)
	}
}

func BenchmarkRun(b *testing.B) {
	dir := b.TempDir()
	texts := map[string]string{}
	for i := range 500 {
		texts[fmt.Sprintf("%d/%d.go", i/25, i)] = strings.Repeat("func some(line int) error { return nil }\n", 250)
	}
	texts["0/0.go"] += "needle"
	tree(b, dir, texts)
	for _, o := range []Options{{}, {Regexp: true}} {
		b.Run(fmt.Sprint("regexp=", o.Regexp), func(b *testing.B) {
			b.SetBytes(500 * 250 * 41)
			for b.Loop() {
				run(b, Request{Root: dir, Pattern: pattern(b, "needle", o)})
			}
		})
	}
}
