//go:build linux || windows

package workbench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
)

// No test reaches the user's own bin.
func init() {
	moveToBin = func(string) error { return errors.New("a test without a bin") }
}

// bin puts a folder of the test in the place of the system's bin.
func bin(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldMove, oldHas := moveToBin, hasBin
	t.Cleanup(func() { moveToBin, hasBin = oldMove, oldHas })
	hasBin = func(string) bool { return true }
	moveToBin = func(p string) error { return os.Rename(p, filepath.Join(dir, filepath.Base(p))) }
	return dir
}

func there(path string) bool { _, err := os.Lstat(path); return err == nil }

// linkTo makes a junction, which needs no rights on Windows, or a link.
func linkTo(t *testing.T, to, at string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, to).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
}

func (w *window) selectFile(path string) *files {
	w.t.Helper()
	w.s.Open(FilesID)
	f := w.s.panes[FilesID].pane.(*files)
	for dir := filepath.Dir(path); len(dir) > len(w.s.Project()); dir = filepath.Dir(dir) {
		defer func(dir string) {
			if n, _ := f.find(dir); n != nil {
				f.expand(n)
			}
		}(dir)
	}
	f.Rows.Selected = path
	w.frame()
	return f
}

func TestDelete(t *testing.T) {
	dir, run := repository(t)
	trash := bin(t)
	outside := t.TempDir()
	write(t, outside, map[string]string{"keep.txt": "keep"})
	write(t, dir, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c", "sub/deep/x.txt": "x", "sub/y.txt": "y"})
	run("add", "a.txt")
	run("commit", "-q", "-m", "a")
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	linkTo(t, outside, at("sub/link"))
	linkTo(t, outside, at("away"))
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	for _, name := range []string{"a.txt", "b.txt", "sub/y.txt", "sub/deep/x.txt"} {
		w.s.OpenFile(at(name))
	}
	w.frame()

	// The key asks, and Enter is Cancel.
	f := w.selectFile(at("b.txt"))
	del := func() string {
		w.t.Helper()
		w.key(0, app.KeyDelete, "")
		if w.s.dialog == nil {
			t.Fatal("no question")
		}
		return w.s.dialog.title + "\n" + w.s.dialog.text
	}
	if q := del(); !strings.HasPrefix(q, "Delete b.txt?\nIt is open. Its tab will be closed.\nIt is not in Git.\nIt goes to the ") {
		t.Errorf("the question: %s", q)
	}
	w.key(0, app.KeyEnter, "")
	if w.s.dialog != nil || !there(at("b.txt")) {
		t.Fatal("Enter deleted it")
	}
	del()
	w.key(0, app.KeyTab, "")
	w.key(0, app.KeyEnter, "")
	if there(at("b.txt")) || !there(filepath.Join(trash, "b.txt")) {
		t.Fatal("it is not in the bin")
	}
	if f.Rows.Selected != at("c.txt") || w.s.message != "Deleted b.txt and closed its tab." {
		t.Errorf("selected %v, said %q", f.Rows.Selected, w.s.message)
	}
	if slices.Contains(w.s.TabIDs(), "file:b.txt") || !slices.Contains(w.s.TabIDs(), "file:a.txt") {
		t.Errorf("tabs: %v", w.s.TabIDs())
	}

	// What Git knows of a committed file that was changed.
	write(t, dir, map[string]string{"a.txt": "other"})
	w.selectFile(at("a.txt"))
	if q := del(); !strings.Contains(q, "\nIt has changes that are not committed.\n") {
		t.Errorf("the question: %s", q)
	}
	w.press("Cancel")

	// A link goes alone.
	w.selectFile(at("away"))
	if q := del(); !strings.Contains(q, "Only the link is deleted") {
		t.Errorf("the question: %s", q)
	}
	w.press("Delete")
	if there(at("away")) || !there(filepath.Join(outside, "keep.txt")) {
		t.Fatal("the link stays, or what it points to went")
	}

	// A folder with a file in use stays whole.
	oldHeld := heldOpen
	heldOpen = func(string) string { return at("sub/y.txt") }
	w.selectFile(at("sub"))
	q := del()
	for _, want := range []string{"It holds 3 files and 1 folder.", "2 of them are open. Their tabs will be closed.", "files in it are not in Git."} {
		if !strings.Contains(q, want) {
			t.Errorf("%q is not in the question: %s", want, q)
		}
	}
	w.press("Delete")
	heldOpen = oldHeld
	if !there(at("sub/deep/x.txt")) || w.s.message != "Nothing was deleted: sub/y.txt is in use by a program." {
		t.Fatalf("said %q", w.s.message)
	}

	// No bin after all: a second question, and then for good.
	moveToBin = func(string) error { return app.ErrNoTrash }
	del()
	w.press("Delete")
	if w.s.dialog == nil || !there(at("sub")) {
		t.Fatal("no second question")
	}
	w.press("Delete for good")
	if there(at("sub")) || !there(filepath.Join(outside, "keep.txt")) {
		t.Fatal("the folder stays, or the link in it was followed")
	}
	if got := w.s.message; got != "Deleted sub and closed 2 tabs." {
		t.Errorf("said %q", got)
	}

	// A place without a bin says so at once.
	hasBin = func(string) bool { return false }
	w.selectFile(at("c.txt"))
	if q := del(); !strings.Contains(q, "It will be deleted for good.") {
		t.Errorf("the question: %s", q)
	}
	w.key(0, app.KeyEscape, "")

	// Neither the project nor a repository's own folder.
	w.selectFile(dir)
	w.key(0, app.KeyDelete, "")
	f.askDelete(&fileNode{name: ".git", path: at(".git"), dir: true})
	if w.s.dialog != nil {
		t.Error("asked about the project or .git")
	}
	for _, r := range f.list() {
		has := r.Menu != nil && slices.ContainsFunc(r.Menu(), func(it MenuItem) bool { return it.Label == "Delete..." })
		if has != (r.Key != dir) {
			t.Errorf("%s: Delete in its menu: %v", r.Label, has)
		}
	}
}

// showsFile is a pane that chooses its file itself.
type showsFile struct {
	*demoPane
	file string
	gone int
}

func (p *showsFile) File() string { return p.file }
func (p *showsFile) FileGone()    { p.gone++ }

func TestGoneTabs(t *testing.T) {
	old := goneRest
	t.Cleanup(func() { goneRest = old })
	goneRest = 200 * time.Millisecond

	dir, config, away := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "drive")
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	write(t, dir, map[string]string{"a.txt": "a", "b.txt": "b", "sub/c.txt": "c", "sub/d.txt": "d", "design": "x"})
	write(t, away, map[string]string{"e.txt": "e"})
	w := open(t, Options{Project: dir, ConfigDir: config})
	w.register(FileTool())
	pane, work := &showsFile{demoPane: &demoPane{id: canvasID, title: "Canvas", s: w.s}, file: at("design")}, &draft{unsaved: true}
	w.register(Tool{ID: canvasID, Title: "Canvas", Keeper: work, New: func(Context) (Pane, error) { return pane, nil }})
	w.s.Open(canvasID)
	w.frame()
	for _, name := range []string{at("a.txt"), at("b.txt"), at("sub/c.txt"), at("sub/d.txt"), filepath.Join(away, "e.txt")} {
		w.s.OpenFile(name)
	}
	w.frame()
	has := func(id string) bool { return slices.Contains(w.s.TabIDs(), id) }
	settle := func() {
		time.Sleep(goneRest + 100*time.Millisecond)
		w.send(nil)
		w.s.runPosted()
		w.frame()
	}

	// One that comes back stays, as when a program saves by renaming.
	if err := os.Remove(at("a.txt")); err != nil {
		t.Fatal(err)
	}
	w.s.Refresh()
	if !has("file:a.txt") {
		t.Fatal("closed at once")
	}
	write(t, dir, map[string]string{"a.txt": "new"})
	settle()
	if !has("file:a.txt") || len(w.s.gone.since) != 0 {
		t.Fatal("a file that came back lost its tab")
	}

	// A folder goes with its tabs; a drive that is away takes none; what is
	// not saved stays.
	for _, p := range []string{at("sub"), away, at("design")} {
		if err := os.RemoveAll(p); err != nil {
			t.Fatal(err)
		}
	}
	w.s.Refresh()
	settle()
	if has("file:sub/c.txt") || has("file:sub/d.txt") || !has("file:b.txt") || !has(w.s.fileID(filepath.Join(away, "e.txt"))) {
		t.Errorf("tabs: %v", w.s.TabIDs())
	}
	if w.s.dialog != nil || w.s.message != "2 files are gone, so their tabs were closed. design is gone, but its tab has work that is not saved and stays open." {
		t.Errorf("said %q", w.s.message)
	}
	if !has(canvasID) || pane.gone != 0 {
		t.Fatal("unsaved work was closed")
	}
	w.s.message = ""
	w.s.Refresh()
	if w.s.message != "" {
		t.Errorf("said again: %q", w.s.message)
	}
	work.unsaved = false // given up
	w.s.Refresh()
	if has(canvasID) || pane.gone != 1 || pane.closed != 1 {
		t.Errorf("it stays without work: %+v", pane)
	}

	// After a restart.
	if err := os.Remove(at("b.txt")); err != nil {
		t.Fatal(err)
	}
	w.s.Close()
	s := New(withTools(Options{Project: dir, ConfigDir: config, Sync: true}))
	defer s.Close()
	if ids := s.TabIDs(); slices.Contains(ids, "file:b.txt") || !slices.Contains(ids, "file:a.txt") {
		t.Errorf("after a restart: %v", ids)
	}
}

// TestDeletePictures draws the question, in both themes.
func TestDeletePictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	dir, _ := repository(t)
	bin(t)
	for _, theme := range []string{"dark", "light"} {
		s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
		if err := s.Register(FileTool()); err != nil {
			t.Fatal(err)
		}
		s.OpenFile(filepath.Join(dir, "src", "square.go"))
		c, err := NewCapture(s, 1000, 640, 1)
		if err != nil {
			t.Skip(err)
		}
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		f := s.pane(FilesID).pane.(*files)
		n, _ := f.find(filepath.Join(dir, "src"))
		f.Rows.Selected = n.path
		f.askDelete(n)
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		if err := c.Save(filepath.Join(out, "delete-"+theme+".png")); err != nil {
			t.Fatal(err)
		}
		c.Close()
		s.Close()
	}
}
