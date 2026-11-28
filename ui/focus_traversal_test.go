package ui

import (
	"slices"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// focusName names the focused element for these tests: its FocusID, or
// "slider"/"input" for the unnamed ones, or "" when nothing has focus.
func focusName(u *UI) string {
	switch el := u.focusedEl().(type) {
	case nil:
		return ""
	case *SliderEl:
		return "slider"
	case *InputEl:
		if id := metaOf(el).id; id != "" {
			return id
		}
		return "input"
	default:
		return metaOf(el).id
	}
}

func tab(u *UI, shift bool) {
	u.Key(app.KeyEvent{Down: true, Key: app.KeyTab, Shift: shift})
	u.Layout(400, 300)
}

// Roadmap UI-07: Tab visits each enabled control in tree order through
// nested groups, skips disabled and hidden ones, wraps, and Shift+Tab walks
// back; a slider and a text field are stops like the buttons.
func TestTabOrderSkipsDisabledAndNests(t *testing.T) {
	var v core.Property[float32]
	field := NewInput("")
	hidden := true
	u := New(nil, nil, func() Element {
		btn := func(id string, disabled bool) Element {
			d := Div().Size(40, 20).Focusable().FocusID(id).Role(RoleButton, id)
			if disabled {
				d.Access(Access{Role: RoleButton, Name: id, Disabled: true, Checked: -1, Expanded: -1})
			}
			return d
		}
		group := Div().Col().Children(btn("b", false), Div().Row().Children(btn("c-off", true), btn("d", false)))
		kids := []Element{btn("a", false), group, Slider(&v, 100), Input(field, 100)}
		if !hidden {
			kids = append(kids, btn("e", false))
		}
		return Div().Col().Children(kids...)
	})
	u.Layout(400, 300)
	want := []string{"a", "b", "d", "slider", "input", "a"}
	for i, w := range want {
		tab(u, false)
		if got := focusName(u); got != w {
			t.Fatalf("Tab %d: focus %q, want %q", i+1, got, w)
		}
	}
	for i, w := range []string{"input", "slider", "d", "b", "a", "input"} {
		tab(u, true)
		if got := focusName(u); got != w {
			t.Fatalf("Shift+Tab %d: focus %q, want %q", i+1, got, w)
		}
	}
	// A control that appears joins the chain at its place.
	hidden = false
	core.BumpRevision()
	u.Layout(400, 300)
	tab(u, false)
	if got := focusName(u); got != "e" {
		t.Fatalf("after showing e: focus %q, want e", got)
	}
}

// A focused control keeps focus when the controls around it are rebuilt
// in another order, and loses it when it is removed.
func TestFocusFollowsIdentity(t *testing.T) {
	order := []string{"a", "b", "c"}
	u := New(nil, nil, func() Element {
		var kids []Element
		for _, id := range order {
			kids = append(kids, Div().Size(40, 20).Focusable().FocusID(id))
		}
		return Div().Col().Children(kids...)
	})
	u.Layout(400, 300)
	if !u.FocusID("b") {
		t.Fatal("FocusID b")
	}
	order = []string{"c", "a", "b"}
	u.Layout(400, 300)
	if got := focusName(u); got != "b" {
		t.Fatalf("after reorder: focus %q, want b", got)
	}
	tab(u, false)
	if got := focusName(u); got != "c" { // the next one in the NEW order wraps to c
		t.Fatalf("Tab after reorder: %q, want c", got)
	}
	u.FocusID("a")
	order = slices.DeleteFunc(order, func(s string) bool { return s == "a" })
	u.Layout(400, 300)
	if got := focusName(u); got != "" {
		t.Fatalf("after removing the focused control: focus %q, want none", got)
	}
	// A text field is followed by its state.
	f1, f2 := NewInput(""), NewInput("")
	swap := false
	u2 := New(nil, nil, func() Element {
		a, b := Input(f1, 100), Input(f2, 100)
		if swap {
			a, b = b, a
		}
		return Div().Col().Children(a, b)
	})
	u2.Layout(400, 300)
	tab(u2, false)
	tab(u2, false) // f2
	swap = true
	u2.Layout(400, 300)
	if in, ok := u2.focusedEl().(*InputEl); !ok || in.state != f2 {
		t.Fatal("the focused field did not keep focus through the swap")
	}
}

// A focused control that becomes disabled loses focus (Qt: activeFocus
// goes), and Tab then starts again from the first enabled control.
func TestFocusLeavesDisabledControl(t *testing.T) {
	off := false
	u := New(nil, nil, func() Element {
		reset := Div().Size(40, 20).Focusable().FocusID("reset")
		reset.Access(Access{Role: RoleButton, Name: "Reset", Disabled: off, Checked: -1, Expanded: -1})
		return Div().Col().Children(Div().Size(40, 20).Focusable().FocusID("name"), reset)
	})
	u.Layout(400, 300)
	u.FocusID("reset")
	off = true
	u.Layout(400, 300)
	if got := focusName(u); got != "" {
		t.Fatalf("focus %q stayed on a disabled control", got)
	}
	tab(u, false)
	if got := focusName(u); got != "name" {
		t.Fatalf("Tab after the loss: %q, want name", got)
	}
	tab(u, false)
	if got := focusName(u); got != "name" {
		t.Fatalf("Tab with the other control disabled: %q, want name (the only stop)", got)
	}
}

// A focused slider steps with the arrow keys, goes to its ends with Home
// and End, reports the user's move, and a disabled one is no stop.
func TestSliderKeyboard(t *testing.T) {
	var v core.Property[float32]
	v.Set(50)
	moves := 0
	disabled := false
	u := New(nil, nil, func() Element {
		s := Slider(&v, 200).Range(0, 100).Step(10, false).OnMoved(func() { moves++ })
		if disabled {
			s.Disabled()
		}
		return Div().Col().Children(s)
	})
	u.Layout(400, 300)
	tab(u, false)
	key := func(k app.Key) { u.Key(app.KeyEvent{Down: true, Key: k}); u.Layout(400, 300) }
	for _, c := range []struct {
		k    app.Key
		want float32
	}{{app.KeyRight, 60}, {app.KeyUp, 70}, {app.KeyLeft, 60}, {app.KeyDown, 50}, {app.KeyEnd, 100}, {app.KeyRight, 100}, {app.KeyHome, 0}, {app.KeyLeft, 0}} {
		key(c.k)
		if got := v.Get(); got != c.want {
			t.Fatalf("after %v: %v, want %v", c.k, got, c.want)
		}
	}
	if moves != 6 { // the two presses at an end change nothing
		t.Fatalf("OnMoved ran %d times, want 6", moves)
	}
	// No step: a tenth of the range.
	var w core.Property[float32]
	u2 := New(nil, nil, func() Element { return Slider(&w, 100).Range(0, 2) })
	u2.Layout(400, 300)
	tab(u2, false)
	u2.Key(app.KeyEvent{Down: true, Key: app.KeyRight})
	if got := w.Get(); got < 0.199 || got > 0.201 {
		t.Fatalf("unstepped slider moved to %v, want 0.2", got)
	}
	disabled = true
	u.Layout(400, 300)
	if focusName(u) != "" {
		t.Fatal("a disabled slider kept focus")
	}
	tab(u, false)
	if focusName(u) != "" {
		t.Fatal("Tab focused a disabled slider")
	}
}
