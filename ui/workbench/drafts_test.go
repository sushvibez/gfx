//go:build linux || windows

package workbench

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/drafts"
)

// drafting is a window on a folder that keeps copies.
func drafting(t *testing.T, dir, kept string) *window {
	t.Helper()
	w := open(t, Options{Project: dir, Drafts: kept})
	w.register(FileTool())
	return w
}

func (w *window) type1(name, text string) *filePane {
	w.t.Helper()
	w.s.OpenFile(filepath.Join(w.s.project, name))
	w.frame()
	w.typed(text)
	f := w.document("file:" + name)
	f.keepDraft() // the pause
	return f
}

// crash ends a window's hold on its copies as the end of its program does.
func (w *window) crash() {
	w.s.drafts.own.Close()
	w.s.drafts.own = nil
}

// copies are the texts of the copies on disk, whoever has them.
func copies(t *testing.T, kept string) (out []string) {
	t.Helper()
	list, err := filepath.Glob(filepath.Join(kept, "*", "*", "*.draft"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, _ := strings.Cut(string(b), "\n")
		_, text, _ := strings.Cut(rest, "\n")
		out = append(out, text)
	}
	slices.Sort(out)
	return out
}

func wantCopies(t *testing.T, kept, when string, want ...string) {
	t.Helper()
	if got := copies(t, kept); !slices.Equal(got, want) {
		t.Fatalf("%s the copies are %q, want %q", when, got, want)
	}
}

// inFolder: nothing is made in the project.
func inFolder(t *testing.T, dir string, want ...string) {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range list {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("the project has %q, want %q", got, want)
	}
}

// TestDraftComesAndGoes: a copy while there is something unsaved, and only then.
func TestDraftComesAndGoes(t *testing.T) {
	dir, kept := t.TempDir(), filepath.Join(t.TempDir(), "kept")
	write(t, dir, map[string]string{"a.txt": "one\n", "b.txt": "two\n"})
	w := drafting(t, dir, kept)
	f := w.type1("a.txt", "x")
	wantCopies(t, kept, "after typing", "xone\n")
	onDisk(t, f.path, "one\n")
	inFolder(t, dir, "a.txt", "b.txt")

	w.typed("y")
	if f.draft.since.IsZero() || f.draft.timer == nil {
		t.Error("nothing waits for the pause")
	}
	w.key('s', 0, "c")
	wantCopies(t, kept, "after saving")
	onDisk(t, f.path, "xyone\n")

	w.typed("z")
	f.keepDraft()
	wantCopies(t, kept, "after more typing", "xyzone\n")
	w.key('z', 0, "c")
	f.keepDraft()
	wantCopies(t, kept, "after undoing it")

	w.typed("q")
	f.keepDraft()
	g := w.type1("b.txt", "r")
	wantCopies(t, kept, "of two files", "rtwo\n", "xyqone\n")
	w.s.ClosePane("file:a.txt")
	w.frame()
	w.press("Don't save")
	wantCopies(t, kept, "after giving up one", "rtwo\n")
	g.Discard()
	wantCopies(t, kept, "after giving up both")

	// Another program's text in place of the user's.
	g = w.type1("b.txt", "s")
	wantCopies(t, kept, "again", "stwo\n")
	later(t, g.path, "theirs\n")
	g.load()
	w.frame()
	w.press("Take theirs")
	wantCopies(t, kept, "after taking theirs")

	w.s.Close()
	if list, _ := os.ReadDir(kept); len(list) != 0 {
		t.Errorf("there is still something in %s", kept)
	}
}

// TestDraftPause: by itself, and not on the window's goroutine.
func TestDraftPause(t *testing.T) {
	rest := draftRest
	draftRest = 20 * time.Millisecond
	defer func() { draftRest = rest }()
	dir, kept := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"a.txt": "one\n"})
	w := drafting(t, dir, kept)
	w.s.OpenFile(filepath.Join(dir, "a.txt"))
	w.frame()
	w.s.opts.Sync = false
	w.typed("x")
	f := w.document("file:a.txt")
	f.keepDraft()
	if !f.draft.writing {
		t.Error("it was written while the window waited")
	}
	w.within(5*time.Second, "the copy", func() bool { return !f.draft.writing })
	wantCopies(t, kept, "at last", "xone\n")
	w.typed("y")
	w.within(5*time.Second, "the next copy", func() bool { return slices.Equal(copies(t, kept), []string{"xyone\n"}) })
	// The end of the window with nobody asked.
	w.typed("z")
	w.s.Close()
	wantCopies(t, kept, "after the end", "xyzone\n")
}

func TestDraftTooLarge(t *testing.T) {
	limit := draftLimit
	draftLimit = 10
	defer func() { draftLimit = limit }()
	dir, kept := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"a.txt": "12345678\n"})
	w := drafting(t, dir, kept)
	f := w.type1("a.txt", "x")
	wantCopies(t, kept, "at the limit", "x12345678\n")
	w.typed("y")
	f.keepDraft()
	w.frame()
	wantCopies(t, kept, "above it")
	if !w.named(f.draft.none) || !strings.Contains(f.draft.none, "too large") {
		t.Errorf("it says %q", f.draft.none)
	}
	w.key(0, app.KeyBackspace, "")
	f.keepDraft()
	wantCopies(t, kept, "below it again", "x12345678\n")
	if f.draft.none != "" {
		t.Errorf("it still says %q", f.draft.none)
	}
}

// crashed leaves copies behind: what is on disk, and what was typed before it.
func crashed(t *testing.T, texts map[string]string) (dir, kept string) {
	t.Helper()
	dir, kept = t.TempDir(), t.TempDir()
	write(t, dir, texts)
	w := drafting(t, dir, kept)
	for name := range texts {
		w.type1(name, "NEW ")
	}
	w.crash()
	return dir, kept
}

func (w *window) offers(want ...string) {
	w.t.Helper()
	w.frame()
	var got []string
	for _, f := range w.s.drafts.found {
		got = append(got, filepath.Base(f.Path)+": "+f.disk)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		w.t.Fatalf("it offers %q, want %q", got, want)
	}
	if on := slices.Contains(w.s.TabIDs(), DraftsID); on != (len(want) > 0) {
		w.t.Errorf("the tab is there: %v", on)
	}
}

func TestDraftRestore(t *testing.T) {
	dir, kept := crashed(t, map[string]string{"a.txt": "one\r\n"})
	w := drafting(t, dir, kept)
	w.offers("a.txt: ")
	if w.s.focus != DraftsID {
		t.Errorf("%s is in front", w.s.focus)
	}
	path := filepath.Join(dir, "a.txt")
	onDisk(t, path, "one\r\n")
	w.press("Restore")
	w.offers()
	f := w.document("file:a.txt")
	if f.doc.String() != "NEW one\r\n" || !f.doc.Dirty() || f.doc.Changed() || w.s.focus != "file:a.txt" {
		t.Errorf("%q, unsaved %v, asks %v, %s in front", f.doc.String(), f.doc.Dirty(), f.doc.Changed(), w.s.focus)
	}
	onDisk(t, path, "one\r\n")
	wantCopies(t, kept, "after restoring", "NEW one\r\n") // its own again
	w.key('z', 0, "c")
	if f.doc.Dirty() || f.doc.String() != "one\r\n" {
		t.Error("undo does not go back to the file")
	}
	w.key('y', 0, "c")
	w.key('s', 0, "c")
	onDisk(t, path, "NEW one\r\n")
	wantCopies(t, kept, "after saving")
	w.s.Close()
	drafting(t, dir, kept).offers()
}

// TestDraftFileChanged: the file is another one than the text began with.
func TestDraftFileChanged(t *testing.T) {
	dir, kept := crashed(t, map[string]string{"a.txt": "one\n"})
	path := filepath.Join(dir, "a.txt")
	later(t, path, "theirs\n")
	w := drafting(t, dir, kept)
	w.offers("a.txt: The file has changed since.")
	if !w.named("The file has changed since.") {
		t.Error("it is not on the screen")
	}
	w.press("Compare")
	p := w.s.panes[DraftsID].pane.(*draftsPane)
	if !p.shown() || p.text.Added != 1 || p.text.Removed != 1 {
		t.Fatalf("it compares %+v, %s", p.text, p.err)
	}
	w.press("Restore")
	f := w.document("file:a.txt")
	if f.doc.String() != "NEW one\n" || !f.doc.Changed() {
		t.Fatalf("%q, asks %v", f.doc.String(), f.doc.Changed())
	}
	w.key('s', 0, "c")
	if err := f.Save(); err == nil {
		t.Error("it saves over the other text")
	}
	onDisk(t, path, "theirs\n")
	f.load() // looking again does not end the question
	w.frame()
	if !f.doc.Changed() {
		t.Error("the question is gone")
	}
	// A second crash before the answer still knows it.
	f.keepDraft()
	w.crash()
	w = drafting(t, dir, kept)
	w.offers("a.txt: The file has changed since.")
	w.press("Restore")
	w.press("Keep mine")
	w.key('s', 0, "c")
	onDisk(t, path, "NEW one\n")
	wantCopies(t, kept, "after saving")
}

func TestDraftFileGone(t *testing.T) {
	dir, kept := crashed(t, map[string]string{"a.txt": "one\n"})
	path := filepath.Join(dir, "a.txt")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w := drafting(t, dir, kept)
	w.offers("a.txt: The file is not there any more.")
	w.press("Restore")
	inFolder(t, dir)
	f := w.document("file:a.txt")
	if f.doc == nil || f.doc.String() != "NEW one\n" || !f.gone {
		t.Fatalf("the tab has %+v", f.doc)
	}
	w.key('s', 0, "c")
	onDisk(t, path, "NEW one\n")
	wantCopies(t, kept, "after saving")
}

// TestDraftChoices: discard, not now, a damaged one, and one that was saved
// just before the end.
func TestDraftChoices(t *testing.T) {
	dir, kept := crashed(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n", "c.txt": "three\n", "d.txt": "four\n"})
	later(t, filepath.Join(dir, "c.txt"), "NEW three\n")
	list, _ := filepath.Glob(filepath.Join(kept, "*", "*", "*.draft"))
	for _, p := range list {
		if b, _ := os.ReadFile(p); strings.HasSuffix(string(b), "NEW two\n") {
			if err := os.WriteFile(p, b[:len(b)-2], 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	w := drafting(t, dir, kept)
	w.offers("a.txt: ", "b.txt: ", "d.txt: ")
	if !w.named("The copy is damaged and can't be used.") {
		t.Error("nothing is said of the damaged one")
	}
	of := func(name string) *foundText {
		t.Helper()
		for _, f := range w.s.drafts.found {
			if filepath.Base(f.Path) == name {
				return f
			}
		}
		t.Fatalf("no %s", name)
		return nil
	}
	// Another window with the project does not have them meanwhile.
	drafting(t, dir, kept).offers()

	w.s.ClosePane(DraftsID) // not now
	w.frame()
	if !w.s.RunCommand("drafts.show") {
		t.Error("there is no way back to them")
	}
	w.s.forget(of("b.txt"))
	w.offers("a.txt: ", "d.txt: ")

	// A file with changes in its tab is left alone.
	f := w.type1("a.txt", "other ")
	w.s.restoreDraft(of("a.txt"))
	w.frame()
	if w.s.dialog == nil || f.doc.String() != "other one\n" {
		t.Errorf("the tab has %q", f.doc.String())
	}
	w.press("Close")
	f.Discard()
	w.s.Close()

	w = drafting(t, dir, kept)
	w.offers("a.txt: ", "d.txt: ")
	w.press("Discard")
	if len(w.s.drafts.found) != 2 {
		t.Error("it does not ask")
	}
	w.s.acceptDialog()
	w.frame()
	w.press("Discard")
	w.s.acceptDialog()
	w.offers()
	wantCopies(t, kept, "after discarding")
	for name, text := range map[string]string{"a.txt": "one\n", "b.txt": "two\n", "c.txt": "NEW three\n", "d.txt": "four\n"} {
		onDisk(t, filepath.Join(dir, name), text)
	}
}

// TestDraftsApart: windows and projects do not get in each other's way.
func TestDraftsApart(t *testing.T) {
	kept, one, two := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, one, map[string]string{"a.txt": "one\n"})
	write(t, two, map[string]string{"a.txt": "two\n"})
	a, b, c := drafting(t, one, kept), drafting(t, one, kept), drafting(t, two, kept)
	a.type1("a.txt", "A")
	b.type1("a.txt", "B")
	c.type1("a.txt", "C")
	wantCopies(t, kept, "of three windows", "Aone\n", "Bone\n", "Ctwo\n")
	a.crash()
	c.crash()
	d := drafting(t, one, kept)
	d.offers("a.txt: ")
	if d.s.drafts.found[0].Text != "Aone\n" {
		t.Errorf("it found %q", d.s.drafts.found[0].Text)
	}
	drafting(t, two, kept).offers("a.txt: ")
	b.key('s', 0, "c")
	wantCopies(t, kept, "after saving one", "Aone\n", "Ctwo\n")
}

// TestDraftFollowsFile: a file that is moved has its copy under the new name.
func TestDraftFollowsFile(t *testing.T) {
	dir, kept := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"a.txt": "one\n"})
	w := drafting(t, dir, kept)
	f := w.type1("a.txt", "x")
	to := filepath.Join(dir, "b.txt")
	if err := os.Rename(f.path, to); err != nil {
		t.Fatal(err)
	}
	f.follow("file:b.txt", to)
	w.crash()
	w = drafting(t, dir, kept)
	w.offers("b.txt: ")
}

const draftEnv = "WORKBENCH_TEST_DRAFT"

// TestDraftKilled ends a program of its own while a text in it is not saved.
func TestDraftKilled(t *testing.T) {
	if at := os.Getenv(draftEnv); at != "" {
		draftRest = 20 * time.Millisecond
		dir, kept, _ := strings.Cut(at, "|")
		w := drafting(t, dir, kept)
		w.s.OpenFile(filepath.Join(dir, "a.txt"))
		w.frame()
		w.s.opts.Sync = false
		w.typed("typed ")
		w.within(20*time.Second, "the copy", func() bool { return len(copies(t, kept)) == 1 })
		os.Stdout.WriteString("written\n")
		time.Sleep(time.Minute)
		return
	}
	dir, kept := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"a.txt": "one\n"})
	c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDraftKilled$", "-test.timeout=60s")
	c.Env = append(os.Environ(), draftEnv+"="+dir+"|"+kept)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	drafting(t, dir, kept).offers() // while it runs, the text is its own
	c.Process.Kill()
	c.Wait()
	if line != "written\n" {
		t.Fatalf("it said %q", line)
	}
	w := drafting(t, dir, kept)
	w.offers("a.txt: ")
	w.press("Restore")
	if f := w.document("file:a.txt"); f.doc.String() != "typed one\n" || !f.doc.Dirty() {
		t.Errorf("it has %q", f.doc.String())
	}
	onDisk(t, filepath.Join(dir, "a.txt"), "one\n")
}

// TestDraftShots draws the tab, for looking at.
func TestDraftShots(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	var long strings.Builder
	long.WriteString("Notes about the bracket\n\nMaterial: aluminium\n")
	for range 12 {
		long.WriteString("One more line of text that stays as it is.\n")
	}
	dir, kept := crashed(t, map[string]string{"notes.txt": long.String(), "docs/plan.md": "# Plan\n", "main.go": "package main\n"})
	later(t, filepath.Join(dir, "notes.txt"), strings.Replace(long.String(), "aluminium", "steel", 1))
	list, _ := filepath.Glob(filepath.Join(kept, "*", "*", "*.draft"))
	for _, p := range list {
		if b, _ := os.ReadFile(p); strings.HasSuffix(string(b), "package main\n") {
			os.WriteFile(p, b[:len(b)-2], 0o600)
		}
	}
	for _, theme := range []string{"dark", "light"} {
		o := withTools(Options{Project: dir, Drafts: kept, Theme: theme, Sync: true})
		o.Tools = append(o.Tools, FileTool())
		s := New(o)
		s.layout.Hide(chatID)
		c, err := NewCapture(s, 1200, 760, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		shoot := func(name string) {
			t.Helper()
			for range 2 {
				if err := c.Frame(); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Save(filepath.Join(out, name+"-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		shoot("drafts")
		for _, x := range s.drafts.found {
			if filepath.Base(x.Path) == "notes.txt" {
				s.panes[DraftsID].pane.(*draftsPane).compare(x)
			}
		}
		shoot("drafts-compare")
		c.Close() // and the workbench
	}
	l, _ := drafts.Left(kept, pathKey(dir))
	if len(l) != 3 {
		t.Errorf("%d copies are left", len(l))
	}
	for _, f := range l {
		f.Release()
	}
}
