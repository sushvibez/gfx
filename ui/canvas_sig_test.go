package ui

import (
	"testing"

	"github.com/sushvibez/gfx/render"
)

// wrappedCanvas is a canvas inside another element type, as mdui.Element is.
type wrappedCanvas struct{ *Canvas }

// A canvas with no signature is repainted every frame, as it always was;
// one with a signature only when that or its rect changes.
func TestCanvasPaintSig(t *testing.T) {
	var plain, signed, wrapped int
	sig, x := uint64(1), float32(0)
	count := func(n *int) func(*render.Renderer2D, Rect) {
		return func(*render.Renderer2D, Rect) { *n++ }
	}
	withPlain := false
	u := New(&render.Renderer2D{}, nil, func() Element {
		same := func(Rect) uint64 { return sig }
		w := &wrappedCanvas{NewCanvas(50, 50, count(&wrapped)).PaintSig(same)}
		w.Canvas.Owner(w)
		row := Div().Row().Children(
			Div().W(100+x).H(100),
			Div().W(100).H(100).Children(NewCanvas(50, 50, count(&signed)).PaintSig(same)),
			Div().W(100).H(100).Children(w))
		if withPlain {
			row.Children(Div().W(100).H(100).Children(NewCanvas(50, 50, count(&plain))))
		}
		return row
	})
	u.EnableDamage(true)
	frame := func() Rect {
		plain, signed, wrapped = 0, 0, 0
		u.Layout(500, 200)
		u.PrepareDamage()
		r, _ := u.Damage()
		u.Frame(500, 200)
		return r
	}
	want := func(when string, p, s, w int) {
		t.Helper()
		if plain != p || signed != s || wrapped != w {
			t.Errorf("%s: plain drawn %d, signed %d, wrapped %d times; want %d, %d, %d", when, plain, signed, wrapped, p, s, w)
		}
	}
	frame()
	want("first frame", 0, 1, 1)
	if r := frame(); r.W != 0 {
		t.Errorf("nothing changed, damage %v", r)
	}
	want("nothing changed", 0, 0, 0)
	sig = 2
	if r := frame(); r.X < 98 || r.W < 150 {
		t.Errorf("signature changed, damage %v", r)
	}
	want("signature changed", 0, 1, 1)
	x = 10
	frame()
	want("moved", 0, 1, 1)
	withPlain = true
	frame()
	for range 2 {
		if r := frame(); r.X < 308 || r.W != 52 {
			t.Errorf("damage %v, want the unsigned canvas's rect alone", r)
		}
		want("beside an unsigned canvas", 1, 0, 0)
	}
}

// Visible is what a Scroll leaves of a canvas, and all of it where the
// layout rect does not say where the pixels land.
func TestCanvasVisible(t *testing.T) {
	var vis, rect Rect
	st := &ScrollState{Y: 300}
	turn, inScroll := false, true
	u := New(&render.Renderer2D{}, nil, func() Element {
		var c *Canvas
		c = NewCanvas(100, 1000, func(_ *render.Renderer2D, r Rect) { vis, rect = c.Visible(), r })
		box := Div().W(100).H(1000).Children(c)
		if turn {
			box.Rotate(10)
		}
		if !inScroll {
			return box
		}
		return Div().Children(Scroll(st).W(100).H(200).Children(box))
	})
	u.Layout(400, 400)
	u.Frame(400, 400)
	if rect.Y != -300 || vis.Y != -viewCullMargin || vis.H != 200+2*viewCullMargin {
		t.Errorf("scrolled: rect %v, visible %v", rect, vis)
	}
	turn = true
	u.Layout(400, 400)
	u.Frame(400, 400)
	if vis != rect {
		t.Errorf("rotated: visible %v, want all of %v", vis, rect)
	}
	turn, inScroll = false, false
	u.Layout(400, 400)
	u.Frame(400, 400)
	if vis != rect || vis.H != 1000 {
		t.Errorf("not in a scroll: visible %v of %v", vis, rect)
	}
}
