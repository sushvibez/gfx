package workbench

import (
	"hash/fnv"
	"strings"

	"github.com/sushvibez/gfx/ui"
)

// Colors is the workbench's palette. Panes that draw their own surfaces read
// it through Workbench.Colors, so that they match the frame around them.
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
	PopupLine ui.RGBA
	Shade     ui.RGBA // behind a dialog
	DropFill  ui.RGBA

	Red, Yellow, Green, Blue ui.RGBA
	Term                     ui.RGBA // a terminal's or code view's surface
}

func alpha(hex uint32, a float32) ui.RGBA { c := ui.RGB(hex); c.A = a; return c }

// barColor is a scrollbar's thumb, on any surface.
var barColor = alpha(0x808080, 0.45)

// The palettes are designed for this package: greys that lean to plum, a violet
// accent, amber and coral for marks.
func darkColors() Colors {
	return Colors{
		Dark: true,
		Back: ui.RGB(0x211d2b), Panel: ui.RGB(0x16131d), Line: ui.RGB(0x2b2637),
		RailLine: ui.RGB(0x4a4359), Outline: ui.RGB(0x474056),
		Text: ui.RGB(0xdcd8e6), Muted: ui.RGB(0xa8a1b8), Faint: ui.RGB(0x7f778f), Icon: ui.RGB(0xc9c3d6),
		Accent: ui.RGB(0x7b5be6), OnAccent: ui.RGB(0xffffff),
		Hover: alpha(0xffffff, 0.08), Press: alpha(0xffffff, 0.14), RailOpen: ui.RGB(0x4a3f6b),
		Row: ui.RGB(0x2e283b), RowFocus: ui.RGB(0x44357a),
		Tab: ui.RGB(0x352a5c), TabLine: ui.RGB(0x6a50c0), TabIdle: ui.RGB(0x2a2536), TabIdleLn: ui.RGB(0x474056),
		Chip: ui.RGB(0x4d3c91), ChipText: ui.RGB(0xe4dcff),
		Popup: ui.RGB(0x272232), PopupLine: ui.RGB(0x4a4359), Shade: alpha(0x000000, 0.35),
		DropFill: alpha(0x7b5be6, 0.28),
		Red:      ui.RGB(0xf0646c), Yellow: ui.RGB(0xf0b45a), Green: ui.RGB(0x58b586), Blue: ui.RGB(0x9d8cf5),
		Term: ui.RGB(0x16131d),
	}
}

func lightColors() Colors {
	return Colors{
		Back: ui.RGB(0xebe7f1), Panel: ui.RGB(0xffffff), Line: ui.RGB(0xede9f3),
		RailLine: ui.RGB(0xcdc5da), Outline: ui.RGB(0xcac2d8),
		Text: ui.RGB(0x221d2c), Muted: ui.RGB(0x625a72), Faint: ui.RGB(0x776f87), Icon: ui.RGB(0x5f5670),
		Accent: ui.RGB(0x6b48d6), OnAccent: ui.RGB(0xffffff),
		Hover: alpha(0x000000, 0.06), Press: alpha(0x000000, 0.11), RailOpen: ui.RGB(0xd9d0ea),
		Row: ui.RGB(0xeae5f2), RowFocus: ui.RGB(0xdfd5fb),
		Tab: ui.RGB(0xe9e1fd), TabLine: ui.RGB(0xb9a5f2), TabIdle: ui.RGB(0xf3f0f8), TabIdleLn: ui.RGB(0xd6cee3),
		Chip: ui.RGB(0xdfd5fb), ChipText: ui.RGB(0x5232b0),
		Popup: ui.RGB(0xffffff), PopupLine: ui.RGB(0xcdc5da), Shade: alpha(0x000000, 0.18),
		DropFill: alpha(0x6b48d6, 0.18),
		Red:      ui.RGB(0xc93a4a), Yellow: ui.RGB(0xb07400), Green: ui.RGB(0x23854f), Blue: ui.RGB(0x5b3fc4),
		Term: ui.RGB(0xffffff),
	}
}

// uiTheme is the toolkit's theme in these colours, for its own controls and
// for panes built from them.
func (c Colors) uiTheme() ui.Theme {
	t := ui.LightTheme()
	if c.Dark {
		t = ui.DarkTheme()
	}
	t = t.WithAccent(c.Accent)
	t.Window, t.Text, t.Label, t.Dim, t.Border = c.Panel, c.Text, c.Text, c.Muted, c.Outline
	t.Input, t.InputBorder, t.InputText = c.Panel, c.Outline, c.Text
	t.Field, t.Surface, t.Panel = c.Panel, c.Popup, c.Popup
	t.RowHover, t.RowSelected = c.Row, c.RowFocus
	t.Menu, t.MenuBorder, t.MenuHover, t.MenuText, t.MenuDim = c.Popup, c.PopupLine, c.RowFocus, c.Text, c.Faint
	t.ToolTip, t.ToolTipText = ui.RGB(0x453d56), ui.RGB(0xf3f0f8)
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
