//go:build !js

package files

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// holds complains of all in a folder but these files with these contents.
func holds(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list {
		b, _ := os.ReadFile(filepath.Join(dir, d.Name()))
		if text, ok := want[d.Name()]; !ok || text != string(b) {
			t.Errorf("%s holds %.40q, want %.40q", d.Name(), b, text)
		}
	}
	if len(list) != len(want) {
		t.Errorf("%d files, want %d", len(list), len(want))
	}
}

// TestRewriteLastMoment: another program changes, deletes or makes the file
// after everything has been compared.
func TestRewriteLastMoment(t *testing.T) {
	defer func() { atSwap = func() {} }()
	old := Sum(sha256.Sum256([]byte("old")))
	for name, c := range map[string]struct {
		there bool
		do    func(path string) error
		want  string
		err   error
	}{
		"nothing": {true, func(string) error { return nil }, "new", nil},
		"written": {true, func(p string) error { return os.WriteFile(p, []byte("theirs"), 0o600) }, "theirs", ErrChanged},
		"replaced": {true, func(p string) error {
			if err := os.WriteFile(p+"x", []byte("theirs"), 0o600); err != nil {
				return err
			}
			return os.Rename(p+"x", p)
		}, "theirs", ErrChanged},
		"the same as mine": {true, func(p string) error { return os.WriteFile(p, []byte("new"), 0o600) }, "new", nil},
		"deleted":          {true, os.Remove, "new", nil},
		"made":             {false, func(p string) error { return os.WriteFile(p, []byte("theirs"), 0o600) }, "theirs", ErrChanged},
	} {
		dir := t.TempDir()
		path, was := filepath.Join(dir, "a.txt"), (*Sum)(nil)
		if c.there {
			put(t, path, "old")
			was = &old
		}
		once := false
		atSwap = func() {
			if !once {
				once = true
				if err := c.do(path); err != nil {
					t.Error(err)
				}
			}
		}
		if _, err := RewriteIf(path, []byte("new"), was); err != c.err {
			t.Errorf("%s: %v", name, err)
		}
		t.Log(name)
		holds(t, dir, map[string]string{"a.txt": c.want})
	}
}

// TestRewriteTwice: the other program writes again while its text is put
// back. Its latest stays.
func TestRewriteTwice(t *testing.T) {
	defer func() { atSwap, swap = func() {}, exchange }()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	put(t, path, "old")
	was := Sum(sha256.Sum256([]byte("old")))
	n := 0
	swap = func(from, to, aside string) error {
		if n++; n <= 3 {
			put(t, path, fmt.Sprintf("theirs %d", n))
		}
		err := exchange(from, to, aside)
		if errors.Is(err, errNoExchange) {
			t.Skip("files can't be exchanged here")
		}
		return err
	}
	if _, err := RewriteIf(path, []byte("new"), &was); err != ErrChanged {
		t.Error(err)
	}
	holds(t, dir, map[string]string{"a.txt": "theirs 3"})
}

// TestRewriteNoExchange: a drive that can't do it.
func TestRewriteNoExchange(t *testing.T) {
	defer func() { swap = exchange }()
	swap = func(string, string, string) error { return errNoExchange }
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	put(t, path, "old")
	was := Sum(sha256.Sum256([]byte("old")))
	if _, err := RewriteIf(path, []byte("new"), &was); err != nil {
		t.Error(err)
	}
	if _, err := RewriteIf(path, []byte("newer"), &was); err != ErrChanged {
		t.Error(err)
	}
	holds(t, dir, map[string]string{"a.txt": "new"})
}

// TestSweep: what a killed program left goes, and nothing else does.
func TestSweep(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	long := time.Now().Add(-time.Hour)
	sum := func(s string) Sum { return sha256.Sum256([]byte(s)) }
	keep := map[string]string{"a.txt": "new", "~notes.tmp": "x", "a.txt.123.tmp": "x", "~0123456789abcdef01.tmp": "x",
		"~0123456789abcdef01-0123456789ab-0123456789ab.tmp": "x"}
	for name, text := range keep {
		put(t, filepath.Join(dir, name), text)
	}
	add := func(at, text string, old, kept bool) {
		put(t, at, text)
		if kept {
			keep[filepath.Base(at)] = text
		}
		if old {
			if err := os.Chtimes(at, long, long); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range 2 {
		f, err := beside(path)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
		add(f.Name(), "half", i == 0, i == 1) // one of them is being written
	}
	other := filepath.Join(dir, "b.txt")
	add(asideName(path, sum("old"), sum("new")), "old", true, false)
	add(asideName(path, sum("old"), sum("new")), "new", true, false)
	add(asideName(path, sum("old"), sum("new")), "theirs", true, true) // nobody has seen this
	add(asideName(other, sum("old"), sum("new")), "old", true, true)   // b.txt is not there
	for name := range keep {
		if !strings.HasPrefix(name, "~") || strings.Contains(name, "0123456789") || name == "~notes.tmp" {
			if err := os.Chtimes(filepath.Join(dir, name), long, long); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := Rewrite(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	holds(t, dir, keep)
}

// TestRewriteLinks: a link to a link that leads nowhere is not replaced.
func TestRewriteLinks(t *testing.T) {
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "a"), filepath.Join(dir, "b"), filepath.Join(dir, "c")
	if err := os.Symlink("b", a); err != nil {
		t.Skip("no links here: ", err)
	}
	if err := os.Symlink("c", b); err != nil {
		t.Fatal(err)
	}
	if err := Rewrite(a, []byte("new")); err == nil {
		t.Error("no error")
	}
	if to, err := os.Readlink(b); to != "c" {
		t.Errorf("the second link: %q %v", to, err)
	}
	if err := Rewrite(b, []byte("new")); err != nil { // one link to nothing is a file to make
		t.Error(err)
	}
	if err := Rewrite(a, []byte("newer")); err != nil {
		t.Error(err)
	}
	if text, _ := os.ReadFile(c); string(text) != "newer" {
		t.Errorf("%q", text)
	}
}
