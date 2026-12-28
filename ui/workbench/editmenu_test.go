//go:build linux || windows

package workbench

import (
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// edit chooses something in the Edit menu, with the pointer.
func (w *window) edit(label string) {
	w.t.Helper()
	w.press("Main menu")
	w.frame()
	x, y := w.find("Edit")
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}}) // a click would close it again
	w.frame()
	w.press(label)
	w.frame()
}

func (w *window) why(label string) string {
	w.t.Helper()
	w.press("Main menu")
	w.frame()
	it := w.item(label)
	w.s.closeMenu()
	w.frame()
	if !it.Disabled {
		return ""
	}
	return it.Why
}

// TestEditMenu: the menu works on a text file, also from the file tree, and
// on the search field in it.
func TestEditMenu(t *testing.T) {
	w, f, _ := editing(t, "a.txt", "one two\nthree")
	w.register(SearchTool())
	if a, b, c := w.why("Undo"), w.why("Copy"), w.why("Paste"); a != "Nothing to undo" || b != "Nothing is selected" || c != "" {
		t.Errorf("at first: %q, %q, %q", a, b, c)
	}
	w.typed("my ")
	w.edit("Undo")
	if s := f.doc.String(); s != "one two\nthree" {
		t.Errorf("after undo %q", s)
	}
	w.edit("Redo")
	w.edit("Select all")
	w.edit("Cut")
	if s := f.doc.String(); s != "" {
		t.Errorf("after cut %q", s)
	}
	w.edit("Paste")
	w.edit("Paste")
	if s := f.doc.String(); s != "my one two\nthreemy one two\nthree" {
		t.Errorf("after paste %q", s)
	}
	w.key(0, app.KeyHome, "c")
	w.edit("Replace...")
	w.typed("two")
	w.edit("Select all") // of the search field, which has the keyboard
	w.edit("Cut")
	if s := f.doc.String(); s != "my one two\nthreemy one two\nthree" || f.text.Selected() != "" {
		t.Errorf("a cut in the search field: %q, selected %q", s, f.text.Selected())
	}
	w.key(0, app.KeyEscape, "")
	w.edit("Go to line...")
	w.typed("3")
	w.key(0, app.KeyEnter, "")
	if l, _ := f.text.Caret(); l != 3 {
		t.Errorf("in line %d", l)
	}
	w.edit("Select all")
	w.s.Open(FilesID)
	w.frame()
	w.edit("Copy") // the tab in front
	if w.s.focus != "file:a.txt" {
		t.Errorf("the keyboard is in %s", w.s.focus)
	}
	w.edit("Find in files...")
	if w.s.focus != SearchID {
		t.Errorf("find in files: %s", w.s.focus)
	}
}

// TestEditMenuField: a text field that has the keyboard keeps it, and is what
// the menu is about, whether it opens by a press or by Alt.
func TestEditMenuField(t *testing.T) {
	w, dir := searching(t, map[string]string{"a.txt": "one"})
	w.s.OpenFile(filepath.Join(dir, "a.txt"))
	w.frame()
	w.key('F', 0, "cs")
	w.typed("abc")
	in := w.finder().query
	w.edit("Undo")
	if s := in.Text.Get(); s != "" || w.document("file:a.txt").doc.Dirty() {
		t.Errorf("undo in the field left %q", s)
	}
	w.typed("xy")
	if s := in.Text.Get(); s != "xy" {
		t.Errorf("the field has lost the keyboard: %q", s)
	}
	w.altTap()
	w.key('e', 0, "")
	w.frame()
	w.press("Select all")
	w.frame()
	w.typed("z")
	if s := in.Text.Get(); s != "z" {
		t.Errorf("by Alt: %q", s)
	}
}

// TestFindSealed: files for other programs are not searched, whatever is asked
// for.
func TestFindSealed(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "two", "b.dxf": "two", "sub/C.DXF": "two", "d.svg": "two"})
	w := open(t, Options{Project: dir, NoViewer: []string{".dxf", ".svg"}})
	w.register(FileTool(), SearchTool())
	w.key('F', 0, "cs")
	w.typed("two")
	w.key(0, app.KeyEnter, "")
	w.searched()
	if f := w.finder(); f.says != "2 found in 2 files" { // a viewer has .svg
		t.Error(f.says)
	}
	w.finder().which.SetText("*.dxf, *.txt")
	w.finder().find()
	w.searched()
	if f := w.finder(); f.says != "1 found in 1 file" {
		t.Error(f.says)
	}
}
