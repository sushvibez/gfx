// Package theme has colour themes for whole windows: surfaces, text and marks,
// code, differences and a terminal's colours, made to go together.
//
// A theme is data: a Palette of named colours, from which Theme works out the
// rest. All are the built-in ones (themes.go); a program adds its own to that
// list.
package theme

import (
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/syntax"
)

// Palette is what a theme is written down as, in 0xRRGGBB. Every colour of a
// published theme is one of that theme's own; which role it has is our choice.
type Palette struct {
	ID   string // "nord": what settings keep
	Name string // "Nord": what the user reads
	Dark bool
	// From says whose colours these are, with their licence.
	From string

	Back, Panel, Popup uint32 // the window behind the panels, a panel, a menu or dialog
	Line, Outline      uint32 // a separator on a panel; a field's or button's border
	Row, RowFocus      uint32 // the selected row; the same in the pane with the keyboard
	Text, Muted, Faint uint32 // Faint is for hints and what is disabled
	Accent, OnAccent   uint32 // a button to be pressed, and the text on it
	Blue               uint32 // links and information
	Red, Yellow, Green uint32

	Code Code
	Term Term
	// Lanes are the lines of a graph, side by side.
	Lanes [8]uint32
}

// Code are the colours of source text on Panel.
type Code struct {
	Text uint32 // the window's if zero

	Comment, Keyword, String, Number, Type, Function, Key, Tag, Heading uint32

	// Behind the text: selected, a match, the current match. Without a
	// FoundNow it is a wash of the theme's yellow.
	Select, Found, FoundNow uint32
}

// Term are a terminal's colours.
type Term struct {
	Back, Text, Cursor, Select uint32
	Ansi                       [16]uint32
}

// Colors is a window's palette. Panes that draw their own surfaces read it, so
// that they match the frame around them.
type Colors struct {
	Dark bool

	Back     ui.RGBA // the window behind the panels
	Panel    ui.RGBA // a panel's surface
	Line     ui.RGBA // a separator on a panel
	RailLine ui.RGBA // a separator on a rail
	Outline  ui.RGBA // a button's or field's border

	Text  ui.RGBA
	Muted ui.RGBA // secondary text
	Faint ui.RGBA // hints and disabled text
	Icon  ui.RGBA

	Accent    ui.RGBA // focused icon, primary button
	OnAccent  ui.RGBA
	Hover     ui.RGBA // over any surface
	Press     ui.RGBA
	RailOpen  ui.RGBA // the icon of an open tool window
	Row       ui.RGBA // the selected row
	RowFocus  ui.RGBA // the selected row of the focused pane
	Tab       ui.RGBA // the active tab of the focused group
	TabLine   ui.RGBA
	TabIdle   ui.RGBA // the active tab of another group
	TabIdleLn ui.RGBA
	Chip      ui.RGBA // a status chip
	ChipText  ui.RGBA
	Popup     ui.RGBA
	PopupRow  ui.RGBA // the chosen row of a menu or list on a popup, and the one under the pointer
	PopupLine ui.RGBA
	Shade     ui.RGBA // behind a dialog
	DropFill  ui.RGBA
	Tip       ui.RGBA
	TipText   ui.RGBA
	Checker   [2]ui.RGBA // the squares behind a picture that can be seen through

	Select, Found, FoundNow ui.RGBA // behind code

	Red, Yellow, Green, Blue ui.RGBA
	Term                     ui.RGBA // a terminal's surface
}

// Diff are the colours behind the lines of a difference, and behind the parts
// of a line that changed.
type Diff struct {
	Added, Removed, AddedPart, RemovedPart, Hunk ui.RGBA
}

// Theme is a palette worked out. It can be compared with ==.
type Theme struct {
	Palette
	Colors Colors
	Kinds  [syntax.Kinds]ui.RGBA
	Diff   Diff
}

func rgba(hex uint32, a float32) ui.RGBA { c := ui.RGB(hex); c.A = a; return c }

// Mix is a with the share k of b.
func Mix(a, b ui.RGBA, k float32) ui.RGBA {
	return ui.RGBA{R: a.R + (b.R-a.R)*k, G: a.G + (b.G-a.G)*k, B: a.B + (b.B-a.B)*k, A: 1}
}

// seen is how far apart two surfaces are that are told from each other at a
// glance.
const seen = 0.05

// apart is the mean difference of two colours, from 0 to 1.
func apart(a, b ui.RGBA) float32 {
	d := func(x, y float32) float32 { return max(x-y, y-x) }
	return (d(a.R, b.R) + d(a.G, b.G) + d(a.B, b.B)) / 3
}

// Theme works the palette out.
func (p Palette) Theme() Theme {
	ink := uint32(0x000000)
	hover, press, shade := float32(0.06), float32(0.11), float32(0.18)
	if p.Dark {
		ink, hover, press, shade = 0xffffff, 0.08, 0.14, 0.35
	}
	c := ui.RGB
	t := Theme{Palette: p}
	t.Colors = Colors{
		Dark: p.Dark, Back: c(p.Back), Panel: c(p.Panel), Line: c(p.Line), RailLine: c(p.Outline), Outline: c(p.Outline),
		Text: c(p.Text), Muted: c(p.Muted), Faint: c(p.Faint), Icon: c(p.Muted),
		Accent: c(p.Accent), OnAccent: c(p.OnAccent), Hover: rgba(ink, hover), Press: rgba(ink, press),
		RailOpen: c(p.RowFocus), Row: c(p.Row), RowFocus: c(p.RowFocus),
		Tab: c(p.Row), TabLine: c(p.Accent), TabIdle: Mix(c(p.Panel), c(p.Row), 0.5), TabIdleLn: c(p.Outline),
		Chip: c(p.Row), ChipText: c(p.Text), Popup: c(p.Popup), PopupLine: c(p.Outline),
		Shade: rgba(0, shade), DropFill: rgba(p.Accent, 0.25), Tip: c(p.Text), TipText: c(p.Panel),
		Checker: [2]ui.RGBA{Mix(c(p.Panel), c(p.Text), 0.06), Mix(c(p.Panel), c(p.Text), 0.13)},
		Red:     c(p.Red), Yellow: c(p.Yellow), Green: c(p.Green), Blue: c(p.Blue), Term: c(p.Term.Back),
	}
	// Some themes have one colour for a menu and for a selected row, or nearly.
	// Away from the text's colour, the text stays as easy to read.
	t.Colors.PopupRow = t.Colors.RowFocus
	if apart(t.Colors.PopupRow, t.Colors.Popup) < seen {
		t.Colors.PopupRow = Mix(t.Colors.Popup, c(0xffffff-ink), 0.5)
	}
	t.Diff = Diff{
		Added: Mix(c(p.Panel), c(p.Green), 0.1), Removed: Mix(c(p.Panel), c(p.Red), 0.1),
		AddedPart: Mix(c(p.Panel), c(p.Green), 0.24), RemovedPart: Mix(c(p.Panel), c(p.Red), 0.24),
		Hunk: Mix(c(p.Panel), c(p.Text), 0.04),
	}
	t.Colors.Select, t.Colors.Found, t.Colors.FoundNow = c(p.Code.Select), c(p.Code.Found), c(p.Code.FoundNow)
	if p.Code.FoundNow == 0 {
		t.Colors.FoundNow = Mix(c(p.Panel), c(p.Yellow), 0.2)
	}
	k := &t.Kinds
	if p.Code.Text == 0 {
		p.Code.Text = p.Text
	}
	k[syntax.Plain] = c(p.Code.Text)
	k[syntax.Comment], k[syntax.Keyword], k[syntax.String] = c(p.Code.Comment), c(p.Code.Keyword), c(p.Code.String)
	k[syntax.Number], k[syntax.Type], k[syntax.Function] = c(p.Code.Number), c(p.Code.Type), c(p.Code.Function)
	k[syntax.Key], k[syntax.Tag], k[syntax.Heading] = c(p.Code.Key), c(p.Code.Tag), c(p.Code.Heading)
	k[syntax.Added], k[syntax.Removed] = c(p.Green), c(p.Red)
	return t
}

// Find is the palette of that ID in a list.
func Find(list []Palette, id string) (Palette, bool) {
	for _, p := range list {
		if p.ID == id {
			return p, true
		}
	}
	return Palette{}, false
}

// Default is the ID of the theme to begin with, and to fall back to.
func Default(dark bool) string {
	if dark {
		return "dark"
	}
	return "light"
}
