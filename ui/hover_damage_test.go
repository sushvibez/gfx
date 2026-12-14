//go:build !js

package ui

import (
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// TestHoverPartialRepaintMatchesFull moves the pointer over a page through
// two UIs, one repainting only what the hover changed and one everything,
// and requires the same pixels: hover colours beside each other, nested, see
// through, turned, in a tree kept from frame to frame, and over a focus ring.
func TestHoverPartialRepaintMatchesFull(t *testing.T) {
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
	red, glass := RGB(0xff5030), RGBA{R: 0.2, G: 0.9, B: 0.5, A: 0.4}
	page := func() Element {
		return Div().Col().P(20).Gap(14).W(300).H(240).Bg(RGB(0x24303c)).Children(
			Div().Row().Gap(3).Children( // 20..50
				Div().Size(80, 30).Bg(RGB(0x3b5bdb)).HoverBg(red).Rounded(6).FocusID("a").Focusable().OnClick(func() {}),
				Div().Size(80, 30).Bg(glass).HoverBg(red).Rounded(6)),
			Div().P(8).HoverBg(glass).W(200).H(50).Children( // 64..114
				Div().Size(60, 30).HoverBg(glass).Children(Text("in", RGB(0xffffff)))),
			Div().Size(60, 30).Bg(RGB(0x406040)).HoverBg(red).Rotate(20), // 128..158
		)
	}
	for _, kept := range []bool{false, true} {
		for _, scale := range []float32{1, 1.25} {
			view := func() func() Element {
				if tree := page(); kept {
					return func() Element { return tree }
				}
				return page
			}
			part := newDamageHost(t, device, r, font, scale, true, view())
			full := newDamageHost(t, device, r, font, scale, false, view())
			for i, at := range [][2]float32{{-9, -9}, {150, 190}, {40, 30}, {50, 35}, {130, 30}, {150, 100}, {40, 85}, {150, 100}, {50, 143}, {250, 10}, {40, 30}, {250, 10}} {
				for _, h := range []*damageHost{part, full} {
					if i == 4 {
						h.u.FocusID("a")
					}
					h.u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: at[0], Y: at[1]}})
				}
				if needs := part.u.TakeInput(); i > 0 && needs != (i != 1 && i != 3) {
					t.Errorf("kept=%v, pointer at %v: needs a frame: %v", kept, at, needs)
				}
				got, want := part.frame(), full.frame()
				bad := 0
				for k := range got {
					if got[k] != want[k] {
						bad++
					}
				}
				if bad > 0 {
					t.Errorf("kept=%v scale %v, pointer at %v: partial repaint differs from full in %d channels; damage %v full=%v", kept, scale, at, bad, part.last, part.lastFull)
				}
				if i > 0 && part.lastFull {
					t.Errorf("kept=%v, pointer at %v: the whole window repainted", kept, at)
				}
				if i == 3 && part.last.W > 0 {
					t.Errorf("a move within one button damaged %v", part.last)
				}
			}
		}
	}
}
