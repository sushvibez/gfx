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

// darkColors follow the reference screenshot.
func darkColors() Colors {
	return Colors{
		Dark: true,
		Back: ui.RGB(0x26282c), Panel: ui.RGB(0x191a1c), Line: ui.RGB(0x26282c),
		RailLine: ui.RGB(0x454847), Outline: ui.RGB(0x40434a),
		Text: ui.RGB(0xd1d3d9), Muted: ui.RGB(0x9fa2a8), Faint: ui.RGB(0x73767c), Icon: ui.RGB(0xc3c5cb),
		Accent: ui.RGB(0x3871e1), OnAccent: ui.RGB(0xffffff),
		Hover: alpha(0xffffff, 0.08), Press: alpha(0xffffff, 0.14), RailOpen: ui.RGB(0x4b4b4e),
		Row: ui.RGB(0x33353b), RowFocus: ui.RGB(0x2a4371),
		Tab: ui.RGB(0x233558), TabLine: ui.RGB(0x2e4d89), TabIdle: ui.RGB(0x2b2d31), TabIdleLn: ui.RGB(0x40434a),
		Chip: ui.RGB(0x305294), ChipText: ui.RGB(0xd0dffe),
		Popup: ui.RGB(0x2b2d31), PopupLine: ui.RGB(0x43454a), Shade: alpha(0x000000, 0.35),
		DropFill: alpha(0x3871e1, 0.28),
		Red:      ui.RGB(0xe55765), Yellow: ui.RGB(0xf2c55c), Green: ui.RGB(0x4e9d6c), Blue: ui.RGB(0x6b9bfa),
		Term: ui.RGB(0x191a1c),
	}
}

func lightColors() Colors {
	return Colors{
		Back: ui.RGB(0xe9eaee), Panel: ui.RGB(0xffffff), Line: ui.RGB(0xebecf0),
		RailLine: ui.RGB(0xc9ccd6), Outline: ui.RGB(0xc9ccd6),
		Text: ui.RGB(0x1f2024), Muted: ui.RGB(0x5e616b), Faint: ui.RGB(0x7a7e8a), Icon: ui.RGB(0x5a5d6b),
		Accent: ui.RGB(0x3574f0), OnAccent: ui.RGB(0xffffff),
		Hover: alpha(0x000000, 0.06), Press: alpha(0x000000, 0.11), RailOpen: ui.RGB(0xd3d5db),
		Row: ui.RGB(0xe6e8ed), RowFocus: ui.RGB(0xd4e2ff),
		Tab: ui.RGB(0xe0eaff), TabLine: ui.RGB(0xa9c4fa), TabIdle: ui.RGB(0xf0f1f4), TabIdleLn: ui.RGB(0xd3d5db),
		Chip: ui.RGB(0xd4e2ff), ChipText: ui.RGB(0x2656b8),
		Popup: ui.RGB(0xffffff), PopupLine: ui.RGB(0xc9ccd6), Shade: alpha(0x000000, 0.18),
		DropFill: alpha(0x3574f0, 0.18),
		Red:      ui.RGB(0xd13b4b), Yellow: ui.RGB(0xc98a00), Green: ui.RGB(0x208a4c), Blue: ui.RGB(0x2f62d0),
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
	t.ToolTip, t.ToolTipText = ui.RGB(0x43454a), ui.RGB(0xf0f1f4)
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
