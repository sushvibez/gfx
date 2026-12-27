//go:build linux || windows

package workbench

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/search"
)

// Tests that show faults.

// TestNobodyCanDecide: an agent's change that leaves size and time as they
// were. Saving refuses, rightly, and then has to ask.
func TestNobodyCanDecide(t *testing.T) {
	w, f, path := editing(t, "a.txt", "one")
	w.typed("my ")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		w.key('s', 0, "c")
	}
	onDisk(t, path, "two")
	if !w.named("Keep mine") {
		t.Errorf("it says %q each time and offers no way on; unsaved: %v", w.s.message, f.doc.Dirty())
	}
}

// TestReplaceMoreThanAsked: the search still goes on when the user is asked,
// and finds more before the answer.
func TestReplaceMoreThanAsked(t *testing.T) {
	w, dir := searching(t, map[string]string{"a.txt": "old a", "b.txt": "old b"})
	w.key('H', 0, "cs")
	f := w.finder()
	w.typed("old")
	f.with.SetText("new")
	w.frame()
	w.key(0, app.KeyEnter, "")
	w.searched()
	// As it is while the search goes on: one file is listed, and the other
	// comes while the question is there.
	list := append([]search.File(nil), f.results.Files()...)
	if len(list) != 2 {
		t.Fatalf("%d files", len(list))
	}
	f.results.Clear()
	f.results.Add(list[0])
	ctx, stop := context.WithCancel(context.Background())
	f.stop, f.going = stop, true
	w.frame()
	if w.named("Replace 1") {
		t.Error("it can be replaced while the search goes on")
	}
	f.askReplace()
	if w.s.dialog != nil {
		t.Error("it asks while the search goes on")
	}
	f.going = false
	w.frame()
	w.press("Replace 1")
	if ctx.Err() == nil { // what the search posts
		f.results.Add(list[1])
	}
	w.frame()
	w.press("Replace")
	w.within(soonIsh, "the end", func() bool { return !f.writing })
	onDisk(t, filepath.Join(dir, list[0].Path), "new "+list[0].Path[:1])
	b, _ := os.ReadFile(filepath.Join(dir, list[1].Path))
	if string(b) != "old "+list[1].Path[:1] {
		t.Errorf("the question was about 1 place in 1 file, and %s was changed too: %q", list[1].Path, b)
	}
}
