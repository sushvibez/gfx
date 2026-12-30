//go:build linux || windows

package git

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSides(t *testing.T) {
	r, git := place(t)
	first := git("rev-parse", "HEAD")
	r.put(t, "sub/näme [x].txt", "in sub\n")
	r.put(t, "a.txt", "two\n")
	git("add", ".")
	git("commit", "-qm", "Two of them")
	second := git("rev-parse", "HEAD")
	r.put(t, "a.txt", "three\n")
	git("add", ".")
	r.put(t, "a.txt", "four\n")
	before := git("status", "--porcelain") + git("for-each-ref")

	// say is what the two sides have of a file, "-" for nothing.
	say := func(r Repo, s Spec, path string) string {
		t.Helper()
		old, new, err := r.Sides(s)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, side := range []Side{old, new} {
			o, err := side.Read(path, 100)
			switch {
			case err != nil:
				t.Fatal(err)
			case o.None:
				out += "-\n"
			default:
				out += string(o.Data)
			}
		}
		return out
	}
	sub := Repo{filepath.Join(r.Dir, "sub")}
	name := "sub/näme [x].txt"
	for _, c := range []struct {
		r    Repo
		s    Spec
		path string
		want string
	}{
		{r, Spec{Which: Since, Hash: "HEAD"}, "a.txt", "two\nfour\n"},
		{r, Spec{Which: Since, Hash: first}, "a.txt", "one\nfour\n"},
		{r, Spec{Which: Staged}, "a.txt", "two\nthree\n"},
		{Repo{t.TempDir()}, Spec{Which: Staged, Dir: r.Dir}, "a.txt", "two\nthree\n"},
		{r, Spec{Which: Changed}, "a.txt", "three\nfour\n"},
		{r, Spec{Hash: second}, "a.txt", "one\ntwo\n"},
		{r, Spec{Hash: first}, "a.txt", "-\none\n"},
		{r, Spec{Hash: second}, name, "-\nin sub\n"},
		{r, Spec{Which: Staged}, name, "in sub\nin sub\n"},
		{sub, Spec{Which: Staged}, name, "in sub\nin sub\n"},
		{sub, Spec{Which: Since, Hash: "HEAD"}, name, "in sub\nin sub\n"},
		{sub, Spec{Which: Changed}, "a.txt", "three\nfour\n"},
		{r, Spec{Which: Changed}, "sub", "-\n-\n"},
		{r, Spec{Which: Changed}, "none.txt", "-\n-\n"},
	} {
		if got := say(c.r, c.s, c.path); got != c.want {
			t.Errorf("%+v of %s: %q, not %q", c.s, c.path, got, c.want)
		}
	}
	old, new, err := r.Sides(Spec{Which: Changed})
	if err != nil || old.Folder || !new.Folder {
		t.Errorf("the folder: %+v, %+v, %v", old, new, err)
	}
	for _, s := range []Side{old, new} {
		if o, err := s.Read("a.txt", 3); err != nil || !o.Large || o.Data != nil {
			t.Errorf("a large one: %+v, %v", o, err)
		}
	}
	if _, _, err := r.Sides(Spec{Which: Since, Hash: "nothing"}); err == nil {
		t.Error("a commit that is not there")
	}
	if _, _, err := (Repo{t.TempDir()}).Sides(Spec{Which: Since, Hash: "HEAD"}); !errors.Is(err, ErrNone) {
		t.Errorf("without a repository: %v", err)
	}
	if got := git("status", "--porcelain") + git("for-each-ref"); got != before {
		t.Errorf("it was changed: %s", got)
	}

	// Before the first commit.
	dir := t.TempDir()
	asks(t, dir, "init", "-q", "-b", "main")
	put(t, filepath.Join(dir, "a.txt"), "new\n")
	asks(t, dir, "add", ".")
	if got := say(Repo{dir}, Spec{Which: Staged}, "a.txt"); got != "-\nnew\n" {
		t.Errorf("before the first commit: %q", got)
	}
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if got := say(Repo{dir}, Spec{Which: Changed}, "a.txt"); got != "new\n-\n" {
		t.Errorf("a deleted file: %q", got)
	}
}

// TestSidesRunNothing: whatever a repository names for a file, none of it is
// started.
func TestSidesRunNothing(t *testing.T) {
	dir, marker, touch := trap(t)
	asks(t, dir, "config", "filter.own.smudge", touch)
	old, new, err := (Repo{dir}).Sides(Spec{Which: Changed})
	if err != nil {
		t.Fatal(err)
	}
	if o, err := old.Read("a.txt", 100); err != nil || o.Filter != "own" || o.Data != nil {
		t.Errorf("%+v, %v", o, err)
	}
	if o, err := new.Read("a.txt", 100); err != nil || string(o.Data) != "six\n" {
		t.Errorf("%+v, %v", o, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the filter has run")
	}
}
