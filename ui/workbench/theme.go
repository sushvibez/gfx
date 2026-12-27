package workbench

import (
	"hash/fnv"
	"runtime"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
)

// Colors is the workbench's palette. Panes that draw their own surfaces read
// it through Workbench.Colors, so that they match the frame around them.
type Colors = theme.Colors

func alpha(hex uint32, a float32) ui.RGBA { c := ui.RGB(hex); c.A = a; return c }

// barColor is a scrollbar's thumb, on any surface.
var barColor = alpha(0x808080, 0.45)

// uiTheme is the toolkit's theme in these colours, for its own controls and
// for panes built from them.
func uiTheme(c Colors) ui.Theme {
	t := ui.LightTheme()
	if c.Dark {
		t = ui.DarkTheme()
	}
	t = t.WithAccent(c.Accent)
	t.Window, t.Text, t.Label, t.Dim, t.Border = c.Panel, c.Text, c.Text, c.Muted, c.Outline
	t.Input, t.InputBorder, t.InputText = c.Panel, c.Outline, c.Text
	t.Field, t.Surface, t.Panel = c.Panel, c.Popup, c.Popup
	t.RowHover, t.RowSelected = c.Row, c.RowFocus
	t.Menu, t.MenuBorder, t.MenuHover, t.MenuText, t.MenuDim = c.Popup, c.PopupLine, c.PopupRow, c.Text, c.Faint
	t.ToolTip, t.ToolTipText, t.SwitchOff = c.Tip, c.TipText, c.Outline
	t.ScrollBarWidth = 6
	return t
}

// avatarColors tell projects apart. The colour comes from the folder name,
// so a project always has the same one.
var avatarColors = []uint32{0x8a9b5a, 0x4f8f8b, 0x5a7fb8, 0x8a6bb0, 0xb0637f, 0xb5784a, 0x9a8a3f, 0x5b8f5f}

func avatarColor(name string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(name)))
	return avatarColors[h.Sum32()%uint32(len(avatarColors))]
}

// System is the theme that follows the system's setting for dark or light.
const System = "system"

// systemDark is app.SystemDark, but in tests.
var systemDark = app.SystemDark

// Theme is the theme in use. A pane with colours of its own takes them from
// here at each View, or compares it with the one it has.
func (s *Workbench) Theme() theme.Theme { return s.theme }

// Themes are those to choose from: the built-in ones and Options.Themes.
func (s *Workbench) Themes() []theme.Palette {
	return slices.Concat(theme.All(), s.opts.Themes)
}

// themeID is the theme that the settings lead to now.
func (s *Workbench) themeID() string {
	id := s.set.Theme
	if id == System {
		if id = s.set.Light; s.sysDark {
			id = s.set.Dark
		}
	}
	p, ok := theme.Find(s.Themes(), id)
	switch {
	case s.set.Theme == System && (!ok || p.Dark != s.sysDark):
		return theme.Default(s.sysDark)
	case !ok:
		return theme.Default(true)
	}
	return id
}

func (s *Workbench) applyTheme() {
	p, _ := theme.Find(s.Themes(), s.themeID())
	s.theme = p.Theme()
	s.colors = s.theme.Colors
	ui.SetTheme(uiTheme(s.colors))
	s.Redraw()
}

// change changes the settings for every project of the window.
func (s *Workbench) change(set settings) {
	dark := s.sysDark
	s.eachTheme(func(wb *Workbench) { wb.set, wb.sysDark = set, dark })
	if err := s.cfg.write("settings.json", set); err != nil {
		s.Say("Could not save the settings: " + err.Error())
	}
}

// SetTheme gives the window the theme of that ID, or System, and saves the
// choice.
func (s *Workbench) SetTheme(id string) {
	set := s.set
	set.Theme = id
	s.change(set)
	if id == System {
		s.askSystem(true)
	}
}

// askSystem looks whether the system is dark, if the theme follows it. wait
// has the answer at once where that takes no time.
func (s *Workbench) askSystem(wait bool) {
	if s.set.Theme != System {
		return
	}
	s.sysSeen = app.SystemSettings()
	answer := func(dark, known bool) {
		if known && dark != s.sysDark && s.set.Theme == System {
			s.sysDark = dark
			s.eachTheme(func(wb *Workbench) { wb.sysDark = dark })
		}
	}
	if wait && runtime.GOOS != "linux" {
		answer(systemDark())
		return
	}
	s.background(func() func() {
		dark, known := systemDark()
		return func() { answer(dark, known) }
	})
}

// eachTheme changes and applies the settings of every project's workbench.
func (s *Workbench) eachTheme(f func(wb *Workbench)) {
	all := []*Workbench{s}
	if s.win != nil {
		all = append(all, s.win.Workbenches()...)
	}
	for _, wb := range all {
		f(wb)
		wb.applyTheme()
	}
}
