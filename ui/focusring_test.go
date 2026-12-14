package ui

import "testing"

// TestFocusRingRadius: the ring is concentric with what shows.
func TestFocusRingRadius(t *testing.T) {
	at := func(d *DivEl) *DivEl { d.rect = Rect{0, 0, 96, 38}; return d }
	for _, c := range []struct {
		name string
		el   *DivEl
		want float32
	}{
		{"rounded", at(Div().Bg(RGB(0)).Rounded(4)), 4},
		{"pill", at(Div().Bg(RGB(0)).Rounded(99)), 19},
		{"square, filled", at(Div().Bg(RGB(0))), 0},
		{"nothing showing", at(Div()), 6},
	} {
		if got := focusRingRadius(c.el); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestDrawerHoldsFocus: an open drawer has focus inside it, Tab stays
// there, and closing gives focus back to what opened it; overlayOf says
// which overlay the focused element is in.
func TestDrawerHoldsFocus(t *testing.T) {
	var st DrawerState
	u := New(nil, nil, func() Element {
		return Div().Col().Children(
			Div().Size(80, 30).Focusable().FocusID("open"),
			Div().Size(80, 30).Focusable().FocusID("other"),
			Drawer(&st, Div().Col().Children(
				Div().Size(80, 30).Focusable().FocusID("in1"),
				Div().Size(80, 30).Focusable().FocusID("in2"),
			), DrawerOpts{Size: 200}),
		)
	})
	u.Layout(600, 400)
	u.FocusID("open")
	u.Layout(600, 400)
	if k := u.ctx.overlayOf(u.focusIdx); k != -1 {
		t.Fatalf("a button on the page is in overlay %d", k)
	}
	st.pos.Set(1)
	st.target = true
	u.Layout(600, 400)
	if u.FocusedID() != "in1" {
		t.Fatalf("drawer open: focus on %q, want in1", u.FocusedID())
	}
	if k := u.ctx.overlayOf(u.focusIdx); k < 0 || u.ctx.overlays[k].bounds().W != 200 {
		t.Errorf("focus is in overlay %d, want the drawer's panel", k)
	}
	u.FocusID("in2")
	u.Layout(600, 400)
	if u.FocusedID() != "in2" {
		t.Errorf("focus did not stay on in2: %q", u.FocusedID())
	}
	st.pos.Set(0)
	st.target = false
	u.Layout(600, 400)
	if u.FocusedID() != "open" {
		t.Errorf("drawer closed: focus on %q, want open", u.FocusedID())
	}
}

// TestOverlayOfNested: the innermost overlay, whichever was registered
// first (a Modal registers after its content, an Overlay before).
func TestOverlayOfNested(t *testing.T) {
	in := func(a, b int) focusRange { return focusRange{a, b} }
	for _, c := range []struct {
		list []focusRange
		want int
	}{
		{[]focusRange{in(0, 0), in(3, 4), in(2, 6)}, 1},
		{[]focusRange{in(0, 0), in(2, 6), in(3, 4)}, 2},
		{[]focusRange{in(0, 0), in(4, 6)}, -1},
	} {
		ctx := &Context{overlayFocus: c.list}
		if got := ctx.overlayOf(3); got != c.want {
			t.Errorf("%+v: %d, want %d", c.list, got, c.want)
		}
	}
}
