package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

// TestTakeInput: which input needs a frame.
func TestTakeInput(t *testing.T) {
	entered, moves := 0, 0
	was := false
	tip := false
	u := New(nil, nil, func() Element {
		page := Div().Col().Children(
			Div().Size(100, 40).HoverBg(RGB(0xff0000)), // 0..40
			Div().Size(100, 40).OnHoverChanged(func(in bool) { // 40..80
				if in && !was {
					entered++
				}
				was = in
			}),
			Div().Size(100, 40).OnHoverMove(func(x, y float32) { moves++ }), // 80..120
			Div().Size(100, 40).OnClick(func() {}).FocusID("button").Focusable(),
		)
		if tip {
			o := Overlay(Text("tip", RGB(0)), 0, 0)
			o.cursor = true
			page.Children(o)
		}
		return page
	})
	u.EnableDamage(true)
	// frame is a pass of an event-driven loop: it reports whether the input
	// needed a frame, and how many more followed.
	frame := func(ev ...app.MouseEvent) (first bool, more int) {
		u.Mouse(ev)
		first = u.TakeInput()
		if first {
			u.Layout(200, 300)
		}
		for u.Mouse(nil); u.TakeInput() && more < 5; u.Mouse(nil) {
			u.Layout(200, 300)
			more++
		}
		return first, more
	}
	move := func(x, y float32) app.MouseEvent { return app.MouseEvent{Kind: app.MouseMove, X: x, Y: y} }
	u.Layout(200, 300)
	frame(move(150, 250))
	for _, c := range []struct {
		what  string
		ev    []app.MouseEvent
		first bool
		more  int
	}{
		{"over nothing", []app.MouseEvent{move(160, 250)}, false, 0},
		{"over a button with no hover look", []app.MouseEvent{move(50, 140)}, false, 0},
		{"onto a hover colour", []app.MouseEvent{move(50, 20)}, true, 0},
		{"within it", []app.MouseEvent{move(60, 25)}, false, 0},
		{"onto a hover handler", []app.MouseEvent{move(50, 60)}, true, 1},
		{"within it", []app.MouseEvent{move(60, 65)}, false, 0},
		{"onto a move handler", []app.MouseEvent{move(50, 100)}, true, 1},
		{"within it", []app.MouseEvent{move(60, 105)}, true, 1},
		{"off it", []app.MouseEvent{move(160, 250)}, true, 1},
		{"across everything between two frames", []app.MouseEvent{move(50, 20), move(170, 250)}, false, 0},
		{"a press over nothing", []app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: 170, Y: 250}}, true, 0},
		{"a move with the button held", []app.MouseEvent{move(172, 250)}, true, 0},
		{"the release", []app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: 172, Y: 250}}, true, 0},
		{"the wheel", []app.MouseEvent{{Kind: app.MouseScroll, X: 172, Y: 250, ScrollY: 72}}, true, 0},
	} {
		if first, more := frame(c.ev...); first != c.first || more != c.more {
			t.Errorf("%s: needs a frame %v and %d more, want %v and %d", c.what, first, more, c.first, c.more)
		}
	}
	if entered != 1 || moves == 0 {
		t.Errorf("hover handler entered %d times, move handler ran %d times", entered, moves)
	}

	key := func(ev app.KeyEvent) bool { u.Key(ev); return u.TakeInput() }
	if key(app.KeyEvent{Down: true, Rune: 'x'}) {
		t.Error("a key with nothing to take it needs a frame")
	}
	if !key(app.KeyEvent{Down: true, Key: app.KeyTab}) {
		t.Error("Tab needs no frame")
	}
	if key(app.KeyEvent{Down: true, Rune: 'x'}) {
		t.Error("a key the focused button has no use for needs a frame")
	}
	if !key(app.KeyEvent{Down: true, Rune: ' '}) {
		t.Error("Space on a button needs no frame")
	}

	tip = true
	u.Layout(200, 300)
	if first, _ := frame(move(180, 260)); !first {
		t.Error("a tip that follows the pointer stayed behind")
	}
}

// TestKeyOfferedNeedsFrame: a handler that declines a key may have changed
// plain Go state first.
func TestKeyOfferedNeedsFrame(t *testing.T) {
	u := New(nil, nil, func() Element {
		return Div().Children(Div().Size(10, 10).OnShortcut(func(app.KeyEvent) bool { return false }))
	})
	u.Layout(100, 100)
	u.TakeInput()
	u.Key(app.KeyEvent{Down: true, Rune: 'x'})
	if !u.TakeInput() {
		t.Error("a key put to a shortcut handler needs no frame")
	}
}
