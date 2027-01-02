package workbench

import (
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// Placer is a Pane that can say where what it shows is, such as a file's
// path. Its tab says it when the pointer rests there, below the whole title.
type Placer interface{ Place() string }

const (
	tabGap    = 4
	tabX      = 18 + 5 // the x and what is beside it
	tabsLeft  = 6      // before the first tab
	tabPeek   = 28     // how much of its neighbours shows beside a tab that was scrolled to
	tabsBarH  = 3
	tabsGrabH = 7 // the bar takes the pointer above the tabs
)

// tabStrip is a tab group's strip from one build to the next. Tabs are as
// wide as their titles want. Those that don't fit side by side are scrolled
// sideways: by the wheel, by a bar along the top edge that shows under the
// pointer, and by the group itself to its active tab.
type tabStrip struct {
	scroll ui.ScrollState
	hover  core.Property[bool]
	drag   bool
	from   float32 // the offset a drag of the bar began at
	build  uint64

	// The active tab is brought into view when one of these changes, not
	// at every build: the user may look elsewhere.
	active string // "" to bring it in again
	room   float32
}

// strip is a group's strip, which is made when the group first shows.
func (s *Workbench) strip(id int) *tabStrip {
	t := s.strips[id]
	if t == nil {
		t = &tabStrip{}
		s.strips[id] = t
	}
	t.build = s.build
	return t
}

// dropStrips forgets the strips of groups that are gone.
func (s *Workbench) dropStrips() {
	for id, t := range s.strips {
		if t.build != s.build {
			delete(s.strips, id)
		}
	}
}

// tabFit is how a group's tabs lie in its strip.
type tabFit struct {
	widths []float32
	total  float32 // of all, with the gaps between them
	room   float32 // what the strip has for them
	over   bool    // they don't fit
	// The first tabs are fixed: they stand before the strip and do not
	// scroll. total and room are without them.
	fixed  int
	fixedW float32
}

func (s *Workbench) fitTabs(g dock.GroupBox) tabFit {
	f := tabFit{room: g.Rect.W - tabsLeft - 8 - 30 - float32(len(s.actions(g.Active)))*30}
	for i, id := range g.Tabs {
		w := 8 + 18 + 6 + s.textWidth(s.title(id)) + 12 + tabX + 1
		if s.fixed(id) && f.fixed == i {
			w = min(w-tabX, tabMax)
			f.fixed++
			f.fixedW += w + tabGap
		} else {
			w = min(w, tabMax)
			f.total += w + tabGap
		}
		f.widths = append(f.widths, w)
	}
	f.total -= tabGap
	if f.fixed > 0 && f.fixed < len(g.Tabs) {
		f.fixedW += 1 + tabGap // a line after them
	}
	f.room -= f.fixedW
	if f.over = f.total > f.room; f.over {
		f.room = max(f.room-30, 40) // the arrow
		f.total = -tabGap
		for i := f.fixed; i < len(f.widths); i++ {
			f.widths[i] = min(f.widths[i], f.room)
			f.total += f.widths[i] + tabGap
		}
	}
	return f
}

// span is where tab i lies among those that scroll.
func (f tabFit) span(i int) (from, to float32) {
	for _, w := range f.widths[f.fixed:i] {
		from += w + tabGap
	}
	return from, from + f.widths[i]
}

// settle keeps the offset within bounds, and brings the active tab into view
// when it is another one, was opened again, or the room has changed.
func (t *tabStrip) settle(g dock.GroupBox, f tabFit) {
	x := t.scroll.X
	if t.active != g.Active || t.room != f.room {
		t.active, t.room = g.Active, f.room
		for i, id := range g.Tabs {
			if id == g.Active && i >= f.fixed {
				from, to := f.span(i)
				peek := min(tabPeek, (f.room-(to-from))/2)
				x = max(min(x, from-peek), to+peek-f.room)
			}
		}
	}
	t.scroll.X = max(min(x, f.total-f.room), 0)
}

// hiddenTabs are the tabs of a group that are out of view, wholly or in part.
func (s *Workbench) hiddenTabs(g dock.GroupBox) []string {
	f, t := s.fitTabs(g), s.strip(g.Node.ID)
	if !f.over {
		return nil
	}
	t.settle(g, f)
	var out []string
	for i, id := range g.Tabs {
		if i < f.fixed {
			continue
		}
		if from, to := f.span(i); from < t.scroll.X-1 || to > t.scroll.X+f.room+1 {
			out = append(out, id)
		}
	}
	return out
}

// group is a tab group: the strip and the active pane.
func (s *Workbench) group(g dock.GroupBox) ui.Element {
	box := s.surface(g.Rect)
	if len(g.Tabs) == 0 {
		return box.Children(s.welcome(g.Rect))
	}
	c := s.colors
	row := ui.Div().Row().Size(g.Rect.W, headerH-1).Padding(0, 8, 0, tabsLeft).Gap(tabGap).ItemsCenter()
	f, t := s.fitTabs(g), s.strip(g.Node.ID)
	t.settle(g, f)
	tabs := ui.Div().Row().H(headerH - 1).Gap(tabGap).ItemsCenter()
	left := g.Rect.X + tabsLeft
	boxes := make([]dock.Rect, 0, len(g.Tabs))
	for i, id := range g.Tabs[:f.fixed] {
		w := f.widths[i]
		row.Children(s.tab(g, id, w))
		boxes = append(boxes, dock.Rect{X: left, Y: g.Rect.Y + 7, W: w, H: tabH})
		left += w + tabGap
	}
	if f.fixed > 0 && f.fixed < len(g.Tabs) {
		row.Children(ui.Div().Size(1, 18).Bg(c.Outline))
		left += 1 + tabGap
	}
	x := left - t.scroll.X
	for i, id := range g.Tabs {
		if i < f.fixed {
			continue
		}
		w := f.widths[i]
		tabs.Children(s.tab(g, id, w))
		// Where a tab can be dropped: one that is out of view has no width.
		a, b := max(min(x, left+f.room), left), max(min(x+w, left+f.room), left)
		boxes = append(boxes, dock.Rect{X: a, Y: g.Rect.Y + 7, W: b - a, H: tabH})
		x += w + tabGap
	}
	s.tabRects[g.Node.ID] = boxes
	if f.over {
		view := ui.Scroll(&t.scroll).W(f.room).H(headerH - 1).BarColor(ui.RGBA{}).Children(tabs.W(f.total))
		var b *ui.DivEl
		b = s.button("down", "Tabs out of view", 26, c.Icon, func() {
			r := b.Rect()
			s.tabsMenu(g.Node.ID, r.X+r.W, r.Y+r.H+4)
		})
		row.Children(view, ui.Div().Grow(), s.spot("buttons."+g.Active, b))
	} else {
		row.Children(tabs, ui.Div().Grow())
	}
	for _, a := range s.actions(g.Active) {
		row.Children(s.spot("buttons."+g.Active, s.button(a.Icon, a.Tip, 26, c.Icon, a.Run)))
	}
	var more *ui.DivEl
	more = s.button("more", "Options", 26, c.Icon, func() {
		r := more.Rect()
		s.OpenMenuRight(r.X+r.W, r.Y+r.H+4, s.paneMenu(g.Active))
	})
	row.Children(s.spot("buttons."+g.Active, more))
	head := ui.Div().AnchorMode().Size(g.Rect.W, headerH-1).Children(at(row, 0, 0))
	if f.over {
		head.OnWheel(func(dx, dy float32) bool {
			// The view inside has taken a sideways wheel unless it is at its end.
			x := max(min(t.scroll.X+dx+dy, f.total-f.room), 0)
			if x == t.scroll.X {
				return false
			}
			t.scroll.X = x
			s.Redraw()
			return true
		}).OnHoverChanged(func(v bool) {
			if t.hover.Get() != v {
				t.hover.Set(v)
			}
		})
		if t.hover.Get() && !s.popup() && !s.drag.on || t.drag {
			head.Children(s.tabsBar(t, f))
		}
	}
	return box.Children(head, ui.Div().H(1).Bg(c.Line), s.body(g.Active, g.Rect.H-headerH))
}

// tabsBar is the bar along a strip's top edge. It can be dragged.
func (s *Workbench) tabsBar(t *tabStrip, f tabFit) ui.Element {
	w := max(f.room*f.room/f.total, 30)
	way := f.room - w
	x := way * t.scroll.X / (f.total - f.room)
	col := barColor
	if t.drag {
		col.A = 0.8
	}
	grab := ui.Div().Key("tabs bar").AnchorMode().Size(w, tabsGrabH).Role(ui.RoleSlider, "Scroll the tabs").
		OnDrag(func(dx, _ float32, ph ui.DragPhase) {
			switch ph {
			case ui.DragStart:
				t.drag, t.from = true, t.scroll.X
			case ui.DragMove:
				if way > 0 {
					t.scroll.X = max(min(t.from+dx*(f.total-f.room)/way, f.total-f.room), 0)
				}
			case ui.DragEnd:
				t.drag = false
			}
			s.Redraw()
		})
	return at(grab.Children(at(ui.Div().Size(w, tabsBarH).Rounded(tabsBarH/2).Bg(col), 0, 2)), tabsLeft+f.fixedW+x, 0)
}

func (s *Workbench) tab(g dock.GroupBox, id string, w float32) ui.Element {
	c := s.colors
	fg := c.Muted
	b := ui.Div().Key("tab "+id).Row().Size(w, tabH).Rounded(6).Padding(0, 5, 0, 8).Gap(6).ItemsCenter().Clip()
	switch {
	case id == g.Active && s.focus == id:
		b.Bg(c.Tab).Border(1, c.TabLine)
		fg = c.Text
	case id == g.Active:
		b.Bg(c.TabIdle).Border(1, c.TabIdleLn)
		fg = c.Text
	default:
		b.HoverBg(c.Hover)
	}
	m := s.tabMark(id)
	fg = m.color(fg, s)
	b.OnClick(func() { s.Open(id) }).OnDoubleClick(func() { s.expand(id) }).
		OnSecondaryClick(func() { r := b.Rect(); s.OpenMenu(r.X, r.Y+r.H+4, s.paneMenu(id)) }).
		Access(ui.Access{Role: ui.RoleTab, Name: s.title(id), Selected: id == g.Active, Checked: -1, Expanded: -1})
	s.dragSource(b, id)
	if s.fixed(id) {
		b.Children(Icon(s.iconOf(id), 18, fg), s.text(s.elide(s.title(id), w-8-18-6-12), fg))
		return s.tipMore(b, s.title(id), s.placeOf(id))
	}
	mark, place := Icon("close", 14, c.Faint), s.placeOf(id)
	say := func(what string) {
		if place == "" {
			place = s.title(id)
		}
		place += ", " + what
	}
	if m != markNone {
		say(markSay[m].word)
	}
	if s.unsaved(id) { // the x is a dot, and closes all the same: it asks
		mark = ui.Div().Size(8, 8).Rounded(4).Bg(c.Text)
		say("not saved")
	}
	b.Children(Icon(s.iconOf(id), 18, fg), s.text(s.elide(s.title(id), w-8-18-6-12-tabX), fg), ui.Div().Grow(),
		s.IconHover(ui.Div().Size(18, 18).Rounded(4).JustifyCenter().ItemsCenter(), false).OnClick(func() { s.ClosePane(id) }).
			Role(ui.RoleButton, "Close "+s.title(id)).Children(mark))
	return s.tipMore(b, s.title(id), place)
}

// placeOf is where a pane's content is, "" when that says no more than its
// title.
func (s *Workbench) placeOf(id string) string {
	if h := s.panes[id]; h != nil {
		if p, ok := h.pane.(Placer); ok {
			if at := p.Place(); at != s.title(id) {
				return at
			}
		}
	}
	return ""
}

// tabsMenu lists a group's tabs that are out of view, each with an x. It
// stays while tabs are closed from it.
func (s *Workbench) tabsMenu(group int, x, y float32) {
	for _, g := range s.arrange().Groups {
		if g.Node.ID != group {
			continue
		}
		var items []MenuItem
		for _, id := range s.hiddenTabs(g) {
			items = append(items, MenuItem{Label: s.title(id), Icon: s.iconOf(id), Detail: s.placeOf(id), Checked: id == g.Active,
				Run: func() { s.Open(id) },
				Close: func() {
					s.ClosePane(id)
					if s.dialog == nil {
						s.tabsMenu(group, x, y)
					}
				}})
		}
		if len(items) > 0 {
			s.OpenMenuRight(x, y, items)
		}
		return
	}
}
