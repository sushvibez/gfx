//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

func titles(p *palette) (out []string) {
	for _, h := range p.hits {
		out = append(out, h.title)
	}
	return out
}

func TestGoToFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"src/main.go": "package main\n\nfunc main() {}\n", "src/main_test.go": "package main\n",
		"docs/read me.md": "text", "out/main.exe": "x", ".gitignore": "out/\n"})
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.key('p', 0, "c")
	w.within(soonIsh, "the files", func() bool { return len(w.s.palette.hits) == 4 })
	w.typed("main")
	if got := titles(w.s.palette); len(got) != 2 || got[0] != "main.go" {
		t.Fatalf("found %v", got)
	}
	w.typed(".go:3:6")
	w.key(0, app.KeyEnter, "")
	f := w.document("file:src/main.go")
	if l, c := f.text.Caret(); l != 3 || c != 6 || w.s.palette != nil {
		t.Errorf("at %d:%d", l, c)
	}
	// The last one opened comes first, and what is typed goes to the field.
	w.s.OpenFile(filepath.Join(dir, "docs", "read me.md"))
	w.frame()
	w.key('p', 0, "c")
	w.within(soonIsh, "the files again", func() bool { return len(w.s.palette.hits) == 4 })
	if got := titles(w.s.palette); !slices.Equal(got[:2], []string{"read me.md", "main.go"}) {
		t.Errorf("listed %v", got)
	}
	w.typed("zzz")
	w.key(0, app.KeyEnter, "") // nothing to open
	w.key(0, app.KeyEscape, "")
	if w.s.palette != nil || w.document("file:docs/read me.md").doc.Dirty() {
		t.Error("typing went into the file")
	}
}

func searching(t *testing.T, files map[string]string) (*window, string) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, files)
	w := open(t, Options{Project: dir})
	w.register(FileTool(), SearchTool())
	return w, dir
}

func (w *window) finder() *finder { return w.s.panes[SearchID].pane.(*finder) }

func (w *window) searched() {
	w.t.Helper()
	w.within(soonIsh, "the search", func() bool { f := w.finder(); return !f.going && !f.writing })
}

func TestFindInFiles(t *testing.T) {
	w, dir := searching(t, map[string]string{"a.txt": "one two\nTWO\n", "b/b.txt": "two\n", "c.bin": "two\x00", "d.txt": "none"})
	// It finds what is typed and not saved.
	w.s.OpenFile(filepath.Join(dir, "d.txt"))
	w.frame()
	w.typed("two ")
	w.key('F', 0, "cs")
	w.typed("two")
	w.key(0, app.KeyEnter, "")
	w.searched()
	f := w.finder()
	if n, files := f.results.Count(); n != 4 || files != 3 || f.says != "4 found in 3 files" {
		t.Fatalf("%d in %d: %s", n, files, f.says)
	}
	w.press("Match case")
	w.searched()
	if n, _ := f.results.Count(); n != 3 {
		t.Errorf("by case: %d", n)
	}
	// Enter goes on to the list, and there opens the place.
	w.find("Find")
	f.query.RequestFocus()
	w.frame()
	w.key(0, app.KeyEnter, "")
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "")
	g := w.document("file:a.txt")
	if l, c := g.text.Caret(); w.s.focus != "file:a.txt" || l != 1 || c != 5 {
		t.Errorf("%s is at %d:%d", w.s.focus, l, c)
	}
	// What is selected is what is looked for.
	g.text.Select(0, 3)
	w.key('F', 0, "cs")
	if got := f.query.Text.Get(); got != "one" {
		t.Errorf("the field has %q", got)
	}
	// A pattern that is none says so.
	w.press("Regular expression")
	f.query.SetText("(")
	f.find()
	if f.says == "" || f.going {
		t.Error("a wrong pattern says nothing")
	}
}

func TestReplaceInFiles(t *testing.T) {
	w, dir := searching(t, map[string]string{"a.txt": "one two\r\ntwo\r\n", "b.txt": "two\n", "c.txt": "two c", "d.txt": "two d"})
	at := func(name string) string { return filepath.Join(dir, name) }
	w.s.OpenFile(at("c.txt")) // open, and nothing unsaved
	w.s.OpenFile(at("d.txt")) // with unsaved text
	w.frame()
	w.typed("my ")
	w.key('H', 0, "cs")
	f := w.finder()
	w.typed("two")
	f.with.SetText("three")
	w.frame()
	w.key(0, app.KeyEnter, "")
	w.searched()
	w.press("Replace 5")
	w.key(0, app.KeyEnter, "") // Cancel is the one that Enter gives
	onDisk(t, at("b.txt"), "two\n")
	// Another text to put there needs another search.
	f.with.SetText("four")
	w.frame()
	if w.named("Replace 5") {
		t.Fatal("it would put another text in than the one shown")
	}
	f.find()
	w.searched()
	// One place is left out.
	f.results.HandleKey(app.KeyEvent{Down: true, Key: app.KeyHome})
	f.results.HandleKey(app.KeyEvent{Down: true, Key: app.KeyDown})
	f.results.HandleKey(app.KeyEvent{Down: true, Rune: ' '})
	w.frame()
	w.press("Replace 4")
	w.press("Replace")
	w.searched()
	onDisk(t, at("a.txt"), "one two\r\nfour\r\n")
	onDisk(t, at("b.txt"), "four\n")
	onDisk(t, at("c.txt"), "four c")
	onDisk(t, at("d.txt"), "two d")
	d := w.document("file:d.txt")
	if d.doc.String() != "my four d" || !d.doc.Dirty() {
		t.Errorf("the unsaved text is %q", d.doc.String())
	}
	if f.says != "4 replaced in 4 files" {
		t.Error(f.says)
	}
	w.s.Open("file:d.txt")
	w.frame()
	w.key('z', 0, "c")
	if d.doc.String() != "my two d" {
		t.Errorf("undone: %q", d.doc.String())
	}
	w.s.Open("file:c.txt")
	w.frame()
	w.frame()
	if c := w.document("file:c.txt"); c.doc.String() != "four c" {
		t.Errorf("the tab still shows %q", c.doc.String())
	}
}

// TestEditorPictures draws the editor, its questions, "Go to file" and the
// search; with WORKBENCH_SHOTS set it writes them there.
func TestEditorPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	src, err := os.ReadFile("document.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, theme := range []string{"dark", "light"} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"document.go": string(src), "locked.txt": "This one can't be changed.\n", "ui/dock/layout.go": "package dock\n",
			"docs/plan.md": "# Plan\n\nA document has a page and a text.\n"})
		o := withTools(Options{Project: dir, Theme: theme, Sync: true})
		o.Tools = append(o.Tools, FileTool(), SearchTool())
		s := New(o)
		s.layout.Hide(chatID)
		c, err := NewCapture(s, 1437, 851, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		frame := func() {
			t.Helper()
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		save := func(name string) {
			t.Helper()
			frame()
			frame()
			if out != "" {
				if err := c.Save(filepath.Join(out, name+"-"+theme+".png")); err != nil {
					t.Fatal(err)
				}
			}
		}
		path := filepath.Join(dir, "document.go")
		locked := filepath.Join(dir, "locked.txt")
		if err := os.Chmod(locked, 0o444); err != nil {
			t.Fatal(err)
		}
		s.OpenFile(locked)
		save("edit-locked")
		_ = os.Chmod(locked, 0o644)
		s.OpenAt(path, 60, 10)
		frame()
		f := s.panes["file:document.go"].pane.(*filePane)
		f.text.Insert("changed ")
		save("edit")
		later(t, path, strings.Replace(string(src), "package workbench", "package other", 1))
		s.Refresh()
		save("edit-conflict")
		s.ClosePane("file:document.go")
		save("edit-close")
		s.cancelDialog()
		f.doc.Keep()
		s.RunCommand("file.goto")
		for s.palette.input.SetText("do"); len(s.palette.hits) == 0; s.filterPalette() {
			s.runPosted()
		}
		save("goto")
		s.closePalette()
		s.findInFiles(true)
		g := s.panes[SearchID].pane.(*finder)
		g.query.SetText("workbench")
		g.with.SetText("bench")
		g.find()
		for g.going {
			s.runPosted()
		}
		g.results.HandleKey(app.KeyEvent{Down: true, Key: app.KeyDown})
		g.results.HandleKey(app.KeyEvent{Down: true, Key: app.KeyDown})
		save("search")
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
