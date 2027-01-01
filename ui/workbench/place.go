package workbench

import (
	"maps"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// The places of the window have names, so that something can point at them (see
// Tour):
//
//	menu, projects, branch, run, search, settings   in the title bar
//	status.branch                                   the branch in the status bar
//	tools                                           the button with all tool windows
//	tool.ID                                         a tool's icon
//	tab.ID                                          a pane's tab
//	pane.ID                                         a pane, with its header or tabs
//
// and those that the program adds with SetPlace.

var titlePlaces = []string{"menu", "projects", "branch", "run", "search", "settings", "status.branch", "tools"}

// SetPlace gives a place of the program's own a name. find says where it is in the
// window now, and ok false while it is nowhere. It is asked often.
func (s *Workbench) SetPlace(name string, find func() (at dock.Rect, ok bool)) {
	if s.places == nil {
		s.places = map[string]func() (dock.Rect, bool){}
	}
	s.places[name] = find
}

// HasPlace reports whether there is a place of that name at all, in sight or not.
func (s *Workbench) HasPlace(name string) bool {
	if s.places[name] != nil || slices.Contains(titlePlaces, name) {
		return true
	}
	kind, id, _ := strings.Cut(name, ".")
	switch kind {
	case "tool", "tab", "pane":
		k, _ := kindOf(id)
		return s.tools[k] != nil
	}
	return false
}

// Place is where a place is in the window now. ok is false while it is not in sight.
func (s *Workbench) Place(name string) (at dock.Rect, ok bool) {
	if find := s.places[name]; find != nil {
		return find()
	}
	if b := s.spots[name]; b != nil {
		r := dock.Rect(b.Rect())
		if r.W <= 0 { // it has not been laid out yet
			r = s.spotsWere[name]
		}
		return r, r.W > 0
	}
	kind, id, _ := strings.Cut(name, ".")
	switch kind {
	case "pane":
		for _, p := range s.arr.Panels {
			if p.ID == id {
				return p.Rect, true
			}
		}
		for _, g := range s.arr.Groups {
			if g.Active == id {
				return g.Rect, true
			}
		}
	case "tab":
		for _, g := range s.arr.Groups {
			rects := s.tabRects[g.Node.ID]
			if i := slices.Index(g.Tabs, id); i >= 0 && i < len(rects) && rects[i].W >= 24 {
				return rects[i], true
			}
		}
	}
	return dock.Rect{}, false
}

// spot remembers an element as a place.
func (s *Workbench) spot(name string, b *ui.DivEl) *ui.DivEl {
	if s.spots == nil {
		s.spots = map[string]*ui.DivEl{}
	}
	s.spots[name] = b
	return b
}

// nextSpots begins another build, whose elements have no place until it is laid
// out.
func (s *Workbench) nextSpots() {
	were := maps.Clone(s.spotsWere)
	if were == nil {
		were = map[string]dock.Rect{}
	}
	for name, b := range s.spots {
		if r := b.Rect(); r.W > 0 {
			were[name] = dock.Rect(r)
		}
	}
	s.spotsWere = were
	clear(s.spots)
}
