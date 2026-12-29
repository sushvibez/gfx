//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const aProgram = "MZ\x00\x01"

// TestOpenedAgain: a file that was away when it was opened shows when it is
// opened again, also where nothing gives notice of its return.
func TestOpenedAgain(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.exe": aProgram, "b.txt": "one"})
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.frame()
	for _, name := range []string{"a.exe", "b.txt"} {
		path := filepath.Join(dir, name)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		w.s.OpenFile(path)
		w.frame()
		f := w.document("file:" + name)
		if f.err == "" {
			t.Fatalf("%s: a file that is away has no message", name)
		}
		w.within(soonIsh, "the end of its row", func() bool { return !w.inTree(path) })
		write(t, dir, map[string]string{name: aProgram[:1] + "two"})
		w.s.OpenFile(path)
		w.frame()
		if f.err != "" {
			t.Errorf("%s is back, and its tab says %q", name, f.err)
		}
	}
	// Changed meanwhile, without a notice.
	write(t, dir, map[string]string{"b.txt": "three"})
	w.s.OpenFile(filepath.Join(dir, "b.txt"))
	w.frame()
	if got := w.document("file:b.txt").doc.String(); got != "three" {
		t.Errorf("opened again it shows %q", got)
	}
}

// TestOpenedWhileAway: a tab of a file that isn't there closes by itself, and
// shows the file if that comes back before.
func TestOpenedWhileAway(t *testing.T) {
	was := goneRest
	goneRest = 300 * time.Millisecond
	defer func() { goneRest = was }()
	dir := t.TempDir()
	write(t, dir, map[string]string{"x.txt": "x"})
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.frame()
	path := filepath.Join(dir, "a.exe")
	w.s.OpenFile(path)
	w.frame()
	write(t, dir, map[string]string{"a.exe": aProgram})
	w.within(soonIsh, "the file that is back", func() bool { return w.document("file:a.exe").err == "" })
	w.s.ClosePane("file:a.exe")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w.s.OpenFile(path)
	w.within(soonIsh, "the end of the tab", func() bool { return len(w.s.TabIDs()) == 0 })
	if !strings.Contains(w.s.message, "a.exe is gone") {
		t.Errorf("it says %q", w.s.message)
	}
}

// TestRowsMoveBetweenClicks: a double click opens the row that the first click
// was on, or none.
func TestRowsMoveBetweenClicks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c"})
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.frame()
	x, y := w.find("b.txt")
	w.click(x, y)
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	w.s.FilesChanged()
	w.frame()
	w.click(x, y)
	if tabs := w.s.TabIDs(); len(tabs) > 0 {
		t.Errorf("a double click on b.txt opens %v", tabs)
	}
	w.click(x, y) // now it is c.txt's
	w.click(x, y)
	if tabs := w.s.TabIDs(); !slices.Equal(tabs, []string{"file:c.txt"}) {
		t.Errorf("a double click opens %v", tabs)
	}
}

// TestProgramPage: a program is not started, and the page says so, with a way
// to it.
func TestProgramPage(t *testing.T) {
	shown := ""
	was := showOutside
	showOutside = func(p string) error { shown = p; return nil }
	defer func() { showOutside = was }()
	dir := t.TempDir()
	write(t, dir, map[string]string{"setup.exe": aProgram})
	path := filepath.Join(dir, "setup.exe")
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.s.OpenFile(path)
	w.frame()
	if !w.node("setup.exe is not started from here.") {
		t.Error("the page does not say that programs are not started")
	}
	w.press(showLabel())
	if shown != path {
		t.Errorf("%s shows %q", showLabel(), shown)
	}

	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		return
	}
	for _, theme := range []string{"dark", "light"} {
		o := withTools(Options{Project: dir, Theme: theme, Sync: true})
		o.Tools = append(o.Tools, FileTool())
		s := New(o)
		c, err := NewCapture(s, 1000, 420, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		s.OpenFile(path)
		for range 3 {
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Save(filepath.Join(out, "program-"+theme+".png")); err != nil {
			t.Fatal(err)
		}
		c.Close()
		s.Close()
	}
}
