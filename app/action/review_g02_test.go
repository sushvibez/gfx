package action

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestReviewG02ReleaseAndRepressInOneUpdate(t *testing.T) {
	m := NewMap()
	m.Bind("jump", Key(app.KeyEnter), Key(app.KeyTab))
	m.Update(keys(kd(app.KeyEnter)))
	// The action becomes inactive when Enter is released. Tab then
	// activates it again, before the next simulation tick reads it.
	m.Update(keys(ku(app.KeyEnter), kd(app.KeyTab)))
	check(t, "gap between bindings", m, "jump", edge{true, true, true})
	m.Update(keys())
	check(t, "following update", m, "jump", edge{true, false, false})
}

func TestReviewG02OverlappingHandoffDoesNotEmitEdges(t *testing.T) {
	m := NewMap()
	m.Bind("jump", Key(app.KeyEnter), Key(app.KeyTab))
	m.Update(keys(kd(app.KeyEnter)))
	m.Update(keys(kd(app.KeyTab), ku(app.KeyEnter)))
	check(t, "overlapping handoff", m, "jump", edge{true, false, false})
	m.Update(keys(ku(app.KeyTab)))
	check(t, "last binding released", m, "jump", edge{false, false, true})
}

func TestReviewG02ShiftedWindowsDigitDoesNotStick(t *testing.T) {
	m := NewMap()
	m.Bind("alternate", Rune('!'))
	// On a US layout Win32 delivers WM_CHAR ('!') on Shift+1, then
	// WM_KEYUP as the virtual key ('1'), even if Shift is still held.
	// Since round 2 every backend reports that release with the rune its
	// press typed (app.pressRunes, TestPressRunesWin32ShiftedDigit), so
	// this is the sequence the Map receives: '!' down, '!' up, whatever
	// Shift is doing by then.
	m.Update(keys(app.KeyEvent{Down: true, Rune: '!', Shift: true}))
	check(t, "shifted digit down", m, "alternate", edge{true, true, false})
	m.Update(keys(app.KeyEvent{Rune: '!'}))
	check(t, "shifted digit up", m, "alternate", edge{false, false, true})
}

func TestReviewG02InvalidDeadZoneIsFinite(t *testing.T) {
	m := NewMap()
	m.Bind("right", PadAxis(0, 1))
	m.SetDeadZone("right", float32(math.NaN()))
	if dz := m.DeadZone("right"); !(dz >= 0 && dz < 1) {
		t.Fatalf("dead zone after NaN configuration = %v, want a finite value in [0,1)", dz)
	}
}

func TestReviewG02RebindToHeldPadAxis(t *testing.T) {
	m := NewMap()
	m.Bind("move", PadAxis(0, 1).OnPad(0))
	m.SetDeadZone("move", 0.25)
	pads := []app.GamepadState{{Connected: true}, {Connected: true}}
	pads[1].Axes[0] = 0.625
	in := Input{Pads: pads, Focused: true}
	m.Update(in)
	check(t, "unbound pad is already active", m, "move", edge{})
	m.Bind("move", PadAxis(0, 1).OnPad(1))
	m.Update(in)
	check(t, "rebound to active pad", m, "move", edge{true, true, false})
	if v := m.Value("move"); v != 0.5 {
		t.Fatalf("strength after rebind = %v, want 0.5", v)
	}
	pads[1].Axes[0] = 0.25
	m.Update(in)
	check(t, "axis reaches threshold", m, "move", edge{false, false, true})
	m.Update(in)
	check(t, "axis remains at threshold", m, "move", edge{})
}

func TestReviewG02FocusLossDiscardsHeldRuneAndRepeat(t *testing.T) {
	m := NewMap()
	m.Bind("move", Rune('w'))
	m.Update(keys(rd('w')))
	check(t, "initial press", m, "move", edge{true, true, false})
	m.Update(Input{})
	check(t, "lost focus", m, "move", edge{false, false, true})
	m.Update(keys(app.KeyEvent{Down: true, Rune: 'w', Repeat: true}))
	check(t, "refocused while previous key repeats", m, "move", edge{})
	m.Update(keys(rd('w')))
	check(t, "fresh physical press after refocus", m, "move", edge{true, true, false})
}
