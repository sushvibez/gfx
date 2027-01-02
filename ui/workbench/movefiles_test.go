//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	disk "github.com/sushvibez/gfx/core/files"
)

// tree is a window with a project of these files and its tree, which has the
// keyboard.
func tree(t *testing.T, o Options, list map[string]string) (w *window, f *files, at func(string) string) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, list)
	o.Project = dir
	w = open(t, o)
	w.register(FileTool())
	w.s.setFocus(FilesID)
	return w, w.s.panes[FilesID].pane.(*files), func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
}

// cutTo cuts one by its key and pastes it into another.
func (w *window) cutTo(from, to string) {
	w.s.setFocus(FilesID)
	f := w.s.panes[FilesID].pane.(*files)
	f.show2(from)
	w.key('x', 0, "c")
	f.show2(to)
	w.key('v', 0, "c")
	w.frame()
}

// show2 opens the folders on the way to a path and selects it.
func (f *files) show2(path string) {
	var up []string
	for p := filepath.Dir(path); within(f.root.path, p); p = filepath.Dir(p) {
		up = append(up, p)
	}
	for _, p := range slices.Backward(up) {
		if n := f.node(p); n != nil && !n.open {
			f.expand(n)
		}
	}
	f.Rows.Selected = path
}

// yesMove answers the question about a move.
func (w *window) yesMove() {
	w.t.Helper()
	if !strings.HasPrefix(w.title(), "Move ") {
		w.t.Fatalf("it asks %q and says %q", w.title(), w.s.message)
	}
	w.press("Move")
	w.frame()
}

// refused closes the message that says why, which has to have this in it.
func (w *window) refused(why string) {
	w.t.Helper()
	if w.s.dialog == nil || !strings.Contains(w.title()+" "+w.s.dialog.text, why) {
		w.t.Fatalf("not refused for %q: asks %q, says %q", why, w.title(), w.s.message)
	}
	w.press("Close")
	if w.s.copying != nil {
		w.t.Fatal("it still goes on")
	}
}

func TestCutAndPaste(t *testing.T) {
	w, f, at := tree(t, Options{}, map[string]string{"a.txt": "a", "sub/x.txt": "x", "b/c.txt": "c"})
	faded := func(name string) bool {
		f.Rows.rows = f.list()
		i := slices.IndexFunc(f.Rows.rows, func(r Row) bool { return r.Key == at(name) })
		return i >= 0 && f.Rows.rows[i].Faded
	}

	// Faded until it is pasted, or Esc, or another copy.
	f.Rows.Selected = at("a.txt")
	w.key('x', 0, "c")
	if !faded("a.txt") || faded("sub") || !there(at("a.txt")) {
		t.Fatal("cut: not faded, or gone at once")
	}
	w.key(0, app.KeyEscape, "")
	if faded("a.txt") {
		t.Error("Esc does not end it")
	}
	f.Rows.Selected = at("sub")
	w.key('v', 0, "c")
	w.frame()
	if there(at("sub/a.txt")) || !there(at("a.txt")) || w.title() != "" {
		t.Error("pasted after Esc")
	}
	f.Rows.Selected = at("a.txt")
	w.key('x', 0, "c")
	f.Rows.Selected = at("b")
	w.key('c', 0, "c")
	if faded("a.txt") {
		t.Error("another copy does not end it")
	}

	// The question, with Cancel and with Move.
	w.cutTo(at("a.txt"), at("sub"))
	if w.title() != "Move a.txt to "+w.s.shortPath(at("sub"))+"?" {
		t.Fatalf("it asks %q", w.title())
	}
	w.press("Cancel")
	if !there(at("a.txt")) || there(at("sub/a.txt")) || w.s.copying != nil || !faded("a.txt") {
		t.Fatal("cancelled, and something was done, or the cut is gone")
	}
	f.show2(at("sub/x.txt")) // beside a file
	w.key('v', 0, "c")
	w.frame()
	w.yesMove()
	if there(at("a.txt")) || content(at("sub/a.txt")) != "a" || f.Rows.Selected != at("sub/a.txt") || w.s.cutPaths() != nil {
		t.Errorf("not moved: %q, selected %v", w.s.message, f.Rows.Selected)
	}
	w.find("a.txt")
	w.key('v', 0, "c")
	w.frame()
	if there(at("sub/a (2).txt")) || w.title() != "" {
		t.Error("pasted twice")
	}

	// Put back by Ctrl+Z, without a question.
	w.key('z', 0, "c")
	w.frame()
	if !there(at("a.txt")) || there(at("sub/a.txt")) || w.s.lastMove != nil {
		t.Fatalf("not put back: %q, asks %q", w.s.message, w.title())
	}

	// In its own folder there is nothing to do.
	w.cutTo(at("a.txt"), at("b"))
	w.press("Cancel")
	f.Rows.Selected = at("a.txt")
	w.key('v', 0, "c")
	if w.title() != "" || !strings.Contains(w.s.message, "is in this folder already") {
		t.Errorf("in its own folder: %q", w.s.message)
	}

	// The menus have it, but not for the project's folder.
	w.secondary(w.find("a.txt"))
	for _, label := range []string{"Cut", "Copy", "Paste", "Rename..."} {
		if !slices.Contains(w.menuLabels(), label) {
			t.Errorf("no %q in the menu", label)
		}
	}
	w.key(0, app.KeyEscape, "")
	f.Rows.Selected = f.root.path
	w.key('x', 0, "c")
	if !strings.Contains(w.s.message, "can't be moved") {
		t.Errorf("the project's folder: %q", w.s.message)
	}
}

// TestMoveUnasked: "Don't ask again", and the settings that bring it back.
func TestMoveUnasked(t *testing.T) {
	w, _, at := tree(t, Options{ConfigDir: t.TempDir()}, map[string]string{"a.txt": "a", "b.txt": "b", "sub/x.txt": "x"})
	w.cutTo(at("a.txt"), at("sub"))
	w.press("Don't ask again")
	w.yesMove()
	if w.s.AskMoves() {
		t.Fatal("it asks again")
	}
	w.cutTo(at("b.txt"), at("sub"))
	if w.title() != "" || !there(at("sub/b.txt")) {
		t.Errorf("asks %q, says %q", w.title(), w.s.message)
	}
	w.s.OpenSettings(filesPage)
	w.frame()
	w.press("Ask before files are moved")
	if !w.s.AskMoves() {
		t.Error("the settings don't bring it back")
	}
}

func TestMoveOverNames(t *testing.T) {
	list := map[string]string{"a.txt": "new", "sub/a.txt": "old", "dir/in.txt": "new", "sub/dir/other.txt": "old", "sub/deep/sub/me.txt": "me"}
	w, _, at := tree(t, Options{}, list)
	taken := bin(t)
	w.cutTo(at("a.txt"), at("sub"))
	if w.title() != "a.txt is there already" {
		t.Fatalf("it asks %q", w.title())
	}
	w.press("Cancel")
	if content(at("a.txt")) != "new" || content(at("sub/a.txt")) != "old" {
		t.Fatal("cancelled, and something was done")
	}
	w.cutTo(at("a.txt"), at("sub"))
	w.press("Keep both")
	w.frame()
	if content(at("sub/a.txt")) != "old" || content(at("sub/a (2).txt")) != "new" || there(at("a.txt")) {
		t.Error("Keep both")
	}
	w.key('z', 0, "c")
	w.frame()
	if content(at("a.txt")) != "new" || there(at("sub/a (2).txt")) {
		t.Errorf("not put back under its own name: %q", w.s.message)
	}
	w.cutTo(at("a.txt"), at("sub"))
	w.press("Replace")
	w.frame()
	if content(at("sub/a.txt")) != "new" || content(filepath.Join(taken, "a.txt")) != "old" || there(at("a.txt")) {
		t.Error("Replace")
	}

	// A folder is replaced as a whole, not put together.
	w.cutTo(at("dir"), at("sub"))
	w.press("Replace")
	w.frame()
	if content(at("sub/dir/in.txt")) != "new" || there(at("sub/dir/other.txt")) || content(filepath.Join(taken, "dir/other.txt")) != "old" {
		t.Error("Replace a folder")
	}

	// What it is in can't be replaced by it.
	w.cutTo(at("sub/deep/sub"), f(w).root.path)
	if w.title() != "sub is there already" || !strings.Contains(w.s.dialog.text, "What is to be moved is in it.") || w.node("Replace") {
		t.Fatalf("over its own folder: %+v", w.s.dialog)
	}
	w.press("Cancel")
}

func f(w *window) *files { return w.s.panes[FilesID].pane.(*files) }

func TestRenameFiles(t *testing.T) {
	w, f, at := tree(t, Options{}, map[string]string{"a.txt": "a", "b.txt": "b", "Sub/x.txt": "x"})
	rename := func(from, to string) {
		t.Helper()
		w.s.setFocus(FilesID)
		f.Rows.Selected = at(from)
		w.key(0, app.KeyF2, "")
		w.frame()
		if w.title() != "Rename "+filepath.Base(at(from)) {
			t.Fatalf("it asks %q", w.title())
		}
		w.s.dialog.line.Text.Set(to)
		w.press("Rename")
		w.frame()
	}
	names := func() (out []string) {
		des, _ := os.ReadDir(f.root.path)
		for _, d := range des {
			out = append(out, d.Name())
		}
		return out
	}
	rename("a.txt", "c.txt")
	if !slices.Equal(names(), []string{"Sub", "b.txt", "c.txt"}) || f.Rows.Selected != at("c.txt") {
		t.Fatalf("%v, selected %v", names(), f.Rows.Selected)
	}
	rename("c.txt", "C.TXT") // only the capitals
	rename("Sub", "sub")
	if got := names(); !slices.Contains(got, "C.TXT") || !slices.Contains(got, "sub") || len(got) != 3 {
		t.Fatalf("only the capitals: %v", got)
	}
	w.find("C.TXT")

	// Names that can't be are answered in the question.
	for _, name := range []string{"b.txt", "", "a/b", ".git"} {
		w.s.setFocus(FilesID)
		f.Rows.Selected = at("C.TXT")
		w.key(0, app.KeyF2, "")
		w.frame()
		w.s.dialog.line.Text.Set(name)
		w.press("Rename")
		w.frame()
		if w.s.dialog == nil || w.s.dialog.wrong == "" {
			t.Fatalf("%q is taken", name)
		}
		w.press("Cancel")
	}
	if len(names()) != 3 || content(at("b.txt")) != "b" {
		t.Fatalf("%v", names())
	}

	// Undone too.
	rename("b.txt", "d.txt")
	w.key('z', 0, "c")
	w.frame()
	if !there(at("b.txt")) || there(at("d.txt")) {
		t.Errorf("not undone: %q", w.s.message)
	}
}

// TestUndoMoveRefused: the place is taken, or it is no longer there.
func TestUndoMoveRefused(t *testing.T) {
	w, _, at := tree(t, Options{}, map[string]string{"a.txt": "a", "b.txt": "b", "c/c.txt": "c", "sub/x.txt": "x"})
	w.s.SetAskMoves(false)
	undo := func(why string) {
		t.Helper()
		w.s.setFocus(FilesID)
		w.key('z', 0, "c")
		w.frame()
		if !strings.Contains(w.s.message, "can't be undone: "+why) || w.s.lastMove != nil {
			t.Errorf("it says %q, want %q", w.s.message, why)
		}
	}
	w.cutTo(at("a.txt"), at("sub"))
	write(t, filepath.Dir(at("a.txt")), map[string]string{"a.txt": "another"})
	undo("there is another a.txt in its old place now.")
	if content(at("a.txt")) != "another" || content(at("sub/a.txt")) != "a" {
		t.Fatal("something is lost")
	}
	w.cutTo(at("b.txt"), at("sub"))
	if err := os.Remove(at("sub/b.txt")); err != nil {
		t.Fatal(err)
	}
	undo("it is not where it was moved to.")
	w.cutTo(at("c/c.txt"), at("sub"))
	if err := os.Remove(at("c")); err != nil {
		t.Fatal(err)
	}
	undo("the folder it was in is not there any more.")
	if content(at("sub/c.txt")) != "c" {
		t.Error("it is lost")
	}
}

func TestMoveRefused(t *testing.T) {
	list := map[string]string{"a.txt": "a", "dir/deep/x.txt": "x", "other/y.txt": "y", ".git/config": "c", "lib/.git": "gitdir: ../.git/modules/lib"}
	w, _, at := tree(t, Options{}, list)
	out := t.TempDir()
	w.cutTo(at("dir"), at("dir/deep"))
	w.refused("can't be moved into itself")
	for _, x := range []struct{ from, to, why string }{
		{at(".git"), at("other/.git"), "Git keeps the project's history there"},
		{at("a.txt"), at(".git/a.txt"), "Git keeps the project's history there"},
		{at("a.txt"), filepath.Join(out, "a.txt"), "only within the project"},
		{filepath.Dir(at("a.txt")), at("other/p"), "own folder"},
		{at("lib"), at("other/lib"), "submodule or a worktree"},
		{at("gone.txt"), at("other/gone.txt"), "not there"},
		{at("a.txt"), at("nowhere/a.txt"), ""},
	} {
		w.s.move(x.from, x.to, moveTo)
		w.frame()
		w.refused(x.why)
	}

	// Through a link that leads out, and the link itself.
	linkTo(t, out, at("away"))
	w.s.FilesChanged()
	w.frame()
	w.cutTo(at("a.txt"), at("away"))
	if there(filepath.Join(out, "a.txt")) {
		t.Fatal("it left the project")
	}
	if w.title() != "" {
		w.refused("")
	}
	w.s.move(at("a.txt"), at("away/a.txt"), moveTo)
	w.frame()
	w.refused("leads out of the project")
	w.s.move(at("away"), at("other/away"), moveTo)
	w.frame()
	w.refused("It is a link")

	for name, text := range list {
		if content(at(name)) != text {
			t.Errorf("%s is not as it was", name)
		}
	}
}

// TestMoveHeld: a file that a program holds, and one that it lets go in time.
func TestMoveHeld(t *testing.T) {
	w, _, at := tree(t, Options{}, map[string]string{"dir/a.txt": "a", "sub/x.txt": "x"})
	w.s.SetAskMoves(false)
	if runtime.GOOS != "windows" {
		return // nobody can hold a file there
	}
	const errBusy = syscall.Errno(32) // ERROR_SHARING_VIOLATION
	h, err := os.Open(at("dir/a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	w.cutTo(at("dir"), at("sub"))
	w.refused("in use")
	h.Close()
	real, tries := moveFiles, 0
	t.Cleanup(func() { moveFiles = real })
	moveFiles = func(from, to string) error {
		if tries++; tries < 4 {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: errBusy}
		}
		return real(from, to)
	}
	w.cutTo(at("dir"), at("sub"))
	w.within(5*time.Second, "the move", func() bool { return w.s.copying == nil })
	if tries != 4 || content(at("sub/dir/a.txt")) != "a" {
		t.Errorf("%d tries, %q", tries, w.s.message)
	}
	oldRest := moveRest
	t.Cleanup(func() { moveRest = oldRest })
	moveRest = 100 * time.Millisecond
	moveFiles = func(from, to string) error {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: errBusy}
	}
	w.cutTo(at("sub/dir"), f(w).root.path)
	w.within(5*time.Second, "the refusal", func() bool { return w.s.copying == nil })
	w.refused("dir was not moved")
	if content(at("sub/dir/a.txt")) != "a" {
		t.Error("it is lost")
	}
}

// TestMoveWarns: who is at work in it is said before, also when nothing else
// is asked, and it may be refused.
func TestMoveWarns(t *testing.T) {
	never, warn := "", "An agent works in it."
	asked := ""
	o := Options{Moving: func(_ *Workbench, path string) (string, string) { asked = path; return never, warn }}
	w, _, at := tree(t, o, map[string]string{"dir/a.txt": "a", "sub/x.txt": "x"})
	w.s.SetAskMoves(false)
	w.cutTo(at("dir"), at("sub"))
	if w.s.dialog == nil || !strings.Contains(w.s.dialog.text, warn) || asked != at("dir") {
		t.Fatalf("no warning: %+v", w.s.dialog)
	}
	never = "It is being saved." // only now, with the question open
	w.press("Move")
	w.frame()
	w.refused(never)
	w.cutTo(at("dir"), at("sub"))
	w.refused(never)
	if !there(at("dir/a.txt")) {
		t.Fatal("it was moved")
	}
}

// ---- another drive ----------------------------------------------------------------------

// otherDrive has the rename fail as between two drives.
func otherDrive(t *testing.T) {
	real := moveFiles
	t.Cleanup(func() { moveFiles = real })
	code := syscall.Errno(17)
	if runtime.GOOS == "linux" {
		code = 18 // EXDEV
	}
	moveFiles = func(from, to string) error { return &os.LinkError{Op: "rename", Old: from, New: to, Err: code} }
	if !disk.OtherDrive(moveFiles("a", "b")) {
		t.Fatal("this is not how it fails between drives")
	}
}

func TestMoveAcross(t *testing.T) {
	w, _, at := tree(t, Options{}, map[string]string{"dir/a.txt": "a", "dir/deep/b.txt": "b", "sub/x.txt": "x"})
	taken := bin(t)
	otherDrive(t)
	w.s.SetAskMoves(false)
	w.s.OpenFile(at("dir/a.txt"))
	w.frame()
	w.cutTo(at("dir"), at("sub"))
	if content(at("sub/dir/a.txt")) != "a" || content(at("sub/dir/deep/b.txt")) != "b" || there(at("dir")) || content(filepath.Join(taken, "dir/deep/b.txt")) != "b" {
		t.Errorf("it says %q, asks %q", w.s.message, w.title())
	}
	if !slices.Contains(w.tabs(), w.s.fileID(at("sub/dir/a.txt"))) {
		t.Errorf("the tab did not follow: %v", w.tabs())
	}
	noStages(t, at("sub"))
}

// TestMoveAcrossBreaks: whatever goes wrong, all of it is in one place at
// least.
func TestMoveAcrossBreaks(t *testing.T) {
	list := map[string]string{"dir/a.txt": "a", "dir/deep/b.txt": "b", "sub/x.txt": "x"}
	whole := func(t *testing.T, root string) bool {
		return content(filepath.Join(root, "a.txt")) == "a" && content(filepath.Join(root, "deep", "b.txt")) == "b"
	}
	t.Run("no bin", func(t *testing.T) {
		w, _, at := tree(t, Options{}, list)
		bin(t)
		hasBin = func(string) bool { return false }
		otherDrive(t)
		w.s.SetAskMoves(false)
		w.cutTo(at("dir"), at("sub"))
		w.refused("no " + binName())
		if !whole(t, at("dir")) || there(at("sub/dir")) {
			t.Error("not as it was")
		}
	})
	t.Run("the bin refuses", func(t *testing.T) {
		w, _, at := tree(t, Options{}, list)
		bin(t)
		moveToBin = func(string) error { return os.ErrPermission }
		otherDrive(t)
		w.s.SetAskMoves(false)
		w.cutTo(at("dir"), at("sub"))
		if w.title() != "The old one is still there" || !whole(t, at("dir")) || !whole(t, at("sub/dir")) || w.s.lastMove != nil {
			t.Errorf("asks %q, says %q", w.title(), w.s.message)
		}
	})
	t.Run("changed after the copy", func(t *testing.T) {
		w, _, at := tree(t, Options{}, list)
		bin(t)
		otherDrive(t)
		w.s.SetAskMoves(false)
		w.s.OnMove(Mover{}) // one that does nothing
		oldPlace := placeFile
		t.Cleanup(func() { placeFile = oldPlace })
		placeFile = func(from, to string) error {
			err := oldPlace(from, to)
			later(t, at("dir/a.txt"), "changed")
			return err
		}
		w.cutTo(at("dir"), at("sub"))
		if w.title() != "The old one is still there" || content(at("dir/a.txt")) != "changed" || !whole(t, at("sub/dir")) {
			t.Errorf("asks %q, says %q", w.title(), w.s.message)
		}
	})
	t.Run("not placed", func(t *testing.T) {
		w, _, at := tree(t, Options{}, list)
		bin(t)
		otherDrive(t)
		w.s.SetAskMoves(false)
		oldPlace := placeFile
		t.Cleanup(func() { placeFile = oldPlace })
		placeFile = func(string, string) error { return os.ErrPermission }
		w.cutTo(at("dir"), at("sub"))
		w.refused("dir was not moved")
		if !whole(t, at("dir")) || there(at("sub/dir")) {
			t.Error("not as it was")
		}
		noStages(t, at("sub"))
	})
}

// ---- what follows -----------------------------------------------------------------------

// TestTabsFollow: text that is not saved, its undo, the caret and the marks
// go along, and so do pages, pictures and the order of the tabs.
func TestTabsFollow(t *testing.T) {
	lines := strings.Repeat("a line of text\n", 200)
	w, tr, at := tree(t, Options{}, map[string]string{"dir/a.txt": lines, "dir/p.png": testPicture(), "z.txt": "z", "sub/x.txt": "x"})
	w.s.SetAskMoves(false)
	for _, name := range []string{"z.txt", "dir/a.txt", "dir/p.png"} {
		w.s.OpenFile(at(name))
		w.frame()
	}
	w.s.OpenFile(at("dir/a.txt"))
	w.frame()
	id := func(name string) string { return w.s.fileID(at(name)) }
	doc := w.document(id("dir/a.txt"))
	doc.text.GoTo(150)
	w.typed("new ")
	line, col := doc.text.Caret()
	before := w.tabs()

	w.cutTo(at("dir"), at("sub"))
	if there(at("dir")) || w.title() != "" {
		t.Fatalf("not moved: %q, %q", w.title(), w.s.message)
	}
	want := slices.Clone(before)
	for i := range want {
		want[i] = strings.ReplaceAll(want[i], id("dir/a.txt"), id("sub/dir/a.txt"))
		want[i] = strings.ReplaceAll(want[i], id("dir/p.png"), id("sub/dir/p.png"))
	}
	if !slices.Equal(w.tabs(), want) {
		t.Fatalf("the tabs are %v, want %v", w.tabs(), want)
	}
	now := w.document(id("sub/dir/a.txt"))
	if now != doc || !doc.doc.Dirty() {
		t.Fatal("the text did not go along")
	}
	if l, c := doc.text.Caret(); l != line || c != col {
		t.Errorf("the caret is at %d, %d, was at %d, %d", l, c, line, col)
	}
	if tr.node(at("sub/dir")) == nil || tr.node(at("dir")) != nil {
		t.Error("the tree does not have it at its new place")
	}

	// Saved, it goes to the new place; undone, it is as before.
	w.s.setFocus(id("sub/dir/a.txt"))
	w.key('s', 0, "c")
	w.frame()
	if !strings.Contains(content(at("sub/dir/a.txt")), "new ") || there(at("dir")) || doc.doc.Dirty() {
		t.Error("not saved at the new place")
	}
	w.key('z', 0, "c")
	if doc.doc.String() != lines {
		t.Error("undo is lost")
	}

	// Back again: they come back too, with what is unsaved.
	w.s.setFocus(FilesID)
	w.key('z', 0, "c")
	w.frame()
	if !slices.Equal(w.tabs(), before) || w.document(id("dir/a.txt")) != doc || !doc.doc.Dirty() {
		t.Errorf("after the undo: %v, %q", w.tabs(), w.s.message)
	}
}

// TestRenameOtherKind: another ending can be another kind of file. What is
// not saved stays in sight.
func TestRenameOtherKind(t *testing.T) {
	w, _, at := tree(t, Options{}, map[string]string{"a.txt": "text", "b.txt": "text", "p.png": testPicture()})
	for _, name := range []string{"a.txt", "b.txt", "p.png"} {
		w.s.OpenFile(at(name))
		w.frame()
	}
	b := w.document(w.s.fileID(at("b.txt")))
	b.text.Insert("un")
	w.s.move(at("a.txt"), at("a.png"), moveName)
	w.s.move(at("b.txt"), at("b.png"), moveName)
	w.s.move(at("p.png"), at("p.dat"), moveName)
	w.frame()
	if a := w.document(w.s.fileID(at("a.png"))); a.viewer == nil {
		t.Error("a.png is still text")
	}
	if b != w.document(w.s.fileID(at("b.png"))) || b.doc == nil || !b.doc.Dirty() || b.mode != asText {
		t.Error("what was not saved is gone")
	}
	if p := w.document(w.s.fileID(at("p.dat"))); p.viewer != nil {
		t.Error("p.dat is still a picture")
	}
}

// TestMovedIsNotGone: the notices about both places come later, and nothing
// closes or shows as deleted.
func TestMovedIsNotGone(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"dir/a.txt": "a", "dir/b.txt": "b", "sub/x.txt": "x"})
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := watching(t, Options{Project: dir})
	w.s.SetAskMoves(false)
	for _, name := range []string{"dir/a.txt", "dir/b.txt"} {
		w.s.OpenFile(at(name))
		w.frame()
	}
	tr := f(w)
	tr.expand(tr.node(at("dir")))
	tr.expand(tr.node(at("sub")))
	w.quiet(300 * time.Millisecond)
	w.cutTo(at("dir"), at("sub"))
	w.within(5*time.Second, "the move", func() bool { return w.s.copying == nil && there(at("sub/dir")) })
	w.quiet(1500 * time.Millisecond)
	for _, name := range []string{"sub/dir/a.txt", "sub/dir/b.txt"} {
		id := w.s.fileID(at(name))
		if !slices.Contains(w.tabs(), id) {
			t.Fatalf("%s is closed: %v", name, w.tabs())
		}
		if p := w.document(id); p.gone || p.trouble != "" || p.err != "" {
			t.Errorf("%s: gone %v, %q, %q", name, p.gone, p.trouble, p.err)
		}
	}
	if len(w.tabs()) != len(slices.Compact(w.tabs())) || !w.inTree(at("sub/dir/a.txt")) || w.inTree(at("dir")) {
		t.Errorf("tabs %v", w.tabs())
	}
	// It goes on to follow what others do to it there.
	other(t, "write", at("sub/dir/b.txt"), "changed") // the one in front
	w.within(soonIsh, "the change", func() bool { return w.document(w.s.fileID(at("sub/dir/b.txt"))).doc.String() == "changed" })
}

// TestMovers: other parts are told before and after, with where it is in the
// end.
func TestMovers(t *testing.T) {
	w, _, at := tree(t, Options{}, map[string]string{"a.txt": "a", "sub/x.txt": "x"})
	var said []string
	w.s.OnMove(Mover{Begin: func(from string) { said = append(said, "begin "+filepath.Base(from)) },
		End: func(from, to string) { said = append(said, w.s.relative(from)+" is "+w.s.relative(to)) }})
	w.s.SetAskMoves(false)
	w.cutTo(at("a.txt"), at("sub"))
	if !slices.Equal(said, []string{"begin a.txt", "a.txt is sub/a.txt"}) {
		t.Errorf("%q", said)
	}
	said = nil
	real := moveFiles
	t.Cleanup(func() { moveFiles = real })
	moveFiles = func(string, string) error { return os.ErrPermission }
	w.cutTo(at("sub/a.txt"), filepath.Dir(at("sub")))
	w.refused("was not moved")
	if !slices.Equal(said, []string{"begin a.txt", "sub/a.txt is sub/a.txt"}) {
		t.Errorf("%q", said)
	}
}

// TestMovedMarks: a moved file's changed lines are still those against the
// last commit.
func TestMovedMarks(t *testing.T) {
	dir, run := repository(t)
	write(t, dir, map[string]string{"a.txt": "one\ntwo\nthree\n", "sub/x.txt": "x\n"})
	run("add", ".")
	run("commit", "-qm", "files")
	write(t, dir, map[string]string{"a.txt": "one\nTWO\nthree\n"})
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.s.refreshGit()
	w.s.OpenFile(at("a.txt"))
	w.frame()
	w.s.SetAskMoves(false)
	w.cutTo(at("a.txt"), at("sub"))
	w.frame()
	if p := w.document(w.s.fileID(at("sub/a.txt"))); len(p.text.Changes()) != 1 {
		t.Errorf("%d changes, want the one line", len(p.text.Changes()))
	}
	if out := run("status", "--porcelain"); !strings.Contains(out, "D a.txt") || !strings.Contains(out, "?? sub/a.txt") {
		t.Errorf("Git was told something: %q", out)
	}
}

// ---- dragging --------------------------------------------------------------------------

func (w *window) mouse(kind app.MouseKind, x, y float32, ctrl bool) {
	ev := app.MouseEvent{Kind: kind, X: x, Y: y, Ctrl: ctrl}
	if kind != app.MouseMove {
		ev.Button = 1
	}
	w.send([]app.MouseEvent{ev})
}

func TestDragInTree(t *testing.T) {
	w, tr, at := tree(t, Options{}, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c", "sub/deep/x.txt": "x"})
	w.s.SetAskMoves(false)
	from := func(name string) (x, y float32) {
		x, y = w.find(name)
		w.mouse(app.MouseDown, x, y, false)
		return x, y
	}

	// A click with an unsteady hand moves nothing.
	x, y := from("a.txt")
	w.mouse(app.MouseMove, x+5, y+6, false)
	if w.s.carrying() != nil {
		t.Error("a click carries it off")
	}
	w.mouse(app.MouseUp, x+5, y+6, false)

	// Esc and the outside.
	sx, sy := w.find("sub")
	from("a.txt")
	w.mouse(app.MouseMove, sx, sy, false)
	if w.s.carrying() == nil || tr.carry.to != at("sub") || tr.over != at("sub") || !w.node("Move a.txt to sub") {
		t.Fatalf("over the folder: %+v", tr.carry)
	}
	w.key(0, app.KeyEscape, "")
	if w.s.carrying() != nil || tr.over != "" {
		t.Error("Esc does not end it")
	}
	w.mouse(app.MouseUp, sx, sy, false)
	from("a.txt")
	w.mouse(app.MouseMove, 900, 400, false)
	w.mouse(app.MouseUp, 900, 400, false)
	if !there(at("a.txt")) || there(at("sub/a.txt")) || w.title() != "" {
		t.Fatal("it was moved all the same")
	}

	// Ctrl copies: at the end it counts, not at the beginning.
	from("a.txt")
	w.mouse(app.MouseMove, sx, sy, false)
	w.mouse(app.MouseMove, sx+1, sy, true)
	if !w.node("Copy a.txt to sub") {
		t.Error("the label does not say that it copies")
	}
	w.mouse(app.MouseUp, sx+1, sy, true)
	w.frame()
	if content(at("a.txt")) != "a" || content(at("sub/a.txt")) != "a" {
		t.Fatalf("not copied: %q", w.s.message)
	}

	// Without it, a move; the closed folder opens after a moment.
	tr.node(at("sub")).open = false
	w.frame()
	from("b.txt")
	sx, sy = w.find("sub")
	w.mouse(app.MouseMove, sx, sy, false)
	for range int(carryOpens*60) + 5 {
		w.turn()
	}
	if !tr.node(at("sub")).open {
		t.Error("the folder did not open")
	}
	dx, dy := w.find("deep")
	w.mouse(app.MouseMove, dx, dy, false)
	w.mouse(app.MouseUp, dx, dy, false)
	w.frame()
	if there(at("b.txt")) || content(at("sub/deep/b.txt")) != "b" {
		t.Fatalf("not moved: %q, asks %q", w.s.message, w.title())
	}

	// Beside a file; and a folder not into itself.
	from("c.txt")
	x, y = w.find("a.txt") // the lowest of that name: in the project's folder
	w.mouse(app.MouseMove, x, y, false)
	if tr.carry.to != "" {
		t.Errorf("into its own folder: %+v", tr.carry)
	}
	w.key(0, app.KeyEscape, "")
	w.mouse(app.MouseUp, x, y, false)
	from("sub")
	dx, dy = w.find("deep")
	w.mouse(app.MouseMove, dx, dy, false)
	if tr.carry.to != "" || !w.node("A folder can't go into itself") {
		t.Errorf("into itself: %+v", tr.carry)
	}
	w.mouse(app.MouseUp, dx, dy, false)
	if !there(at("sub/deep")) || w.title() != "" {
		t.Error("something was done")
	}
}

// TestDragScrolls: a long tree moves under the file at its edges.
func TestDragScrolls(t *testing.T) {
	list := map[string]string{"zz.txt": "z"}
	for i := range 80 {
		list[string(rune('a'+i%20))+strings.Repeat("x", i/20)+"/f.txt"] = "f"
	}
	w, tr, at := tree(t, Options{}, list)
	w.s.SetAskMoves(false)
	tr.Rows.pick(len(tr.Rows.rows) - 1)
	w.frame()
	w.frame()
	x, y := w.find("zz.txt")
	w.mouse(app.MouseDown, x, y, false)
	z := tr.place()
	w.mouse(app.MouseMove, x, z.Y+4, false)
	for range 400 {
		w.turn()
	}
	if got := tr.Rows.list.Scroll().Y; got > 1 {
		t.Fatalf("it is at %v", got)
	}
	x, y = w.find("a")
	w.mouse(app.MouseMove, x, y, false)
	w.mouse(app.MouseUp, x, y, false)
	w.frame()
	if there(at("zz.txt")) || content(at("a/zz.txt")) != "z" {
		t.Errorf("not moved: %q", w.s.message)
	}
}
