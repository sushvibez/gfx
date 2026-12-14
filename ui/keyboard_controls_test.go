package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

// TestEveryControlByKeyboard: a control whose value can be changed is one
// Tab stop, and once there its keys change it.
func TestEveryControlByKeyboard(t *testing.T) {
	space := app.KeyEvent{Down: true, Rune: ' '}
	key := func(k app.Key) app.KeyEvent { return app.KeyEvent{Down: true, Key: k} }
	toggle := func(mk func(*core.Property[bool]) Element) func() (func() Element, func() string) {
		return func() (func() Element, func() string) {
			p := &core.Property[bool]{}
			return func() Element { return mk(p) }, func() string { return fmt.Sprint(p.Get()) }
		}
	}
	number := func(at int, mk func(*core.Property[int]) Element) func() (func() Element, func() string) {
		return func() (func() Element, func() string) {
			p := &core.Property[int]{}
			p.Set(at)
			return func() Element { return mk(p) }, func() string { return fmt.Sprint(p.Get()) }
		}
	}
	var in *InputState
	var open core.Property[bool]
	num := &NumberState{Input: NewInput("")}
	wheel := &TumblerState{}
	items := []string{"a", "b", "c"}
	type press struct {
		ev   app.KeyEvent
		want string
	}
	for _, c := range []struct {
		name  string
		build func() (func() Element, func() string)
		keys  []press
	}{
		{"Checkbox", toggle(func(p *core.Property[bool]) Element { return Checkbox(p, "x") }), []press{{space, "true"}}},
		{"Switch", toggle(func(p *core.Property[bool]) Element { return Switch(p, "x") }), []press{{space, "true"}}},
		{"Radio", toggle(func(p *core.Property[bool]) Element { return Radio(p, "x", nil) }), []press{{space, "true"}}},
		{"RadioRing", toggle(func(p *core.Property[bool]) Element { return RadioRing(p, nil) }), []press{{space, "true"}}},
		{"TriCheckbox", number(0, func(p *core.Property[int]) Element { return TriCheckbox(p, "x") }), []press{{space, "1"}}},
		{"SpinBox", number(5, func(p *core.Property[int]) Element { return SpinBox(p, SpinOpts{To: 20}) }),
			[]press{{key(app.KeyUp), "6"}, {key(app.KeyDown), "4"}, {key(app.KeyRight), "6"}, {key(app.KeyLeft), "4"}, {key(app.KeyPageUp), "15"}}},
		{"SpinBox, editable", number(5, func(p *core.Property[int]) Element { return SpinBox(p, SpinOpts{To: 20, Input: in}) }),
			[]press{{key(app.KeyUp), "6"}, {key(app.KeyDown), "4"}, {key(app.KeyRight), "5"}}},
		{"NumberField", func() (func() Element, func() string) {
			p := &core.Property[float64]{}
			p.Set(5)
			return func() Element { return NumberField(p, num, NumberOpts{}) }, func() string { return fmt.Sprint(p.Get()) }
		}, []press{{key(app.KeyUp), "6"}, {key(app.KeyLeft), "4"}}},
		{"ComboBox", number(1, func(p *core.Property[int]) Element { return ComboBox(p, &open, ComboOpts{Items: items}) }),
			[]press{{key(app.KeyUp), "0"}, {key(app.KeyDown), "2"}}},
		{"ComboBox, editable", number(1, func(p *core.Property[int]) Element { return ComboBox(p, &open, ComboOpts{Items: items, Input: in}) }),
			[]press{{key(app.KeyUp), "0"}, {key(app.KeyDown), "2"}}},
		{"TabBar", number(1, func(p *core.Property[int]) Element {
			return TabBar(p.Get(), []Tab{{Label: "a"}, {Label: "b"}, {Label: "c"}}, p.Set)
		}), []press{{key(app.KeyLeft), "0"}, {key(app.KeyRight), "2"}}},
		{"Tumbler", number(5, func(p *core.Property[int]) Element {
			return Tumbler(wheel, p.Get(), p.Set, TumblerOpts{Count: 24, Visible: 3, W: 56, H: 96}, nil)
		}), []press{{key(app.KeyUp), "4"}, {key(app.KeyDown), "6"}}},
	} {
		for _, k := range c.keys {
			in = NewInput("")
			view, value := c.build()
			u := New(nil, nil, func() Element { return Div().Children(view()) })
			u.Layout(400, 300)
			if n := len(u.tabOrder()); n != 1 {
				t.Errorf("%s: %d Tab stops, want 1", c.name, n)
				break
			}
			tab(u, false)
			u.Key(k.ev)
			u.Layout(400, 300)
			if got := value(); got != k.want {
				t.Errorf("%s: key %v %q gave %s, want %s", c.name, k.ev.Key, k.ev.Rune, got, k.want)
			}
		}
	}
}

// TestPressLeavesKeysOnTheControl: after a click on a part of a control,
// the keys go on from there.
func TestPressLeavesKeysOnTheControl(t *testing.T) {
	var v, cur core.Property[int]
	v.Set(5)
	u := New(nil, nil, func() Element {
		return Div().Col().Children(SpinBox(&v, SpinOpts{To: 20}),
			TabBar(cur.Get(), []Tab{{Label: "a", Fixed: true}, {Label: "b", Fixed: true}, {Label: "c", Fixed: true}}, cur.Set))
	})
	u.Layout(400, 300)
	click := func(el Element) {
		b := el.bounds()
		x, y := b.X+b.W/2, b.Y+b.H/2
		u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x, Y: y}, {Kind: app.MouseUp, Button: 1, X: x, Y: y}})
		u.Layout(400, 300)
	}
	part := func(control, i int) Element { return Children(Children(u.root)[control])[i] }
	click(part(0, 2)) // +
	u.Key(app.KeyEvent{Down: true, Key: app.KeyUp})
	if v.Get() != 7 {
		t.Errorf("+ then Up: %d, want 7", v.Get())
	}
	click(part(1, 1))
	u.Key(app.KeyEvent{Down: true, Key: app.KeyRight})
	if cur.Get() != 2 {
		t.Errorf("click on tab 1 then Right: tab %d, want 2", cur.Get())
	}
	// A pad's right steps the spin box and does not leave it.
	click(part(0, 1))
	u.Navigate(NavPadRight)
	if v.Get() != 8 {
		t.Errorf("pad right: %d, want 8", v.Get())
	}
}

// TestSpinBoxTyping: what was typed counts when stepping and when leaving
// the field, and Escape drops it.
func TestSpinBoxTyping(t *testing.T) {
	var v core.Property[int]
	v.Set(5)
	in := NewInput("")
	u := New(nil, nil, func() Element {
		return Div().Col().Children(SpinBox(&v, SpinOpts{To: 99, Input: in}), Div().Size(20, 20).Focusable().FocusID("next"))
	})
	typed := func(s string) {
		t.Helper()
		u.Focus(in)
		u.Layout(400, 300)
		in.SetText(s)
	}
	u.Layout(400, 300)
	typed("40")
	u.Key(app.KeyEvent{Down: true, Key: app.KeyUp})
	if v.Get() != 41 || in.Text.Get() != "41" {
		t.Errorf("typed 40 then Up: %d, field %q, want 41", v.Get(), in.Text.Get())
	}
	typed("60")
	tab(u, false)
	if v.Get() != 60 {
		t.Errorf("typed 60 then Tab: %d, want 60", v.Get())
	}
	typed("70")
	u.Key(app.KeyEvent{Down: true, Key: app.KeyEscape})
	u.FocusID("next")
	u.Layout(400, 300)
	if v.Get() != 60 {
		t.Errorf("typed 70 then Escape: %d, want 60 kept", v.Get())
	}
	typed("junk")
	u.FocusID("next")
	u.Layout(400, 300)
	if v.Get() != 60 || in.Text.Get() != "60" {
		t.Errorf("typed junk: %d, field %q, want 60", v.Get(), in.Text.Get())
	}
}

// TestDelayButtonHeldBySpace: Space holds it as the pointer does, until let
// go or focus leaves.
func TestDelayButtonHeldBySpace(t *testing.T) {
	st := &DelayState{}
	u := New(nil, nil, func() Element {
		return Div().Children(DelayButton("x", st, DelayOpts{Delay: time.Second}), Div().Size(20, 20).Focusable().FocusID("next"))
	})
	u.Layout(400, 300)
	tab(u, false)
	u.Key(app.KeyEvent{Down: true, Rune: ' '})
	u.Layout(400, 300)
	if !st.pressed {
		t.Fatal("Space does not hold the button")
	}
	u.Key(app.KeyEvent{Rune: ' '})
	u.Layout(400, 300)
	if st.pressed {
		t.Error("still held after Space is let go")
	}
	u.Key(app.KeyEvent{Down: true, Rune: ' '})
	u.Layout(400, 300)
	tab(u, false)
	u.Layout(400, 300)
	if st.pressed {
		t.Error("still held after focus left")
	}
}
