//go:build !js

package ui

import (
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// TestKeptViewMatchesBuilt changes by code what the controls of a page show,
// through a UI that keeps its tree and repaints only what changed, and one
// that builds and repaints everything, and requires the same pixels.
func TestKeptViewMatchesBuilt(t *testing.T) {
	inst, err := gpu.NewInstance(wgpuLib(t))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.New2DMSAA(device, device.Queue(), gpu.FormatRGBA8Unorm, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	font, err := r.NewFont(goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer font.Release()

	var val, lo, hi core.Property[float32]
	var on core.Property[bool]
	var label core.Property[string]
	hi.Set(0.8)
	label.Set("one")
	type page struct {
		field, area InputState
		list        ListState
	}
	var parts, fulls page
	builds := 0
	view := func(p *page) func() Element {
		return func() Element {
			if p == &parts {
				builds++
			}
			return Div().Col().P(8).Gap(6).W(310).H(250).Bg(RGB(0x24303c)).Children(
				Slider(&val, 120),
				RangeSlider(&lo, &hi, 120),
				Input(&p.field, 120),
				TextArea(&p.area, 120, 50),
				Memo("label", func() Element { return Text(label.Get(), RGB(0xffffff)) }),
				Switch(&on, "on"),
				Div().W(120).H(40).Children(List(&p.list, 14, 100, func(i int) Element {
					return Div().W(100).H(14).Bg(RGBA{R: float32(i%5) / 5, G: 0.4, B: 0.3, A: 1})
				})),
			)
		}
	}
	part := newDamageHost(t, device, r, font, 1, true, view(&parts))
	part.u.KeepView(true)
	full := newDamageHost(t, device, r, font, 1, false, view(&fulls))
	for _, c := range []struct {
		name   string
		do     func()
		builds int // of the kept view
	}{
		{"first", func() {}, 1},
		{"slider", func() { val.Set(0.6) }, 0},
		{"range slider", func() { lo.Set(0.3) }, 0},
		{"field", func() { parts.field.Text.Set("typed"); fulls.field.Text.Set("typed") }, 0},
		{"area", func() { parts.area.Text.Set("a\nb"); fulls.area.Text.Set("a\nb") }, 0},
		{"area, as long", func() { parts.area.Text.Set("c\nd"); fulls.area.Text.Set("c\nd") }, 0},
		{"list", func() { parts.list.SetOffset(31); fulls.list.SetOffset(31) }, 0},
		{"label", func() { label.Set("two") }, 1},
		{"switch", func() { on.Set(true); core.TickAnimations(time.Second) }, 1},
	} {
		was := builds
		c.do()
		got, want := part.frame(), full.frame()
		bad := 0
		for k := range got {
			if got[k] != want[k] {
				bad++
			}
		}
		if bad > 0 {
			t.Errorf("%s: kept differs from built in %d channels; damage %v full=%v", c.name, bad, part.last, part.lastFull)
		}
		if builds-was != c.builds {
			t.Errorf("%s: the view was built %d times, want %d", c.name, builds-was, c.builds)
		}
		if c.name != "first" && part.lastFull {
			t.Errorf("%s: the whole window repainted", c.name)
		}
	}
}
