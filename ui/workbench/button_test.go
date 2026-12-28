//go:build linux || windows

package workbench

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

type thingsPane struct{ ListPane }

func (p *thingsPane) View() ui.Element { return p.Rows.View(true) }

// TestRowButton: in a list whose lines take two clicks, one is enough for a
// line that is a button.
func TestRowButton(t *testing.T) {
	w := open(t, Options{})
	thing, act := 0, 0
	w.register(Tool{ID: "things", Title: "Things", Icon: "info", Slot: dock.Left, New: func(c Context) (Pane, error) {
		p := &thingsPane{NewListPane(c, 24)}
		p.Rows.Build = func() []Row {
			return []Row{{Key: 1, Label: "a thing", Detail: "of today", Chip: "New", Open: func() { thing++ }},
				{Key: 2, Label: "do it", Button: true, Open: func() { act++ }}}
		}
		return p, nil
	}})
	w.s.Open("things")
	w.frame()
	w.press("do it")
	if act != 1 {
		t.Errorf("one click acts %d times", act)
	}
	w.press("a thing")
	if thing != 0 {
		t.Error("one click opens a thing")
	}
	w.press("a thing")
	if thing != 1 {
		t.Errorf("two clicks open a thing %d times", thing)
	}
	w.key(0, app.KeyEnter, "")
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "")
	if thing != 2 || act != 2 {
		t.Errorf("Enter: %d, %d", thing, act)
	}
	said := ""
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n.Name == "a thing" {
			said = n.Description
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(w.u.AccessTree())
	if said != "of today, New" {
		t.Errorf("a screen reader is told %q", said)
	}
}
