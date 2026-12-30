package workbench

import (
	"slices"
	"strings"
	"unicode"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// palette is the open command palette.
type palette struct {
	input *ui.InputState
	list  ui.ListState
	hits  []paletteItem
	sel   int
	files bool   // it finds files (goto.go)
	empty string // what it says without hits
	// items is all that it offers, and hint what it is for, when it was
	// opened to choose one of them.
	items []paletteItem
	hint  string
	// show is the row to bring into view, once there is a height, plus one.
	show int
}

type paletteItem struct {
	title, detail, icon, keys string
	level                     int
	plain                     bool     // no icon, and no room for one
	marks                     [][2]int // the letters of a file's name that were typed
	run                       func()
}

func (s *Workbench) openPalette() {
	s.menu, s.bar = nil, nil
	p := &palette{input: ui.NewInput("")}
	p.input.OnEdit(func(string) { s.filterPalette() })
	s.palette = p
	s.filterPalette()
}

// pickOne lets the user choose one of these, by typing a part of it.
func (s *Workbench) pickOne(hint string, items []paletteItem) {
	s.openPalette()
	s.palette.hint, s.palette.items = hint, items
	s.filterPalette()
}

// PickRow is a row of Pick.
type PickRow struct {
	Title  string
	Detail string // at the end, dim
	Icon   string // may be empty
	Level  int    // how far it is moved in: below the row above it that has less
	Run    func()
}

// Pick opens a list in the middle of the window, where the user takes a row by a
// click or the keys, or types a part of its title. now is the row to begin at, and
// hint says what the list is for. It can be long; Choose is for a few answers.
func (s *Workbench) Pick(hint string, now int, rows []PickRow) {
	items := make([]paletteItem, len(rows))
	for i, r := range rows {
		items[i] = paletteItem{title: r.Title, detail: r.Detail, icon: r.Icon, plain: r.Icon == "", level: r.Level, run: r.Run}
	}
	s.pickOne(hint, items)
	if now > 0 && now < len(rows) {
		s.palette.sel, s.palette.show = now, now+1
	}
}

func (s *Workbench) closePalette() {
	s.palette = nil
	if s.app != nil && s.app.UI != nil {
		s.app.UI.Focus(nil)
	}
	s.Redraw()
}

// paletteItems is everything the palette offers now.
func (s *Workbench) paletteItems() []paletteItem {
	var out []paletteItem
	for _, id := range s.cmdOrder {
		c := s.commands[id]
		if id == "palette" || c.Enabled != nil && !c.Enabled() {
			continue
		}
		out = append(out, paletteItem{title: c.name(), icon: c.Icon, keys: s.keymap.Text(id), run: c.Run})
	}
	out = append(out, s.paneItems()...)
	for _, g := range s.layout.Groups() {
		for _, id := range g.Tabs {
			if s.known(id) {
				out = append(out, paletteItem{title: s.title(id), detail: "Open tab", icon: s.iconOf(id), run: func() { s.Open(id) }})
			}
		}
	}
	for _, p := range s.recent {
		if s.project == "" || !SamePath(p, s.project) {
			out = append(out, paletteItem{title: p, detail: "Project", icon: "projects", run: func() { s.OpenProject(p) }})
		}
	}
	return out
}

// paneItems is what the tab in front has in its menus, and its other commands.
func (s *Workbench) paneItems() []paletteItem {
	h := s.panes[s.frontTab()]
	if h == nil {
		return nil
	}
	var out []paletteItem
	var add func(items []MenuItem, of string)
	add = func(items []MenuItem, of string) {
		for _, it := range items {
			switch {
			case it.Disabled || it.Label == "":
			case it.Items != nil:
				add(it.Items, of)
			case it.Run != nil:
				keys, detail := it.Keys, it.Detail
				if detail == "" && keys == "" {
					detail = of
				}
				out = append(out, paletteItem{title: it.Label, detail: detail, icon: it.Icon, keys: keys, run: it.Run})
			}
		}
	}
	if m, ok := h.pane.(Menuer); ok {
		_, menus := m.Menus()
		for _, m := range menus {
			add(m.Items(), m.Title)
		}
	}
	if c, ok := h.pane.(Commander); ok {
		add(c.Commands(), "")
	}
	return out
}

func (s *Workbench) filterPalette() {
	p := s.palette
	p.show = 0
	if p.files {
		p.hits = s.fileHits(p.input.Text.Get())
		p.sel = 0
		p.list.SetOffset(0)
		s.Redraw()
		return
	}
	p.empty = "No matches"
	type hit struct {
		it    paletteItem
		score int
	}
	var hits []hit
	q := p.input.Text.Get()
	items := p.items
	if items == nil {
		items = s.paletteItems()
	}
	for _, it := range items {
		if n, ok := match(q, it.title); ok {
			hits = append(hits, hit{it, n})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.score - a.score })
	p.hits = p.hits[:0]
	for _, h := range hits {
		p.hits = append(p.hits, h.it)
	}
	p.sel = 0
	p.list.SetOffset(0)
	s.Redraw()
}

// match scores how well a query fits a title: its letters in order, more
// for letters at the start of words and for runs. ok is false for no fit.
func match(query, title string) (score int, ok bool) {
	t := []rune(strings.ToLower(title))
	i, run := 0, 0
	for _, q := range strings.ToLower(query) {
		if unicode.IsSpace(q) {
			run = 0
			continue
		}
		found := false
		for ; i < len(t); i++ {
			start := i == 0 || !unicode.IsLetter(t[i-1]) && !unicode.IsDigit(t[i-1])
			if t[i] == q {
				run++
				score += run
				if start {
					score += 6
				}
				i++
				found = true
				break
			}
			run = 0
		}
		if !found {
			return 0, false
		}
	}
	return score, true
}

func (s *Workbench) pickPalette(i int) {
	if i < 0 || i >= len(s.palette.hits) {
		return
	}
	run := s.palette.hits[i].run
	s.closePalette()
	run()
}

func (s *Workbench) paletteKey(ev app.KeyEvent) bool {
	p := s.palette
	move := func(d int) {
		if n := len(p.hits); n > 0 {
			p.sel = min(max(p.sel+d, 0), n-1)
			p.list.ScrollToRow(p.sel)
		}
		s.Redraw()
	}
	switch ev.Key {
	case app.KeyDown:
		move(1)
	case app.KeyUp:
		move(-1)
	case app.KeyPageDown:
		move(8)
	case app.KeyPageUp:
		move(-8)
	case app.KeyEnter:
		s.pickPalette(p.sel)
	case app.KeyEscape:
		s.closePalette()
	case app.KeyTab:
	default:
		return false // typing goes to the field
	}
	return true
}

const paletteRow = 30

func (s *Workbench) paletteView() ui.Element {
	c, p := s.colors, s.palette
	w := min(620, s.w-24)
	h := min(float32(max(len(p.hits), 1))*paletteRow, 12*paletteRow, s.h-140)
	if p.show > 0 {
		if p.list.ViewH() > 0 { // it has been laid out
			p.list.ScrollToRow(min(p.show+3, len(p.hits)) - 1) // with some of what follows
			p.show = 0
		}
		s.Redraw()
	}
	hint := "Search commands, tabs and projects"
	switch {
	case p.files:
		hint = "Part of a file's name, or name:line"
	case p.hint != "":
		hint = p.hint
	}
	box := ui.Div().Col().W(w).Rounded(10).Bg(c.Popup).Border(1, c.PopupLine).Shadow(28, 0, 10, ui.RGBA{A: 0.45})
	box.Children(ui.Div().Row().H(44).PadXY(12, 0).Gap(4).ItemsCenter().Children(
		Icon("search", 18, c.Muted),
		ui.Div().Grow().Children(ui.Input(p.input, w-60).Bg(ui.RGBA{}).Border(0, ui.RGBA{}).Accent(ui.RGBA{}).
			TextColor(c.Text).SizePx(14).Placeholder(hint, c.Faint).Focus())),
		ui.Div().H(1).Bg(c.PopupLine))
	if len(p.hits) == 0 {
		box.Children(ui.Div().H(paletteRow + 12).JustifyCenter().ItemsCenter().Children(s.text(p.empty, c.Faint)))
	} else {
		box.Children(ui.Div().P(6).Children(ui.List(&p.list, paletteRow, len(p.hits), func(i int) ui.Element {
			it := p.hits[i]
			row := ui.Div().Row().H(paletteRow).PadXY(8, 0).Gap(8).Rounded(5).ItemsCenter().OnClick(func() { s.pickPalette(i) }).
				Access(ui.Access{Role: ui.RoleMenuItem, Name: it.title, Selected: i == p.sel, Checked: -1, Expanded: -1})
			if i == p.sel {
				row.Bg(c.PopupRow)
			} else {
				row.HoverBg(c.Hover)
			}
			if p.files {
				name := s.marked(it.title, it.marks)
				room := w - 80 - s.textWidth(it.title)
				if room < 40 { // the name alone, or what fits of it
					name, room = s.text(s.elide(it.title, w-80), c.Text), 0
				}
				row.Children(Icon(it.icon, 16, c.Icon), name)
				if room > 0 {
					row.Children(s.text(s.elide(it.detail, room), c.Faint))
				}
				return row
			}
			tail := it.keys
			if it.detail != "" {
				tail = it.detail
			}
			if it.plain {
				in := float32(0)
				if p.input.Text.Get() == "" { // else they are no longer below each other
					in = float32(min(it.level, 8)) * 16
				}
				return row.Children(ui.Div().Size(in, 1), s.text(s.elide(it.title, w-60-in-s.textWidth(tail)), c.Text), ui.Div().Grow(), s.text(tail, c.Faint))
			}
			return row.Children(Icon(it.icon, 16, c.Icon), s.text(s.elide(it.title, w-80-s.textWidth(tail)), c.Text), ui.Div().Grow(), s.text(tail, c.Faint))
		}).W(w - 12).H(h).AutoHideBar()))
	}
	return ui.PositionedModal(box, (s.w-w)/2, min(90, s.h/8), c.Shade, s.closePalette)
}
