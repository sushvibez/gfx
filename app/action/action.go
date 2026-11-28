// Package action maps raw input (keys, printable runes, mouse buttons,
// gamepad buttons and gamepad axes) onto named game actions with held,
// pressed and released states and analog strength (roadmap G-02).
//
// A game binds each action to one or more inputs, feeds the frame's input
// to Map.Update once per frame (or once per fixed tick, with the input
// gathered since the last one), and reads the actions back:
//
//	m := action.NewMap()
//	m.Bind("jump", action.Key(app.KeyEnter), action.Rune(' '), action.PadButton(app.PadA))
//	m.Bind("left", action.Rune('a'), action.PadAxis(0, -1))
//	m.Bind("right", action.Rune('d'), action.PadAxis(0, +1))
//	...
//	pads := app.Gamepads()
//	m.Update(action.Input{Keys: win.KeyEvents(), Mouse: mouse, Pads: pads[:], Focused: win.Focused()})
//	if m.Pressed("jump") { ... }
//	vx := m.Axis("left", "right")
//
// The rules:
//   - An action is held while any of its bindings is active; its value is
//     the strongest active binding (1 for a digital input, the dead-zone
//     rescaled deflection for an axis).
//   - Pressed and Released are edges of the action, not of its bindings:
//     holding a second binding of a held action emits nothing, and
//     releasing one of two held bindings emits nothing. A key's auto-repeat
//     Down events (app.KeyEvent.Repeat, or a Down of a key already down)
//     emit nothing either, even when a repeat types another rune.
//   - Events are applied in order, and an edge is reported if the action
//     crossed it at any point inside the Update: a tap shorter than a frame
//     reports Pressed and Released with Held false, and releasing one
//     binding before pressing another (a gap, however short) reports
//     Released and Pressed with Held true. Pressing the second before
//     releasing the first is a handoff and reports nothing. Gamepads are
//     polled snapshots, applied after the events.
//   - An axis binding is active only when its deflection in the bound
//     direction is strictly greater than the action's dead zone; exactly
//     at the dead zone it is inactive. Its value rescales the deflection
//     past the dead zone to (0, 1].
//   - Losing focus clears every held key, rune and mouse button and
//     ignores the gamepads, so every held action releases once; a key
//     still physically down when focus returns counts again from its next
//     Down (the backends forget held keys on focus loss, so that Down is
//     a fresh press even if it is the key auto-repeating).
//   - Bindings are read from the current device state: an action rebound
//     to a key that is already down is held from the next Update.
//
// A Map belongs to one goroutine. Update allocates nothing once each
// distinct key and rune has been seen.
package action

import (
	"unicode"

	"github.com/sushvibez/gfx/app"
)

// Kind is the input a Binding reads.
type Kind uint8

const (
	KindKey       Kind = iota + 1 // an app.Key
	KindRune                      // a printable rune, case-insensitive
	KindMouse                     // a mouse button (1 = primary)
	KindPadButton                 // a gamepad button (app.Pad*)
	KindPadAxis                   // one direction of a gamepad axis
)

// AnyPad is the Pad of a binding that reads every connected gamepad.
const AnyPad = -1

// Binding is one input that can drive an action. Build it with Key, Rune,
// MouseButton, PadButton or PadAxis; OnPad restricts a gamepad binding to
// one pad slot. Bindings are comparable values.
type Binding struct {
	Kind  Kind
	Key   app.Key
	Rune  rune
	Code  int     // mouse button, pad button or pad axis index
	Dir   float32 // KindPadAxis: +1 or -1, the deflection that activates it
	Pad   int     // gamepad slot, or AnyPad
	valid bool
}

// Key binds a non-printable key.
func Key(k app.Key) Binding { return Binding{Kind: KindKey, Key: k, Pad: AnyPad, valid: true} }

// Rune binds a printable key by its character, ignoring case (so 'w'
// stays bound while Shift is held).
func Rune(r rune) Binding {
	return Binding{Kind: KindRune, Rune: unicode.ToLower(r), Pad: AnyPad, valid: true}
}

// MouseButton binds a mouse button (1 = primary, as in app.MouseEvent).
func MouseButton(button int) Binding {
	return Binding{Kind: KindMouse, Code: button, Pad: AnyPad, valid: true}
}

// PadButton binds a gamepad button (app.PadA, app.PadStart, ...) on any pad.
func PadButton(button int) Binding {
	return Binding{Kind: KindPadButton, Code: button, Pad: AnyPad, valid: true}
}

// PadAxis binds one direction of a gamepad axis (0 LX, 1 LY, 2 RX, 3 RY;
// up and left are negative): dir > 0 binds the positive half, dir < 0 the
// negative half. A zero dir is treated as positive.
func PadAxis(axis int, dir float32) Binding {
	d := float32(1)
	if dir < 0 {
		d = -1
	}
	return Binding{Kind: KindPadAxis, Code: axis, Dir: d, Pad: AnyPad, valid: true}
}

// OnPad returns the binding restricted to gamepad slot pad; it changes
// nothing for keyboard and mouse bindings.
func (b Binding) OnPad(pad int) Binding {
	if b.Kind == KindPadButton || b.Kind == KindPadAxis {
		b.Pad = pad
	}
	return b
}

// DefaultDeadZone is an action's dead zone until SetDeadZone changes it.
const DefaultDeadZone = 0.2

// Input is one Update's worth of raw input.
type Input struct {
	Keys    []app.KeyEvent     // in arrival order
	Mouse   []app.MouseEvent   // in arrival order; only MouseDown/MouseUp matter
	Pads    []app.GamepadState // polled snapshot, indexed by slot
	Focused bool               // the window holds keyboard focus
}

type state struct {
	name     string
	bindings []Binding
	deadZone float32

	held, pressed, released bool
	value                   float32
}

// Map holds the actions, their bindings and the device state they read.
type Map struct {
	actions []state
	index   map[string]int

	keys  map[app.Key]bool
	runes map[rune]bool
	mouse [8]bool
	pads  []app.GamepadState

	cur []bool // per action, held as of the event being applied
}

// NewMap returns an empty map.
func NewMap() *Map {
	return &Map{
		index: map[string]int{},
		keys:  map[app.Key]bool{},
		runes: map[rune]bool{},
	}
}

func (m *Map) action(name string) *state {
	i, ok := m.index[name]
	if !ok {
		i = len(m.actions)
		m.index[name] = i
		m.actions = append(m.actions, state{name: name, deadZone: DefaultDeadZone})
	}
	return &m.actions[i]
}

// Bind sets the bindings of an action, creating it if needed and
// replacing every binding it had (rebinding): an input bound before and
// not now no longer drives it. Bind with no bindings leaves the action
// defined but unbound. Duplicate and zero-value bindings are dropped.
func (m *Map) Bind(name string, bindings ...Binding) {
	a := m.action(name)
	a.bindings = a.bindings[:0]
	for _, b := range bindings {
		m.add(a, b)
	}
}

// Add adds bindings to an action, creating it if needed.
func (m *Map) Add(name string, bindings ...Binding) {
	a := m.action(name)
	for _, b := range bindings {
		m.add(a, b)
	}
}

func (m *Map) add(a *state, b Binding) {
	if !b.valid {
		return
	}
	for _, have := range a.bindings {
		if have == b {
			return
		}
	}
	a.bindings = append(a.bindings, b)
}

// Remove removes bindings from an action; the action stays defined.
func (m *Map) Remove(name string, bindings ...Binding) {
	i, ok := m.index[name]
	if !ok {
		return
	}
	a := &m.actions[i]
	kept := a.bindings[:0]
	for _, have := range a.bindings {
		drop := false
		for _, b := range bindings {
			if have == b {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, have)
		}
	}
	a.bindings = kept
}

// Bindings returns a copy of an action's bindings (nil for an unknown
// action).
func (m *Map) Bindings(name string) []Binding {
	i, ok := m.index[name]
	if !ok {
		return nil
	}
	return append([]Binding(nil), m.actions[i].bindings...)
}

// Actions returns the defined action names in definition order.
func (m *Map) Actions() []string {
	names := make([]string, len(m.actions))
	for i := range m.actions {
		names[i] = m.actions[i].name
	}
	return names
}

// SetDeadZone sets the dead zone of an action's axis bindings, clamped to
// [0, 1); the action is created if needed.
// A NaN dead zone is DefaultDeadZone.
func (m *Map) SetDeadZone(name string, dz float32) {
	if dz != dz {
		dz = DefaultDeadZone
	}
	if dz < 0 {
		dz = 0
	}
	if dz >= 1 {
		dz = 0.999
	}
	m.action(name).deadZone = dz
}

// DeadZone is an action's dead zone (DefaultDeadZone for an unknown action).
func (m *Map) DeadZone(name string) float32 {
	if i, ok := m.index[name]; ok {
		return m.actions[i].deadZone
	}
	return DefaultDeadZone
}

func mouseSlot(b int) int {
	if b < 0 || b >= 8 {
		return -1
	}
	return b
}

// Update consumes one frame's input and recomputes every action's held,
// pressed, released and value. Pressed and Released describe the change
// since the previous Update, including changes that were undone inside it.
func (m *Map) Update(in Input) {
	if cap(m.cur) < len(m.actions) {
		m.cur = make([]bool, len(m.actions))
	}
	m.cur = m.cur[:len(m.actions)]
	for i := range m.actions {
		a := &m.actions[i]
		m.cur[i] = a.held
		a.pressed, a.released = false, false
	}
	if in.Focused {
		for _, k := range in.Keys {
			if k.Repeat {
				continue // an auto-repeat starts no press
			}
			changed := false
			if k.Key != app.KeyNone && m.keys[k.Key] != k.Down {
				m.keys[k.Key] = k.Down
				changed = true
			}
			if k.Rune != 0 {
				r := unicode.ToLower(k.Rune)
				if m.runes[r] != k.Down {
					m.runes[r] = k.Down
					changed = true
				}
			}
			if changed {
				m.step()
			}
		}
		for _, e := range in.Mouse {
			s := mouseSlot(e.Button)
			if s < 0 || (e.Kind != app.MouseDown && e.Kind != app.MouseUp && e.Kind != app.MouseCancel) {
				continue
			}
			if down := e.Kind == app.MouseDown; m.mouse[s] != down {
				m.mouse[s] = down
				m.step()
			}
		}
		m.pads = append(m.pads[:0], in.Pads...)
	} else {
		// Focus loss: forget everything held. Events that arrive while
		// unfocused are dropped, so a key released elsewhere cannot stay
		// stuck down here.
		clear(m.keys)
		clear(m.runes)
		m.mouse = [8]bool{}
		m.pads = m.pads[:0]
	}
	for i := range m.actions {
		a := &m.actions[i]
		a.value = m.strength(a)
		m.cross(i, a.value > 0)
		a.held = a.value > 0
	}
}

// step re-evaluates every action after one device-state change, latching
// the edges it crosses.
func (m *Map) step() {
	for i := range m.actions {
		m.cross(i, m.strength(&m.actions[i]) > 0)
	}
}

func (m *Map) cross(i int, held bool) {
	a := &m.actions[i]
	if held && !m.cur[i] {
		a.pressed = true
	} else if !held && m.cur[i] {
		a.released = true
	}
	m.cur[i] = held
}

// strength is the action's value from the current device state.
func (m *Map) strength(a *state) float32 {
	var v float32
	for _, b := range a.bindings {
		if bv := m.read(b, a.deadZone); bv > v {
			v = bv
		}
	}
	return v
}

// read returns a binding's strength from the current device state.
func (m *Map) read(b Binding, dz float32) float32 {
	switch b.Kind {
	case KindKey:
		return digital(m.keys[b.Key])
	case KindRune:
		return digital(m.runes[b.Rune])
	case KindMouse:
		if s := mouseSlot(b.Code); s >= 0 {
			return digital(m.mouse[s])
		}
	case KindPadButton:
		var v float32
		for p := range m.pads {
			if (b.Pad == AnyPad || b.Pad == p) && m.pads[p].Connected && m.pads[p].Pressed(b.Code) {
				v = 1
			}
		}
		return v
	case KindPadAxis:
		var v float32
		for p := range m.pads {
			pad := &m.pads[p]
			if (b.Pad != AnyPad && b.Pad != p) || !pad.Connected || b.Code < 0 || b.Code >= len(pad.Axes) {
				continue
			}
			if a := axisValue(pad.Axes[b.Code]*b.Dir, dz); a > v {
				v = a
			}
		}
		return v
	}
	return 0
}

func digital(down bool) float32 {
	if down {
		return 1
	}
	return 0
}

// axisValue rescales a deflection d past the dead zone dz to (0, 1];
// d <= dz is 0.
func axisValue(d, dz float32) float32 {
	if !(d > dz) { // also rejects NaN
		return 0
	}
	if d >= 1 {
		return 1
	}
	return (d - dz) / (1 - dz)
}

func (m *Map) get(name string) *state {
	if i, ok := m.index[name]; ok {
		return &m.actions[i]
	}
	return nil
}

// Held reports whether any binding of the action is active.
func (m *Map) Held(name string) bool {
	a := m.get(name)
	return a != nil && a.held
}

// Pressed reports whether the action became held (or was tapped) in the
// last Update.
func (m *Map) Pressed(name string) bool {
	a := m.get(name)
	return a != nil && a.pressed
}

// Released reports whether the action stopped being held (or was tapped)
// in the last Update.
func (m *Map) Released(name string) bool {
	a := m.get(name)
	return a != nil && a.released
}

// Value is the action's strength in [0, 1]: 1 for a held digital binding,
// the rescaled deflection for an axis, the strongest of its bindings.
func (m *Map) Value(name string) float32 {
	if a := m.get(name); a != nil {
		return a.value
	}
	return 0
}

// Axis combines two opposed actions into one value in [-1, 1]:
// Value(positive) - Value(negative).
func (m *Map) Axis(negative, positive string) float32 {
	return m.Value(positive) - m.Value(negative)
}

// Reset forgets all device state and action state, as if no input had
// ever arrived; bindings and dead zones are kept. No Released edges are
// reported.
func (m *Map) Reset() {
	clear(m.keys)
	clear(m.runes)
	m.mouse = [8]bool{}
	m.pads = m.pads[:0]
	for i := range m.actions {
		a := &m.actions[i]
		a.held, a.pressed, a.released, a.value = false, false, false, 0
	}
}
