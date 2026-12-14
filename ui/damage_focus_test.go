//go:build !js

package ui

import (
	"math"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// ringScene is a page with two focusable buttons, a third that paints its
// own focus, a text field, a block that animates, and translucent content
// under the rings: everything the focus ring can get wrong on a partial
// repaint.
type ringScene struct {
	hue    float32     // the animated block's colour
	ax, ay float32     // ... and its position
	pad    float32     // moves the first button
	bare   bool        // no page background: the ring blends onto the clear colour
	gone   bool        // removes the first button
	field  *InputState // a text field, when there is one: rebuilt, it damages itself every frame
}

func (s *ringScene) view() Element {
	col := Div().Col().P(20).Gap(14).W(300).H(220)
	if !s.bare {
		col.Bg(RGB(0x24303c))
	}
	if s.pad > 0 {
		col.Children(Div().W(10).H(s.pad))
	}
	if !s.gone {
		col.Children(Div().Size(90, 30).Bg(RGBA{R: 1, G: 0.3, B: 0.2, A: 0.5}).Rounded(6).
			FocusID("a").Focusable().OnClick(func() {}))
	}
	col.Children(
		Div().Size(90, 30).Bg(RGB(0x3b5bdb)).Rounded(6).FocusID("b").Focusable().OnClick(func() {}),
		Div().Size(90, 30).Bg(RGB(0x406040)).FocusID("own").FocusBorder(3, RGB(0xffcc00)),
	)
	if s.field != nil {
		col.Children(Input(s.field, 90).FocusID("field"))
	}
	block := Div().Size(40, 24).Bg(RGBA{R: s.hue, G: 0.8, B: 0.4, A: 0.7})
	return Div().AnchorMode().Children(
		Anchored(col, "col", Anchors{}),
		Anchored(block, "block", Anchors{X: s.ax, Y: s.ay, HasX: true, HasY: true}),
	)
}

// damageHost presents a UI the way ui/shell does: a persistent MSAA target,
// the damaged rectangle re-based on the clear colour, the rest loaded.
type damageHost struct {
	t        *testing.T
	device   *gpu.Device
	queue    *gpu.Queue
	r        *render.Renderer2D
	u        *UI
	msaa     *gpu.TextureView
	target   *gpu.Texture
	view     *gpu.TextureView
	scale    float32
	w, h     int
	partials int
	last     Rect // the last frame's damage, and whether it was full
	lastFull bool
}

func newDamageHost(t *testing.T, device *gpu.Device, r *render.Renderer2D, font *render.Font,
	scale float32, damage bool, view func() Element) *damageHost {
	h := &damageHost{t: t, device: device, queue: device.Queue(), r: r, scale: scale, w: 320, h: 260}
	ms := device.CreateMSAATexture(h.w, h.h, gpu.FormatRGBA8Unorm, 4)
	h.msaa = ms.CreateView()
	h.target = device.CreateRenderTexture(h.w, h.h, gpu.FormatRGBA8Unorm)
	h.view = h.target.CreateView()
	t.Cleanup(func() { h.view.Release(); h.target.Release(); h.msaa.Release(); ms.Release() })
	h.u = New(r, font, view)
	h.u.EnableDamage(damage)
	return h
}

func (h *damageHost) frame() []byte {
	h.t.Helper()
	clear := gpu.Color{R: 0.1, G: 0.1, B: 0.12, A: 1}
	lw, lh := float32(h.w)/h.scale, float32(h.h)/h.scale
	h.r.SetScale(h.scale)
	h.u.Layout(lw, lh)
	h.u.PrepareDamage()
	h.r.Begin(h.w, h.h)
	d, full := h.u.Damage()
	h.last, h.lastFull = d, full
	if !full {
		h.partials++
		h.r.FillRect(d.X, d.Y, d.W, d.H, RGBA{R: 0.1, G: 0.1, B: 0.12, A: 1})
	}
	h.u.Frame(lw, lh)
	enc := h.device.CreateCommandEncoder()
	var pass *gpu.RenderPass
	if full {
		pass = enc.BeginRenderPassResolve(h.msaa, h.view, clear)
	} else {
		pass = enc.BeginRenderPassResolveLoad(h.msaa, h.view)
		px := func(v float32) int { return int(math.Round(float64(v * h.scale))) }
		h.r.SetDamage(px(d.X), px(d.Y), px(d.X+d.W)-px(d.X), px(d.Y+d.H)-px(d.Y))
	}
	if err := h.r.Flush(pass); err != nil {
		h.t.Fatal(err)
	}
	h.r.ClearDamage()
	pass.End()
	h.queue.Submit(enc.Finish())
	pix, err := h.device.ReadTexture(h.queue, h.target, h.w, h.h)
	if err != nil {
		h.t.Fatal(err)
	}
	return pix
}

// TestFocusRingPartialRepaintMatchesFull drives one scene through two UIs,
// one repainting only damage and one repainting everything, and requires
// the same pixels after every frame: an animation beside the ring, across
// it and on it, the focused element moving and being removed, and focus
// moving between a ring, an element with its own focus style and a text
// field with no input event (which would force a full frame).
func TestFocusRingPartialRepaintMatchesFull(t *testing.T) {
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
	for i, scale := range []float32{1, 1.25, 1.5, 1, 1.25, 1.5} {
		s := &ringScene{ax: 200, ay: 20, bare: i >= 3}
		part := newDamageHost(t, device, r, font, scale, true, s.view)
		full := newDamageHost(t, device, r, font, scale, false, s.view)
		focus := func(id string) {
			for _, h := range []*damageHost{part, full} {
				if id == "" {
					h.u.setFocusIdx(-1)
				} else if !h.u.FocusID(id) {
					t.Fatalf("no element %q", id)
				}
			}
		}
		steps := []struct {
			name string
			do   func()
		}{
			{"first", func() {}},
			{"unfocused animation", func() { s.hue += 0.1 }},
			{"focus the first button", func() { focus("a") }},
			{"animation beside the ring", func() { s.hue += 0.1 }},
			{"animation cutting the ring", func() { s.ax, s.ay = 95.3, 8.4 }},
			{"animation crossing the ring", func() { s.ax, s.ay = 80.7, 30.2 }},
			{"animation over the ring, in place", func() { s.hue += 0.1 }},
			{"animation leaving", func() { s.ax, s.ay = 200, 20 }},
			{"nothing", func() {}},
			{"the focused button moves", func() { s.pad = 7.3 }},
			{"... and again", func() { s.pad = 2.1 }},
			{"focus the second button", func() { focus("b") }},
			{"focus the one with its own style", func() { focus("own") }},
			{"animation", func() { s.hue += 0.1 }},
			{"a field appears", func() { s.field = NewInput("abc") }},
			{"focus the field", func() { focus("field") }},
			{"focus the first from the field", func() { focus("a") }},
			{"the field goes", func() { s.field = nil }},
			{"the focused button goes", func() { s.gone = true }},
			{"blur", func() { focus("") }},
			{"own again", func() { focus("own") }},
			{"blur own", func() { focus("") }},
		}
		for _, st := range steps {
			st.do()
			got, want := part.frame(), full.frame()
			bad, worst, at := 0, 0, 0
			for i := range got {
				if d := int(math.Abs(float64(got[i]) - float64(want[i]))); d > 0 {
					bad++
					if d > worst {
						worst, at = d, i/4
					}
				}
			}
			if bad > 0 {
				t.Errorf("scale %v bare=%v, %s: partial repaint differs from full in %d channels, by up to %d at (%d, %d); damage %v full=%v",
					scale, s.bare, st.name, bad, worst, at%part.w, at/part.w, part.last, part.lastFull)
			}
		}
		if want := len(steps) - 1; part.partials != want {
			t.Errorf("scale %v: %d of %d frames repainted partially, want all but the first", scale, part.partials, len(steps))
		}
	}
}

// TestFocusKeepsDamagePartial: a focused element does not turn every later
// frame into a full repaint; a clean frame damages nothing, and the
// animated block's frame damages that block alone.
func TestFocusKeepsDamagePartial(t *testing.T) {
	s := &ringScene{ax: 200, ay: 20}
	u := New(nil, nil, s.view)
	u.EnableDamage(true)
	run := func(n int) (partial int, area float32) {
		for i := 0; i < n; i++ {
			s.hue += 0.001
			u.Layout(320, 260)
			u.PrepareDamage()
			if d, full := u.Damage(); full {
				area += 320 * 260
			} else {
				partial++
				area += d.W * d.H
			}
			u.dmg.prepared = false // no renderer to paint with
		}
		return partial, area / float32(n) / (320 * 260)
	}
	run(1)
	before, areaB := run(100)
	u.FocusID("b")
	run(1) // the ring appears
	after, areaA := run(100)
	t.Logf("partial frames: %d/100 unfocused (%.1f%% of the window), %d/100 focused (%.1f%%)", before, areaB*100, after, areaA*100)
	if before != 100 || after != 100 {
		t.Fatalf("partial frames = %d/100 unfocused, %d/100 focused, want 100 and 100", before, after)
	}
	if areaA != areaB {
		t.Fatalf("damaged share = %v focused, %v unfocused, want the same", areaA, areaB)
	}
}

// TestOverlayGoneRepaintsFull: overlays paint outside the tree, so the
// frame after the last one goes repaints everything, whatever closed it (a
// timer gives no input event, which would force that).
func TestOverlayGoneRepaintsFull(t *testing.T) {
	open := true
	u := New(nil, nil, func() Element {
		page := Div().W(100).H(100)
		if open {
			page.Children(Overlay(Div().W(40).H(40), 10, 10))
		}
		return page
	})
	u.EnableDamage(true)
	full := func() bool {
		u.Layout(300, 200)
		u.PrepareDamage()
		_, f := u.Damage()
		u.dmg.prepared = false // no renderer to paint with
		return f
	}
	full()
	if !full() {
		t.Fatal("a frame with an overlay must be full")
	}
	open = false
	if !full() {
		t.Error("the frame after the overlay went must be full")
	}
	if full() {
		t.Error("the frame after that must not be")
	}
}
