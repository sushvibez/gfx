package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

// modalPage: page buttons "open" and "behind"; while open > 0 a modal
// with buttons "a1", "a2"; while open > 1 a second modal on top with
// "b1". Escape (or an outside click) closes the top modal.
type modalPage struct {
	open       int
	behind, a1 int
	dismissed  int
	named      bool
}

func (p *modalPage) view() Element {
	btn := func(id string, fn func()) *DivEl {
		d := Div().Size(60, 20).Focusable().OnClick(fn)
		if p.named {
			d.FocusID(id)
		}
		return d
	}
	page := Div().Col().Children(btn("open", func() { p.open = 1 }), btn("behind", func() { p.behind++ }))
	kids := []Element{page}
	if p.open > 0 {
		kids = append(kids, Modal(Div().Col().Children(btn("a1", func() { p.a1++ }), btn("a2", nil)),
			RGBA{A: 0.4}, func() { p.open--; p.dismissed++ }))
	}
	if p.open > 1 {
		kids = append(kids, Modal(Div().Col().Children(btn("b1", nil)), RGBA{A: 0.4}, func() { p.open--; p.dismissed++ }))
	}
	return Div().Children(kids...)
}

func (p *modalPage) focus(u *UI) string {
	el := u.focusedEl()
	if el == nil {
		return ""
	}
	if id := metaOf(el).id; id != "" {
		return id
	}
	for i, f := range u.ctx.focusables {
		if f == el {
			return []string{"open", "behind", "a1", "a2", "b1"}[i]
		}
	}
	return "?"
}

func TestModalHoldsAndReturnsFocus(t *testing.T) {
	for _, named := range []bool{true, false} {
		p := &modalPage{named: named}
		u := New(nil, nil, p.view)
		lay := func() { u.Layout(400, 300) }
		key := func(k app.Key, shift bool) { u.Key(app.KeyEvent{Down: true, Key: k, Shift: shift}); lay() }
		lay()
		key(app.KeyTab, false) // focus "open"
		if got := p.focus(u); got != "open" {
			t.Fatalf("named=%v: focus %q before opening", named, got)
		}
		key(app.KeyEnter, false) // opens the modal
		lay()
		if p.open != 1 || p.focus(u) != "a1" {
			t.Fatalf("named=%v: after opening, open=%d focus %q, want a1", named, p.open, p.focus(u))
		}
		for _, want := range []string{"a2", "a1", "a2"} {
			key(app.KeyTab, false)
			if got := p.focus(u); got != want {
				t.Fatalf("named=%v: Tab inside the modal: %q, want %q", named, got, want)
			}
		}
		key(app.KeyTab, true)
		if got := p.focus(u); got != "a1" {
			t.Fatalf("named=%v: Shift+Tab inside the modal: %q", named, got)
		}
		key(app.KeyEscape, false)
		if p.open != 0 || p.focus(u) != "open" {
			t.Fatalf("named=%v: after Escape, open=%d focus %q, want the opener", named, p.open, p.focus(u))
		}
	}
}

func TestNestedModalsEscapeOneLayer(t *testing.T) {
	p := &modalPage{named: true}
	u := New(nil, nil, p.view)
	lay := func() { u.Layout(400, 300) }
	lay()
	u.FocusID("open")
	p.open = 1
	lay()
	key := func(k app.Key) { u.Key(app.KeyEvent{Down: true, Key: k}); lay() }
	key(app.KeyTab) // a2
	p.open = 2
	lay()
	if got := p.focus(u); got != "b1" {
		t.Fatalf("second modal: focus %q, want b1", got)
	}
	key(app.KeyEscape)
	if p.open != 1 || p.dismissed != 1 || p.focus(u) != "a2" {
		t.Fatalf("first Escape: open=%d dismissed=%d focus %q, want one layer closed and focus back on a2", p.open, p.dismissed, p.focus(u))
	}
	key(app.KeyEscape)
	if p.open != 0 || p.dismissed != 2 || p.focus(u) != "open" {
		t.Fatalf("second Escape: open=%d dismissed=%d focus %q", p.open, p.dismissed, p.focus(u))
	}
	key(app.KeyEscape) // nothing open: nothing happens
	if p.dismissed != 2 {
		t.Fatal("Escape with no modal dismissed something")
	}
}

// An outside click closes the modal and does not activate the control
// behind it; a click inside fires its control once.
func TestModalOutsideClickConsumed(t *testing.T) {
	p := &modalPage{named: true}
	u := New(nil, nil, p.view)
	u.Layout(400, 300)
	behind := u.ctx.focusables[1].bounds()
	p.open = 1
	u.Layout(400, 300)
	a1 := u.ctx.focusables[2].bounds()
	click := func(r Rect) {
		x, y := r.X+r.W/2, r.Y+r.H/2
		u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, X: x, Y: y, Button: 1}, {Kind: app.MouseUp, X: x, Y: y, Button: 1}})
		u.Layout(400, 300)
	}
	click(a1)
	if p.a1 != 1 || p.open != 1 {
		t.Fatalf("click inside: a1 fired %d times, open=%d", p.a1, p.open)
	}
	click(behind)
	if p.behind != 0 || p.open != 0 || p.dismissed != 1 {
		t.Fatalf("outside click: behind=%d open=%d dismissed=%d, want the modal closed and nothing behind it activated", p.behind, p.open, p.dismissed)
	}
	click(behind)
	if p.behind != 1 {
		t.Fatalf("with the modal gone the click reaches the page: behind=%d", p.behind)
	}
}

// What is behind a modal gets neither the start of a drag nor the wheel; what
// is in the modal does.
func TestModalStopsDragsAndWheel(t *testing.T) {
	t.Run("flow", func(t *testing.T) { modalStops(t, func(e Element) Element { return e }) })
	t.Run("anchored", func(t *testing.T) {
		modalStops(t, func(e Element) Element { return Anchored(e, "", Anchors{HasX: true, HasY: true}) })
	})
}

func modalStops(t *testing.T, place func(Element) Element) {
	open := true
	behind, inside := 0, 0
	area := func(n *int) *DivEl {
		return Div().OnDrag(func(_, _ float32, p DragPhase) {
			if p == DragStart {
				*n++
			}
		}).OnWheel(func(_, _ float32) bool { *n += 10; return true })
	}
	u := New(nil, nil, func() Element {
		page := Div().Size(400, 300).Children(place(area(&behind).Size(400, 300)))
		if open {
			page.Children(Modal(Div().Children(area(&inside).Size(60, 20), Div().Size(60, 20).OnClick(func() { open = false })), RGBA{A: 0.4}, nil))
		}
		return page
	})
	send := func(x, y float32) {
		u.Layout(400, 300)
		u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseScroll, X: x, Y: y, ScrollY: 10},
			{Kind: app.MouseDown, X: x, Y: y, Button: 1}, {Kind: app.MouseUp, X: x, Y: y, Button: 1}})
	}
	send(20, 20)
	send(200, 140)
	if behind != 0 || inside != 11 {
		t.Errorf("behind it got %d, in it %d, want 0 and 11", behind, inside)
	}
	send(200, 160) // the button
	if open || behind != 0 {
		t.Errorf("open %v; behind it got %d", open, behind)
	}
	send(20, 20)
	if behind != 11 {
		t.Errorf("with the modal gone it gets %d, want 11", behind)
	}
}

// A menu item's selection fires once, and the transparent scrim behind
// it does not also fire as a dismissal.
func TestMenuSelectionFiresOnce(t *testing.T) {
	picked, dismissed := 0, 0
	open := true
	u := New(nil, nil, func() Element {
		if !open {
			return Div()
		}
		item := Div().Size(80, 20).OnClick(func() { picked++; open = false })
		return Div().Children(PositionedModal(Div().Col().Children(item), 10, 10, RGBA{}, func() { dismissed++; open = false }))
	})
	u.Layout(300, 200)
	u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: 20, Y: 15}, {Kind: app.MouseDown, X: 20, Y: 15, Button: 1}, {Kind: app.MouseUp, X: 20, Y: 15, Button: 1}})
	u.Layout(300, 200)
	if picked != 1 || dismissed != 0 {
		t.Fatalf("picked %d dismissed %d, want 1 and 0", picked, dismissed)
	}
}

// A text field asking for focus behind a blocking modal does not get it,
// and focus callbacks report the modal's control as focused (review
// UI-08 r1).
func TestModalKeepsFocusFromOutsideRequests(t *testing.T) {
	field := NewInput("")
	var outsideFocused, insideFocused bool
	u := New(nil, nil, func() Element {
		in := Input(field, 100)
		inside := Div().Size(60, 20).Focusable().FocusID("inside").OnFocusChange(func(f bool) { insideFocused = f })
		outside := Div().Size(60, 20).Focusable().FocusID("outside").OnFocusChange(func(f bool) { outsideFocused = f })
		return Div().Children(in, outside, Modal(inside, RGBA{A: 0.4}, func() {}))
	})
	field.RequestFocus()
	u.Layout(400, 300)
	if u.FocusedID() != "inside" || outsideFocused || !insideFocused {
		t.Errorf("focus %q (outside %v, inside %v)", u.FocusedID(), outsideFocused, insideFocused)
	}
}
