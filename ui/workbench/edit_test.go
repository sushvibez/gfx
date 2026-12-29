//go:build linux || windows

package workbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// editing is a window with one file open.
func editing(t *testing.T, name, text string) (*window, *filePane, string) {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, map[string]string{name: text})
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	path := filepath.Join(dir, name)
	w.s.OpenFile(path)
	w.frame()
	return w, w.document("file:" + name), path
}

func onDisk(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("the file has %q, want %q", b, want)
	}
}

// later writes a file as another program would, with a time that differs.
func later(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(time.Minute)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// TestEditFile types into a file, saves it, and looks at every byte.
func TestEditFile(t *testing.T) {
	const was = "one\r\ntwo\nthree\xff\r\nlast"
	w, f, path := editing(t, "a.txt", was)
	if f.ends != "LF and CRLF" {
		t.Errorf("line ends %q", f.ends)
	}
	if w.s.RunCommand("file.save") || w.s.RunCommand("file.saveAll") {
		t.Error("there is nothing to save, and Save is offered")
	}
	w.key(0, app.KeyEnd, "")
	w.typed("s")
	if !f.doc.Dirty() || !w.s.unsaved("file:a.txt") {
		t.Fatal("typing did not change the text")
	}
	onDisk(t, path, was)
	w.key('s', 0, "c")
	onDisk(t, path, strings.Replace(was, "one", "ones", 1))
	if f.doc.Dirty() || w.s.unsaved("file:a.txt") {
		t.Error("it is saved and has the mark")
	}
	w.key('z', 0, "c")
	if !f.doc.Dirty() {
		t.Error("undo after saving is no change")
	}
	w.key('y', 0, "c")
	if f.doc.Dirty() {
		t.Error("as saved again, and it has the mark")
	}
	// The workbench's own keys still work, and Tab types.
	w.key(0, app.KeyTab, "")
	if !strings.HasPrefix(f.doc.String(), "ones ") || w.s.focus != "file:a.txt" {
		t.Errorf("Tab: %q", f.doc.String())
	}
	w.key('z', 0, "c")

	// Find and replace.
	w.key('h', 0, "c")
	w.typed("two")
	w.find("Replace with")
	w.key(0, app.KeyEscape, "")
	if f.doc.Dirty() {
		t.Error("what was typed into the search went into the text")
	}
}

// TestCloseUnsaved: a tab with unsaved work asks before it closes.
func TestCloseUnsaved(t *testing.T) {
	w, f, path := editing(t, "a.txt", "text")
	w.typed("my ")
	w.key('w', 0, "c")
	if w.s.dialog == nil || w.s.dialog.text != "a.txt has changes that are not saved." {
		t.Fatalf("closing did not ask: %+v", w.s.dialog)
	}
	w.press("Cancel")
	if len(w.tabs()) != 1 || f.doc.String() != "my text" || w.s.mayClose() {
		t.Fatal("cancel lost the tab or the text, or the window would close")
	}
	w.key(0, app.KeyEscape, "") // mayClose asked
	w.press("Close a.txt")
	w.press("Save")
	onDisk(t, path, "my text")
	if len(w.tabs()) != 0 {
		t.Fatal("saved, and it stays")
	}
	w.s.OpenFile(path)
	w.frame()
	w.typed("no ")
	w.press("Close a.txt")
	w.press("Don't save")
	onDisk(t, path, "my text")
	if len(w.tabs()) != 0 || !w.s.mayClose() {
		t.Fatal("given up, and it stays")
	}
}

// TestSaveAll saves the tabs that don't show too.
func TestSaveAll(t *testing.T) {
	w, _, path := editing(t, "a.txt", "a")
	w.typed("1")
	b := filepath.Join(filepath.Dir(path), "b.txt")
	later(t, b, "b")
	w.s.OpenFile(b)
	w.frame()
	w.typed("2")
	w.key('s', 0, "cs")
	onDisk(t, path, "1a")
	onDisk(t, b, "2b")
	if len(w.s.allKeepers()) != 0 {
		t.Error("something is still unsaved")
	}
}

// TestChangedElsewhere: another program writes the file while it is edited.
func TestChangedElsewhere(t *testing.T) {
	w, f, path := editing(t, "a.txt", "one\ntwo\n")
	// Nothing unsaved: it is taken over, the cursor stays, undo goes back.
	w.key(0, app.KeyDown, "")
	later(t, path, "zero\none\ntwo\n")
	w.s.Refresh()
	w.frame()
	if line, _ := f.text.Caret(); f.doc.String() != "zero\none\ntwo\n" || line != 3 {
		t.Fatalf("%q, line %d", f.doc.String(), line)
	}
	w.typed("my ")
	later(t, path, "other\n")
	w.key('s', 0, "c")
	onDisk(t, path, "other\n") // nothing is written over
	w.press("Keep mine")
	if w.named("Keep mine") {
		t.Fatal("decided, and it still asks")
	}
	w.key('s', 0, "c")
	onDisk(t, path, "zero\none\nmy two\n")

	w.typed("x")
	later(t, path, "theirs\n")
	w.s.Refresh()
	w.frame()
	// Saving before the decision, also from the question of closing.
	w.key('s', 0, "c")
	w.press("Close a.txt")
	w.press("Save")
	onDisk(t, path, "theirs\n")
	if len(w.tabs()) != 1 {
		t.Fatal("it was not saved, and closed")
	}
	w.press("Take theirs")
	if f.doc.String() != "theirs\n" || f.doc.Dirty() {
		t.Fatalf("%q", f.doc.String())
	}
	w.key('z', 0, "c")
	if !strings.Contains(f.doc.String(), "my xtwo") {
		t.Error("undo does not bring back what was mine")
	}
}

// TestGoneWhileEdited: the tab of a deleted file with unsaved work stays, and
// saving makes the file again.
func TestGoneWhileEdited(t *testing.T) {
	w, f, path := editing(t, "a.txt", "text")
	w.typed("my ")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w.s.Refresh()
	w.s.gone.since["file:a.txt"] = time.Now().Add(-time.Hour)
	w.s.checkGone()
	w.frame()
	if !f.gone || len(w.tabs()) != 1 {
		t.Fatal("the unsaved text is gone too")
	}
	w.key('s', 0, "c")
	onDisk(t, path, "my text")
	if f.gone || f.doc.Dirty() {
		t.Error("saved, and it is still said to be gone")
	}
}

// TestReadOnlyFiles: what can't be edited says why.
func TestReadOnlyFiles(t *testing.T) {
	w, f, path := editing(t, "a.txt", "text")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	w.s.Refresh()
	w.frame()
	w.typed("x")
	if f.doc.Dirty() || f.locked != "Read only: the file is marked as that." || w.s.RunCommand("file.save") {
		t.Errorf("a read-only file was changed, or says %q", f.locked)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	w.s.Refresh()
	w.frame()
	w.typed("x")
	if f.doc.String() != "xtext" {
		t.Errorf("it may be written again: %q, %q", f.doc.String(), f.locked)
	}

	big := filepath.Join(filepath.Dir(path), "big.txt")
	h, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.WriteString(strings.Repeat("a line of text\n", 1000)); err != nil {
		t.Fatal(err)
	}
	if err := h.Truncate(maxText + 1); err != nil {
		t.Fatal(err)
	}
	h.Close()
	w.s.OpenFile(big)
	w.frame()
	g := w.document("file:big.txt")
	if g.doc != nil || g.text == nil || !strings.HasPrefix(g.locked, "Read only: it has 64.0 MB") {
		t.Errorf("a file too large: %q", g.locked)
	}
	// Nothing makes the file on disk what is shown of it.
	w.typed("x")
	w.key('s', 0, "c")
	if st, err := os.Stat(big); err != nil || st.Size() != maxText+1 || g.toSave() || w.s.RunCommand("file.save") {
		t.Errorf("the file is %v now, %v", st, err)
	}
}

// TestCutPage: a viewer gets no more than the beginning of a large file, and
// its page says so, also if it can make nothing of that.
func TestCutPage(t *testing.T) {
	dir := t.TempDir()
	w := open(t, Options{Project: dir})
	fails := false
	w.register(FileTool(Viewer{Name: "page", Exts: []string{".md"}, New: func(d Document) (DocumentView, error) {
		if len(d.Data) != maxText {
			t.Errorf("the viewer gets %d bytes", len(d.Data))
		}
		if fails {
			return nil, errors.New("It ends in the middle.")
		}
		return cutPage{}, nil
	}}))
	for _, name := range []string{"a.md", "b.md"} {
		path := filepath.Join(dir, name)
		h, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.WriteString(strings.Repeat("a line of text\n", 1000)); err != nil {
			t.Fatal(err)
		}
		if err := h.Truncate(maxText + 1<<20); err != nil {
			t.Fatal(err)
		}
		h.Close()
		fails = name == "b.md"
		w.s.OpenFile(path)
		w.frame()
		w.frame()
		const says = "This file has 65.0 MB, and only the first 64.0 MB are read: its end is missing here."
		f := w.document("file:" + name)
		if f.cut() != says || (f.pageE != "") != fails || !fails && !w.named(says) {
			t.Errorf("%s does not say that it is cut: %q, %q", name, f.cut(), f.pageE)
		}
		if w.s.RunCommand("file.save") {
			t.Errorf("%s can be saved", name)
		}
	}
}

type cutPage struct{}

func (cutPage) View() ui.Element            { return ui.Div() }
func (cutPage) HandleKey(app.KeyEvent) bool { return false }
func (cutPage) Update([]byte) error         { return nil }
func (cutPage) Close() error                { return nil }

// TestEncodings: a letter that the file's encoding does not have asks.
func TestEncodings(t *testing.T) {
	w, f, path := editing(t, "a.txt", "caf\xe9")
	if !strings.Contains(f.Status(), "Windows-1252") {
		t.Fatalf("status %q", f.Status())
	}
	w.typed("é")
	w.key('s', 0, "c")
	onDisk(t, path, "\xe9caf\xe9")
	w.typed("日")
	w.key('s', 0, "c")
	onDisk(t, path, "\xe9caf\xe9")
	w.press("Save as UTF-8")
	onDisk(t, path, "é日café")
}

// TestPageOfEdits: a page shows what is typed, saved or not.
func TestPageOfEdits(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.page": "one"})
	w := open(t, Options{Project: dir})
	p := &testPage{}
	w.register(FileTool(Viewer{Name: "page", Exts: []string{".page"}, New: func(d Document) (DocumentView, error) { p.text = string(d.Data); return p, nil }}))
	w.s.OpenFile(filepath.Join(dir, "a.page"))
	w.frame()
	if p.text != "one" {
		t.Fatalf("the page has %q", p.text)
	}
	w.press("Show the text")
	w.typed("x")
	w.press("Show the page")
	if p.text != "xone" {
		t.Errorf("the page has %q", p.text)
	}
	later(t, filepath.Join(dir, "a.page"), "two")
	w.s.Refresh()
	w.frame()
	w.find("Take theirs") // the page asks too
}

type testPage struct{ text string }

func (p *testPage) View() ui.Element            { return ui.Div().Grow() }
func (p *testPage) HandleKey(app.KeyEvent) bool { return false }
func (p *testPage) Update(b []byte) error       { p.text = string(b); return nil }
func (p *testPage) Close() error                { return nil }

// TestLongFile edits 100,000 lines with a mixture of line ends and bytes that
// are no letters: what was not touched stays as it was.
func TestLongFile(t *testing.T) {
	var b strings.Builder
	for i := range 100_000 {
		fmt.Fprintf(&b, "line %d, \tünd \xff mehr  ", i+1)
		switch i % 5 {
		case 0:
			b.WriteString("\r\n")
		case 1:
			b.WriteString("\r\n\n")
		default:
			b.WriteString("\n")
		}
	}
	b.WriteString("no line end")
	was := b.String()
	w, f, path := editing(t, "long.txt", was)
	if f.locked != "" {
		t.Fatal(f.locked)
	}
	w.s.OpenLine(path, 60_000)
	w.frame()
	w.typed("new ")
	line, _ := f.text.Caret()
	at := 0
	for range line - 1 {
		at += strings.IndexByte(was[at:], '\n') + 1
	}
	w.key('s', 0, "c")
	now := was[:at] + "new " + was[at:]
	onDisk(t, path, now)
	w.key(0, app.KeyEnd, "c")
	w.typed("!")
	w.key('s', 0, "c")
	onDisk(t, path, now+"!")
	for range 5 {
		w.key('z', 0, "c")
	}
	w.key('s', 0, "c")
	onDisk(t, path, was)
}

// TestOpenAt goes to a letter in a line.
func TestOpenAt(t *testing.T) {
	w, f, path := editing(t, "a.txt", "one\nzwölf Äpfel\nend")
	for _, x := range []struct{ line, column, wantL, wantC int }{{2, 7, 2, 7}, {2, 99, 2, 12}, {3, 0, 3, 1}, {99, 1, 3, 1}} {
		w.s.OpenAt(path, x.line, x.column)
		w.frame()
		if l, c := f.text.Caret(); l != x.wantL || c != x.wantC {
			t.Errorf("%d:%d is at %d:%d", x.line, x.column, l, c)
		}
	}
}
