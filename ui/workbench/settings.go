package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

// SettingsPage is a page of the program's own in the settings, beside the one
// for themes.
type SettingsPage struct {
	Title    string
	Settings []Setting
}

// Setting is a line of a SettingsPage: a switch (On and Set), a folder
// (Folder and SetFolder), or something to do (Button and Run). What the user
// changes holds at once, and Cancel sets it back.
type Setting struct {
	Title, Why string
	On         func() bool
	Set        func(on bool)
	Folder     func() string
	SetFolder  func(path string)
	// Pick says what the folder is for, as the title of its chooser.
	Pick string
	// Button is the label of what does Run; the settings stay open. Text is
	// what there is to say about it now, a line each; nil is nothing.
	Button string
	Run    func()
	Text   func() string
}

// AddSettings adds a page to the settings, or replaces the one of that title.
func (s *Workbench) AddSettings(p SettingsPage) {
	if i := slices.IndexFunc(s.pages, func(x SettingsPage) bool { return x.Title == p.Title }); i >= 0 {
		s.pages[i] = p
		return
	}
	s.pages = append(s.pages, p)
}

// themesPage is the page of themes, the first.
const themesPage = "Themes"

type settingsView struct {
	at     int // 0 the themes, then the program's pages
	themes *themePick
	on     map[*Setting]*core.Property[bool]
	scroll ui.ScrollState
}

// OpenSettings shows the settings, at the page of a title; "" is the first.
func (s *Workbench) OpenSettings(page string) {
	v := &settingsView{themes: s.newThemePick(), on: map[*Setting]*core.Property[bool]{}}
	undo := []func(){s.themesUndo()}
	for i, p := range s.pages {
		if p.Title == page {
			v.at = i + 1
		}
		for j := range p.Settings {
			x := &p.Settings[j]
			if x.On != nil {
				was := x.On()
				v.on[x] = &core.Property[bool]{}
				v.on[x].Set(was)
				undo = append(undo, func() {
					if x.On() != was {
						x.Set(was)
					}
				})
			}
			if x.Folder != nil {
				was := x.Folder()
				undo = append(undo, func() {
					if x.Folder() != was {
						x.SetFolder(was)
					}
				})
			}
		}
	}
	s.menu, s.bar, s.palette = nil, nil, nil
	s.dialog = &dialog{title: "Settings", yes: "Done", run: func() {}, settings: v, undo: func() {
		for _, f := range undo {
			f()
		}
	}}
	s.Redraw()
}

func (s *Workbench) settingsPages(v *settingsView, w float32) ui.Element {
	c := s.colors
	h := max(min(s.h-170, 700), 120)
	const side = 150
	list := ui.Div().Col().W(side).Gap(2)
	for i := range len(s.pages) + 1 {
		title := themesPage
		if i > 0 {
			title = s.pages[i-1].Title
		}
		el := ui.Div().Row().Size(side, 28).PadXY(10, 0).Rounded(5).ItemsCenter().
			OnClick(func() { v.at = i; v.scroll.Y = 0; s.Redraw() }).
			Access(ui.Access{Role: ui.RoleTab, Name: title, Selected: i == v.at, Checked: -1, Expanded: -1}).
			Children(s.text(s.elide(title, side-20), c.Text))
		if i == v.at {
			el.Bg(c.PopupRow)
		} else {
			el.HoverBg(c.Hover)
		}
		list.Children(el)
	}
	room := w - side - 25
	var page ui.Element
	if v.at == 0 {
		page = s.themesView(v.themes, room)
	} else {
		col := ui.Div().Col().W(room - 12).Gap(16)
		p := s.pages[v.at-1]
		for i := range p.Settings {
			col.Children(s.settingView(v, &p.Settings[i], room-12))
		}
		page = ui.Scroll(&v.scroll).W(room).H(h).BarColor(barColor).Children(col)
	}
	return ui.Div().Row().Size(w, h).Gap(12).Children(list, ui.Div().Size(1, h).Bg(c.PopupLine), page)
}

func (s *Workbench) settingView(v *settingsView, x *Setting, w float32) ui.Element {
	c := s.colors
	if x.Run != nil {
		col := ui.Div().Col().W(w).Gap(6).Children(s.text(x.Title, c.Text))
		text := x.Why
		if x.Text != nil {
			text += "\n" + x.Text()
		}
		for _, l := range strings.Split(text, "\n") {
			if l != "" {
				col.Children(ui.Wrapped(l, c.Muted, w).SizePx(12))
			}
		}
		return col.Children(ui.Div().Row().Children(s.outlineButton("", x.Button, x.Run)))
	}
	if x.Folder == nil {
		return s.switchRow(v.on[x], x.Title, x.Why, w, x.Set)
	}
	folder := x.Folder()
	shown := folder
	if folder == "" {
		shown = "None is set."
	}
	return ui.Div().Col().W(w).Gap(6).Children(
		s.text(x.Title, c.Text), ui.Wrapped(x.Why, c.Muted, w).SizePx(12),
		ui.Wrapped(s.fold(shown, w-4), c.Muted, w).SizePx(fontPx),
		ui.Div().Row().Children(s.outlineButton("files", "Choose a folder...", func() {
			d, start := s.dialog, folder
			if start == "" {
				start, _ = os.UserHomeDir()
			}
			back := func() { s.dialog = d; s.Redraw() }
			s.ChooseFolder(x.Pick, "Use this folder", start, func(path string) {
				x.SetFolder(filepath.Clean(path))
				back()
			})
			if s.dialog != d && s.dialog != nil {
				s.dialog.undo = back
			}
		})))
}

// switchRow is a switch with a line that says what it does.
func (s *Workbench) switchRow(on *core.Property[bool], title, why string, w float32, set func(bool)) ui.Element {
	return ui.Div().Col().W(w).Gap(2).Children(
		ui.Switch(on, title, func(v bool) { set(v); s.Redraw() }),
		ui.Div().Padding(0, 0, 0, 48).Children(ui.Wrapped(why, s.colors.Muted, w-50).SizePx(12)))
}
