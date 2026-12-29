//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// content is a file's, "" without one.
func content(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

// noStages fails if something half copied is left.
func noStages(t *testing.T, dir string) {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range des {
		if strings.HasPrefix(d.Name(), staging) {
			t.Errorf("%s is left", d.Name())
		}
	}
}

// node reports whether something of this name is in the window.
func (w *window) node(name string) bool {
	var has func(n *ui.AccessNode) bool
	has = func(n *ui.AccessNode) bool {
		return n != nil && (n.Name == name || slices.ContainsFunc(n.Children, has))
	}
	return has(w.u.AccessTree())
}

func (w *window) title() string {
	if w.s.dialog == nil {
		return ""
	}
	return w.s.dialog.title
}

// TestPasteFiles copies files and folders into the tree. No test is near the
// user's clipboard: see ownClip.
func TestPasteFiles(t *testing.T) {
	dir, from := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"sub/x.txt": "x", "a.txt": "old"})
	write(t, from, map[string]string{"parts/one.txt": "1", "parts/deep/two.txt": "2", "parts/.git/config": "c", "b.txt": "new b"})
	if err := os.Mkdir(filepath.Join(from, "parts", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	taken := bin(t)
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := open(t, Options{Project: dir})
	if !w.s.ownClip() {
		t.Fatal("the test would use the user's clipboard")
	}
	f := w.s.panes[FilesID].pane.(*files)

	// Nothing there: it says so, and the menu too.
	w.s.setFocus(FilesID)
	f.Rows.Selected = at("sub")
	w.key('v', 0, "c")
	if !strings.Contains(w.s.message, "Only files and folders can be pasted") {
		t.Errorf("it says %q", w.s.message)
	}
	w.secondary(w.find("sub"))
	if it := w.menuItem("Paste"); it.can() || it.Why == "" {
		t.Errorf("Paste with nothing there: %+v", it)
	}
	w.key(0, app.KeyEscape, "")

	// As if copied elsewhere, into the chosen folder.
	w.s.clip.paths = []string{filepath.Join(from, "parts"), filepath.Join(from, "b.txt")}
	w.key('v', 0, "c")
	w.frame()
	if content(at("sub/parts/one.txt")) != "1" || content(at("sub/parts/deep/two.txt")) != "2" || content(at("sub/parts/.git/config")) != "c" ||
		!there(at("sub/parts/empty")) || content(at("sub/b.txt")) != "new b" {
		t.Error("not all of it is there")
	}
	if content(filepath.Join(from, "b.txt")) != "new b" || !there(filepath.Join(from, "parts")) {
		t.Error("the source is gone")
	}
	if f.Rows.Selected != at("sub/parts") || w.s.message != "Copied 2 items into "+w.s.shortPath(at("sub"))+"." {
		t.Errorf("selected %v, says %q", f.Rows.Selected, w.s.message)
	}
	w.find("b.txt")
	noStages(t, at("sub"))

	// Undone after a question, to the bin.
	w.key('z', 0, "c")
	w.frame()
	if w.title() != "Undo the paste?" || !strings.Contains(w.s.dialog.text, "b.txt") {
		t.Fatalf("the question: %+v", w.s.dialog)
	}
	w.press("Cancel")
	if !there(at("sub/b.txt")) {
		t.Fatal("cancelled, and it went")
	}
	w.key('z', 0, "c")
	w.frame()
	w.press("To the " + binName())
	if there(at("sub/b.txt")) || there(at("sub/parts")) || content(filepath.Join(taken, "b.txt")) != "new b" || w.s.pasted != nil {
		t.Error("it is not undone")
	}

	// Within the tree: a file beside itself, by the menu, gets a number.
	w.secondary(w.find("a.txt"))
	w.pressMenu("Copy")
	w.secondary(w.find("a.txt"))
	w.pressMenu("Paste")
	if content(at("a (2).txt")) != "old" || w.title() != "" {
		t.Errorf("beside itself: %q, asks %q", content(at("a (2).txt")), w.title())
	}
	// The Edit menu does the same, on files.
	w.s.setFocus(FilesID)
	f.Rows.Selected = at("sub/x.txt")
	edit := func(label string) MenuItem {
		for _, it := range w.s.editMenu() {
			if it.Label == label {
				return it
			}
		}
		t.Fatalf("no %q", label)
		return MenuItem{}
	}
	edit("Copy").Run()
	f.Rows.Selected = at("a.txt")
	edit("Paste").Run()
	w.frame()
	if content(at("x.txt")) != "x" {
		t.Error("nothing by the Edit menu")
	}

	// A folder is not copied into itself.
	f.Rows.Selected = at("sub")
	w.key('c', 0, "c")
	w.key('v', 0, "c")
	w.frame()
	if w.title() != "It could not be copied" || !strings.Contains(w.s.dialog.text, "into itself") || there(at("sub/sub")) {
		t.Fatalf("into itself: %q, %q, %v, selected %v", w.title(), w.s.message, w.s.clip.paths, f.Rows.Selected)
	}
	w.press("Close")

	// What was cut elsewhere stays there.
	w.s.clip.paths, w.s.clip.cut = []string{filepath.Join(from, "b.txt")}, true
	f.Rows.Selected = at("sub")
	w.key('v', 0, "c")
	if !there(filepath.Join(from, "b.txt")) || content(at("sub/b.txt")) != "new b" || !strings.HasSuffix(w.s.message, "What was cut stays where it was.") {
		t.Errorf("cut: %q", w.s.message)
	}
}

func TestPasteOverNames(t *testing.T) {
	dir, from := t.TempDir(), t.TempDir()
	taken := bin(t)
	names := []string{"a.txt", "b.txt", "c.txt", "d.txt", "kind"}
	write(t, dir, map[string]string{"a.txt": "old a", "b.txt": "old b", "c.txt": "old c", "d.txt": "old d", "kind/in.txt": "k"})
	write(t, from, map[string]string{"a.txt": "new a", "b.txt": "new b", "c.txt": "new c", "d.txt": "new d", "kind": "a file"})
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := open(t, Options{Project: dir})
	paste := func(names ...string) {
		var paths []string
		for _, n := range names {
			paths = append(paths, filepath.Join(from, n))
		}
		w.s.copyInto(dir, paths, false)
		w.frame()
	}

	// Cancel is for all of it.
	paste("a.txt", "b.txt")
	if w.title() != "a.txt is there already" || !strings.Contains(w.s.dialog.text, "There now: 5 ") {
		t.Fatalf("the question: %+v", w.s.dialog)
	}
	w.press("Cancel")
	if content(at("a.txt")) != "old a" || there(at("a (2).txt")) || w.s.copying != nil {
		t.Fatal("cancelled, and something was done")
	}

	// One answer each. The one that can't be replaced doesn't offer it.
	paste(names...)
	w.press("Keep both")
	w.press("Replace")
	w.press("Skip")
	w.press("Replace")
	if w.title() != "kind is there already" || w.node("Replace") || !strings.Contains(w.s.dialog.text, "It is a folder, and the new one is a file.") {
		t.Fatalf("the last question: %+v", w.s.dialog)
	}
	if content(at("b.txt")) != "old b" {
		t.Fatal("it writes before the last answer")
	}
	w.press("Keep both")
	for name, want := range map[string]string{"a.txt": "old a", "a (2).txt": "new a", "b.txt": "new b", "c.txt": "old c", "c (2).txt": "", "d.txt": "new d", "kind/in.txt": "k", "kind (2)": "a file"} {
		if got := content(at(name)); got != want {
			t.Errorf("%s has %q, not %q", name, got, want)
		}
	}
	if content(filepath.Join(taken, "b.txt")) != "old b" || content(filepath.Join(taken, "d.txt")) != "old d" {
		t.Error("the old ones are not in the bin")
	}

	// One for all. What can't be replaced stays, and gets company.
	os.Remove(filepath.Join(taken, "b.txt"))
	paste("a.txt", "b.txt", "kind")
	w.press("Do the same for the other 2 that are there already")
	w.press("Replace")
	if w.title() != "" || content(at("a.txt")) != "new a" || content(at("b.txt")) != "new b" || content(at("kind/in.txt")) != "k" || content(at("kind (3)")) != "a file" {
		t.Errorf("for all: asks %q", w.title())
	}

	// The bin refuses: the old one stays, and the new one is there too.
	moveToBin = func(string) error { return app.ErrNoTrash }
	paste("c.txt")
	w.press("Replace")
	w.frame()
	if content(at("c.txt")) != "old c" || content(at("c (2).txt")) != "new c" || w.title() != "Copied, but not all as you wanted" {
		t.Errorf("without the bin: %q", w.title())
	}
	noStages(t, dir)
}

// TestPasteLosesPlace: the old one is in the bin, and then the new one does not
// get the name. The user hears where both are.
func TestPasteLosesPlace(t *testing.T) {
	for _, all := range []bool{false, true} {
		dir, from := t.TempDir(), t.TempDir()
		taken := bin(t)
		write(t, dir, map[string]string{"a.txt": "old a"})
		write(t, from, map[string]string{"a.txt": "new a"})
		a := filepath.Join(dir, "a.txt")
		was := placeFile
		placeFile = func(at, to string) error {
			if all || to == a {
				return &os.LinkError{Op: "rename", Old: at, New: to, Err: os.ErrPermission}
			}
			return was(at, to)
		}
		w := open(t, Options{Project: dir})
		w.s.copyInto(dir, []string{filepath.Join(from, "a.txt")}, false)
		w.frame()
		w.press("Replace")
		w.frame()
		placeFile = was
		if content(filepath.Join(taken, "a.txt")) != "old a" || there(a) {
			t.Fatal("the old one is not in the bin")
		}
		if w.s.dialog == nil {
			t.Fatal("nothing is said")
		}
		text := w.s.dialog.text
		if all {
			contains(t, text, "a.txt: ", "The old one is in the "+binName()+".")
		} else {
			contains(t, text, "a.txt is in the "+binName(), "It is a (2).txt.")
		}
		if got := content(filepath.Join(dir, "a (2).txt")); got != "new a" && !all || got != "" && all {
			t.Errorf("all %v: the new one has %q", all, got)
		}
		noStages(t, dir)
	}
}

func TestPasteLeavesOut(t *testing.T) {
	dir, from := t.TempDir(), t.TempDir()
	write(t, from, map[string]string{"parts/one.txt": "1", "parts/two.txt": "2", "far/away.txt": "far"})
	linkTo(t, filepath.Join(from, "far"), filepath.Join(from, "parts", "link"))
	linkTo(t, filepath.Join(from, "far"), filepath.Join(from, "alone"))
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := open(t, Options{Project: dir})
	if runtime.GOOS == "windows" { // a file that another program has for itself
		lock(t, filepath.Join(from, "parts", "two.txt"))
	}
	w.s.copyInto(dir, []string{filepath.Join(from, "parts"), filepath.Join(from, "alone"), filepath.Join(from, "gone.txt"), filepath.VolumeName(from) + string(filepath.Separator)}, false)
	w.frame()
	if w.title() != "Not everything could be copied" {
		t.Fatalf("%q", w.title())
	}
	want := []string{filepath.Join("parts", "link") + ": It is a link", "alone: It is a link", "gone.txt: ", "A whole drive"}
	if runtime.GOOS == "windows" {
		want = append(want, filepath.Join("parts", "two.txt")+": Another program keeps it")
	}
	for _, x := range want {
		if !strings.Contains(w.s.dialog.text, x) {
			t.Errorf("no word of %q in %q", x, w.s.dialog.text)
		}
	}
	if content(at("parts/one.txt")) != "1" || there(at("parts/link")) || there(at("alone")) {
		t.Error("the rest is not there, or a link is")
	}
	w.press("Close")
	noStages(t, dir)
}

func TestDropFiles(t *testing.T) {
	dir, from := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"sub/x.txt": "x", "a.txt": "a"})
	write(t, from, map[string]string{"n.txt": "n", "m.txt": "m"})
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	w := open(t, Options{Project: dir})
	f := w.s.panes[FilesID].pane.(*files)
	drag := func(over bool, x, y float32, names ...string) bool {
		var paths []string
		for _, n := range names {
			paths = append(paths, filepath.Join(from, n))
		}
		d := app.FileDrag{Over: over}
		d.X, d.Y, d.Paths = x, y, paths
		took := w.u.DragFiles(d)
		w.frame()
		return took
	}
	x, y := w.find("sub")
	if !drag(true, x, y, "n.txt") || f.over != at("sub") {
		t.Errorf("over sub: %q", f.over)
	}
	marked := 0
	for i := range f.Rows.rows {
		if f.Rows.marked(&f.Rows.rows[i]) {
			marked++
		}
	}
	if marked != 1 {
		t.Errorf("%d rows are marked", marked)
	}
	ax, ay := w.find("a.txt")
	if !drag(true, ax, ay, "n.txt") || f.over != dir {
		t.Errorf("over a file: %q", f.over)
	}
	if drag(false, 0, 0); f.over != "" {
		t.Error("it has left, and the mark is there")
	}
	drag(true, x, y, "n.txt")
	w.u.DropFiles(app.FileDrop{X: x, Y: y, Paths: []string{filepath.Join(from, "n.txt")}})
	w.frame()
	if content(at("sub/n.txt")) != "n" || f.over != "" {
		t.Error("nothing was dropped into sub")
	}
	r := w.s.arr.Panels[0].Rect // the free part below
	w.u.DropFiles(app.FileDrop{X: r.X + 60, Y: r.Y + r.H - 30, Paths: []string{filepath.Join(from, "m.txt")}})
	w.frame()
	if content(at("m.txt")) != "m" {
		t.Error("nothing was dropped into the project's folder")
	}
}

// TestCopyStops: a copy goes on beside the window, says how far it is, and can
// be stopped, with the button and with the project.
func TestCopyStops(t *testing.T) {
	dir, from := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(from, "big.bin"), make([]byte, 64<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	old := copyBarAfter
	copyBarAfter = 0
	t.Cleanup(func() { copyBarAfter = old })
	w := open(t, Options{Project: dir})
	w.s.opts.Sync = false
	var many []string
	for range 40 { // 2.5 GB, of which little gets written
		many = append(many, filepath.Join(from, "big.bin"))
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("no %s", what)
			}
			w.send(nil)
		}
	}
	w.s.copyInto(dir, many, false)
	until("Stop button", func() bool { return w.s.copying != nil && w.s.copying.name.Load() != nil && w.node("Stop") })
	w.s.FilesChanged()
	until("reading", func() bool { return !w.s.panes[FilesID].pane.(*files).root.reading })
	for _, r := range w.s.panes[FilesID].pane.(*files).list() {
		if strings.HasPrefix(r.Label, staging) {
			t.Error("the tree shows what is half copied")
		}
	}
	w.press("Stop")
	until("end", func() bool { return w.s.copying == nil })
	if !strings.HasPrefix(w.s.message, "Stopped. ") {
		t.Errorf("it says %q", w.s.message)
	}
	noStages(t, dir)

	w.s.copyInto(dir, many, false)
	until("copying", func() bool { return w.s.copying != nil && w.s.copying.name.Load() != nil })
	w.s.Close()
	noStages(t, dir)
}

func TestNumbered(t *testing.T) {
	var got []string
	for _, n := range []string{"a.txt", ".env", "x.tar.gz", "none"} {
		got = append(got, numbered(n, 2, false))
	}
	got = append(got, numbered("v1.2", 3, true), numbered("a.txt", 1, false))
	if want := []string{"a (2).txt", ".env (2)", "x.tar (2).gz", "none (2)", "v1.2 (3)", "a.txt"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
