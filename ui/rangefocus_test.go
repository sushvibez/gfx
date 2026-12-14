package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// TestRangeSliderKeyboard: Tab stops at each handle, the keys move the one
// with focus as far as the other, and a press focuses the handle it grabs.
func TestRangeSliderKeyboard(t *testing.T) {
	var lo, hi core.Property[float32]
	lo.Set(20)
	hi.Set(50)
	moves := 0
	var rs *RangeSliderEl
	u := New(nil, nil, func() Element {
		rs = RangeSlider(&lo, &hi, 218).Range(0, 100).Step(10, false).OnMoved(func() { moves++ })
		return Div().Col().Children(Div().Size(40, 20).Focusable().FocusID("before"), rs, Div().Size(40, 20).Focusable().FocusID("after"))
	})
	u.Layout(400, 300)
	key := func(ks ...app.Key) {
		for _, k := range ks {
			u.Key(app.KeyEvent{Down: true, Key: k})
			u.Layout(400, 300)
		}
	}
	want := func(when string, a, b float32) {
		t.Helper()
		if lo.Get() != a || hi.Get() != b {
			t.Errorf("%s: %v..%v, want %v..%v", when, lo.Get(), hi.Get(), a, b)
		}
	}
	on := func(when string, i int) {
		t.Helper()
		if u.focusedEl() != Element(&rs.handles[i]) {
			t.Fatalf("%s: focus on %T, want handle %d", when, u.focusedEl(), i)
		}
	}
	u.FocusID("before")
	tab(u, false)
	on("Tab", 0)
	if b := u.focusedEl().bounds(); b.X != rs.rect.X+40 || b.W != 2*sliderKnob || focusRingRadius(u.focusedEl()) != sliderKnob {
		t.Errorf("ring box %v, want round the knob at 20 of 100", b)
	}
	if !contains(u.root, focusOwner(u.focusedEl())) {
		t.Error("the focused handle belongs to nothing in the tree")
	}
	key(app.KeyRight)
	want("Right", 30, 50)
	key(app.KeyEnd, app.KeyRight)
	want("End, Right: stops at the other handle", 50, 50)
	key(app.KeyHome, app.KeyDown)
	want("Home, Down", 0, 50)
	tab(u, false)
	on("second Tab", 1)
	key(app.KeyUp)
	want("Up", 0, 60)
	key(app.KeyHome)
	want("Home: stops at the other handle", 0, 0)
	key(app.KeyEnd)
	want("End", 0, 100)
	if moves != 6 {
		t.Errorf("OnMoved ran %d times, want 6", moves)
	}
	tab(u, false)
	if u.FocusedID() != "after" {
		t.Errorf("third Tab: %q, want after", u.FocusedID())
	}
	tab(u, true)
	on("Shift+Tab", 1)

	press := func(x float32) {
		y := rs.rect.Y + rs.rect.H/2
		u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x, Y: y}, {Kind: app.MouseUp, Button: 1, X: x, Y: y}})
		u.Layout(400, 300)
	}
	press(rs.rect.X + sliderKnob + 20)
	on("press near the first", 0)
	press(rs.rect.X + sliderKnob + 180)
	on("press near the second", 1)

	// Both handles at the low end: a press above them moves the second, the
	// only one that can go there.
	lo.Set(0)
	hi.Set(0)
	u.Layout(400, 300)
	press(rs.rect.X + sliderKnob + 100)
	want("press above both", 0, 50)
}

// TestDialKeyboard: a dial is a Tab stop and takes the slider's keys.
func TestDialKeyboard(t *testing.T) {
	var v core.Property[float32]
	v.Set(0.5)
	u := New(nil, nil, func() Element { return Div().Children(DialControl(&v, 0, 1, DialOpts{Size: 64, Step: 0.25})) })
	u.Layout(400, 300)
	tab(u, false)
	if _, ok := u.focusedEl().(*DialEl); !ok {
		t.Fatalf("Tab: focus on %T, want the dial", u.focusedEl())
	}
	if r := focusRingRadius(u.focusedEl()); r != 32 {
		t.Errorf("ring radius %v, want 32", r)
	}
	for _, c := range []struct {
		k    app.Key
		want float32
	}{{app.KeyRight, 0.75}, {app.KeyDown, 0.5}, {app.KeyEnd, 1}, {app.KeyUp, 1}, {app.KeyHome, 0}} {
		u.Key(app.KeyEvent{Down: true, Key: c.k})
		if v.Get() != c.want {
			t.Errorf("after %v: %v, want %v", c.k, v.Get(), c.want)
		}
	}
}

// TestSliderRingOnKnob: focus shows on the knob and follows it, in either
// direction and at a stated knob size; a bare slider gets it round itself.
func TestSliderRingOnKnob(t *testing.T) {
	var v core.Property[float32]
	v.Set(0.25)
	at := func(s *SliderEl, r Rect) *SliderEl { s.rect = r; return s }
	for _, c := range []struct {
		name string
		s    *SliderEl
		want Rect
		r    float32
	}{
		{"horizontal", at(Slider(&v, 218), Rect{0, 0, 218, 22}), Rect{50, 2, 18, 18}, 9},
		{"vertical", at(Slider(&v, 22).Vertical(), Rect{0, 0, 22, 218}), Rect{2, 150, 18, 18}, 9},
		{"big knob", at(Slider(&v, 220).Thickness(4, 20), Rect{0, 0, 220, 22}), Rect{50, 1, 20, 20}, 10},
		{"bare", at(Slider(&v, 218).Bare(), Rect{0, 0, 218, 22}), Rect{0, 0, 218, 22}, 6},
	} {
		if got := focusRingBox(c.s); got != c.want {
			t.Errorf("%s: ring round %v, want %v", c.name, got, c.want)
		}
		if got := focusRingRadius(c.s); got != c.r {
			t.Errorf("%s: radius %v, want %v", c.name, got, c.r)
		}
	}
}
