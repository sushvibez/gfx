package appinput

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

func TestMouseDrag(t *testing.T) {
	var m Mouse
	if mo := m.Event(app.MouseEvent{Kind: app.MouseMove, X: 5, Y: 5}); mo.Button != 0 || mo.DX != 0 {
		t.Fatalf("a move with no button down: %+v", mo)
	}
	m.Event(app.MouseEvent{Kind: app.MouseDown, Button: 1, X: 10, Y: 10, Shift: true})
	mo := m.Event(app.MouseEvent{Kind: app.MouseMove, X: 14, Y: 7})
	if mo.Button != 1 || !mo.Shift || mo.DX != 4 || mo.DY != -3 {
		t.Fatalf("drag: %+v", mo)
	}
	// Another button's release does not end it; its own does.
	m.Event(app.MouseEvent{Kind: app.MouseUp, Button: 3})
	if m.Dragging() != 1 {
		t.Fatal("another button's release ended the drag")
	}
	m.Event(app.MouseEvent{Kind: app.MouseUp, Button: 1})
	if m.Dragging() != 0 {
		t.Fatal("the release did not end the drag")
	}
	// A cancel (focus left mid-drag) ends it, whatever button it names.
	m.Event(app.MouseEvent{Kind: app.MouseDown, Button: 3, X: 1, Y: 1})
	m.Event(app.MouseEvent{Kind: app.MouseCancel})
	if mo := m.Event(app.MouseEvent{Kind: app.MouseMove, X: 50, Y: 50}); mo.Button != 0 || mo.DX != 0 || mo.DY != 0 {
		t.Fatalf("motion after a cancel: %+v", mo)
	}
	// Buttons limits which buttons drag.
	m = Mouse{Buttons: 1}
	m.Event(app.MouseEvent{Kind: app.MouseDown, Button: 3})
	if m.Dragging() != 0 {
		t.Fatal("button 3 started a drag limited to button 1")
	}
	if mo := m.Event(app.MouseEvent{Kind: app.MouseScroll, ScrollY: 120}); mo.ScrollY != 120 {
		t.Fatalf("scroll: %+v", mo)
	}
}

func TestOrbitAndLook(t *testing.T) {
	var m Mouse
	b := OrbitBinding{RotateSpeed: 0.01, ZoomSpeed: 0.001, ViewHeight: 400}
	in := m.Orbit([]app.MouseEvent{
		{Kind: app.MouseDown, Button: 1, X: 100, Y: 100},
		{Kind: app.MouseMove, X: 110, Y: 100},
		{Kind: app.MouseMove, X: 130, Y: 95},
		{Kind: app.MouseScroll, ScrollY: 100},
	}, b)
	if math32.Abs(in.Rotate.X-0.3) > 1e-6 || math32.Abs(in.Rotate.Y+0.05) > 1e-6 || !in.Held || in.Pan != (core.Vec2{}) {
		t.Errorf("rotate: %+v", in)
	}
	if math32.Abs(in.Dolly-math32.Log(1.1)) > 1e-6 {
		t.Errorf("dolly %v, want log 1.1", in.Dolly)
	}
	in = m.Orbit([]app.MouseEvent{
		{Kind: app.MouseUp, Button: 1},
		{Kind: app.MouseDown, Button: 3, X: 0, Y: 0},
		{Kind: app.MouseMove, X: 40, Y: 20},
		{Kind: app.MouseUp, Button: 3},
	}, b)
	if in.Rotate != (core.Vec2{}) || math32.Abs(in.Pan.X-0.1) > 1e-6 || math32.Abs(in.Pan.Y-0.05) > 1e-6 || in.Held {
		t.Errorf("pan: %+v", in)
	}
	in = m.Orbit([]app.MouseEvent{
		{Kind: app.MouseDown, Button: 1, Shift: true},
		{Kind: app.MouseMove, X: 40},
	}, b)
	if in.Rotate != (core.Vec2{}) || in.Pan.X == 0 {
		t.Errorf("shift drag: %+v", in)
	}

	// Look: captured relative motion when the events carry it, the drag
	// otherwise.
	m = Mouse{}
	if d := m.Look([]app.MouseEvent{{Kind: app.MouseMove, DX: 3, DY: -2}, {Kind: app.MouseMove, DX: 1, DY: 1}}); d != core.V2(4, -1) {
		t.Errorf("captured look %v", d)
	}
	if d := m.Look([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: 5, Y: 5}, {Kind: app.MouseMove, X: 9, Y: 6}}); d != core.V2(4, 1) {
		t.Errorf("dragged look %v", d)
	}
}
