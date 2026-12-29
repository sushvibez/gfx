//go:build linux || windows

package git

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestOld(t *testing.T) {
	r, git := place(t)
	first := git("rev-parse", "HEAD")
	r.put(t, "sub/näme [x].txt", "in sub\n")
	r.put(t, "a.txt", "two\n")
	git("add", ".")
	git("commit", "-qm", "Two of them")
	r.put(t, "a.txt", "three\n")

	old := func(r Repo, commit, path string) Old {
		t.Helper()
		o, err := r.Old(commit, path, 100)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := old(r, "HEAD", "a.txt"); string(o.Data) != "two\n" || o.Subject != "Two of them" || o.Hash == first || o.None {
		t.Errorf("the last: %+v", o)
	}
	if o := old(r, first, "a.txt"); string(o.Data) != "one\n" || o.Hash != first {
		t.Errorf("the first: %+v", o)
	}
	if o := old(r, first, "sub/näme [x].txt"); !o.None {
		t.Errorf("not there yet: %+v", o)
	}
	if o := old(r, "HEAD", "sub"); !o.None {
		t.Errorf("a folder: %+v", o)
	}
	sub := Repo{filepath.Join(r.Dir, "sub")}
	if o := old(sub, "HEAD", "näme [x].txt"); string(o.Data) != "in sub\n" {
		t.Errorf("from a folder: %+v", o)
	}
	if o := old(sub, "HEAD", filepath.Join("..", "a.txt")); string(o.Data) != "two\n" {
		t.Errorf("from beside it: %+v", o)
	}
	if o, err := r.Old("HEAD", "a.txt", 3); err != nil || !o.Large || o.Data != nil || o.Size != 4 {
		t.Errorf("a large one: %+v, %v", o, err)
	}
	for _, bad := range []string{"nothing", "--all", ""} {
		if _, err := r.Old(bad, "a.txt", 100); bad != "" && err == nil {
			t.Errorf("%q is a commit", bad)
		}
	}
}

// TestOldRunsNothing: whatever a repository names for the file, none of it is
// started, also when the user has allowed it for other uses.
func TestOldRunsNothing(t *testing.T) {
	dir, marker, touch := trap(t)
	r := Repo{dir}
	for _, name := range []string{"filter.own.smudge", "filter.own.clean", "filter.own.process", "diff.own.textconv", "diff.own.command"} {
		asks(t, dir, "config", name, touch)
		o, err := r.Old("HEAD", "a.txt", 100)
		if x := new(ProgramsError); errors.As(err, &x) {
			Allow(dir, x.Programs)
			o, err = r.Old("HEAD", "a.txt", 100)
		}
		if ran(marker) {
			t.Fatalf("%s ran", name)
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if name[0] == 'f' && (o.Filter != "own" || o.Data != nil) {
			t.Errorf("%s: %+v", name, o)
		}
		if name[0] == 'd' && string(o.Data) != "two\n" {
			t.Errorf("%s: %+v", name, o)
		}
		asks(t, dir, "config", "--unset", name)
	}
	if o, err := r.Old("HEAD", "a.txt", 100); err != nil || string(o.Data) != "two\n" { // a filter that nobody has set
		t.Errorf("%+v, %v", o, err)
	}
}
