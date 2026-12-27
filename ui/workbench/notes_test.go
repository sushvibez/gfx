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
	"github.com/sushvibez/gfx/ui/dock"
)

// place takes what the notes send it.
type post struct {
	name string
	got  []string
	err  error
	wait func(error) // set: it answers later
	late bool
}

func (p *post) target() NoteTarget {
	return NoteTarget{Name: p.name, Detail: "idle", Send: func(text string, done func(error)) {
		if p.err == nil {
			p.got = append(p.got, text)
		}
		if p.late {
			p.wait = done
			return
		}
		done(p.err)
	}}
}

func notesWindow(t *testing.T, config, project string, to ...*post) *window {
	t.Helper()
	w := open(t, Options{ConfigDir: config, Project: project})
	w.register(FileTool(), NotesTool(NotesOptions{Keys: "Alt+8", Send: "Send it", NoTarget: "No chat is open.", Targets: func(*Workbench) []NoteTarget {
		var out []NoteTarget
		for _, p := range to {
			out = append(out, p.target())
		}
		return out
	}}))
	w.frame()
	return w
}

func (w *window) text() string { return w.s.pad().state.Text.Get() }

func (w *window) sentTexts() string {
	var out []string
	for _, x := range w.s.pad().sent {
		out = append(out, x.To+": "+x.Text)
	}
	return strings.Join(out, " | ")
}

func TestNotes(t *testing.T) {
	config, project := t.TempDir(), t.TempDir()
	chat := &post{name: "Chat"}
	w := notesWindow(t, config, project, chat)
	w.place(ToolNotes, "")

	// The icon opens a tab, and what is typed goes there.
	w.press("Notes")
	w.place(ToolNotes, dock.Main)
	w.typed("first point")
	w.key(0, app.KeyEnter, "")
	w.typed("second point")
	if w.text() != "first point\nsecond point" {
		t.Fatalf("typed %q", w.text())
	}
	saved := func() string {
		t.Helper()
		b, err := os.ReadFile(w.s.pad().file.pad)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b)
	}
	for end := time.Now().Add(5 * time.Second); saved() != w.text(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not saved after a rest: %q", saved())
		}
		w.send(nil)
	}
	if list, _ := os.ReadDir(project); len(list) > 0 {
		t.Error("something was written to the project")
	}

	// Another tab takes the keyboard: saved at once, and keys do not go here.
	w.typed("!")
	w.s.Open(FilesID)
	if saved() != "first point\nsecond point!" {
		t.Errorf("not saved when it was left: %q", saved())
	}
	w.frame()
	w.typed("x")
	if w.text() != "first point\nsecond point!" {
		t.Errorf("keys for another pane came to the notes: %q", w.text())
	}
	w.key('8', 0, "a")
	w.typed("?")
	if !strings.HasSuffix(w.text(), "!?") {
		t.Errorf("the shortcut does not give the keyboard back: %q", w.text())
	}

	// A selection goes alone, then the rest.
	w.s.pad().state.Select(0, len("first point"))
	w.frame()
	w.press("Send it")
	if fmt.Sprint(chat.got) != "[first point]" || w.text() != "\nsecond point!?" {
		t.Fatalf("the selection: %q, left %q", chat.got, w.text())
	}
	w.key(0, app.KeyEnter, "c")
	if len(chat.got) != 2 || chat.got[1] != "second point!?" || w.text() != "" || saved() != "" {
		t.Fatalf("everything: %q, left %q, saved %q", chat.got, w.text(), saved())
	}
	if w.sentTexts() != "Chat: first point | Chat: second point!?" {
		t.Errorf("under Sent: %s", w.sentTexts())
	}
	// Undo brings it back to the pad, and so does the button.
	w.key('z', 0, "c")
	if w.text() != "\nsecond point!?" {
		t.Errorf("undone: %q", w.text())
	}
	w.key('y', 0, "c")
	w.press("Sent")
	w.press("Bring back")
	if w.text() != "first point\n" && w.text() != "second point!?\n" {
		t.Errorf("brought back: %q", w.text())
	}
	w.key('a', 0, "c")
	w.key(0, app.KeyDelete, "")
	w.press("Send it")
	if len(chat.got) != 2 || w.s.pad().notice == "" {
		t.Errorf("an empty pad: %q %q", chat.got, w.s.pad().notice)
	}

	// The next start has it all.
	w.typed("for next time")
	w.s.Close()
	w = notesWindow(t, config, project)
	if w.text() != "for next time" || w.sentTexts() != "Chat: first point | Chat: second point!?" {
		t.Errorf("after a restart: %q; %s", w.text(), w.sentTexts())
	}
	w.press("Send it")
	if w.s.pad().notice != "No chat is open." || w.text() != "for next time" {
		t.Errorf("without a target: %q, %q", w.s.pad().notice, w.text())
	}
	// Another project has its own.
	if x := notesWindow(t, config, t.TempDir()); x.text() != "" || x.sentTexts() != "" {
		t.Errorf("another project shows %q", x.text())
	}
}

func TestNotesSending(t *testing.T) {
	a, b := &post{name: "One"}, &post{name: "Two", late: true}
	w := notesWindow(t, t.TempDir(), t.TempDir(), a, b)
	w.s.Open(ToolNotes)
	w.frame()
	w.typed("hello")
	w.press("Send it")
	if len(a.got)+len(b.got) != 0 || w.s.menu == nil {
		t.Fatal("no menu to choose from")
	}
	w.press("Two")
	// It is on its way; the user goes on writing below.
	w.typed(" more")
	b.wait(nil)
	b.wait(nil)
	w.frame()
	if w.text() != " more" || len(b.got) != 1 || w.sentTexts() != "Two: hello" {
		t.Errorf("left %q, sent %q, %s", w.text(), b.got, w.sentTexts())
	}
	// Changed meanwhile: nothing is taken away.
	w.press("Send it")
	w.press("Two")
	w.s.pad().state.Select(0, 0)
	w.typed("x")
	b.wait(nil)
	w.frame()
	if w.text() != "x more" || w.s.pad().notice == "" {
		t.Errorf("a changed text: %q, %q", w.text(), w.s.pad().notice)
	}
	// Refused: it stays, with the reason and a way to copy it.
	a.err = errors.New("It would be sent line by line.")
	w.press("Send it")
	w.press("One")
	if w.text() != "x more" || !strings.Contains(w.s.pad().notice, "line by line") {
		t.Errorf("refused: %q, %q", w.text(), w.s.pad().notice)
	}
	w.frame()
	w.find("Copy")
}

// TestNotesTwoWindows: two windows on one project lose nothing of either.
func TestNotesTwoWindows(t *testing.T) {
	config, project := t.TempDir(), t.TempDir()
	a, b := notesWindow(t, config, project), notesWindow(t, config, project)
	for _, w := range []*window{a, b} {
		w.s.Open(ToolNotes)
		w.frame()
	}
	a.typed("from a")
	a.s.saveNotes()
	// b has nothing of its own: it takes a's.
	b.s.Refresh()
	if b.text() != "from a" {
		t.Errorf("b shows %q", b.text())
	}
	// Both write.
	a.typed(", more")
	b.typed(", other")
	a.s.saveNotes()
	b.s.saveNotes()
	if b.text() != "from a, other" || b.sentTexts() != "from another window: from a, more" || b.s.pad().notice == "" {
		t.Errorf("b has %q; %s", b.text(), b.sentTexts())
	}
	a.s.Refresh()
	if a.text() != "from a, other" || a.sentTexts() != b.sentTexts() {
		t.Errorf("a has %q; %s", a.text(), a.sentTexts())
	}
	if a.key('z', 0, "c"); a.text() != "from a, more" {
		t.Errorf("undone in a: %q", a.text())
	}
}

func TestAddToNotes(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"src/a.go": "package a\n\nvar x int\nvar y int\n"})
	w := notesWindow(t, t.TempDir(), dir)
	w.s.OpenFile(filepath.Join(dir, "src", "a.go"))
	w.frame()
	f := w.document("file:src/a.go")
	if w.key('N', 0, "cs"); w.text() != "" {
		t.Error("nothing was selected")
	}
	line := strings.Index(f.doc.String(), "var x")
	f.text.Select(line, line+len("var x int\n"))
	w.key('N', 0, "cs")
	f.text.SelectAll()
	w.key('N', 0, "cs")
	want := "src/a.go:3\n> var x int\n\nsrc/a.go:1-4\n> package a\n>\n> var x int\n> var y int\n"
	if got := w.text(); strings.ReplaceAll(got, "\n\n", "\n") != strings.ReplaceAll(want, "\n\n", "\n") {
		t.Errorf("the notes: %q, want %q", got, want)
	}
	if b, _ := os.ReadFile(w.s.pad().file.pad); string(b) != w.text() {
		t.Error("not saved")
	}
}

// TestNotesCrash: a line cut short by a crash, and long histories.
func TestNotesCrash(t *testing.T) {
	c := config{t.TempDir()}
	f := c.notes("p")
	for i := range 150 {
		if err := f.add(sentNote{Text: fmt.Sprint("text ", i), To: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	w, _ := os.OpenFile(f.sent, os.O_APPEND|os.O_WRONLY, 0)
	w.WriteString(`{"text":"cut sho`)
	w.Close()
	f.add(sentNote{Text: "after", To: "x"})
	list, err := f.history()
	if err != nil || len(list) != sentShown || list[len(list)-1].Text != "after" || list[len(list)-2].Text != "text 149" {
		t.Errorf("%d, %v", len(list), err)
	}
}
