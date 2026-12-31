//go:build linux || windows

package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core/drafts"
)

// shaper is a tool with one piece of work in it, which goes with its file.
type shaper struct {
	s          *Workbench
	path       string
	work       string
	saved      string
	base       string
	busy       bool
	bad        error // why there is no copy
	refuses    error // to restore
	restored   Draft
	givenUp    int
	saveReturn error
}

const makerID = "maker"

func (m *shaper) Unsaved() string {
	if m.HasUnsaved() {
		return "The work is not saved."
	}
	return ""
}
func (m *shaper) HasUnsaved() bool { return m.work != m.saved }
func (m *shaper) Save() error {
	if m.saveReturn == nil {
		m.saved = m.work
		m.s.DraftChanged(makerID)
	}
	return m.saveReturn
}
func (m *shaper) Discard() {
	m.givenUp++
	m.work = m.saved
	m.s.DraftChanged(makerID)
}
func (m *shaper) Draft() (Draft, bool) {
	d := Draft{Path: m.path, Data: m.work, Err: m.bad}
	if st, err := os.Stat(m.path); err == nil {
		d.Was, d.Size, d.Mod = true, st.Size(), st.ModTime()
	}
	if m.base != "" {
		d.Base, d.Sum = []byte(m.base), drafts.SumOf([]byte(m.base))
	}
	return d, !m.busy
}
func (m *shaper) Restore(d Draft, done func(error)) {
	if m.refuses == nil {
		m.restored, m.path, m.work, m.base = d, d.Path, d.Data, string(d.Base)
	}
	done(m.refuses)
}

// change is the user's work, and the pause after it.
func (m *shaper) change(work string) {
	m.work = work
	m.s.DraftChanged(makerID)
	if t := m.s.drafts.tools[makerID]; t != nil {
		t.keep(nil)
	}
}

func making(t *testing.T, dir, kept string) (*window, *shaper) {
	t.Helper()
	w := open(t, Options{Project: dir, Drafts: kept})
	m := &shaper{s: w.s, path: filepath.Join(dir, "part.bin"), base: "the part's file"}
	w.register(Tool{ID: makerID, Title: "Maker", Keeper: m, New: func(Context) (Pane, error) {
		return &draftsPane{s: w.s}, nil
	}})
	return w, m
}

func basesIn(t *testing.T, kept string) int {
	t.Helper()
	l, err := filepath.Glob(filepath.Join(kept, "*", "*", "*.base"))
	if err != nil {
		t.Fatal(err)
	}
	return len(l)
}

// TestToolDraft: a copy while a tool has unsaved work, and only then.
func TestToolDraft(t *testing.T) {
	dir, kept := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"part.bin": "the part's file"})
	w, m := making(t, dir, kept)
	m.change("a hole")
	wantCopies(t, kept, "after a change", "a hole")
	if basesIn(t, kept) != 1 {
		t.Error("what it goes with is not there")
	}
	m.busy = true
	m.change("a hole and a slot")
	wantCopies(t, kept, "while it can't be told", "a hole")
	m.busy = false
	m.change("a hole and a slot")
	wantCopies(t, kept, "after that", "a hole and a slot")

	// A save that fails leaves it.
	m.saveReturn = errors.New("the disk is full")
	w.s.WhenSaved(makerID, "Close", func() { t.Error("it goes on") })
	w.frame()
	w.press("Save")
	wantCopies(t, kept, "after a save that failed", "a hole and a slot")
	m.saveReturn = nil
	m.Save()
	wantCopies(t, kept, "after saving")
	if basesIn(t, kept) != 0 {
		t.Error("what it goes with is still there")
	}

	m.change("a rib")
	went := false
	w.s.WhenSaved(makerID, "Close", func() { went = true })
	w.frame()
	w.press("Don't save")
	if !went || m.givenUp != 1 {
		t.Error("it is not given up")
	}
	wantCopies(t, kept, "after giving it up")
	m.change("a rib")
	m.change(m.saved)
	wantCopies(t, kept, "after undoing it")
	inFolder(t, dir, "part.bin")
	w.s.Close()
	if list, _ := os.ReadDir(kept); len(list) != 0 {
		t.Errorf("there is still something in %s", kept)
	}
}

// TestToolDraftRestore: after a crash, with a file that has changed since.
func TestToolDraftRestore(t *testing.T) {
	dir, kept := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"part.bin": "the part's file"})
	w, m := making(t, dir, kept)
	m.change("a hole")
	w.crash()
	later(t, m.path, "theirs")

	w, m = making(t, dir, kept)
	w.offers("part.bin: The file has changed since.")
	if w.named("Compare") || !w.named("Restore") {
		t.Error("Compare is there, or Restore is not")
	}
	m.refuses = errors.New("It can't be read.")
	w.press("Restore")
	if w.s.dialog == nil {
		t.Error("nothing is said of it")
	}
	w.press("Close")
	w.offers("part.bin: The file has changed since.")
	m.refuses = nil
	m.busy = true // it is still being worked out
	w.press("Restore")
	w.offers("part.bin: The file has changed since.")
	m.busy = false
	m.change(m.work)
	w.offers()
	if r := m.restored; r.Data != "a hole" || string(r.Base) != "the part's file" || !r.Was || r.Size != 15 || r.Path != m.path {
		t.Errorf("it got %+v", r)
	}
	wantCopies(t, kept, "after restoring", "a hole") // its own again
	onDisk(t, m.path, "theirs")
	m.change("a hole and a slot")
	w.crash()

	// Saved before it has a copy of its own.
	w, m = making(t, dir, kept)
	m.busy = true
	w.press("Restore")
	w.offers("part.bin: ")
	m.busy = false
	m.Save()
	w.offers()
	wantCopies(t, kept, "after saving")
	w.s.Close()
	w, _ = making(t, dir, kept)
	w.offers()
}

// TestToolDraftSaving: the program ends around the writing of the file.
func TestToolDraftSaving(t *testing.T) {
	for _, c := range []struct{ name, onDisk, offers string }{
		{"before", "the part's file", "part.bin: "},
		{"after", "with a hole", ""},
		{"and another program wrote", "theirs", "part.bin: The file has changed since."},
	} {
		dir, kept := t.TempDir(), t.TempDir()
		write(t, dir, map[string]string{"part.bin": "the part's file"})
		w, m := making(t, dir, kept)
		w.s.DraftSaving(makerID)("") // there is no copy
		m.change("a hole")
		w.s.DraftSaving(makerID)(drafts.SumOf([]byte("with a hole")))
		if c.onDisk != "the part's file" {
			later(t, m.path, c.onDisk)
		}
		w.crash()
		w, _ = making(t, dir, kept)
		if c.offers == "" {
			w.offers()
			wantCopies(t, kept, c.name)
		} else {
			w.offers(c.offers)
		}
	}
}

// TestToolDraftNeverSaved:work without a file yet; and the project closes
// without anybody having been asked.
func TestToolDraftNeverSaved(t *testing.T) {
	dir, kept := t.TempDir(), t.TempDir()
	w, m := making(t, dir, kept)
	m.base = ""
	m.work = "a new part"
	m.s.DraftChanged(makerID)
	wantCopies(t, kept, "before the pause")
	w.s.Close()
	wantCopies(t, kept, "after the end", "a new part")
	w, m = making(t, dir, kept)
	w.offers("part.bin: It was never saved.")
	w.press("Restore")
	w.offers()
	if m.work != "a new part" || m.restored.Was || m.restored.Base != nil {
		t.Errorf("it got %+v", m.restored)
	}
	inFolder(t, dir)
}

// TestToolDraftNone: too large, no room, and a tool that can't: it is said
// once, and goes on once there can be a copy again.
func TestToolDraftNone(t *testing.T) {
	limit, base, room := draftLimit, draftBase, draftRoom
	defer func() { draftLimit, draftBase, draftRoom = limit, base, room }()
	dir, kept := t.TempDir(), t.TempDir()
	w, m := making(t, dir, kept)
	said := func(want string) {
		t.Helper()
		if !strings.Contains(w.s.message, want) {
			t.Errorf("it says %q, want %q", w.s.message, want)
		}
		w.s.message = ""
	}
	draftBase = 5
	m.change("one")
	wantCopies(t, kept, "above the limit")
	said("too large")
	m.change("two")
	if w.s.message != "" {
		t.Errorf("it says it again: %q", w.s.message)
	}
	draftBase, draftRoom = base, 5
	m.change("three")
	wantCopies(t, kept, "without room")
	said("Restore or discard them")
	draftRoom = room
	m.change("four")
	wantCopies(t, kept, "with room", "four")
	draftLimit = 3
	m.change("five5")
	wantCopies(t, kept, "above the other limit")
	said("too large")
	draftLimit = limit
	m.bad = errors.New("its file can't be read")
	m.change("six")
	wantCopies(t, kept, "when it can't")
	said("its file can't be read")
}

// TestToolDraftFolder: the folder can't be written, and later it can.
func TestToolDraftFolder(t *testing.T) {
	dir, kept := t.TempDir(), filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w, m := making(t, dir, kept)
	m.change("one")
	if !strings.Contains(w.s.message, "There is no recovery copy") {
		t.Errorf("it says %q", w.s.message)
	}
	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	m.change("two")
	wantCopies(t, kept, "after that", "two")
}

// TestToolDraftPause: it is written by itself, once for changes in a row.
func TestToolDraftPause(t *testing.T) {
	rest := draftRest
	draftRest = 20 * time.Millisecond
	defer func() { draftRest = rest }()
	dir, kept := t.TempDir(), t.TempDir()
	w, m := making(t, dir, kept)
	w.s.opts.Sync = false
	for _, s := range []string{"a", "ab", "abc"} {
		m.work = s
		w.s.DraftChanged(makerID)
	}
	w.within(5*time.Second, "the copy", func() bool { return slices.Equal(copies(t, kept), []string{"abc"}) })
	w.s.DraftChanged("no such tool")
}
