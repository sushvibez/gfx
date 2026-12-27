//go:build linux || windows

package workbench

import (
	"reflect"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// TestExpand: a double click on a tab gives its group the whole window, and
// the ways back restore exactly what was there.
func TestExpand(t *testing.T) {
	dir, config := t.TempDir(), t.TempDir()
	w := open(t, Options{Project: dir, ConfigDir: config})
	w.register(FileTool(), deskTool())
	ids := manyTabs(t, w.s, dir, 3)
	if !w.s.layout.Split(ids[2], w.s.layout.Current().ID, dock.EdgeRight) {
		t.Fatal("no split")
	}
	w.s.layoutChanged()
	w.frame()
	before := w.s.arr
	if len(before.Panels) == 0 || len(before.Groups) != 2 {
		t.Fatalf("%+v", before)
	}
	twice := func(id string) {
		t.Helper()
		w.s.Open(id) // in view
		w.frame()
		for _, g := range w.s.arr.Groups {
			if i := slices.Index(g.Tabs, id); i >= 0 {
				r := w.s.tabRects[g.Node.ID][i]
				w.click(r.X+12, r.Y+r.H/2)
				w.click(r.X+12, r.Y+r.H/2)
				return
			}
		}
		t.Fatalf("no tab %s", id)
	}
	big := func(when, id string) {
		t.Helper()
		a := w.s.arr
		if len(a.Panels)+len(a.Splitters) != 0 || len(a.Groups) != 1 || a.Groups[0].Rect != a.Area || a.Groups[0].Active != id || w.s.Focused() != id {
			t.Fatalf("%s: %+v", when, a)
		}
	}
	back := func(when string) {
		t.Helper()
		w.frame()
		if a := w.s.arr; !reflect.DeepEqual(a.Panels, before.Panels) || !reflect.DeepEqual(a.Splitters, before.Splitters) ||
			len(a.Groups) != 2 || a.Groups[0].Rect != before.Groups[0].Rect || a.Groups[1].Rect != before.Groups[1].Rect {
			t.Fatalf("%s: %+v\nwant %+v", when, a, before)
		}
	}

	twice(deskID) // the one that stays
	big("a double click", deskID)
	if saved, err := layoutsIn(config).Load(dir); err != nil || saved == nil || saved.Expanded() || len(saved.Open) != len(w.s.layout.Open) {
		t.Errorf("saved: %+v, %v", saved, err)
	}
	twice(deskID)
	back("another")

	twice(ids[0])
	big("a file's tab", ids[0])
	w.s.Open(ids[1]) // beside it
	w.frame()
	big("another tab of the group", ids[1])
	w.key(0, app.KeyEscape, "")
	back("Esc")
	w.key(0, app.KeyEscape, "")
	back("Esc again")

	w.key(0, app.KeyF12, "s")
	big("the shortcut", ids[1])
	w.key(0, app.KeyF12, "s")
	back("the shortcut again")

	run := func(label string) {
		t.Helper()
		for _, it := range w.s.paneMenu(ids[0]) {
			if it.Label == label {
				it.Run()
				w.frame()
				return
			}
		}
		t.Fatalf("the menu has no %q", label)
	}
	run("Expand")
	big("the menu", ids[0])
	run("Back to normal size")
	back("the menu again")

	// What is shown outside the group is seen.
	twice(ids[0])
	w.s.Open(ids[2])
	back("a tab of another group")
	twice(ids[0])
	w.press("Files")
	back("a tool that was open")
	if w.s.Focused() != FilesID {
		t.Errorf("%s has the keyboard", w.s.Focused())
	}

	// Esc belongs to a pane that takes it.
	twice(deskID)
	w.key(0, app.KeyEscape, "")
	big("Esc in a pane that uses it", deskID)

	// Its last tab gone, the rest is back, and stays when another opens.
	w.s.restore()
	twice(ids[2])
	w.s.ClosePane(ids[2])
	w.frame()
	if len(w.s.arr.Panels) != len(before.Panels) || len(w.s.arr.Groups) != 1 {
		t.Errorf("the group closed: %+v", w.s.arr)
	}
	w.s.Open(ids[2])
	w.frame()
	if len(w.s.arr.Panels) != len(before.Panels) {
		t.Errorf("another opened: %+v", w.s.arr)
	}
}

// naming is a pane with a name that a double click edits.
type naming struct {
	demoPane
	name string
	kept int
}

func (p *naming) View() ui.Element {
	if f := p.s.NameField("name", 120); f != nil {
		return f
	}
	return ui.Div().Size(80, 20).Role(ui.RoleButton, "name "+p.name).
		OnDoubleClick(func() { p.s.EditName("name", p.name, func(n string) { p.name = n; p.kept++ }) })
}

func TestEditName(t *testing.T) {
	w := open(t, Options{})
	p := &naming{name: "one"}
	w.register(Tool{ID: "named", Title: "Named", Open: true, New: func(c Context) (Pane, error) {
		p.demoPane = demoPane{id: c.ID, title: "Named", s: c.Shell}
		return p, nil
	}})
	w.s.Open("named")
	w.frame()
	edit := func() {
		t.Helper()
		x, y := w.find("name " + p.name)
		w.click(x, y)
		w.click(x, y)
		w.frame()
		if !w.u.TextFocused() {
			t.Fatal("the field does not have the keyboard")
		}
	}
	is := func(when, name string, kept int) {
		t.Helper()
		w.frame()
		if p.name != name || p.kept != kept || w.s.naming != nil || w.u.TextFocused() || !w.named("name "+name) {
			t.Fatalf("%s: %q, kept %d times, %+v", when, p.name, p.kept, w.s.naming)
		}
	}
	edit()
	w.typed("two") // over the whole old one
	w.key(0, app.KeyEnter, "")
	is("Enter", "two", 1)
	edit()
	w.typed("three")
	w.key(0, app.KeyEscape, "")
	is("Esc", "two", 1)
	edit()
	w.key(0, app.KeyEnter, "")
	is("Enter without a change", "two", 1)
	edit()
	w.key(0, app.KeyBackspace, "")
	w.key(0, app.KeyEnter, "")
	is("nothing", "", 2)
	edit()
	w.typed("four")
	w.press("Files")
	w.turn()
	is("a click elsewhere", "four", 3)
}
