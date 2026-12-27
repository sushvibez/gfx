package folder

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core/watch"
)

// until waits for the list to be as a walk gives it.
func until(t *testing.T, l *List, dir string) {
	t.Helper()
	var got, want []string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if n, _, err := l.Files(); n != nil && err == nil {
			got = n.Paths()
			want, _ = walked(t, dir, l.o)
			slices.Sort(want)
			if slices.Equal(got, want) {
				return
			}
		}
	}
	t.Fatalf("the list is %q\nthe folder has %q", got, want)
}

func TestList(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, ".git/HEAD", ".gitignore=/out/\n*.log\n", "a", "b/c", "b/d/e", "out/x")
	l := NewList(dir, Options{}, nil)
	defer l.Close()
	until(t, l, dir)
	if err := l.Watch(); errors.Is(err, watch.ErrNone) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	step := func(name string, do func() error) {
		t.Helper()
		if err := do(); err != nil {
			t.Fatal(name, err)
		}
		time.Sleep(20 * time.Millisecond)
		until(t, l, dir)
	}
	at := func(s string) string { return filepath.Join(dir, filepath.FromSlash(s)) }
	step("a new file", func() error { tree(t, dir, "b/new"); return nil })
	step("deleted", func() error { return os.Remove(at("a")) })
	step("a folder renamed", func() error { return os.Rename(at("b"), at("z")) })
	step("new folders", func() error { tree(t, dir, "p/q/r/s", "p/q/t.log", "out/y"); return nil })
	step("other rules", func() error { tree(t, dir, "p/.gitignore=s\n"); return nil })
	step("a folder deleted", func() error { return os.RemoveAll(at("z")) })
	step("the case of a name", func() error { return os.Rename(at("p"), at("P")) })
}

// TestAgain: whatever has changed, the list is as a new walk.
func TestAgain(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, ".gitignore=no\n", "a/b/c", "a/no/x", "d")
	l := NewList(dir, Options{}, nil)
	defer l.Close()
	until(t, l, dir)
	r := rand.New(rand.NewPCG(9, 9))
	names := []string{"a", "b", "no", "a-", "a0", "c"}
	for range 60 {
		var c watch.Change
		told := map[string]bool{}
		for range 1 + r.IntN(4) {
			var parts []string
			for range 1 + r.IntN(3) {
				parts = append(parts, names[r.IntN(len(names))])
			}
			p := filepath.Join(append([]string{dir}, parts...)...)
			had := map[string]bool{}
			for q := p; q != dir; q = filepath.Dir(q) {
				_, err := os.Lstat(q)
				had[q] = err == nil
			}
			if r.IntN(2) == 0 {
				if os.RemoveAll(p) != nil || !had[p] {
					continue
				}
			} else if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, nil, 0o644) != nil {
				// A file is in the way; what was made of folders is told.
				p = filepath.Dir(p)
			}
			for q := p; q != dir; q = filepath.Dir(q) { // as a watcher does
				if _, err := os.Lstat(q); had[q] != (err == nil) {
					told[q] = true
				}
			}
		}
		for p := range told {
			c.Paths = append(c.Paths, p)
			c.Names = append(c.Names, filepath.Dir(p))
		}
		l.Update(c)
		until(t, l, dir)
	}
}

func TestFind(t *testing.T) {
	paths := []string{"README.md", "core/files/files.go", "core/folder/list.go", "ui/codeview/edit.go", "ui/codeview/view.go", "ui/codeview/view_test.go",
		"ui/CodeView.go", "ui/edit/undo.go", "ui/textedit.go", "docs/Größe.md", "x/cv.txt", "a b/c d.txt", "vendor/ui/ed.go"}
	slices.Sort(paths)
	n := NewNames(paths)
	for _, c := range []struct{ text, first string }{
		{"edit", "ui/codeview/edit.go"}, // the whole name, before textedit
		{"cv", "x/cv.txt"},
		{"CoVi", "ui/CodeView.go"},
		{"codeview", "ui/CodeView.go"},
		{"ui/ed", "vendor/ui/ed.go"},
		{"cv/ed", "ui/codeview/edit.go"},
		{"code vi", "ui/CodeView.go"},
		{"codeview view", "ui/codeview/view.go"},
		{"größe", "docs/Größe.md"},
		{"GRÖ", "docs/Größe.md"},
		{`folder\li`, "core/folder/list.go"},
		{"c d", "a b/c d.txt"},
		{"rdme", "README.md"},
	} {
		got, _ := n.Find(c.text, nil, 5)
		if len(got) == 0 || got[0].Path != c.first {
			t.Errorf("%q finds %v, want %s first", c.text, got, c.first)
		}
	}
	marked := func(f Found) string {
		s, at := "", 0
		for _, m := range f.Marks {
			s += f.Path[at:m[0]] + "<" + f.Path[m[0]:m[1]] + ">"
			at = m[1]
		}
		return s + f.Path[at:]
	}
	for text, want := range map[string]string{"covi": "ui/<Co>de<Vi>ew.go", "GRÖ": "docs/<Grö>ße.md", "ui/ed": "vendor/<ui/ed>.go", "undo ui": "<ui>/edit/<undo>.go"} {
		if got, _ := n.Find(text, nil, 1); marked(got[0]) != want {
			t.Errorf("%q marks %s, want %s", text, marked(got[0]), want)
		}
	}
	if got, total := n.Find("zzz", nil, 5); len(got) != 0 || total != 0 {
		t.Errorf("found %v", got)
	}
	recent := []string{"ui/codeview/view_test.go", "gone", "README.md"}
	got, total := n.Find("", recent, 3)
	if len(got) != 3 || got[0].Path != recent[0] || got[1].Path != "README.md" || total != len(paths) {
		t.Errorf("nothing typed: %v of %d", got, total)
	}
	if got, _ := n.Find("view.go", []string{"ui/codeview/view.go"}, 1); got[0].Path != "ui/codeview/view.go" {
		t.Errorf("lately used: %v", got)
	}
	for in, want := range map[string]string{"a.go:12": "a.go 12 0", "a.go:12:5": "a.go 12 5", "a.go:": "a.go 0 0", "a:b": "a:b 0 0", ":7": " 7 0", "x": "x 0 0", "a.go:12:": "a.go 12 0"} {
		text, l, c := ParseQuery(in)
		if s := fmt.Sprint(text, " ", l, " ", c); s != want {
			t.Errorf("%q is %q, want %q", in, s, want)
		}
	}
}

func FuzzFind(f *testing.F) {
	f.Add("ui/codeview/Größe.go", "cö/ g")
	f.Fuzz(func(t *testing.T, p, text string) {
		got, _ := NewNames([]string{p}).Find(text, nil, 1)
		for _, g := range got {
			last := 0
			for _, m := range g.Marks {
				if m[0] < last || m[1] <= m[0] || m[1] > len(p) {
					t.Fatalf("%q in %q: %v", text, p, g.Marks)
				}
				last = m[1]
			}
		}
	})
}

func BenchmarkFind(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 1))
	bits := []string{"core", "ui", "view", "code", "render", "test", "Panel", "Main", "layout", "index", "widget", "scene", "edit"}
	word := func(n int) string {
		s := ""
		for range n {
			s += bits[r.IntN(len(bits))]
		}
		return s
	}
	var paths []string
	for i := range 100_000 {
		paths = append(paths, fmt.Sprintf("%s/%s/%s/%s%d.go", word(1), word(1), word(1+r.IntN(2)), word(1+r.IntN(2)), i%50))
	}
	n := NewNames(paths)
	for _, q := range []string{"e", "ed", "edit", "coreview", "ui/ed", "scenewidgetedit", strings.Repeat("e", 48)} {
		b.Run(q[:min(len(q), 16)], func(b *testing.B) {
			for b.Loop() {
				n.Find(q, nil, 50)
			}
		})
	}
	b.Run("ready", func(b *testing.B) {
		for b.Loop() {
			NewNames(paths)
		}
	})
}
