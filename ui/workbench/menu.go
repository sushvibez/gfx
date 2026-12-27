package workbench

import (
	"path/filepath"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// MenuItem is a line of a popup menu. An empty Label is a separator; a
// line without Run is a heading.
type MenuItem struct {
	Label, Keys, Icon string
	Avatar            string // a name, drawn as its coloured initial in place of Icon
	Detail            string // after the label, dim
	Note              string // at the end, with a yellow dot: it wants attention
	Checked, Disabled bool
	Run               func()
	Close             func() // an x at the end does this; the menu stays
}

type menu struct {
	items []MenuItem
	x, y  float32
	right bool // x is the menu's right edge
	hl    int  // the item the arrow keys are on, -1 none

	scroll ui.ScrollState // of a menu taller than the window
	follow bool           // bring the item hl into view
}

// OpenMenu opens a menu with its top left corner at a window position.
func (s *Workbench) OpenMenu(x, y float32, items []MenuItem) {
	s.menu = &menu{items: items, x: x, y: y, hl: -1}
	s.Redraw()
}

// OpenMenuRight opens a menu with its top right corner there.
func (s *Workbench) OpenMenuRight(x, y float32, items []MenuItem) {
	s.OpenMenu(x, y, items)
	s.menu.right = true
}

func (s *Workbench) closeMenu() { s.menu = nil; s.Redraw() }

func (it MenuItem) can() bool { return it.Run != nil && !it.Disabled }

func (s *Workbench) pickMenu(i int) {
	it := s.menu.items[i]
	if !it.can() {
		return
	}
	s.closeMenu()
	it.Run()
}

// menuKey moves through the open menu.
func (s *Workbench) menuKey(ev app.KeyEvent) bool {
	m := s.menu
	step := func(d int) {
		for n, i := 0, m.hl; n < len(m.items); n++ {
			if i += d; i < 0 {
				i = len(m.items) - 1
			} else if i >= len(m.items) {
				i = 0
			}
			if m.items[i].can() {
				m.hl, m.follow = i, true
				break
			}
		}
		s.Redraw()
	}
	switch ev.Key {
	case app.KeyDown:
		step(1)
	case app.KeyUp:
		step(-1)
	case app.KeyEnter:
		if m.hl >= 0 {
			s.pickMenu(m.hl)
		}
	case app.KeyEscape:
		s.closeMenu()
	}
	return true
}

func (s *Workbench) menuView() ui.Element {
	c, m := s.colors, s.menu
	w := float32(170)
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
		w = max(w, need+12)
	}
	w = min(w, 420, s.w-8)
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
		if it.Run == nil {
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
			row.HoverBg(c.RowFocus).OnClick(func() { s.pickMenu(i) })
		}
		if m.hl == i {
			row.Bg(c.RowFocus)
		}
		row.Access(ui.Access{Role: ui.RoleMenuItem, Name: it.Label, Disabled: it.Disabled, Checked: -1, Expanded: -1})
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
		label := s.elide(it.Label, room)
		row.Children(s.text(label, fg))
		if left := room - s.textWidth(label) - 8; it.Detail != "" && left > 30 {
			row.Children(s.text(s.elide(it.Detail, left), c.Faint))
		}
		row.Children(ui.Div().Grow())
		if it.Note != "" {
			row.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(s.waitDot(), s.text(it.Note, c.Muted)))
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
		rows.Children(row)
	}
	if room := s.h - 8 - 12; h > room {
		if m.follow {
			m.scroll.Y = max(min(m.scroll.Y, at), at+28-room)
		}
		box.Children(ui.Scroll(&m.scroll).W(w - 12).H(room).BarColor(barColor).Children(rows))
	} else {
		box.Children(rows)
	}
	m.follow = false
	x := m.x
	if m.right {
		x -= w
	}
	return ui.PositionedModal(box, max(x, 4), m.y, ui.RGBA{}, s.closeMenu)
}

// commandItem is a command as a menu line.
func (s *Workbench) commandItem(id string) MenuItem {
	c := s.commands[id]
	return MenuItem{Label: c.Title, Icon: c.Icon, Keys: s.keymap.Text(id), Disabled: c.Enabled != nil && !c.Enabled(), Run: c.Run}
}

func (s *Workbench) mainMenu() []MenuItem {
	items := []MenuItem{
		s.commandItem("project.open"), s.commandItem("project.close"), {},
		s.commandItem("palette"), {},
		s.commandItem("tab.close"), s.commandItem("tab.splitRight"), s.commandItem("tab.splitDown"), {},
		s.commandItem("layout.hideTools"), s.commandItem("layout.reset"), {},
	}
	for _, id := range s.opts.Menu {
		if s.commands[id] != nil {
			items = append(items, s.commandItem(id))
		}
	}
	return append(items, s.commandItem("app.quit"))
}

func (s *Workbench) settingsMenu() []MenuItem {
	theme := func(name, label string, on bool) MenuItem {
		return MenuItem{Label: label, Checked: on, Run: func() { s.SetTheme(name) }}
	}
	return []MenuItem{
		{Label: "Theme"}, theme("dark", "Dark", s.colors.Dark), theme("light", "Light", !s.colors.Dark), {},
		s.commandItem("layout.reset"), s.commandItem("palette"),
	}
}

func (s *Workbench) projectMenu(x, y float32) {
	items := []MenuItem{s.commandItem("project.open")}
	if s.project != "" {
		items = append(items, s.commandItem("project.close"))
	}
	open := func(string) bool { return false }
	if w := s.win; w != nil {
		open = func(p string) bool { return w.find(p) != nil }
		items = append(items, MenuItem{}, MenuItem{Label: "Open projects"})
		for _, p := range w.list {
			it := MenuItem{Label: nameOf(p.path), Avatar: nameOf(p.path), Checked: p == w.cur, Run: func() {
				if err := w.show(p); err != nil {
					s.Say(err.Error())
				}
			}}
			if p.path != "" {
				it.Detail = filepath.Dir(p.path)
			}
			it.Note, _ = w.attention(p.path)
			items = append(items, it)
		}
	}
	var recent []MenuItem
	for _, p := range s.recent {
		if len(recent) == 8 {
			break
		}
		if !open(p) {
			recent = append(recent, MenuItem{Label: filepath.Base(p), Avatar: filepath.Base(p), Detail: filepath.Dir(p),
				Disabled: s.project != "" && SamePath(p, s.project), Run: func() { s.OpenProject(p) }})
		}
	}
	if len(recent) > 0 {
		items = append(append(items, MenuItem{}, MenuItem{Label: "Recent projects"}), recent...)
	}
	s.OpenMenu(x, y, items)
}

// waitDot marks what waits for the user.
func (s *Workbench) waitDot() ui.Element {
	return ui.Div().Size(8, 8).Rounded(4).Bg(s.colors.Yellow)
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

// paneMenu is what can be done with a pane's place.
func (s *Workbench) paneMenu(id string) []MenuItem {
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
		others := func() {
			for _, t := range append([]string(nil), g.Tabs...) {
				if t != id {
					s.ClosePane(t)
				}
			}
		}
		return append(items, MenuItem{}, split("Split right", "splitR", dock.EdgeRight), split("Split down", "splitD", dock.EdgeBottom), MenuItem{},
			MenuItem{Label: "Close", Icon: "close", Keys: s.keymap.Text("tab.close"), Run: func() { s.ClosePane(id) }},
			MenuItem{Label: "Close other tabs", Disabled: len(g.Tabs) < 2, Run: others})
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
