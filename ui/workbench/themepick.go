package workbench

import (
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/syntax"
	"github.com/sushvibez/gfx/ui/theme"
)

// ThemeSwitch is a program's own switch in the chooser of themes, for
// something that goes with them.
type ThemeSwitch struct {
	Title, Why string
	On         func() bool
	Set        func(on bool)
}

// themePick is the chooser of themes.
type themePick struct {
	scroll   ui.ScrollState
	follow   core.Property[bool]
	switches []*core.Property[bool]
}

func (s *Workbench) openThemes() {
	p := &themePick{}
	p.follow.Set(s.set.Theme == System)
	for _, x := range s.opts.ThemeSwitches {
		on := &core.Property[bool]{}
		on.Set(x.On())
		p.switches = append(p.switches, on)
	}
	s.menu, s.palette = nil, nil
	s.dialog = &dialog{title: "Themes", yes: "Done", run: func() {}, undo: s.themesUndo(), themes: p}
	s.Redraw()
}

// themesUndo goes back to the themes and switches of now: a theme is applied
// as soon as it is picked, and Cancel means that none was.
func (s *Workbench) themesUndo() func() {
	was := s.set
	on := make([]bool, len(s.opts.ThemeSwitches))
	for i, x := range s.opts.ThemeSwitches {
		on[i] = x.On()
	}
	return func() {
		set := s.set
		set.Theme, set.Dark, set.Light = was.Theme, was.Dark, was.Light
		if set != s.set {
			s.change(set)
			s.askSystem(true)
		}
		for i, x := range s.opts.ThemeSwitches {
			if x.On() != on[i] {
				x.Set(on[i])
			}
		}
	}
}

// followSystem turns System on, with the theme in use as the one for its side,
// or off, with the theme in use.
func (s *Workbench) followSystem(on bool) {
	id := s.themeID()
	if !on {
		s.SetTheme(id)
		return
	}
	set := s.set
	if s.colors.Dark {
		set.Dark = id
	} else {
		set.Light = id
	}
	set.Theme = System
	s.change(set)
	s.askSystem(true)
}

// pickTheme takes a theme from the chooser: while the system is followed, it
// is the one for dark or for light.
func (s *Workbench) pickTheme(p theme.Palette) {
	switch {
	case s.set.Theme != System:
		s.SetTheme(p.ID)
		return
	case p.Dark:
		set := s.set
		set.Dark = p.ID
		s.change(set)
	default:
		set := s.set
		set.Light = p.ID
		s.change(set)
	}
}

// picked: the card is marked.
func (s *Workbench) picked(p theme.Palette) bool {
	if s.set.Theme != System {
		return s.theme.ID == p.ID
	}
	id := s.set.Light
	if p.Dark {
		id = s.set.Dark
	}
	if q, ok := theme.Find(s.Themes(), id); !ok || q.Dark != p.Dark {
		id = theme.Default(p.Dark)
	}
	return id == p.ID
}

func (s *Workbench) themesView(p *themePick, w float32) ui.Element {
	c := s.colors
	const gap = 12
	n := max(int((w+gap)/(170+gap)), 1)
	cw := (w - 10 - float32(n-1)*gap) / float32(n)
	page := ui.Div().Col().W(w - 10).Gap(10)
	row := func(on *core.Property[bool], title, why string, set func(bool)) ui.Element {
		return ui.Div().Col().W(w-10).Gap(2).Children(
			ui.Switch(on, title, func(v bool) { set(v); s.Redraw() }),
			ui.Div().Padding(0, 0, 0, 48).Children(ui.Wrapped(why, c.Muted, w-60).SizePx(12)))
	}
	page.Children(row(&p.follow, "Follow the system", "Dark or light as the system is. Choose one theme for each.", s.followSystem))
	for i, x := range s.opts.ThemeSwitches {
		page.Children(row(p.switches[i], x.Title, x.Why, x.Set))
	}
	for _, dark := range []bool{true, false} {
		title := "Light"
		if dark {
			title = "Dark"
		}
		page.Children(ui.Div().Padding(4, 0, 0, 0).Children(s.text(title, c.Muted)))
		var line *ui.DivEl
		i := 0
		for _, t := range s.Themes() {
			if t.Dark != dark {
				continue
			}
			if i%n == 0 {
				line = ui.Div().Row().Gap(gap)
				page.Children(line)
			}
			i++
			line.Children(s.themeCard(t, cw))
		}
	}
	return ui.Div().Col().Size(w, max(min(s.h-170, 700), 120)).Children(ui.Scroll(&p.scroll).Grow().Children(page))
}

func (s *Workbench) themeCard(p theme.Palette, w float32) ui.Element {
	c := s.colors
	card := ui.Div().Col().W(w).P(4).Gap(4).Rounded(8).Border(1, c.PopupLine).HoverBg(c.Hover).Focusable().
		OnClick(func() { s.pickTheme(p) })
	mark := ui.Div().Size(16, 16)
	on := int8(0)
	if s.picked(p) {
		card.Border(2, c.Accent)
		mark.Children(Icon("check", 16, c.Text))
		on = 1
	}
	card.Access(ui.Access{Role: ui.RoleRadio, Name: p.Name, Checked: on, Expanded: -1})
	t := p.Theme()
	return card.Children(
		ui.NewCanvas(w-10, 84, func(r *render.Renderer2D, at ui.Rect) { drawTheme(r, t, at) }),
		ui.Div().Row().W(w-10).H(20).ItemsCenter().Children(s.text(s.elide(p.Name, w-30), c.Text), ui.Div().Grow(), mark))
}

// drawTheme paints a small window in a theme: files, code and a terminal.
func drawTheme(r *render.Renderer2D, t theme.Theme, at ui.Rect) {
	c := t.Colors
	r.PushClip(at.X, at.Y, at.W, at.H)
	defer r.PopClip()
	box := func(x, y, w, h, round float32, col ui.RGBA) { r.FillRoundRect(at.X+x, at.Y+y, w, h, round, col) }
	r.FillRoundRect(at.X, at.Y, at.W, at.H, 5, c.Back)
	const bar = 3 // the height of a line of text
	side := at.W * 0.27
	box(6, 5, 22, bar, 1.5, c.Muted)
	box(at.W-26, 4, 20, 5, 2, c.Accent)
	top := float32(13)
	box(4, top, side-4, at.H-top-4, 3, c.Panel)
	box(6, top+12, side-8, 8, 2, c.RowFocus)
	for i, col := range []ui.RGBA{c.Text, c.Text, c.Yellow, c.Green, c.Muted, c.Red} {
		box(9, top+5+float32(i)*9.5, side*(0.45+0.07*float32(i*2%5)), bar, 1.5, col)
	}
	x, w := side+3, at.W-side-7
	term := at.H * 0.3
	h := at.H - top - term - 7
	box(x, top, w, h, 3, c.Panel)
	for i, l := range [][]syntax.Kind{{syntax.Keyword, syntax.Function, syntax.Plain}, {syntax.Comment, syntax.Comment}, {syntax.Type, syntax.Plain, syntax.String}, {syntax.Keyword, syntax.Number}} {
		at := x + 6 + float32(i%3)*4
		for j, k := range l {
			n := w * []float32{0.13, 0.24, 0.3}[(i+j)%3]
			box(at, top+6+float32(i)*8.5, n, bar, 1.5, t.Kinds[k])
			at += n + 4
		}
	}
	y := top + h + 3
	box(x, y, w, term, 3, ui.RGB(t.Term.Back))
	box(x+6, y+5, w*0.4, bar, 1.5, ui.RGB(t.Term.Text))
	for i := range 7 {
		n := (w - 12 - 6*3) / 7
		box(x+6+float32(i)*(n+3), y+13, n, 5, 2, ui.RGB(t.Term.Ansi[[]int{1, 3, 2, 6, 4, 5, 8}[i]]))
	}
}
