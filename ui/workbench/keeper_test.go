//go:build linux || windows

package workbench

import (
	"errors"
	"testing"

	"github.com/sushvibez/gfx/app"

	"github.com/sushvibez/gfx/ui/dock"
)

// draft is a tool's unsaved work.
type draft struct {
	unsaved          bool
	err              error
	saved, discarded int
}

func (d *draft) Unsaved() string {
	if d.unsaved {
		return "The draft is not saved."
	}
	return ""
}

func (d *draft) Save() error {
	if d.err != nil {
		return d.err
	}
	d.saved++
	d.unsaved = false
	return nil
}

func (d *draft) Discard() { d.discarded++; d.unsaved = false }

// quick is a draft that says cheaply whether there is something.
type quick struct {
	draft
	asked int
}

func (q *quick) Unsaved() string  { q.asked++; return q.draft.Unsaved() }
func (q *quick) HasUnsaved() bool { return q.unsaved }

// TestToolTabIsMarked: the tab of a tool with unsaved work has the dot that a
// file's tab has, and none again once it is saved.
func TestToolTabIsMarked(t *testing.T) {
	w := open(t, Options{})
	d, q := &draft{}, &quick{}
	addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas", Keeper: d})
	addDemo(t, w.s, Tool{ID: "sheet", Title: "Sheet", Keeper: q})
	addDemo(t, w.s, Tool{ID: "plain", Title: "Plain"})
	for _, id := range []string{canvasID, "sheet", "plain"} {
		w.s.Open(id)
	}
	w.frame()
	is := func(canvas, sheet bool) {
		t.Helper()
		w.frame()
		if w.s.unsaved(canvasID) != canvas || w.s.unsaved("sheet") != sheet || w.s.unsaved("plain") {
			t.Errorf("marked: %v, %v, %v", w.s.unsaved(canvasID), w.s.unsaved("sheet"), w.s.unsaved("plain"))
		}
	}
	is(false, false)
	d.unsaved = true
	is(true, false)
	q.unsaved = true
	is(true, true)
	if q.asked != 0 {
		t.Errorf("drawing the tabs asked %d times for all of it", q.asked)
	}
	_, _ = d.Save(), q.Save()
	is(false, false)
}

func TestUnsavedWorkIsAskedAbout(t *testing.T) {
	w := open(t, Options{})
	d := &draft{unsaved: true}
	made := addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas", Keeper: d})
	var projects []string
	w.s.OnProject(func(p string) { projects = append(projects, p) })
	first, other := w.s.Project(), t.TempDir()

	// The tool has not been shown: its work counts all the same.
	w.s.OpenProject(other)
	w.frame()
	if w.s.dialog == nil || !SamePath(w.s.Project(), first) {
		t.Fatal("switched without asking")
	}
	w.press("Cancel")
	if d.saved+d.discarded != 0 || len(projects) != 0 || w.s.mayClose() {
		t.Fatalf("cancel went on: %+v, %v", d, projects)
	}
	w.key(0, app.KeyEscape, "") // mayClose asked

	// A save that fails leaves everything as it is.
	d.err = errors.New("the disk is full")
	w.s.OpenProject(other)
	w.frame()
	w.press("Save")
	if !SamePath(w.s.Project(), first) || w.s.message == "" {
		t.Fatal("went on after a failed save")
	}
	d.err = nil
	w.s.OpenProject(other)
	w.frame()
	w.press("Save")
	if !SamePath(w.s.Project(), other) || d.saved != 1 || len(projects) != 1 || !SamePath(projects[0], other) {
		t.Fatalf("project %q, %+v, told %v", w.s.Project(), d, projects)
	}

	// Busy is asked about first, then the work.
	w.s.Open(canvasID)
	w.frame()
	d.unsaved = true
	made[canvasID].busy = "An export is running."
	w.press("Close Canvas")
	w.press("Close Canvas") // the question's button
	if w.s.dialog == nil || len(w.s.dialog.others) != 1 {
		t.Fatal("the unsaved work was not asked about")
	}
	w.press("Don't save")
	w.place(canvasID, "")
	if d.discarded != 1 || made[canvasID].closed != 1 {
		t.Errorf("%+v, closed %d", d, made[canvasID].closed)
	}
	if !w.s.mayClose() {
		t.Error("nothing is unsaved, and it asks")
	}

	// Another tool's work is not this pane's.
	d.unsaved = true
	ran := false
	w.s.WhenSaved(FilesID, "Close", func() { ran = true })
	if !ran {
		t.Error("asked about another tool's work")
	}
}

// pointerPane records its raw input.
type pointerPane struct {
	demoPane
	got []app.MouseEvent
}

func (p *pointerPane) Frame(_ float32, m []app.MouseEvent) { p.got = append(p.got, m...) }

func TestFrameHandlerIsCancelled(t *testing.T) {
	w := open(t, Options{})
	p := &pointerPane{demoPane: demoPane{id: canvasID, title: "Canvas", s: w.s}}
	if err := w.s.Register(Tool{ID: canvasID, Title: "Canvas", Slot: dock.Left, New: func(Context) (Pane, error) { return p, nil }}); err != nil {
		t.Fatal(err)
	}
	cancelled := func(what string) {
		t.Helper()
		if n := len(p.got); n < 3 || p.got[n-1].Kind != app.MouseCancel || p.got[n-3].Button != 1 {
			t.Errorf("%s: %+v", what, p.got)
		}
		p.got = nil
	}
	w.s.Open(canvasID)
	w.frame()
	down := []app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: 700, Y: 400}}
	w.send(down)
	if len(p.got) != 1 {
		t.Fatalf("got %+v", p.got)
	}
	w.s.Ask("Sure?", "", "Yes", func() {})
	w.send(nil)
	cancelled("popup")
	w.send(down)
	if len(p.got) != 0 {
		t.Errorf("input under a popup: %+v", p.got)
	}
	w.key(0, app.KeyEscape, "")
	w.send(down)
	w.s.hide(canvasID)
	w.send(nil)
	cancelled("hidden")
}
