//go:build linux || windows

package workbench

import (
	"slices"
	"testing"

	"github.com/sushvibez/gfx/ui/dock"
)

// TestShowBeside: a pane that goes with another one never covers it, and the
// keyboard stays.
func TestShowBeside(t *testing.T) {
	dir := t.TempDir()
	w := open(t, Options{Project: dir})
	w.register(FileTool(), deskTool())
	ids := manyTabs(t, w.s, dir, 4)
	of := ids[0]
	w.s.Open(of)
	group := w.s.layout.Group
	both := func(what string, groups int, id string) {
		t.Helper()
		w.frame()
		if n := len(w.s.layout.Groups()); n != groups || !w.s.Showing(of) || !w.s.Showing(id) || w.s.Focused() != of || w.s.layout.Group != group {
			t.Errorf("%s: %d groups, shown %v, the keyboard in %s, new tabs go to %d", what, n, w.s.shownNow(), w.s.Focused(), w.s.layout.Group)
		}
	}
	w.s.ShowBeside(ids[1], of) // a tab behind it
	both("split", 2, ids[1])
	w.s.ShowBeside(ids[2], of)
	both("in the other part", 2, ids[2])
	w.s.ShowBeside(ids[1], of) // it is behind the other one now
	both("in front again", 2, ids[1])
	w.s.ShowBeside(ids[1], of)
	both("it shows", 2, ids[1])

	// A tool window at a side stays there.
	side := w.s.toolOrder[slices.IndexFunc(w.s.toolOrder, func(id string) bool { return w.s.layout.HomeOf(id) == dock.Left && !w.s.tabTool(id) })]
	w.s.layout.Hide(side)
	w.s.ShowBeside(side, of)
	both("at the side", 2, side)
	if w.s.layout.PlaceOf(side) != dock.Left {
		t.Errorf("%s went to %s", side, w.s.layout.PlaceOf(side))
	}
}
