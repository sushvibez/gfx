//go:build linux || windows || js

package main

import (
	"fmt"

	"github.com/sushvibez/gfx/ui"
)

// goView is the Go view of the model. Its layout matches refapp.gml box
// for box — one column of fixed-size controls, the pause menu above the
// outliner — so controller navigation finds the same neighbours in both.
func goView(m *model) func() ui.Element {
	return func() ui.Element {
		fg, dim := ui.RGB(0xe8eaf0), ui.RGB(0x9aa0ac)
		col := ui.Div().Col().W(260).Gap(8).Children(
			ui.Text(fmt.Sprintf("HP %d  Ammo %d", m.health.Get(), m.ammo.Get()), fg).ObjectName("hud"),
			ui.Text(m.status(), dim).ObjectName("status"),
		)
		if m.paused.Get() {
			subs := ui.Switch(&m.subtitles, "Subtitles")
			ui.SetObjectName(subs, "subtitles")
			vol := ui.Slider(&m.volume, 200).Range(0, 100).Step(10, false)
			col.Children(
				ui.Text("Paused", fg).ObjectName("pause-title"),
				ui.Div().H(32).Children(subs),
				ui.Div().H(32).ObjectName("volume").Children(vol),
				ui.Button("Resume", ui.ButtonOpts{Width: 160, Height: 32, OnClick: func() { m.paused.Set(false) }}).ObjectName("resume").FocusID("resume"),
			)
		}
		col.Children(ui.Text("Outliner", fg).ObjectName("outliner-title"))
		for i, name := range m.entities {
			i := i
			col.Children(ui.Button(name, ui.ButtonOpts{Width: 160, Height: 32, OnClick: func() { m.selected.Set(i) }}).ObjectName("row-" + name).FocusID("row-" + name))
		}
		return ui.Div().Col().Grow().P(16).Bg(ui.RGB(0x1d1f26)).
			Shortcut(func() { m.paused.Set(!m.paused.Get()) }, "Escape").
			Children(col)
	}
}
