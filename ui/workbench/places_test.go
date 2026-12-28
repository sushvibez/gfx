//go:build linux || windows

package workbench

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui/dock"
)

func (w *window) tabs() []string { return w.s.TabIDs() }

// TestDoubleClickInFiles: a file of the tree opens as one tab of the main
// area, however often it is clicked, and beside what is there.
func TestDoubleClickInFiles(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.go": "package a\n", "b.md": "# B\n", "sub/c.txt": "c\n"})
	w := open(t, Options{Project: dir})
	w.register(FileTool(), Tool{ID: "board", Title: "Board", Notice: "Nothing here."})
	w.s.Open("board")
	w.frame()

	ax, ay := w.find("a.go") // once it is open, its tab has the name too
	w.click(ax, ay)
	if got := w.tabs(); len(got) != 1 {
		t.Fatalf("one click opened %q", got)
	}
	for range 3 { // more than two, by a quick hand
		w.click(ax, ay)
	}
	if got := w.tabs(); !slices.Equal(got, []string{"board", "file:a.go"}) {
		t.Fatalf("tabs %q", got)
	}
	if w.s.layout.Current().Active != "file:a.go" || w.s.layout.PlaceOf("file:a.go") != dock.Main {
		t.Errorf("%+v shows", w.s.layout.Current())
	}
	bx, by := w.find("b.md")
	w.click(bx, by)
	w.click(bx, by)
	w.s.OpenFile(filepath.Join(dir, "a.go")) // it is open: that tab comes back
	if got := w.tabs(); !slices.Equal(got, []string{"board", "file:a.go", "file:b.md"}) || w.s.Focused() != "file:a.go" {
		t.Errorf("tabs %q, the keyboard in %q", got, w.s.Focused())
	}
}

func TestOffer(t *testing.T) {
	w := open(t, Options{})
	w.register(Tool{ID: "a", Title: "A", Notice: "a"}, Tool{ID: "b", Title: "B", Notice: "b"})
	w.s.Open(FilesID)
	w.s.Offer("a")
	if g := w.s.layout.Current(); g.Active != "a" || w.s.Focused() != FilesID {
		t.Errorf("in an empty main area: %+v, the keyboard in %q", g, w.s.Focused())
	}
	w.s.Open("a")
	w.s.Offer("b")
	w.s.Offer("b")
	if g := w.s.layout.Current(); g.Active != "a" || len(g.Tabs) != 2 || w.s.Focused() != "a" {
		t.Errorf("behind another: %+v, the keyboard in %q", g, w.s.Focused())
	}
	w.s.Offer(GitID) // it has its icon
	if w.s.layout.PlaceOf(GitID) != "" {
		t.Error("a tool window was opened")
	}
}

type optioned struct {
	Pane
	items []MenuItem
}

func (o *optioned) Options() []MenuItem { return o.items }

// TestPaneOptions: a pane's own entries stand first in its menu.
func TestPaneOptions(t *testing.T) {
	w := open(t, Options{})
	w.s.hide(chatID)
	w.s.Open(FilesID)
	w.frame()
	plain := len(w.s.paneMenu(FilesID))
	ran, h := false, w.s.panes[FilesID]
	o := &optioned{Pane: h.pane}
	h.pane = o
	if n := len(w.s.paneMenu(FilesID)); n != plain {
		t.Errorf("%d entries without one of its own, want %d", n, plain)
	}
	o.items = []MenuItem{{Label: "Own", Run: func() { ran = true }}}
	w.frame()
	w.press("Options")
	if got := w.items(); len(got) != plain+2 || got[0] != "Own" || got[1] != "" {
		t.Errorf("the menu has %q", got)
	}
	w.press("Own")
	if !ran {
		t.Error("its entry does nothing")
	}
}

// TestNotesDocked: the notes can have their place at a side.
func TestNotesDocked(t *testing.T) {
	w := open(t, Options{})
	w.register(NotesTool(NotesOptions{Slot: dock.Right, Docked: true}))
	w.place(ToolNotes, "")
	w.frame()
	w.press("Notes")
	w.place(ToolNotes, dock.Right)
	w.typed("a point")
	if got := w.text(); got != "a point" {
		t.Errorf("typed %q", got)
	}
}

// TestLayoutRevision:a saved layout is upgraded once; what the user does
// after that stays.
func TestLayoutRevision(t *testing.T) {
	cfg, dir := t.TempDir(), t.TempDir()
	at := func(revision int, slot dock.Slot) *Workbench {
		o := Options{ConfigDir: cfg, Project: dir, LayoutRevision: revision, Sync: true}
		o.Tools = []Tool{{ID: "talk", Title: "Talk", Slot: slot, Open: true, Notice: "talk"}, {ID: "list", Title: "List", Slot: dock.Left, Notice: "list"}}
		o.UpgradeLayout = func(l *dock.Layout) {
			if l.HomeOf("talk") == dock.Right {
				l.RemoveTool("talk")
				l.MoveToMain("talk", 0, 0)
			}
		}
		s := New(o)
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := at(0, dock.Right)
	s.Open("list") // a change: it is saved
	if s.layout.PlaceOf("talk") != dock.Right {
		t.Fatal("the old first layout")
	}
	s = at(1, dock.Main)
	if s.layout.PlaceOf("talk") != dock.Main || s.layout.HomeOf("talk") != "" {
		t.Errorf("not upgraded: %+v", s.layout)
	}
	s.MovePane("talk", dock.Right)
	s = at(1, dock.Main)
	if s.layout.PlaceOf("talk") != dock.Right {
		t.Error("upgraded again")
	}
	s.ResetLayout()
	if s.layout.PlaceOf("talk") != dock.Main || s.layout.Revision != 1 {
		t.Error("the first layout is another")
	}
}

// TestGitHeight: the Git window opens with room, but not over the user's own
// height.
func TestGitHeight(t *testing.T) {
	w := open(t, Options{})
	w.s.Open(ProblemsID)
	usual := w.s.layout.BottomH
	w.s.Open(GitID)
	if got, want := w.s.layout.BottomH, w.s.h*0.45; got != want || got <= usual {
		t.Errorf("it opens %v high, want %v", got, want)
	}
	w.s.layout.BottomH = 300
	w.s.Open(GitID)
	if w.s.layout.BottomH != 300 {
		t.Error("the user's height is gone")
	}
}

func TestMenuCommands(t *testing.T) {
	w := open(t, Options{Menu: []string{"not there", "", "help.more", "", "not there", ""}})
	if err := w.s.AddCommand(Command{ID: "help.more", Title: "More", Run: func() {}}); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, x := range w.s.helpMenu() {
		labels = append(labels, x.Label)
	}
	// "" is a line, and there are never two of them.
	if n := len(labels); n != 6 || labels[2] != "" || labels[3] != "More" || labels[4] != "" || !strings.HasPrefix(labels[5], "About") {
		t.Errorf("%q", labels)
	}
}
