//go:build linux || windows

package workbench

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// maker makes tasks from the notes.
type maker struct {
	got    []string
	made   []func(NoteLink)
	opened []string
	off    bool
}

func (m *maker) window(t *testing.T, config, project string, to *post) *window {
	t.Helper()
	w := open(t, Options{ConfigDir: config, Project: project})
	w.register(FileTool(), NotesTool(NotesOptions{Keys: "Alt+8", Send: "Send it",
		Targets: func(*Workbench) []NoteTarget { return []NoteTarget{to.target()} },
		Actions: func(*Workbench) []NoteAction {
			if m.off {
				return nil
			}
			return []NoteAction{{Label: "New task", Icon: "plus", Hint: "Makes a task", Run: func(text string, made func(NoteLink)) {
				m.got, m.made = append(m.got, text), append(m.made, made)
			}}}
		},
		OpenLink: func(_ *Workbench, l NoteLink) { m.opened = append(m.opened, l.Ref) }}))
	w.s.Open(ToolNotes)
	w.frame()
	return w
}

func (w *window) links() string {
	var out []string
	for _, l := range w.s.pad().linksOf(w.text()) {
		out = append(out, l.Name)
	}
	return strings.Join(out, " ")
}

func TestNoteAction(t *testing.T) {
	config, project := t.TempDir(), t.TempDir()
	m, chat := &maker{}, &post{name: "Chat"}
	w := m.window(t, config, project, chat)
	w.press("New task")
	if len(m.got) != 0 || w.s.pad().notice == "" {
		t.Fatalf("an empty pad: %q", m.got)
	}
	const all = "the lid is too tight\nand the belt slips"
	w.typed("the lid is too tight")
	w.key(0, app.KeyEnter, "")
	w.typed("and the belt slips")

	// Nothing has come of it: nothing changes.
	w.press("New task")
	if !slices.Equal(m.got, []string{all}) || w.text() != all || w.links() != "" {
		t.Fatalf("%q, left %q, links %q", m.got, w.text(), w.links())
	}
	// The selection goes instead of everything.
	w.s.pad().state.Select(0, len("the lid is too tight"))
	w.frame()
	w.press("New task")
	if m.got[1] != "the lid is too tight" {
		t.Fatalf("the selection: %q", m.got[1])
	}
	m.made[1](NoteLink{Name: "#7", Ref: "seven"})
	w.frame()
	if w.text() != all || w.links() != "#7" {
		t.Fatalf("left %q, links %q", w.text(), w.links())
	}
	w.press("#7")
	if !slices.Equal(m.opened, []string{"seven"}) {
		t.Fatalf("opened %q", m.opened)
	}

	// Not made twice by mistake.
	w.s.Open(ToolNotes)
	w.s.pad().state.SelectAll()
	w.frame()
	w.press("New task")
	if len(m.got) != 2 || w.s.dialog == nil {
		t.Fatalf("made again without a question: %q", m.got)
	}
	w.press("Open it")
	if len(m.opened) != 2 {
		t.Fatal("it does not open the first")
	}
	// The other line has none yet.
	w.s.pad().state.Select(len("the lid is too tight\n"), len(all))
	w.frame()
	w.press("New task")
	if len(m.got) != 3 || w.s.dialog != nil {
		t.Fatalf("asked about a text that nothing was made from: %q", m.got)
	}
	w.s.pad().state.SelectAll()
	w.frame()
	w.press("New task")
	w.press("Make another")
	if len(m.got) != 4 {
		t.Fatalf("not made again after a yes: %q", m.got)
	}

	// After a restart it is there, also where nothing can be made now.
	w.s.Close()
	m.off = true
	w = m.window(t, config, project, chat)
	if w.links() != "#7" || w.named("New task") {
		t.Fatalf("after a restart: %q", w.links())
	}
	w.press("#7")
	w.s.Open(ToolNotes)
	w.frame()

	// It goes with the text, and comes back with it.
	w.press("Send it")
	if len(chat.got) != 1 || w.links() != "" || w.named("#7") {
		t.Fatalf("sent %q, links %q", chat.got, w.links())
	}
	w.key('z', 0, "c")
	if w.links() != "#7" {
		t.Fatalf("after undo: %q", w.links())
	}
	w.press("Take the link to #7 away")
	if w.links() != "" || w.text() != all {
		t.Fatalf("taken away: %q, %q", w.links(), w.text())
	}
	if b, _ := os.ReadFile(w.s.pad().file.links); string(b) != "[]" {
		t.Errorf("the file has %s", b)
	}
	if list, _ := os.ReadDir(project); len(list) > 0 {
		t.Error("something was written to the project")
	}
}

// TestNoteLinksTwoWindows: neither window loses the other's link.
func TestNoteLinksTwoWindows(t *testing.T) {
	config, project := t.TempDir(), t.TempDir()
	m, chat := &maker{}, &post{}
	a := m.window(t, config, project, chat)
	a.typed("a long enough line")
	a.s.saveNotes()
	b := m.window(t, config, project, chat)
	a.press("New task")
	b.press("New task")
	m.made[0](NoteLink{Name: "#1", Ref: "1"})
	m.made[1](NoteLink{Name: "#2", Ref: "2"})
	a.s.pad().refresh()
	if a.links() != "#2 #1" || b.links() != "#2 #1" {
		t.Errorf("a has %q, b %q", a.links(), b.links())
	}
}

// TestNoteActionNarrow: at every width of the panel both buttons are whole
// inside it and work; the second becomes an icon with the same name.
func TestNoteActionNarrow(t *testing.T) {
	w, got := open(t, Options{}), 0
	w.register(NotesTool(NotesOptions{Slot: dock.Right, Docked: true, Send: "Send to somebody", SendHint: "Ctrl+Enter.",
		Actions: func(*Workbench) []NoteAction {
			return []NoteAction{{Label: "New task", Icon: "plus", Run: func(string, func(NoteLink)) { got++ }}}
		}}))
	w.s.Open(ToolNotes)
	w.frame()
	w.typed("a point")
	bounds := func(name string) (out ui.AccessNode) {
		var walk func(*ui.AccessNode)
		walk = func(n *ui.AccessNode) {
			if n.Name == name && n.Role == ui.RoleButton {
				out = *n
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(w.u.AccessTree())
		return out
	}
	icons, labels := 0, 0
	for i, width := range []float32{100, 200, 230, 260, 290, 420} {
		w.s.layout.RightW = width
		w.frame()
		send, task := bounds("Send to somebody").Bounds, bounds("New task").Bounds
		if left, right := w.s.w-railW-max(width, 170), w.s.w-railW; send.X < left || task.X < send.X+send.W || task.X+task.W > right || task.W < 20 {
			t.Errorf("at %v: sending has %v, the task %v, between %v and %v", width, send, task, left, right)
		}
		if task.W < 40 {
			icons++
		} else {
			labels++
		}
		if w.press("New task"); got != i+1 {
			t.Errorf("at %v the button does nothing", width)
		}
	}
	if icons == 0 || labels == 0 {
		t.Errorf("%d times an icon, %d times a label", icons, labels)
	}
}

func TestStands(t *testing.T) {
	for _, x := range []struct {
		text, pad string
		want      bool
	}{
		{"the lid is tight", "first\n- the lid is tight, at the corner\n", true},
		{"one line of two\nthe other", "the other\n", true},
		{"yes", "yesterday", false},
		{"yes", "no\n yes \n", true},
		{"---\nsomething", "---\nelse", false},
		{"gone", "", false},
	} {
		if got := stands(x.text, x.pad); got != x.want {
			t.Errorf("%q in %q: %v", x.text, x.pad, got)
		}
	}
}
