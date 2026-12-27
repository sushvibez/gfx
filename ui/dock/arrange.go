package dock

import "slices"

// Rect is a box in logical pixels.
type Rect struct{ X, Y, W, H float32 }

// Contains reports whether the point is in r.
func (r Rect) Contains(x, y float32) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Metrics of the arrangement, logical pixels.
const (
	Gap       = 5  // between two panels
	TabStrip  = 41 // a tab group's strip, its line included
	minSide   = 170
	minMain   = 260
	minBottom = 96
	minMainH  = 130
	minGroup  = 110
)

// PanelBox is an open side panel and where it goes.
type PanelBox struct {
	Slot Slot
	ID   string
	Rect Rect
}

// GroupBox is a tab group and where it goes. Tabs holds only the panes that
// can be shown; Node is the layout's own group.
type GroupBox struct {
	Node   *Node
	Tabs   []string
	Active string
	Rect   Rect
}

// Splitter is a draggable gap. Kind is the slot it sizes, or Main for the
// split Node.
type Splitter struct {
	Kind     Slot
	Node     int
	Vertical bool // a vertical bar, dragged sideways
	Rect     Rect
	span     float32 // what a ratio is a share of
	size     float32 // the size as drawn, which a drag starts from
}

// Arrangement is a layout fitted to a window.
type Arrangement struct {
	Area      Rect
	Panels    []PanelBox
	Groups    []GroupBox
	Splitters []Splitter
}

// Arrange fits the layout into area. known says which panes can be shown;
// the others keep their place in the layout but take no room. In a window
// too small for everything the panel holding focus is the last to go.
func (l *Layout) Arrange(area Rect, known func(string) bool, focus string) Arrangement {
	a := Arrangement{Area: area}
	if g := l.GroupByID(l.alone); g != nil && visible(g, known) {
		a.groups(g, area, known)
		return a
	}
	open := func(s Slot) string {
		if id := l.Open[s]; id != "" && (known == nil || known(id)) {
			return id
		}
		return ""
	}
	left, right, bottom, bright := open(Left), open(Right), open(Bottom), open(BottomRight)
	has := func(ids ...string) bool { return focus != "" && slices.Contains(ids, focus) }

	// Too small for a panel beside the main area: one of them has it all.
	if area.H < minMainH+Gap+minBottom && (bottom != "" || bright != "") {
		if has(bottom, bright) {
			left, right = "", ""
		} else {
			bottom, bright = "", ""
		}
	}
	top := area
	if bottom != "" || bright != "" {
		h := min(max(l.BottomH, minBottom), area.H-Gap-minMainH)
		if area.H < minMainH+Gap+minBottom {
			h = area.H
		}
		row := Rect{area.X, area.Y + area.H - h, area.W, h}
		top.H = area.H - h - Gap
		if top.H > 0 {
			a.Splitters = append(a.Splitters, Splitter{Kind: Bottom, Rect: Rect{area.X, row.Y - Gap, area.W, Gap}, size: h})
		}
		two := bottom != "" && bright != ""
		if two && area.W < 2*minSide+Gap {
			if has(bright) {
				bottom = ""
			} else {
				bright = ""
			}
			two = false
		}
		if two {
			span := row.W - Gap
			w := min(max(span*l.BottomSplit, minSide), span-minSide)
			a.Splitters = append(a.Splitters, Splitter{Kind: BottomRight, Vertical: true, Rect: Rect{row.X + w, row.Y, Gap, h}, span: span, size: w})
			a.Panels = append(a.Panels,
				PanelBox{Bottom, bottom, Rect{row.X, row.Y, w, h}},
				PanelBox{BottomRight, bright, Rect{row.X + w + Gap, row.Y, span - w, h}})
		} else if bottom != "" {
			a.Panels = append(a.Panels, PanelBox{Bottom, bottom, row})
		} else {
			a.Panels = append(a.Panels, PanelBox{BottomRight, bright, row})
		}
	}
	if top.H <= 0 {
		return a
	}

	lw, rw := float32(0), float32(0)
	if left != "" {
		lw = max(l.LeftW, minSide)
	}
	if right != "" {
		rw = max(l.RightW, minSide)
	}
	// room is what the sides may take together.
	room := func() float32 {
		r := top.W - minMain
		if lw > 0 {
			r -= Gap
		}
		if rw > 0 {
			r -= Gap
		}
		return r
	}
	first, second := &rw, &lw // give way in this order
	if has(right) {
		first, second = &lw, &rw
	}
	for _, p := range []*float32{first, second} {
		if over := lw + rw - room(); over > 0 && *p > 0 {
			*p = max(*p-over, minSide)
		}
	}
	for _, p := range []*float32{first, second} {
		if lw+rw > room() && *p > 0 {
			if lone := lw == 0 || rw == 0; lone && has(left, right) {
				// Not even one fits beside the main area, and it is the one
				// in use: it takes the room.
				id, slot := left, Left
				if rw > 0 {
					id, slot = right, Right
				}
				a.Panels = append(a.Panels, PanelBox{slot, id, top})
				return a
			}
			*p = 0
		}
	}
	main := top
	if lw > 0 {
		a.Panels = append(a.Panels, PanelBox{Left, left, Rect{top.X, top.Y, lw, top.H}})
		a.Splitters = append(a.Splitters, Splitter{Kind: Left, Vertical: true, Rect: Rect{top.X + lw, top.Y, Gap, top.H}, size: lw})
		main.X += lw + Gap
		main.W -= lw + Gap
	}
	if rw > 0 {
		x := top.X + top.W - rw
		a.Panels = append(a.Panels, PanelBox{Right, right, Rect{x, top.Y, rw, top.H}})
		a.Splitters = append(a.Splitters, Splitter{Kind: Right, Vertical: true, Rect: Rect{x - Gap, top.Y, Gap, top.H}, size: rw})
		main.W -= rw + Gap
	}
	a.groups(l.Main, main, known)
	if len(a.Groups) == 0 { // nothing to show: the empty main area
		a.Groups = []GroupBox{{Node: l.Current(), Rect: main}}
	}
	return a
}

// visible reports whether any tab under n can be shown.
func visible(n *Node, known func(string) bool) bool {
	if n.Leaf() {
		return len(shown(n.Tabs, known)) > 0
	}
	return visible(n.A, known) || visible(n.B, known)
}

func (a *Arrangement) groups(n *Node, r Rect, known func(string) bool) {
	if n.Leaf() {
		tabs := shown(n.Tabs, known)
		if len(tabs) == 0 {
			return
		}
		active := n.Active
		if !slices.Contains(tabs, active) {
			active = tabs[0]
		}
		a.Groups = append(a.Groups, GroupBox{Node: n, Tabs: tabs, Active: active, Rect: r})
		return
	}
	switch va, vb := visible(n.A, known), visible(n.B, known); {
	case !vb:
		a.groups(n.A, r, known)
		return
	case !va:
		a.groups(n.B, r, known)
		return
	}
	span := r.H - Gap
	if n.Row {
		span = r.W - Gap
	}
	size := span * n.Ratio
	if span > 2*minGroup {
		size = min(max(size, minGroup), span-minGroup)
	}
	ra, rb := r, r
	bar := Splitter{Kind: Main, Node: n.ID, Vertical: n.Row, span: span, size: size}
	if n.Row {
		ra.W, rb.X, rb.W = size, r.X+size+Gap, span-size
		bar.Rect = Rect{r.X + size, r.Y, Gap, r.H}
	} else {
		ra.H, rb.Y, rb.H = size, r.Y+size+Gap, span-size
		bar.Rect = Rect{r.X, r.Y + size, r.W, Gap}
	}
	a.Splitters = append(a.Splitters, bar)
	a.groups(n.A, ra, known)
	a.groups(n.B, rb, known)
}

// Resize applies a splitter drag: s as it was when the drag started, and
// how far the pointer has come since.
func (l *Layout) Resize(s Splitter, area Rect, dx, dy float32) {
	clamp := func(v, lo, hi float32) float32 { return max(min(v, hi), lo) }
	switch s.Kind {
	case Left:
		l.LeftW = clamp(s.size+dx, minSide, area.W-minMain)
	case Right:
		l.RightW = clamp(s.size-dx, minSide, area.W-minMain)
	case Bottom:
		l.BottomH = clamp(s.size-dy, minBottom, area.H-Gap-minMainH)
	case BottomRight:
		l.BottomSplit = clamp((s.size+dx)/s.span, 0.1, 0.9)
	case Main:
		n, d := l.split(s.Node), dy
		if s.Vertical {
			d = dx
		}
		if n != nil && s.span > 0 {
			n.Ratio = clamp((s.size+d)/s.span, 0.05, 0.95)
		}
	}
}

// At is the pane drawn at a point ("" over a gap or an empty group).
func (a Arrangement) At(x, y float32) string {
	for _, p := range a.Panels {
		if p.Rect.Contains(x, y) {
			return p.ID
		}
	}
	for _, g := range a.Groups {
		if g.Rect.Contains(x, y) {
			return g.Active
		}
	}
	return ""
}

// ---- dropping -----------------------------------------------------------

// Rail is one group of rail icons: the area that takes a drop for its slot
// and the boxes of its icons, top to bottom.
type Rail struct {
	Slot  Slot
	Area  Rect
	Icons []Rect
}

// Target is where a dragged pane would land.
type Target struct {
	// Slot is the side it docks at, or Main.
	Slot Slot
	// Index is its place among the side's icons or the group's tabs; -1 last.
	Index int
	// Group is the tab group, and Edge the side of it to split off ("" to
	// join its tabs).
	Group int
	Edge  Edge
	// Mark is what to highlight.
	Mark Rect
}

// edgeBand is how close to the window's edge a drop docks at that side.
const edgeBand = 28

// DropAt is where a pane dropped at (x, y) lands. tabs holds the boxes of
// each group's tabs as drawn, by group id.
func (a Arrangement) DropAt(x, y float32, rails []Rail, tabs map[int][]Rect) (Target, bool) {
	for _, r := range rails {
		if !r.Area.Contains(x, y) {
			continue
		}
		t := Target{Slot: r.Slot, Index: len(r.Icons)}
		mark := Rect{r.Area.X + 5, r.Area.Y + 4, r.Area.W - 10, 2}
		for i, ic := range r.Icons {
			if y < ic.Y+ic.H/2 {
				t.Index = i
				mark.Y = ic.Y - 6
				break
			}
			mark.Y = ic.Y + ic.H + 4
		}
		t.Mark = mark
		return t, true
	}
	if !a.Area.Contains(x, y) {
		return Target{}, false
	}
	// A panel that is open takes the drop for its side.
	for _, p := range a.Panels {
		if p.Rect.Contains(x, y) {
			return Target{Slot: p.Slot, Index: -1, Mark: p.Rect}, true
		}
	}
	r := a.Area
	side := min(r.W/3, 320)
	switch {
	case x < r.X+edgeBand:
		return Target{Slot: Left, Index: -1, Mark: Rect{r.X, r.Y, side, r.H}}, true
	case x >= r.X+r.W-edgeBand:
		return Target{Slot: Right, Index: -1, Mark: Rect{r.X + r.W - side, r.Y, side, r.H}}, true
	case y >= r.Y+r.H-edgeBand:
		h := min(r.H/3, defaultBottom)
		return Target{Slot: Bottom, Index: -1, Mark: Rect{r.X, r.Y + r.H - h, r.W, h}}, true
	}
	for _, g := range a.Groups {
		if !g.Rect.Contains(x, y) {
			continue
		}
		b := g.Rect
		t := Target{Slot: Main, Group: g.Node.ID, Index: -1, Mark: b}
		if len(g.Tabs) == 0 {
			return t, true
		}
		if y < b.Y+TabStrip {
			mark := Rect{b.X + 6, b.Y + 8, 2, TabStrip - 16}
			boxes := tabs[g.Node.ID]
			t.Index = len(boxes)
			for i, tb := range boxes {
				if x < tb.X+tb.W/2 {
					t.Index = i
					mark.X = tb.X - 3
					break
				}
				mark.X = tb.X + tb.W + 1
			}
			// The boxes cover the tabs that can be shown; count in the
			// group's own list, which may hold others.
			if t.Index < len(g.Tabs) {
				t.Index = slices.Index(g.Node.Tabs, g.Tabs[t.Index])
			} else {
				t.Index = -1
			}
			t.Mark = mark
			return t, true
		}
		body := Rect{b.X, b.Y + TabStrip, b.W, b.H - TabStrip}
		fx, fy := (x-body.X)/body.W, (y-body.Y)/body.H
		switch m := min(fx, 1-fx, fy, 1-fy); {
		case m > 0.25:
			return t, true
		case m == fx:
			t.Edge, t.Mark = EdgeLeft, Rect{body.X, body.Y, body.W / 2, body.H}
		case m == 1-fx:
			t.Edge, t.Mark = EdgeRight, Rect{body.X + body.W/2, body.Y, body.W / 2, body.H}
		case m == fy:
			t.Edge, t.Mark = EdgeTop, Rect{body.X, body.Y, body.W, body.H / 2}
		default:
			t.Edge, t.Mark = EdgeBottom, Rect{body.X, body.Y + body.H/2, body.W, body.H / 2}
		}
		return t, true
	}
	return Target{}, false
}

// Drop puts a pane where DropAt said.
func (l *Layout) Drop(id string, t Target) {
	switch {
	case t.Slot != Main:
		l.MoveTool(id, t.Slot, t.Index)
	case t.Edge != "":
		l.Split(id, t.Group, t.Edge)
	default:
		l.MoveToMain(id, t.Group, t.Index)
	}
}
