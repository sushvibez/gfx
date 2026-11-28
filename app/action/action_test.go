package action

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

func kd(k app.Key) app.KeyEvent    { return app.KeyEvent{Down: true, Key: k} }
func ku(k app.Key) app.KeyEvent    { return app.KeyEvent{Key: k} }
func rd(r rune) app.KeyEvent       { return app.KeyEvent{Down: true, Rune: r} }
func ru(r rune) app.KeyEvent       { return app.KeyEvent{Rune: r} }
func keys(e ...app.KeyEvent) Input { return Input{Keys: e, Focused: true} }

type edge struct{ held, pressed, released bool }

func check(t *testing.T, step string, m *Map, name string, want edge) {
	t.Helper()
	got := edge{m.Held(name), m.Pressed(name), m.Released(name)}
	if got != want {
		t.Fatalf("%s: %s held/pressed/released = %v, want %v", step, name, got, want)
	}
}

func TestTransitionsEmitOnce(t *testing.T) {
	m := NewMap()
	m.Bind("jump", Key(app.KeyEnter))
	steps := []struct {
		name string
		in   Input
		want edge
	}{
		{"idle", keys(), edge{}},
		{"down", keys(kd(app.KeyEnter)), edge{true, true, false}},
		{"still held", keys(), edge{true, false, false}},
		{"auto-repeat", keys(kd(app.KeyEnter), kd(app.KeyEnter)), edge{true, false, false}},
		{"up", keys(ku(app.KeyEnter)), edge{false, false, true}},
		{"idle again", keys(), edge{}},
		{"tap within a frame", keys(kd(app.KeyEnter), ku(app.KeyEnter)), edge{false, true, true}},
		{"after tap", keys(), edge{}},
		{"stray up", keys(ku(app.KeyEnter)), edge{}},
	}
	for _, s := range steps {
		m.Update(s.in)
		check(t, s.name, m, "jump", s.want)
	}
}

func TestMultipleBindingsCombine(t *testing.T) {
	m := NewMap()
	m.Bind("fire", Rune('f'), MouseButton(1), PadButton(app.PadRT))
	pad := func(rt bool) []app.GamepadState {
		p := []app.GamepadState{{Connected: true}}
		p[0].Buttons[app.PadRT] = rt
		return p
	}
	steps := []struct {
		name string
		in   Input
		want edge
	}{
		{"key down", Input{Keys: []app.KeyEvent{rd('f')}, Focused: true}, edge{true, true, false}},
		{"mouse joins", Input{Mouse: []app.MouseEvent{{Kind: app.MouseDown, Button: 1}}, Focused: true}, edge{true, false, false}},
		{"pad joins", Input{Pads: pad(true), Focused: true}, edge{true, false, false}},
		{"key leaves (shifted up event)", Input{Keys: []app.KeyEvent{ru('F')}, Pads: pad(true), Focused: true}, edge{true, false, false}},
		{"mouse leaves", Input{Mouse: []app.MouseEvent{{Kind: app.MouseUp, Button: 1}}, Pads: pad(true), Focused: true}, edge{true, false, false}},
		{"pad leaves", Input{Pads: pad(false), Focused: true}, edge{false, false, true}},
	}
	for _, s := range steps {
		m.Update(s.in)
		check(t, s.name, m, "fire", s.want)
	}
	if v := m.Value("fire"); v != 0 {
		t.Fatalf("value %v after release", v)
	}
}

func TestFocusLossClearsHeld(t *testing.T) {
	m := NewMap()
	m.Bind("fwd", Rune('w'))
	m.Bind("click", MouseButton(1))
	m.Bind("go", PadButton(app.PadA))
	pads := []app.GamepadState{{Connected: true}}
	pads[0].Buttons[app.PadA] = true
	m.Update(Input{Keys: []app.KeyEvent{rd('w')}, Mouse: []app.MouseEvent{{Kind: app.MouseDown, Button: 1}}, Pads: pads, Focused: true})
	for _, a := range []string{"fwd", "click", "go"} {
		check(t, "held", m, a, edge{true, true, false})
	}
	// Focus lost: the key's release goes to another window and never
	// arrives here.
	m.Update(Input{Pads: pads, Focused: false})
	for _, a := range []string{"fwd", "click", "go"} {
		check(t, "focus lost", m, a, edge{false, false, true})
	}
	m.Update(Input{Keys: []app.KeyEvent{rd('w')}, Pads: pads, Focused: false})
	check(t, "unfocused input ignored", m, "fwd", edge{})
	// Focus back: the pad is polled again; the key needs a new press.
	m.Update(Input{Pads: pads, Focused: true})
	check(t, "refocused pad", m, "go", edge{true, true, false})
	check(t, "refocused key", m, "fwd", edge{})
	m.Update(Input{Keys: []app.KeyEvent{rd('w')}, Pads: pads, Focused: true})
	check(t, "pressed again", m, "fwd", edge{true, true, false})
}

func TestRebinding(t *testing.T) {
	m := NewMap()
	m.Bind("jump", Rune(' '))
	m.Update(keys(rd(' ')))
	check(t, "old key", m, "jump", edge{true, true, false})

	m.Bind("jump", Key(app.KeyEnter))
	if b := m.Bindings("jump"); len(b) != 1 || b[0] != Key(app.KeyEnter) {
		t.Fatalf("bindings after rebind: %v", b)
	}
	m.Update(keys())
	check(t, "old key still down after rebind", m, "jump", edge{false, false, true})
	m.Update(keys(ru(' '), rd(' ')))
	check(t, "old key pressed again", m, "jump", edge{})
	m.Update(keys(kd(app.KeyEnter)))
	check(t, "new key", m, "jump", edge{true, true, false})

	m.Add("jump", Rune(' '), Rune(' '), Binding{})
	if n := len(m.Bindings("jump")); n != 2 {
		t.Fatalf("Add kept %d bindings, want 2 (duplicates and zero values dropped)", n)
	}
	m.Remove("jump", Key(app.KeyEnter))
	m.Update(keys())
	check(t, "removed binding", m, "jump", edge{true, false, false}) // space is still down
	m.Bind("jump")
	m.Update(keys())
	check(t, "unbound", m, "jump", edge{false, false, true})
	if got := m.Actions(); len(got) != 1 || got[0] != "jump" {
		t.Fatalf("Actions() = %v", got)
	}
}

func TestAxisDeadZone(t *testing.T) {
	m := NewMap()
	m.Bind("left", PadAxis(0, -1))
	m.Bind("right", PadAxis(0, +1))
	m.SetDeadZone("left", 0.25)
	m.SetDeadZone("right", 0.25)
	pad := func(x float32) Input {
		p := []app.GamepadState{{Connected: true}}
		p[0].Axes[0] = x
		return Input{Pads: p, Focused: true}
	}
	cases := []struct {
		x           float32
		left, right float32
		heldR       bool
	}{
		{0, 0, 0, false},
		{0.25, 0, 0, false}, // exactly at the dead zone: inactive
		{0.2500001, 0, 1.3e-7, true},
		{0.625, 0, 0.5, true},
		{1, 0, 1, true},
		{1.5, 0, 1, true},
		{-0.25, 0, 0, false},
		{-0.625, 0.5, 0, false},
	}
	for _, c := range cases {
		m.Update(pad(c.x))
		if l, r := m.Value("left"), m.Value("right"); abs(l-c.left) > 1e-6 || abs(r-c.right) > 1e-6 {
			t.Fatalf("x=%v: left %v right %v, want %v %v", c.x, l, r, c.left, c.right)
		}
		if m.Held("right") != c.heldR {
			t.Fatalf("x=%v: right held %v", c.x, m.Held("right"))
		}
		if ax := m.Axis("left", "right"); abs(ax-(c.right-c.left)) > 1e-6 {
			t.Fatalf("x=%v: Axis %v", c.x, ax)
		}
	}
	// Crossing the threshold emits one press and one release.
	m.Update(pad(0))
	m.Update(pad(0.25))
	check(t, "at threshold", m, "right", edge{})
	m.Update(pad(0.3))
	check(t, "past threshold", m, "right", edge{true, true, false})
	m.Update(pad(0.9))
	check(t, "further", m, "right", edge{true, false, false})
	m.Update(pad(0.25))
	check(t, "back to threshold", m, "right", edge{false, false, true})
}

func TestPadSlotsAndDisconnect(t *testing.T) {
	m := NewMap()
	m.Bind("p2", PadButton(app.PadA).OnPad(1))
	m.Bind("any", PadButton(app.PadA))
	if Key(app.KeyEnter).OnPad(3) != Key(app.KeyEnter) {
		t.Fatal("OnPad changed a key binding")
	}
	pads := make([]app.GamepadState, 2)
	pads[0].Connected = true
	pads[0].Buttons[app.PadA] = true
	m.Update(Input{Pads: pads, Focused: true})
	check(t, "pad 0", m, "p2", edge{})
	check(t, "pad 0", m, "any", edge{true, true, false})
	pads[0].Connected = false // unplugged with the button down
	m.Update(Input{Pads: pads, Focused: true})
	check(t, "unplugged", m, "any", edge{false, false, true})
	pads[1].Connected = true
	pads[1].Buttons[app.PadA] = true
	m.Update(Input{Pads: pads, Focused: true})
	check(t, "pad 1", m, "p2", edge{true, true, false})
}

func TestUnknownAndReset(t *testing.T) {
	m := NewMap()
	if m.Held("x") || m.Pressed("x") || m.Released("x") || m.Value("x") != 0 || m.Bindings("x") != nil {
		t.Fatal("unknown action reports state")
	}
	m.Bind("x", Key(app.KeyTab))
	m.Update(keys(kd(app.KeyTab)))
	m.Reset()
	check(t, "reset", m, "x", edge{})
	m.Update(keys())
	check(t, "after reset", m, "x", edge{})
	if m.DeadZone("x") != DefaultDeadZone {
		t.Fatal("dead zone lost")
	}
	m.SetDeadZone("x", 5)
	if dz := m.DeadZone("x"); dz >= 1 {
		t.Fatalf("dead zone %v not clamped", dz)
	}
}

func TestUpdateAllocatesNothing(t *testing.T) {
	m := NewMap()
	m.Bind("fwd", Rune('w'), PadAxis(1, -1))
	m.Bind("fire", MouseButton(1), PadButton(app.PadRT))
	pads := []app.GamepadState{{Connected: true}}
	on := Input{Keys: []app.KeyEvent{rd('w')}, Mouse: []app.MouseEvent{{Kind: app.MouseDown, Button: 1}}, Pads: pads, Focused: true}
	off := Input{Keys: []app.KeyEvent{ru('w')}, Mouse: []app.MouseEvent{{Kind: app.MouseUp, Button: 1}}, Pads: pads, Focused: true}
	m.Update(on)
	m.Update(off)
	if n := testing.AllocsPerRun(100, func() { m.Update(on); m.Update(off) }); n != 0 {
		t.Fatalf("Update allocates %v times per run", n)
	}
}

func abs(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

// A repeat that types another rune (Shift let go while 1 is held) starts
// no press of that rune, and the release of the first rune ends the hold.
func TestRepeatStartsNoPress(t *testing.T) {
	m := NewMap()
	m.Bind("bang", Rune('!'))
	m.Bind("one", Rune('1'))
	m.Update(keys(app.KeyEvent{Down: true, Rune: '!', Shift: true}))
	check(t, "press", m, "bang", edge{true, true, false})
	m.Update(keys(app.KeyEvent{Down: true, Rune: '1', Repeat: true}, app.KeyEvent{Down: true, Rune: '1', Repeat: true}))
	check(t, "repeats", m, "bang", edge{true, false, false})
	check(t, "repeats", m, "one", edge{})
	m.Update(keys(app.KeyEvent{Rune: '!'}))
	check(t, "release", m, "bang", edge{false, false, true})
	check(t, "release", m, "one", edge{})
}

// Focus lost and regained between two Updates: the Map only ever sees
// Focused true, but the backend's cancellation release in the stream
// still ends the hold once, and a genuine press afterwards is fresh.
func TestFocusBlipBetweenUpdatesReleasesOnce(t *testing.T) {
	m := NewMap()
	m.Bind("fwd", Rune('w'))
	m.Bind("go", Key(app.KeyEnter))
	m.Update(keys(rd('w'), kd(app.KeyEnter)))
	check(t, "held", m, "fwd", edge{true, true, false})
	// FocusOut (the backend appends the cancellations), W released in
	// another window, FocusIn: all inside one frame.
	m.Update(keys(ku(app.KeyEnter), ru('w')))
	check(t, "focus blip", m, "fwd", edge{false, false, true})
	check(t, "focus blip", m, "go", edge{false, false, true})
	m.Update(keys())
	check(t, "quiet", m, "fwd", edge{})
	m.Update(keys(rd('w')))
	check(t, "fresh press", m, "fwd", edge{true, true, false})
	// Held W, then a loss, a re-press and a second loss in one batch:
	// each crossing is reported and the batch ends released.
	m.Update(keys(ru('w'), rd('w'), ru('w')))
	check(t, "loss, press, loss in one batch", m, "fwd", edge{false, true, true})
}

// A MouseCancel (focus lost with the button down) ends the hold like a
// release.
func TestMouseCancelReleases(t *testing.T) {
	m := NewMap()
	m.Bind("fire", MouseButton(1))
	m.Update(Input{Mouse: []app.MouseEvent{{Kind: app.MouseDown, Button: 1}}, Focused: true})
	check(t, "press", m, "fire", edge{true, true, false})
	m.Update(Input{Mouse: []app.MouseEvent{{Kind: app.MouseCancel, Button: 1}}, Focused: true})
	check(t, "cancel", m, "fire", edge{false, false, true})
	m.Update(Input{Mouse: []app.MouseEvent{{Kind: app.MouseDown, Button: 1}}, Focused: true})
	check(t, "fresh press", m, "fire", edge{true, true, false})
}
