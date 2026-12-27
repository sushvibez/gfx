//go:build linux || windows

package workbench

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// The editor against accidents: files that cannot be written, tabs that
// close with several unsaved texts, two tabs on one file, and replacing in
// files that change.

// unsavedIn is a window with two projects, each with two unsaved files.
func unsavedIn(t *testing.T) (x *site, dirs []string) {
	t.Helper()
	dirs = folders(t, "alpha", "beta")
	x = newSite(t, dirs[0])
	for i, d := range dirs {
		if i > 0 {
			x.s.OpenProject(d)
			x.frame()
		}
		write(t, d, map[string]string{"a.txt": "a\r\n", "b.txt": "b"})
		x.register(FileTool())
		for _, n := range []string{"a.txt", "b.txt"} {
			x.s.OpenFile(filepath.Join(d, n))
			x.frame()
			x.typed("my ")
		}
	}
	return x, dirs
}

func all(t *testing.T, dirs []string, a, b string) {
	t.Helper()
	for _, d := range dirs {
		onDisk(t, filepath.Join(d, "a.txt"), a)
		onDisk(t, filepath.Join(d, "b.txt"), b)
	}
}

// TestLeaveUnsaved: the window closes with four unsaved files in two
// projects, by itself and for an update, with each answer.
func TestLeaveUnsaved(t *testing.T) {
	for _, how := range []string{"Exit", "Update"} {
		for _, answer := range []string{"Cancel", "Save", "Don't save"} {
			t.Run(how+", "+answer, func(t *testing.T) {
				x, dirs := unsavedIn(t)
				went := false
				if how == "Exit" {
					x.win.Quit()
				} else {
					x.win.QuitThen("Update", func() { went = true })
				}
				x.frame()
				d := x.s.dialog
				if d == nil {
					t.Fatal("no question")
				}
				for _, n := range []string{"alpha: a.txt", "alpha: b.txt", "beta: a.txt", "beta: b.txt"} {
					if !strings.Contains(d.text, n) {
						t.Errorf("the question does not name %s: %q", n, d.text)
					}
				}
				x.press(answer)
				switch answer {
				case "Save":
					all(t, dirs, "my a\r\n", "my b")
				default:
					all(t, dirs, "a\r\n", "b")
				}
				if gone := answer != "Cancel"; x.win.closing != gone || how == "Update" && went != gone {
					t.Errorf("it closes: %v, the update begins: %v", x.win.closing, went)
				}
				if answer == "Cancel" && len(x.s.allKeepers()) != 4 {
					t.Errorf("%d are unsaved after Cancel", len(x.s.allKeepers()))
				}
			})
		}
	}
	t.Run("a project, Don't save", func(t *testing.T) {
		x, dirs := unsavedIn(t)
		x.s.RunCommand("project.close")
		x.frame()
		x.press("Don't save")
		all(t, dirs, "a\r\n", "b")
		if n := len(x.win.Current().allKeepers()); n != 2 {
			t.Errorf("%d are unsaved in the other project, want 2", n)
		}
	})
}

// TestSaveFailsInTheMiddle: one of the files cannot be written. Nothing
// closes, and what is not saved is still unsaved.
func TestSaveFailsInTheMiddle(t *testing.T) {
	x, dirs := unsavedIn(t)
	stuck := filepath.Join(dirs[0], "b.txt")
	if err := os.Chmod(stuck, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o644) })
	x.win.Quit()
	x.frame()
	x.press("Save")
	if x.win.closing || !strings.Contains(x.s.message, "b.txt") {
		t.Errorf("it closes: %v; it says %q", x.win.closing, x.s.message)
	}
	onDisk(t, stuck, "b")
	unsaved := 0
	for _, wb := range x.win.Workbenches() {
		for _, h := range wb.panes {
			f, ok := h.pane.(*filePane)
			if !ok {
				continue
			}
			b, _ := os.ReadFile(f.path)
			if f.doc.Dirty() {
				unsaved++
			}
			if !strings.HasPrefix(f.doc.String(), "my ") || f.doc.Dirty() == (string(b) == f.doc.String()) {
				t.Errorf("%s: %q in the tab, unsaved %v, %q on disk", f.path, f.doc.String(), f.doc.Dirty(), b)
			}
		}
	}
	if unsaved == 0 {
		t.Error("nothing is unsaved")
	}
	if err := os.Chmod(stuck, 0o644); err != nil {
		t.Fatal(err)
	}
	x.win.Quit()
	x.frame()
	x.press("Save")
	all(t, dirs, "my a\r\n", "my b")
	if !x.win.closing {
		t.Error("everything is saved, and it does not close")
	}
}

// TestPlaceOfFileTaken: the file has become a folder, or its folder is gone.
func TestPlaceOfFileTaken(t *testing.T) {
	for _, what := range []string{"a folder", "no folder"} {
		t.Run(what, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"in/a.txt": "text"})
			w := open(t, Options{Project: dir})
			w.register(FileTool())
			path := filepath.Join(dir, "in", "a.txt")
			w.s.OpenFile(path)
			w.frame()
			f := w.document("file:in/a.txt")
			w.typed("my ")
			if err := os.RemoveAll(filepath.Dir(path)); err != nil {
				t.Fatal(err)
			}
			if what == "a folder" {
				write(t, dir, map[string]string{"in/a.txt/x": "x"})
			}
			w.s.Refresh()
			w.frame()
			w.key('s', 0, "c")
			if !strings.Contains(w.s.message, "Not saved") {
				t.Errorf("it says %q", w.s.message)
			}
			w.press("Close a.txt")
			w.press("Save")
			if len(w.tabs()) != 1 || f.doc == nil || f.doc.String() != "my text" || !f.doc.Dirty() {
				t.Fatal("the text is lost")
			}
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			w.key('s', 0, "c")
			onDisk(t, path, "my text")
		})
	}
}

// TestOneFileTwoTabs: the same file by two paths, each tab with a text of its
// own. The second save asks.
func TestOneFileTwoTabs(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	write(t, outside, map[string]string{"a.txt": "text"})
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("no links here: ", err)
	}
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	path := filepath.Join(outside, "a.txt")
	w.s.OpenFile(filepath.Join(link, "a.txt"))
	w.frame()
	w.typed("one ")
	w.s.OpenFile(path)
	w.frame()
	if len(w.tabs()) != 2 {
		t.Skipf("one tab: %v", w.tabs())
	}
	w.typed("two ")
	w.key('S', 0, "cs")
	b, _ := os.ReadFile(path)
	if len(w.s.allKeepers()) != 1 || string(b) != "one text" && string(b) != "two text" {
		t.Errorf("%d unsaved, %q on disk", len(w.s.allKeepers()), b)
	}
}

// TestCaseOfName: another spelling of the same name on Windows.
func TestCaseOfName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("two names are two files here")
	}
	w, _, path := editing(t, "a.txt", "text")
	w.typed("one ")
	w.s.OpenFile(filepath.Join(filepath.Dir(path), "A.TXT"))
	w.frame()
	if n := len(w.tabs()); n == 2 {
		w.typed("two ")
		w.key('S', 0, "cs")
		b, _ := os.ReadFile(path)
		if len(w.s.allKeepers()) != 1 {
			t.Errorf("%d unsaved, %q on disk", len(w.s.allKeepers()), b)
		}
	}
	t.Logf("%d tabs", len(w.tabs()))
}

// TestAgentAgainAndAgain: several changes in a row, some between the question
// and its answer.
func TestAgentAgainAndAgain(t *testing.T) {
	w, f, path := editing(t, "a.txt", "one")
	w.typed("my ")
	look := func() { w.s.Refresh(); w.frame() }
	later(t, path, "second")
	look()
	later(t, path, "the third")
	w.press("Keep mine") // it was asked about the second
	w.key('s', 0, "c")
	onDisk(t, path, "the third")
	w.press("Take theirs")
	if f.doc.String() != "the third" {
		t.Errorf("taken: %q", f.doc.String())
	}
	w.key('z', 0, "c")
	if f.doc.String() != "my one" {
		t.Errorf("undone: %q", f.doc.String())
	}
	later(t, path, "4")
	look()
	later(t, path, "") // empty for a moment, as some programs write
	look()
	later(t, path, "fifth and last")
	look()
	if f.doc.String() != "my one" {
		t.Fatalf("the unsaved text is %q", f.doc.String())
	}
	w.press("Keep mine")
	w.key('s', 0, "c")
	onDisk(t, path, "my one")
}

// TestReplaceWithTrouble: a file that may not be written, one that changes
// after the search, one that is unsaved in another project's tab, and what
// must not be touched at all.
func TestReplaceWithTrouble(t *testing.T) {
	w, dir := searching(t, map[string]string{"a.txt": "old a", "b.txt": "old b", "c.txt": "old c", "d.txt": "old d",
		".gitignore": "ignored.txt\n", "ignored.txt": "old i", ".git/config": "old g", "sub/.git/HEAD": "old g", "sub/e.txt": "old e", "bin": "old\x00"})
	outside := t.TempDir()
	write(t, outside, map[string]string{"o.txt": "old o"})
	linked := os.Symlink(outside, filepath.Join(dir, "link")) == nil
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w.s.OpenFile(at("d.txt")) // open and as saved
	w.frame()
	w.key('H', 0, "cs")
	f := w.finder()
	w.typed("old")
	f.with.SetText("new")
	w.frame()
	w.key(0, app.KeyEnter, "")
	w.searched()
	w.press("Replace 5")
	later(t, at("b.txt"), "changed, old b")
	if err := os.Chmod(at("c.txt"), 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(at("c.txt"), 0o644) })
	w.press("Replace")
	w.searched()
	for name, want := range map[string]string{"a.txt": "new a", "b.txt": "changed, old b", "c.txt": "old c", "d.txt": "new d", "sub/e.txt": "new e",
		"ignored.txt": "old i", ".git/config": "old g", "sub/.git/HEAD": "old g", "bin": "old\x00"} {
		onDisk(t, at(name), want)
	}
	onDisk(t, filepath.Join(outside, "o.txt"), "old o")
	if !strings.Contains(f.says, "2 files left as it was") && !strings.Contains(f.says, "2 files left") {
		t.Errorf("it says %q", f.says)
	}
	t.Logf("%q; a link to outside was there: %v", f.says, linked)
	w.s.Open("file:d.txt")
	w.s.Refresh()
	w.frame()
	w.key('z', 0, "c")
	if d := w.document("file:d.txt"); d.doc.String() != "old d" || !d.doc.Dirty() {
		t.Errorf("undo in a tab gives %q", d.doc.String())
	}
}

// TestKeysStayInTheirPane: what is typed goes to the pane with the keyboard,
// through every way of changing it.
func TestKeysStayInTheirPane(t *testing.T) {
	w, _, path := editing(t, "a.txt", "a")
	b := filepath.Join(filepath.Dir(path), "b.txt")
	write(t, filepath.Dir(path), map[string]string{"b.txt": "b"})
	w.register(SearchTool())
	w.s.OpenFile(b)
	w.frame()
	text := func(name string) string { return w.document("file:" + name).doc.String() }
	w.typed("1")
	w.s.Open("file:a.txt")
	w.typed("2")
	w.key('F', 0, "cs")
	w.typed("3")
	w.key(0, app.KeyEscape, "")
	w.typed("4")
	w.s.Open("file:b.txt")
	w.key('w', 0, "c") // the question of b
	w.typed("5")
	w.press("Cancel")
	if got := fmt.Sprint(text("a.txt"), " ", text("b.txt")); got != "2a 1b" {
		t.Errorf("the texts are %q", got)
	}
}
