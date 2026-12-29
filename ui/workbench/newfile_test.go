//go:build linux || windows

package workbench

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// secondary clicks with the right button.
func (w *window) secondary(x, y float32) {
	w.t.Helper()
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, X: x, Y: y, Button: 3}, {Kind: app.MouseUp, X: x, Y: y, Button: 3}})
	w.frame()
}

// menuLabels are those of the open menu.
func (w *window) menuLabels() (out []string) {
	w.t.Helper()
	if w.s.menu == nil {
		w.t.Fatal("no menu")
	}
	for _, it := range w.s.menu.items {
		out = append(out, it.Label)
	}
	return out
}

func (w *window) menuItem(label string) MenuItem {
	w.t.Helper()
	w.menuLabels()
	for _, it := range w.s.menu.items {
		if it.Label == label {
			return it
		}
	}
	w.t.Fatalf("no %q in %q", label, w.menuLabels())
	return MenuItem{}
}

func TestNewFolder(t *testing.T) {
	dir := t.TempDir()
	all := map[string]string{"sub/deep/x.txt": "x", "a.txt": "a"}
	for i := range 60 { // more than fits
		all[fmt.Sprintf("many/f%02d.txt", i)] = ""
	}
	write(t, dir, all)
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := open(t, Options{Project: dir})
	f := w.s.panes[FilesID].pane.(*files)
	name := func(text string) { w.s.dialog.line.SetText(text) }

	// On a folder, from its menu.
	w.secondary(w.find("sub"))
	w.menuItem("New folder...").Run()
	if d := w.s.dialog; d == nil || d.title != "New folder" || !strings.Contains(d.text, filepath.Join(filepath.Base(dir), "sub")+".") {
		t.Fatalf("the question: %+v", d)
	}
	for bad, want := range map[string]string{"": "It needs a name.", "deep": "deep is there already.", "a/b": "A name can't have any of these"} {
		name(bad)
		if w.s.acceptDialog(); w.s.dialog == nil || !strings.HasPrefix(w.s.dialog.wrong, want) {
			t.Errorf("%q: %+v", bad, w.s.dialog)
		}
	}
	if runtime.GOOS == "windows" {
		for _, bad := range []string{"con", "x?", "x."} {
			name(bad)
			if w.s.acceptDialog(); w.s.dialog == nil || w.s.dialog.wrong == "" {
				t.Errorf("%q is taken", bad)
			}
		}
	}
	name("fresh")
	w.s.acceptDialog()
	w.frame()
	if n := f.node(at("sub/fresh")); w.s.dialog != nil || !there(at("sub/fresh")) || n == nil || !n.open || f.Rows.Selected != at("sub/fresh") {
		t.Fatalf("made: %+v, selected %v", n, f.Rows.Selected)
	}

	// On what stands in for its content.
	w.secondary(w.find("Empty folder"))
	if got := w.menuLabels(); !slices.Equal(got, []string{"New file...", "New folder...", "", "Paste"}) {
		t.Errorf("in an empty folder: %q", got)
	}
	w.menuItem("New folder...").Run()
	name("inner")
	w.s.acceptDialog()
	if !there(at("sub/fresh/inner")) {
		t.Error("nothing in the empty folder")
	}
	w.frame()

	// Beside a file, which opens nothing.
	w.secondary(w.find("a.txt"))
	w.menuItem("New folder...").Run()
	name("beside")
	w.s.acceptDialog()
	w.frame()
	if !there(at("beside")) || len(w.s.TabIDs()) != 0 {
		t.Errorf("beside a file: %v, tabs %v", there(at("beside")), w.s.TabIDs())
	}

	// The free part below is the project's folder.
	f.collapse()
	w.frame()
	r := w.s.arr.Panels[0].Rect
	w.secondary(r.X+100, r.Y+r.H-20)
	if m := w.s.menu; m == nil || m.x != r.X+100 || !slices.Contains(w.menuLabels(), "New file...") {
		t.Fatalf("the free part's menu: %+v", m)
	}
	w.menuItem("New file...").Run()
	name("top.txt")
	w.s.acceptDialog()
	if !there(at("top.txt")) {
		t.Error("no file at the top")
	}

	// What is new comes into sight.
	f.Rows.Selected = at("many")
	w.s.RunCommand("file.newFolder")
	name("a new one")
	w.s.acceptDialog()
	w.frame()
	w.find("a new one")
	w.s.RunCommand("file.newFolder")
	name("z")
	w.s.acceptDialog()
	f.Rows.Selected = at("many")
	w.s.RunCommand("file.new")
	name("zz.txt")
	w.s.acceptDialog()
	w.frame()
	w.find("zz.txt")
}
