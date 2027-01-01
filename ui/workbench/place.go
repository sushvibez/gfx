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
//	rail.left, rail.right                           the icons at a side, all together
//	tool.ID                                         a tool's icon
//	tools                                           the button with all tool windows
//	status, status.branch                           the status bar, and the branch in it
//	tab.ID                                          a pane's tab
//	pane.ID                                         a pane, with its header or tabs
//	buttons.ID                                      a pane's buttons in those, with Options
//	head.ID, foot.ID                                a pane's first line and its last one,
//	                                                where many have buttons of their own
//
// and those of the program: what a pane draws (Spot) and what it works out (SetPlace).

var (
	titlePlaces = []string{"menu", "projects", "branch", "run", "search", "settings", "rail.left", "rail.right", "tools", "status", "status.branch"}
	panePlaces  = []string{"tool", "tab", "pane", "buttons", "head", "foot"}
)

const (
	headLine = 36
	footLine = 28
)

// SetPlace gives a place of the program's own a name. find says where it is in the
// window now, and ok false while it is nowhere. It is asked often. Where an element
// has the same name (Spot), that comes first: then find is for the time without it.
func (s *Workbench) SetPlace(name string, find func() (at dock.Rect, ok bool)) {
	if s.places == nil {
		s.places = map[string]func() (dock.Rect, bool){}
	}
	s.places[name] = find
}

// Spot makes an element that a pane draws a place. It is called for each element that
// is built; several of one name are one place, around them all.
func (s *Workbench) Spot(name string, b *ui.DivEl) *ui.DivEl { return s.spot(name, b) }

// HasPlace reports whether there is a place of that name at all, in sight or not. Of
// those by Spot it knows the ones that show.
func (s *Workbench) HasPlace(name string) bool {
	if s.places[name] != nil || len(s.spots[name]) > 0 || slices.Contains(titlePlaces, name) {
		return true
	}
	kind, id, _ := strings.Cut(name, ".")
	if !slices.Contains(panePlaces, kind) {
		return false
	}
	k, _ := kindOf(id)
	return s.tools[k] != nil
}

// Place is where a place is in the window now. ok is false while it is not in sight.
func (s *Workbench) Place(name string) (at dock.Rect, ok bool) {
	if l := s.spots[name]; len(l) > 0 {
		r := around(l)
		if r.W <= 0 { // it has not been laid out yet
			r = s.spotsWere[name]
		}
		return r, r.W > 0
	}
	if find := s.places[name]; find != nil {
		return find()
	}
	kind, id, _ := strings.Cut(name, ".")
	switch kind {
	case "rail":
		x := float32(0)
		if id == "right" {
			x = s.w - railW
		}
		var all dock.Rect
		for _, r := range s.rails {
			if r.Area.X == x {
				for _, b := range r.Icons {
					all = union(all, b)
				}
			}
		}
		return all, all.W > 0
	case "pane":
		return s.paneRect(id)
	case "head":
		r, ok := s.paneRect(id)
		r.Y += headerH
		r.H = min(headLine, r.H-headerH)
		return r, ok && r.H > 0
	case "foot":
		r, ok := s.paneRect(id)
		ok = ok && r.H > headerH+footLine
		r.Y, r.H = r.Y+r.H-footLine, footLine
		return r, ok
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

// paneRect is where a pane is, with its header or tabs.
func (s *Workbench) paneRect(id string) (at dock.Rect, ok bool) {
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
	return dock.Rect{}, false
}

func union(a, b dock.Rect) dock.Rect {
	switch {
	case a.W <= 0:
		return b
	case b.W <= 0:
		return a
	}
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	return dock.Rect{X: x, Y: y, W: max(a.X+a.W, b.X+b.W) - x, H: max(a.Y+a.H, b.Y+b.H) - y}
}

func around(l []*ui.DivEl) (r dock.Rect) {
	for _, b := range l {
		r = union(r, dock.Rect(b.Rect()))
	}
	return r
}

// spot remembers an element as a place.
func (s *Workbench) spot(name string, b *ui.DivEl) *ui.DivEl {
	if s.spots == nil {
		s.spots = map[string][]*ui.DivEl{}
	}
	s.spots[name] = append(s.spots[name], b)
	return b
}

// nextSpots begins another build, whose elements have no place until it is laid
// out.
func (s *Workbench) nextSpots() {
	were := maps.Clone(s.spotsWere)
	if were == nil {
		were = map[string]dock.Rect{}
	}
	for name, l := range s.spots {
		if r := around(l); r.W > 0 {
			were[name] = r
		}
	}
	s.spotsWere = were
	clear(s.spots)
}
