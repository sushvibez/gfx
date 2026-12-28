package workbench

import (
	"path/filepath"
	"slices"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// MenuItem is a line of a popup menu. An empty Label is a separator; a
// line without Run and Items is a heading.
type MenuItem struct {
	Label, Keys, Icon string
	Avatar            string // a name, drawn as its coloured initial in place of Icon
	Detail            string // after the label, dim
	Note              string // at the end, with a Sign before it
	Sign              Sign   // of the Note; NoSign is Waits
	Why               string // beside it while it is Disabled: the reason
	Checked, Disabled bool
	Run               func()
	Close             func()     // an x at the end does this; the menu stays
	Items             []MenuItem // the menu that it opens beside it, in place of Run
}

type menu struct {
	items []MenuItem
	x, y  float32
	right bool  // x is the menu's right edge
	hl    int   // the item the arrow keys are on, -1 none
	sub   *menu // that the item hl has opened

	scroll ui.ScrollState // of a menu taller than the window
	follow bool           // bring the item hl into view

	at  dock.Rect // where it is drawn
	hlY float32   // of the item hl in it
}

// last is the menu that was opened last, which has the keys.
func (m *menu) last() *menu {
	for m.sub != nil {
		m = m.sub
	}
	return m
}

// OpenMenu opens a menu with its top left corner at a window position.
func (s *Workbench) OpenMenu(x, y float32, items []MenuItem) {
	s.menu, s.bar = &menu{items: items, x: x, y: y, hl: -1}, nil
	s.Redraw()
}

// OpenMenuRight opens a menu with its top right corner there.
func (s *Workbench) OpenMenuRight(x, y float32, items []MenuItem) {
	s.OpenMenu(x, y, items)
	s.menu.right = true
}

func (s *Workbench) closeMenu() { s.menu, s.bar = nil, nil; s.Redraw() }

func (it MenuItem) can() bool { return (it.Run != nil || len(it.Items) > 0) && !it.Disabled }

func (s *Workbench) pickMenu(m *menu, i int) {
	it := m.items[i]
	switch {
	case !it.can():
	case len(it.Items) > 0:
		m.open(i)
		s.Redraw()
	default:
		s.closeMenu()
		it.Run()
	}
}

// open opens the menu of an item that has one.
func (m *menu) open(i int) {
	m.hl, m.sub = i, &menu{items: m.items[i].Items, hl: -1}
}

// step moves the arrow keys' item.
func (m *menu) step(d int) {
	for n, i := 0, m.hl; n < len(m.items); n++ {
		if i += d; i < 0 {
			i = len(m.items) - 1
		} else if i >= len(m.items) {
			i = 0
		}
		if m.items[i].can() {
			m.hl, m.follow = i, true
			return
		}
	}
}

// menuOver follows the pointer, once it moves: an item under one that rests
// does not take the keys' place.
func (s *Workbench) menuOver(m *menu, i int) {
	if !s.pointing || m.hl == i && (m.sub != nil) == (len(m.items[i].Items) > 0) {
		return
	}
	m.hl, m.sub = i, nil
	if it := m.items[i]; !it.can() {
		m.hl = -1
	} else if len(it.Items) > 0 {
		m.open(i)
	}
	s.Redraw()
}

// menuKey moves through the open menus.
func (s *Workbench) menuKey(ev app.KeyEvent) bool {
	if !ev.Down {
		return true
	}
	if s.menu == nil {
		s.barKey(ev)
		return true
	}
	m := s.menu.last()
	defer s.Redraw()
	switch ev.Key {
	case app.KeyDown:
		m.step(1)
	case app.KeyUp:
		m.step(-1)
	case app.KeyRight:
		if m.hl >= 0 && len(m.items[m.hl].Items) > 0 {
			m.open(m.hl)
			m.sub.step(1)
		} else if s.bar != nil {
			s.barTo(s.bar.at+1, true)
			s.menu.step(1)
		}
	case app.KeyLeft:
		if m != s.menu {
			s.closeLast()
		} else if s.bar != nil {
			s.barTo(s.bar.at-1, true)
			s.menu.step(1)
		}
	case app.KeyEnter:
		if m.hl >= 0 {
			if s.pickMenu(m, m.hl); m.sub != nil {
				m.sub.step(1)
			}
		}
	case app.KeyEscape:
		if m == s.menu {
			s.closeMenu()
		} else {
			s.closeLast()
		}
	}
	return true
}

// closeLast closes the menu that was opened last, beside another.
func (s *Workbench) closeLast() {
	for m := s.menu; m.sub != nil; m = m.sub {
		if m.sub.sub == nil {
			m.sub = nil
			return
		}
	}
}

// menuViews are the open menus. The first closes them all at a click beside
// them.
func (s *Workbench) menuViews() []ui.Element {
	if s.menu == nil {
		return nil
	}
	dismiss := s.closeMenu
	var out []ui.Element
	var up *menu
	for m := s.menu; m != nil; up, m = m, m.sub {
		w := s.menuWidth(m)
		box, h := s.menuBox(m, w)
		x, y := m.x, m.y
		if m.right {
			x -= w
		}
		if up != nil {
			x, y = up.at.X+up.at.W-4, up.at.Y+up.hlY-up.scroll.Y
			if x+w > s.w {
				x = up.at.X - w + 4
			}
		}
		m.at = dock.Rect{X: max(min(x, s.w-w), 4), Y: max(min(y, s.h-h), s.menuTop(m)), W: w, H: h}
		out = append(out, ui.PositionedModal(box, m.at.X, m.at.Y, ui.RGBA{}, dismiss))
		dismiss = nil
	}
	return out
}

// menuTop is how high a menu may go: one of the main menu's leaves its titles
// free, and scrolls instead.
func (s *Workbench) menuTop(m *menu) float32 {
	if s.bar != nil && m == s.menu {
		return m.y
	}
	return 0
}

const whyPx = 11 // the size of the reasons in a menu

func (s *Workbench) whyWidth(t string) float32 { return s.textWidth(t) * whyPx / fontPx }

func (s *Workbench) menuWidth(m *menu) float32 {
	w, most := float32(170), float32(420)
	for _, it := range m.items {
		need := 12 + 24 + s.textWidth(it.Label) + 16
		if it.Keys != "" {
			need += 24 + s.textWidth(it.Keys)
		}
		if it.Note != "" {
			need += 24 + 14 + s.textWidth(it.Note)
		}
		if it.Detail != "" {
			need += 8 + min(s.textWidth(it.Detail), 200)
		}
		if it.Avatar != "" && it.Checked {
			need += 24
		}
		if it.Close != nil {
			need += 34
		}
		if len(it.Items) > 0 {
			need += 24
		}
		if it.Disabled && it.Why != "" {
			need += 8 + s.whyWidth(it.Why)
			most = 520
		}
		w = max(w, need+12)
	}
	return min(w, most, s.w-8)
}

// menuBox is a menu w wide, and its height.
func (s *Workbench) menuBox(m *menu, w float32) (ui.Element, float32) {
	c := s.colors
	box := ui.Div().Col().W(w).P(6).Rounded(8).Bg(c.Popup).Border(1, c.PopupLine).Shadow(20, 0, 8, ui.RGBA{A: 0.4}).Role(ui.RoleMenu, "")
	rows := ui.Div().Col().W(w - 12)
	var h, at float32 // of the rows so far, and where the item hl is
	for i, it := range m.items {
		if i == m.hl {
			at = h
		}
		if it.Label == "" {
			h += 9
			rows.Children(ui.Div().H(9).PadXY(6, 4).Children(ui.Div().H(1).Bg(c.PopupLine)))
			continue
		}
		if it.Run == nil && len(it.Items) == 0 && !it.Disabled {
			h += 24
			rows.Children(ui.Div().Row().H(24).PadXY(8, 0).ItemsCenter().Children(ui.Text(it.Label, c.Faint).SizePx(12)))
			continue
		}
		h += 28
		fg, ic := c.Text, c.Icon
		row := ui.Div().Row().H(28).PadXY(8, 0).Gap(8).Rounded(5).ItemsCenter()
		if it.Disabled {
			fg, ic = c.Faint, c.Faint
		} else {
			row.HoverBg(c.PopupRow).OnClick(func() { s.pickMenu(m, i) })
		}
		row.OnHoverMove(func(float32, float32) { s.menuOver(m, i) })
		if m.hl == i {
			row.Bg(c.PopupRow)
		}
		expanded := int8(-1)
		if len(it.Items) > 0 {
			expanded = 0
			if m.sub != nil && m.hl == i {
				expanded = 1
			}
		}
		why := ""
		if it.Disabled {
			why = it.Why
		}
		row.Access(ui.Access{Role: ui.RoleMenuItem, Name: it.Label, Description: why, Disabled: it.Disabled, Checked: -1, Expanded: expanded})
		switch {
		case it.Avatar != "":
			row.Children(s.avatar(it.Avatar, 16))
		case it.Checked:
			row.Children(Icon("check", 16, ic))
		case it.Icon != "":
			row.Children(Icon(it.Icon, 16, ic))
		default:
			row.Children(ui.Div().Size(16, 16))
		}
		room := w - 12 - 16 - 24 - 8
		if it.Keys != "" {
			room -= s.textWidth(it.Keys) + 24
		}
		if it.Note != "" {
			room -= s.textWidth(it.Note) + 38
		}
		tick := it.Avatar != "" && it.Checked
		if tick {
			room -= 24
		}
		if it.Close != nil {
			room -= 34
		}
		if len(it.Items) > 0 {
			room -= 24
		}
		label := s.elide(it.Label, room)
		row.Children(s.text(label, fg))
		if why != "" {
			row.Children(ui.Text(why, c.Faint).SizePx(whyPx).Truncate())
		}
		if left := room - s.textWidth(label) - 8; it.Detail != "" && left > 30 {
			row.Children(s.text(s.elide(it.Detail, left), c.Faint))
		}
		row.Children(ui.Div().Grow())
		if it.Note != "" {
			row.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(s.Sign(max(it.Sign, Waits)), s.text(it.Note, c.Muted)))
		}
		if tick {
			row.Children(Icon("check", 16, ic))
		}
		if it.Keys != "" {
			row.Children(s.text(it.Keys, c.Faint))
		}
		if it.Close != nil {
			row.Children(ui.Div().Size(18, 18).Rounded(4).JustifyCenter().ItemsCenter().HoverBg(c.Press).OnClick(it.Close).
				Role(ui.RoleButton, "Close "+it.Label).Children(Icon("close", 14, c.Muted)))
		}
		if len(it.Items) > 0 {
			row.Children(Icon("right", 14, c.Muted))
		}
		rows.Children(row)
	}
	m.hlY = at
	room := s.h - s.menuTop(m) - 8 - 12
	if h > room {
		if m.follow {
			m.scroll.Y = max(min(m.scroll.Y, at), at+28-room)
		}
		box.Children(ui.Scroll(&m.scroll).W(w - 12).H(room).BarColor(barColor).Children(rows))
	} else {
		box.Children(rows)
	}
	m.follow = false
	return box, min(h, room) + 12
}

// commandItem is a command as a menu line.
func (s *Workbench) commandItem(id string) MenuItem {
	c := s.commands[id]
	it := MenuItem{Label: c.name(), Icon: c.Icon, Keys: s.keymap.Text(id), Disabled: c.Enabled != nil && !c.Enabled(), Run: c.Run}
	if it.Disabled && c.Why != nil {
		it.Why = c.Why()
	}
	return it
}

func (s *Workbench) projectMenu(x, y float32) {
	var list []*openProject
	if w := s.win; w != nil {
		list = w.ordered(w.list)
	}
	s.projectMenuOf(x, y, list)
}

// projectMenuOf lists the open projects in this order, which stays while the
// menu does.
func (s *Workbench) projectMenuOf(x, y float32, list []*openProject) {
	items := []MenuItem{s.commandItem("project.open")}
	if s.project != "" {
		items = append(items, s.commandItem("project.close"))
	}
	if w := s.win; w != nil {
		items = append(items, w.openItems(list, func() {
			// It is off the list, and the menu goes on without it.
			w.cur.wb.projectMenuOf(x, y, slices.DeleteFunc(list, func(p *openProject) bool { return !slices.Contains(w.list, p) }))
		})...)
	}
	if recent := s.recentItems(); len(recent) > 0 {
		items = append(append(items, MenuItem{}, MenuItem{Label: "Recent projects"}), recent...)
	}
	s.OpenMenu(x, y, items)
}

// isOpen: the project is one of those that are open.
func (s *Workbench) isOpen(p string) bool {
	return s.project != "" && SamePath(p, s.project) || s.win != nil && s.win.find(p) != nil
}

// recentItems are the last projects that are not open.
func (s *Workbench) recentItems() (out []MenuItem) {
	for _, p := range s.recent {
		if len(out) == 8 {
			break
		}
		if !s.isOpen(p) {
			out = append(out, MenuItem{Label: filepath.Base(p), Avatar: filepath.Base(p), Detail: filepath.Dir(p), Run: func() { s.OpenProject(p) }})
		}
	}
	return out
}

func (s *Workbench) runMenu(x, y float32) {
	items := []MenuItem{{Label: "Run"}}
	for _, id := range s.cmdOrder {
		if c := s.commands[id]; c.Runner {
			items = append(items, MenuItem{Label: c.Title, Icon: c.Icon, Checked: id == s.runner,
				Run: func() { s.runner = id; s.Redraw() }})
		}
	}
	s.OpenMenu(x, y, items)
}

// toolsMenu lists every tool window: also those a short rail leaves out.
func (s *Workbench) toolsMenu() []MenuItem {
	items := []MenuItem{{Label: "Tool windows"}}
	var tabs []MenuItem
	for _, id := range s.toolOrder {
		t := s.tools[id]
		if t.Hidden {
			continue
		}
		it := MenuItem{Label: t.Title, Icon: t.Icon, Keys: s.keymap.Text("tool." + id), Checked: s.layout.PlaceOf(id) != "",
			Run: func() { s.Open(id) }}
		if s.layout.HomeOf(id) == "" {
			tabs = append(tabs, it)
		} else {
			items = append(items, it)
		}
	}
	if len(tabs) > 0 {
		items = append(append(items, MenuItem{}, MenuItem{Label: "Tabs"}), tabs...)
	}
	return items
}

// paneMenu has a pane's own entries, and what can be done with its place.
func (s *Workbench) paneMenu(id string) []MenuItem {
	if h := s.panes[id]; h != nil {
		if o, ok := h.pane.(Optioner); ok {
			if own := o.Options(); len(own) > 0 {
				return append(append(slices.Clone(own), MenuItem{}), s.placeMenu(id)...)
			}
		}
	}
	return s.placeMenu(id)
}

func (s *Workbench) placeMenu(id string) []MenuItem {
	place := s.layout.PlaceOf(id)
	move := func(label string, slot dock.Slot) MenuItem {
		return MenuItem{Label: label, Checked: place == slot, Run: func() { s.MovePane(id, slot) }}
	}
	items := []MenuItem{{Label: "Move to"}, move("Left", dock.Left), move("Right", dock.Right), move("Bottom left", dock.Bottom),
		move("Bottom right", dock.BottomRight), move("Main tab", dock.Main)}
	if g := s.layout.GroupOf(id); g != nil {
		split := func(label, ic string, e dock.Edge) MenuItem {
			return MenuItem{Label: label, Icon: ic, Disabled: len(g.Tabs) < 2, Run: func() {
				if s.layout.Split(id, g.ID, e) {
					s.layoutChanged()
					s.setFocus(id)
				}
			}}
		}
		others := slices.DeleteFunc(slices.Clone(g.Tabs), func(t string) bool { return t == id || s.fixed(t) })
		items = append(items, MenuItem{}, s.expandItem(id), split("Split right", "splitR", dock.EdgeRight), split("Split down", "splitD", dock.EdgeBottom), MenuItem{})
		if !s.fixed(id) {
			items = append(items, MenuItem{Label: "Close", Icon: "close", Keys: s.keymap.Text("tab.close"), Run: func() { s.ClosePane(id) }})
		}
		return append(items, MenuItem{Label: "Close other tabs", Disabled: len(others) == 0, Run: func() { s.closeTabs(others) }},
			s.commandItem("tab.closeAll"))
	}
	if place != "" {
		items = append(items, MenuItem{}, MenuItem{Label: "Hide", Icon: "hide", Keys: s.keymap.Text("tool." + id), Run: func() { s.hide(id) }})
	}
	return items
}

// MovePane docks a pane at a side, or makes it a tab (dock.Main).
func (s *Workbench) MovePane(id string, slot dock.Slot) {
	if s.layout.PlaceOf(id) == slot {
		return
	}
	if slot == dock.Main {
		s.layout.MoveToMain(id, 0, -1)
	} else {
		s.layout.MoveTool(id, slot, -1)
	}
	s.layoutChanged()
	s.setFocus(id)
}
