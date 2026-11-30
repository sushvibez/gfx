package ui

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// grid: two columns of three buttons; "b2" (right, middle) is disabled.
//
//	a1 b1
//	a2 b2(off)
//	a3 b3
type navPage struct {
	clicks map[string]int
	modal  bool
}

func (p *navPage) view() Element {
	btn := func(id string, off bool) Element {
		d := Div().Size(80, 30).Focusable().FocusID(id).OnClick(func() { p.clicks[id]++ })
		if off {
			d.Access(Access{Role: RoleButton, Name: id, Disabled: true, Checked: -1, Expanded: -1})
		}
		return d
	}
	col := func(c string) Element {
		return Div().Col().Gap(10).Children(btn(c+"1", false), btn(c+"2", c == "b"), btn(c+"3", false))
	}
	kids := []Element{Div().Row().Gap(20).Children(col("a"), col("b"))}
	if p.modal {
		kids = append(kids, Modal(Div().Col().Children(btn("ok", false), btn("cancel", false)), RGBA{A: 0.3}, func() { p.modal = false }))
	}
	return Div().Children(kids...)
}

func navFocus(u *UI) string {
	if el := u.focusedEl(); el != nil {
		return metaOf(el).id
	}
	return ""
}

func TestControllerNavigation(t *testing.T) {
	p := &navPage{clicks: map[string]int{}}
	u := New(nil, nil, p.view)
	lay := func() { u.Layout(400, 300) }
	lay()
	nav := func(n Nav) { u.Navigate(n); lay() }
	steps := []struct {
		n    Nav
		want string
	}{
		{NavPadDown, "a1"}, // nothing focused: the first control
		{NavPadDown, "a2"},
		{NavPadRight, "b1"}, // b2 is disabled; b1 and b3 tie diagonally, the earlier wins
		{NavPadDown, "b3"},  // skips the disabled b2
		{NavPadLeft, "a3"},  // straight across beats the diagonal a2
		{NavPadUp, "a2"},
		{NavPadUp, "a1"},
		{NavPadUp, "a1"},   // the top edge: stays
		{NavPadLeft, "a1"}, // the left edge: stays
	}
	for i, s := range steps {
		nav(s.n)
		if got := navFocus(u); got != s.want {
			t.Fatalf("step %d: focus %q, want %q", i, got, s.want)
		}
	}
	// Confirm is a click: the same handler, through the click hook.
	hooked := 0
	u.OnClick(func(Element) { hooked++ })
	nav(NavConfirm)
	b := u.ctx.focusables[0].bounds()
	u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: b.X + 5, Y: b.Y + 5}, {Kind: app.MouseDown, X: b.X + 5, Y: b.Y + 5, Button: 1}, {Kind: app.MouseUp, X: b.X + 5, Y: b.Y + 5, Button: 1}})
	lay()
	if p.clicks["a1"] != 2 || hooked != 2 {
		t.Fatalf("confirm and click: a1 ran %d times, hook %d, want 2 and 2", p.clicks["a1"], hooked)
	}
	// Inside a modal, navigation stays in it; Cancel closes it.
	p.modal = true
	lay()
	nav(NavPadDown)
	if got := navFocus(u); got != "cancel" {
		t.Fatalf("in the modal: focus %q, want cancel", got)
	}
	nav(NavPadDown)
	if got := navFocus(u); got != "cancel" {
		t.Fatalf("the modal's bottom: focus %q", got)
	}
	nav(NavCancel)
	if p.modal {
		t.Fatal("Cancel did not close the modal")
	}
	// Confirm on nothing, or on a disabled control, does nothing.
	u2 := New(nil, nil, p.view)
	u2.Layout(400, 300)
	if u2.Navigate(NavConfirm) {
		t.Fatal("confirm with nothing focused acted")
	}
}

// A held D-pad or stick moves once; each new press moves again.
func TestGamepadEdges(t *testing.T) {
	p := &navPage{clicks: map[string]int{}}
	u := New(nil, nil, p.view)
	u.Layout(400, 300)
	var prev, cur app.GamepadState
	poll := func() { u.Gamepad(prev, cur); u.Layout(400, 300); prev = cur }
	cur.Buttons[app.PadDown] = true
	for i := 0; i < 5; i++ {
		poll()
	}
	if got := navFocus(u); got != "a1" {
		t.Fatalf("held D-pad: focus %q, want a1 (one move from nothing)", got)
	}
	cur.Buttons[app.PadDown] = false
	poll()
	cur.Axes[1] = 0.9 // the stick pushed down
	poll()
	poll()
	if got := navFocus(u); got != "a2" {
		t.Fatalf("stick: focus %q, want a2", got)
	}
	cur.Axes[1] = 0
	cur.Buttons[app.PadA] = true
	poll()
	poll()
	if p.clicks["a2"] != 1 {
		t.Fatalf("A held over two polls activated %d times, want 1", p.clicks["a2"])
	}
}

// Left and Right on a focused slider step it; Up and Down leave it
// (UI-19's reference app: a settings menu driven by a pad).
func TestNavigateSliderTakesLeftRight(t *testing.T) {
	var v core.Property[float32]
	v.Set(50)
	u := New(nil, nil, func() Element {
		return Div().Col().Gap(8).Children(
			Slider(&v, 200).Range(0, 100).Step(10, false),
			Div().Size(100, 30).Focusable().FocusID("below"),
		)
	})
	u.Layout(300, 200)
	u.Navigate(NavPadDown) // nothing focused: the first control, the slider
	u.Navigate(NavPadRight)
	u.Navigate(NavPadRight)
	u.Layout(300, 200)
	if v.Get() != 70 {
		t.Errorf("two rights: %v, want 70", v.Get())
	}
	u.Navigate(NavPadLeft)
	if v.Get() != 60 {
		t.Errorf("then left: %v, want 60", v.Get())
	}
	u.Navigate(NavPadDown)
	if u.FocusedID() != "below" {
		t.Errorf("down from the slider focused %q", u.FocusedID())
	}
}
