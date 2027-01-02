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

// clickWith clicks on a row with keys held: c for Ctrl, s for Shift.
func (w *window) clickWith(name, mods string) {
	w.t.Helper()
	x, y := w.find(name)
	ev := app.MouseEvent{X: x, Y: y, Ctrl: strings.Contains(mods, "c"), Shift: strings.Contains(mods, "s")}
	move, down, up := ev, ev, ev
	move.Kind = app.MouseMove
	down.Kind, down.Button = app.MouseDown, 1
	up.Kind, up.Button = app.MouseUp, 1
	w.send([]app.MouseEvent{move, down, up})
}

// names are those of what is chosen.
func (f *files) names() string {
	var out []string
	for _, n := range f.all() {
		out = append(out, n.name)
	}
	return strings.Join(out, " ")
}

func TestChooseSeveral(t *testing.T) {
	w, f, at := tree(t, Options{}, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c", "d.txt": "d", "sub/x.txt": "x", "sub/y.txt": "y"})
	want := func(what, names string) {
		t.Helper()
		if got := f.names(); got != names {
			t.Errorf("%s: %q, want %q", what, got, names)
		}
	}
	w.clickWith("a.txt", "")
	want("a click", "a.txt")
	w.clickWith("c.txt", "c")
	want("Ctrl", "a.txt c.txt")
	w.clickWith("a.txt", "c")
	want("Ctrl again", "c.txt")
	w.clickWith("c.txt", "c")
	want("Ctrl on the only one", "c.txt")
	w.clickWith("a.txt", "s")
	want("Shift", "a.txt b.txt c.txt")
	w.clickWith("d.txt", "s")
	want("Shift from the same place", "c.txt d.txt")
	w.clickWith("b.txt", "")
	want("a click ends it", "b.txt")

	w.key(0, app.KeyDown, "s")
	w.key(0, app.KeyDown, "s")
	want("two down", "b.txt c.txt d.txt")
	w.key(0, app.KeyDown, "s")
	want("at the end", "b.txt c.txt d.txt")
	w.key(0, app.KeyUp, "s")
	w.key(0, app.KeyUp, "s")
	w.key(0, app.KeyUp, "s")
	want("three up", "a.txt b.txt")
	w.key(0, app.KeyHome, "s")
	want("to the top, without the project's folder", "sub a.txt b.txt")
	w.key(0, app.KeyEscape, "")
	want("Esc", "sub")
	w.key(0, app.KeyDown, "s")
	w.key(0, app.KeyDown, "")
	want("an arrow alone", "b.txt")

	// What is in a chosen folder goes with it, and what does not show is not chosen.
	f.expand(f.node(at("sub")))
	w.frame()
	w.clickWith("sub", "")
	w.clickWith("x.txt", "c")
	w.clickWith("a.txt", "c")
	want("a folder and a file in it", "sub a.txt")
	w.clickWith("sub", "c")
	want("without the folder", "x.txt a.txt")
	f.node(at("sub")).open = false
	w.frame()
	want("closed", "a.txt")

	// The project's folder is for itself.
	w.clickWith("b.txt", "")
	w.clickWith(filepath.Base(f.root.path), "c")
	if f.names() != f.root.name {
		t.Errorf("with the project's folder: %q", f.names())
	}

	// Somebody else chooses a row, and Shift begins there.
	w.clickWith("a.txt", "")
	w.clickWith("b.txt", "c")
	f.Rows.Selected = at("d.txt")
	want("set from elsewhere", "d.txt")
	w.clickWith("c.txt", "s")
	want("and Shift from there", "c.txt d.txt")

	// One at a time.
	w.key(0, app.KeyF2, "")
	if w.s.naming != nil || !strings.Contains(w.s.message, "Only one at a time") {
		t.Errorf("F2: %q", w.s.message)
	}
	tabs := len(w.s.TabIDs())
	w.key(0, app.KeyEnter, "")
	if len(w.s.TabIDs()) != tabs {
		t.Error("Enter opens one of them")
	}
	w.secondary(w.find("c.txt"))
	if f.names() != "c.txt d.txt" {
		t.Errorf("the menu changes what is chosen: %q", f.names())
	}
	for label, on := range map[string]bool{"Open": false, "Rename...": false, "File properties...": false, "Cut": true, "Copy": true, "Copy the paths": true, "Delete...": true} {
		i := slices.Index(w.menuLabels(), label)
		if i < 0 {
			t.Errorf("no %q in %q", label, w.menuLabels())
			continue
		}
		if it := w.s.menu.items[i]; it.Disabled == on || !on && it.Why == "" {
			t.Errorf("%s: disabled %v, why %q", label, it.Disabled, it.Why)
		}
	}
	w.key(0, app.KeyEscape, "")
	if w.s.RunCommand("properties") || w.s.WhyNot("properties") != onlyOne {
		t.Errorf("the main menu has the properties of one of them: %q", w.s.WhyNot("properties"))
	}
	if _, why := w.s.gitFile(); why != onlyOne {
		t.Errorf("the Git menu is about one of them: %q", why)
	}
	w.secondary(w.find("a.txt"))
	if f.names() != "a.txt" || w.menuItem("Rename...").Disabled {
		t.Error("the menu of another row is not for that row")
	}
}

func TestMoveSeveral(t *testing.T) {
	trash := bin(t)
	w, f, at := tree(t, Options{}, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c", "dir/in.txt": "in", "sub/x.txt": "x"})
	faded := func(name string) bool {
		f.Rows.rows = f.list()
		i := slices.IndexFunc(f.Rows.rows, func(r Row) bool { return r.Key == at(name) })
		return i >= 0 && f.Rows.rows[i].Faded
	}
	w.s.OpenFile(at("a.txt"))
	w.s.setFocus(FilesID)
	w.clickWith("a.txt", "")
	w.clickWith("b.txt", "c")
	w.clickWith("dir", "c")
	w.key('x', 0, "c")
	if !faded("a.txt") || !faded("b.txt") || !faded("dir") || faded("c.txt") {
		t.Fatal("not all that was cut is faded")
	}
	f.show2(at("sub/x.txt"))
	w.key('v', 0, "c")
	w.frame()
	if w.title() != "Move 2 files and 1 folder to "+w.s.shortPath(at("sub"))+"?" || !strings.Contains(w.s.dialog.text, "b.txt") {
		t.Fatalf("it asks %q, says %q", w.title(), w.s.message)
	}
	w.press("Cancel")
	if !there(at("a.txt")) || w.s.copying != nil || !faded("a.txt") {
		t.Fatal("cancelled, and something was done")
	}
	w.key('v', 0, "c")
	w.frame()
	w.yesMove()
	if there(at("a.txt")) || content(at("sub/a.txt")) != "a" || content(at("sub/b.txt")) != "b" || content(at("sub/dir/in.txt")) != "in" || w.s.copying != nil {
		t.Fatalf("not moved: %q, asks %q", w.s.message, w.title())
	}
	if f.names() != "dir a.txt b.txt" || w.s.message != "Moved 2 files and 1 folder to "+w.s.shortPath(at("sub"))+"." {
		t.Errorf("chosen %q, says %q", f.names(), w.s.message)
	}
	if !slices.Contains(w.s.TabIDs(), "file:sub/a.txt") {
		t.Errorf("the tab did not follow: %q", w.s.TabIDs())
	}

	// All back with one Ctrl+Z. One that can't go back stays, and is named.
	write(t, f.root.path, map[string]string{"b.txt": "another"})
	w.key('z', 0, "c")
	w.frame()
	if w.title() != "Undo the last move?" || !strings.Contains(w.s.dialog.text, "b.txt: there is another b.txt") {
		t.Fatalf("it asks %q, says %q", w.title(), w.s.message)
	}
	w.press("Undo")
	w.frame()
	w.refused("Not everything was moved")
	if content(at("a.txt")) != "a" || content(at("dir/in.txt")) != "in" || content(at("sub/b.txt")) != "b" || content(at("b.txt")) != "another" || w.s.lastMove != nil {
		t.Fatal("not put back as it says")
	}

	// A name that is there: asked once for each, or for all.
	write(t, f.root.path, map[string]string{"sub/a.txt": "old a", "sub/c.txt": "old c"})
	w.s.SetAskMoves(false)
	w.s.FilesChanged()
	w.frame()
	w.s.moveInto(at("sub"), []string{at("a.txt"), at("b.txt"), at("c.txt")})
	w.frame()
	if w.title() != "a.txt is there already" {
		t.Fatalf("it asks %q", w.title())
	}
	w.press("Do the same for the other 2 that are there already")
	w.press("Replace")
	w.frame()
	if content(at("sub/a.txt")) != "a" || content(at("sub/b.txt")) != "another" || content(at("sub/c.txt")) != "c" || content(filepath.Join(trash, "c.txt")) != "old c" {
		t.Fatalf("not replaced: %q, asks %q", w.s.message, w.title())
	}
	if !strings.Contains(w.s.message, "What was replaced is in the") {
		t.Errorf("says %q", w.s.message)
	}

	// Into itself: that one stays, the other goes after the question.
	w.s.moveInto(at("dir"), []string{at("dir"), at("sub/a.txt"), at("sub/b.txt")})
	w.frame()
	if w.title() != "Move 2 files to "+w.s.shortPath(at("dir"))+"?" || !strings.Contains(w.s.dialog.text, "Not moved:") {
		t.Fatalf("it asks %q", w.title())
	}
	w.press("Move")
	w.frame()
	w.refused("dir: A folder can't be moved into itself.")
	if content(at("dir/a.txt")) != "a" || content(at("dir/b.txt")) != "another" {
		t.Error("the others were not moved")
	}

	// Two of the same name from different folders.
	write(t, f.root.path, map[string]string{"one/same.txt": "1", "two/same.txt": "2"})
	w.s.moveInto(at("sub"), []string{at("one/same.txt"), at("two/same.txt")})
	w.frame()
	w.press("Move")
	w.frame()
	w.refused("same.txt: Another one of the same name")
	if content(at("sub/same.txt")) != "1" || content(at("two/same.txt")) != "2" {
		t.Error("the second took the first one's place")
	}

	// Skip leaves one out.
	write(t, f.root.path, map[string]string{"two/more.txt": "m"})
	w.s.moveInto(at("sub"), []string{at("two/same.txt"), at("two/more.txt")})
	w.frame()
	w.press("Skip")
	w.frame()
	if content(at("two/same.txt")) != "2" || content(at("sub/more.txt")) != "m" || w.title() != "" || w.s.copying != nil {
		t.Errorf("says %q, asks %q", w.s.message, w.title())
	}
}

func TestCopyAndDragSeveral(t *testing.T) {
	w, f, at := tree(t, Options{}, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c", "sub/x.txt": "x", "other/y.txt": "y"})
	w.s.SetAskMoves(false)
	w.clickWith("a.txt", "")
	w.clickWith("b.txt", "s")
	w.key('c', 0, "c")
	if !strings.Contains(w.s.message, "Copied 2 files. They can be pasted") {
		t.Errorf("says %q", w.s.message)
	}
	// Several that are in different folders are no place to paste into.
	f.expand(f.node(at("sub")))
	w.frame()
	w.clickWith("x.txt", "")
	w.clickWith("c.txt", "c")
	if it := f.pasteItem(); !it.Disabled || !strings.Contains(it.Why, "Choose one folder") {
		t.Errorf("Paste: %v %q", it.Disabled, it.Why)
	}
	w.key('v', 0, "c")
	w.frame()
	if !strings.Contains(w.s.message, "Choose one folder") {
		t.Errorf("says %q", w.s.message)
	}
	f.Rows.Selected = at("other")
	w.key('v', 0, "c")
	w.frame()
	if content(at("other/a.txt")) != "a" || content(at("other/b.txt")) != "b" || content(at("a.txt")) != "a" {
		t.Fatalf("not copied: %q", w.s.message)
	}
	f.node(at("other")).open = false
	w.frame()

	// A drag from one of them takes all, from another row only that.
	w.clickWith("a.txt", "")
	w.clickWith("c.txt", "s")
	x, y := w.find("b.txt")
	sx, sy := w.find("sub")
	w.mouse(app.MouseDown, x, y, false)
	w.mouse(app.MouseMove, sx, sy, false)
	if !w.node("Move 3 files to sub") {
		t.Errorf("the label: %+v", f.carry)
	}
	w.mouse(app.MouseUp, sx, sy, false)
	w.frame()
	w.frame()
	for _, n := range []string{"a", "b", "c"} {
		if content(at("sub/"+n+".txt")) != n || there(at(n+".txt")) {
			t.Fatalf("%s is not moved: %q", n, w.s.message)
		}
	}
	w.key('z', 0, "c")
	w.frame()
	if !there(at("a.txt")) || !there(at("c.txt")) || w.s.message != "3 files are back in their old places." {
		t.Errorf("says %q, asks %q", w.s.message, w.title())
	}
	w.clickWith("b.txt", "")
	w.clickWith("c.txt", "c")
	x, y = w.find("a.txt")
	w.mouse(app.MouseDown, x, y, false)
	w.mouse(app.MouseMove, sx, sy, false)
	if !w.node("Move a.txt to sub") {
		t.Error("the others go with a row that is not chosen")
	}
	w.key(0, app.KeyEscape, "")
	w.mouse(app.MouseUp, sx, sy, false)

	// Not into one of them.
	w.clickWith("sub", "")
	w.clickWith("a.txt", "c")
	x, y = w.find("a.txt")
	w.mouse(app.MouseDown, x, y, false)
	w.mouse(app.MouseMove, sx, sy, false)
	if f.carry.to != "" || !w.node("A folder can't go into itself") {
		t.Errorf("into one of them: %+v", f.carry)
	}
	w.mouse(app.MouseUp, sx, sy, false)
	if !there(at("a.txt")) || w.title() != "" {
		t.Error("something was done")
	}
}

func TestDeleteSeveral(t *testing.T) {
	dir, run := repository(t)
	trash := bin(t)
	outside := t.TempDir()
	write(t, outside, map[string]string{"keep.txt": "keep"})
	write(t, dir, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c", "d.txt": "d", "sub/deep/x.txt": "x", "sub/y.txt": "y"})
	run("add", "a.txt")
	run("commit", "-q", "-m", "a")
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	linkTo(t, outside, at("away"))
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.s.OpenFile(at("a.txt"))
	w.s.OpenFile(at("sub/y.txt"))
	w.s.setFocus(FilesID)
	w.frame()
	f := w.s.panes[FilesID].pane.(*files)
	f.Rows.Selected = at("a.txt") // a tab has this name too
	w.clickWith("b.txt", "c")
	w.clickWith("sub", "c")
	w.key(0, app.KeyDelete, "")
	if w.title() != "Delete 2 files and 1 folder?" {
		t.Fatalf("it asks %q", w.title())
	}
	for _, x := range []string{"a.txt", "b.txt", "The folder holds 2 files and 1 folder.", "2 files are open. Their tabs will be closed.", "3 files are not in Git.", "They go to the "} {
		if !strings.Contains(w.s.dialog.text, x) {
			t.Errorf("no %q in\n%s", x, w.s.dialog.text)
		}
	}
	w.key(0, app.KeyEnter, "") // is Cancel
	if w.s.dialog != nil || !there(at("a.txt")) || f.names() != "sub a.txt b.txt" {
		t.Fatal("Enter does something")
	}
	w.key(0, app.KeyDelete, "")
	w.press("Delete")
	w.frame()
	for _, n := range []string{"a.txt", "b.txt", "sub"} {
		if there(at(n)) || !there(filepath.Join(trash, n)) {
			t.Errorf("%s is not in the bin", n)
		}
	}
	if w.s.message != "Deleted 2 files and 1 folder and closed 2 tabs." || f.Rows.isMany() {
		t.Errorf("says %q, chosen %q", w.s.message, f.names())
	}

	// A link goes by itself; and what does not go is named, the others go.
	old := moveToBin
	moveToBin = func(p string) error {
		if filepath.Base(p) == "c.txt" {
			return os.ErrPermission
		}
		return old(p)
	}
	w.clickWith("c.txt", "")
	w.clickWith("d.txt", "c")
	w.clickWith("away", "c")
	w.key(0, app.KeyDelete, "")
	if w.s.dialog == nil || !strings.Contains(w.s.dialog.text, "away is a link. Only the link is deleted, for good.") {
		t.Fatalf("asks %q", w.title())
	}
	w.press("Delete")
	w.frame()
	if w.title() != "Not everything was deleted" || !strings.Contains(w.s.dialog.text, "c.txt: ") || strings.Contains(w.s.dialog.text, "d.txt") {
		t.Fatalf("asks %q, says %q", w.title(), w.s.message)
	}
	w.press("Close")
	if !there(at("c.txt")) || there(at("d.txt")) || there(at("away")) || !there(filepath.Join(outside, "keep.txt")) {
		t.Error("the wrong ones are gone")
	}
}

// TestSeveralPictures shows several that are chosen, and the two questions.
func TestSeveralPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	bin(t)
	for _, theme := range []string{"dark", "light"} {
		dir, _ := repository(t)
		write(t, dir, map[string]string{"notes.txt": "n", "parts.csv": "p", "readme.md": "r", "drawings/plate.txt": "p", "drawings/lid.txt": "l"})
		s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
		if err := s.Register(FileTool()); err != nil {
			t.Fatal(err)
		}
		c, err := NewCapture(s, 1000, 640, 1)
		if err != nil {
			t.Skip(err)
		}
		shot := func(name string) {
			for range 2 {
				if err := c.Frame(); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Save(filepath.Join(out, name+"-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		f := s.pane(FilesID).pane.(*files)
		s.setFocus(FilesID)
		picks := map[any]bool{}
		for _, n := range []string{"drawings", "notes.txt", "parts.csv"} {
			picks[filepath.Join(dir, n)] = true
		}
		choose := func() {
			f.Rows.Selected, f.Rows.picks = filepath.Join(dir, "parts.csv"), picks
		}
		choose()
		s.OpenMenu(190, 210, f.forSeveral(f.all(), f.rowMenu(filepath.Join(dir, "parts.csv"))))
		shot("several-menu")
		s.menu = nil
		f.askDeleteAll(f.all())
		shot("several-delete")
		s.dialog = nil
		s.moveInto(filepath.Join(dir, "src"), pathsOf(f.all()))
		shot("several-move")
		c.Close()
		s.Close()
	}
}

// rowMenu is the menu of a path's row.
func (f *files) rowMenu(path string) []MenuItem {
	for _, r := range f.list() {
		if r.Key == path {
			was := f.Rows.picks
			f.Rows.picks = nil
			defer func() { f.Rows.picks = was }()
			return r.Menu()
		}
	}
	return nil
}
