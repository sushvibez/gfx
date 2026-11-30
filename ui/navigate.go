package ui

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
)

// Controller navigation (roadmap UI-10): a HUD or a settings page driven
// by a gamepad's D-pad. Navigate moves focus by direction between the
// enabled focusable controls by where they are on screen, and confirms or
// cancels through the same paths a click and the Escape key take.
//
// The rules:
//
//   - An explicit KeyNav link on the focused element wins.
//   - Otherwise the candidates are the enabled focusables (inside the top
//     modal, when one is open) whose centre lies in that direction from
//     the focused one's centre; the nearest wins, scored by the distance
//     along the direction plus twice the offset across it, ties going to
//     the earlier focusable. No candidate: focus stays.
//   - With nothing focused, any direction focuses the first enabled
//     control in Tab order.
//   - Left and Right on a focused slider step its value (it takes the
//     horizontal arrows) instead of moving focus; Up and Down move focus
//     from it as from anything else.
//   - Confirm activates the focused control exactly as a click on it does
//     (the same handler, the same click hook); Cancel is the Escape key
//     (it closes the top overlay).

// Nav is one controller navigation input.
type Nav int

const (
	NavPadUp Nav = iota
	NavPadDown
	NavPadLeft
	NavPadRight
	NavConfirm
	NavCancel
)

// Navigate applies one navigation input and reports whether it did
// something.
func (u *UI) Navigate(n Nav) bool {
	u.ForceFullRedraw()
	switch n {
	case NavConfirm:
		el := u.focusedEl()
		if el == nil || focusDisabled(el) || el.onClick() == nil {
			return false
		}
		if u.clickHook != nil {
			u.clickHook(el)
		}
		el.onClick()()
		u.gestures.clicked(el)
		return true
	case NavCancel:
		return u.Key(app.KeyEvent{Down: true, Key: app.KeyEscape})
	}
	// Left and Right adjust a focused control that takes the horizontal
	// arrows (a slider) instead of leaving it, as a game's settings menu
	// does; Up and Down still move focus.
	if n == NavPadLeft || n == NavPadRight {
		if el, ok := u.focusedEl().(interface {
			takesHorizontalArrows() bool
			handleKey(app.KeyEvent) bool
		}); ok && el.takesHorizontalArrows() {
			k := app.KeyLeft
			if n == NavPadRight {
				k = app.KeyRight
			}
			if el.handleKey(app.KeyEvent{Down: true, Key: k}) {
				u.focusVisible = true
				return true
			}
		}
	}
	dir := map[Nav]NavDir{NavPadUp: NavUp, NavPadDown: NavDown, NavPadLeft: NavLeft, NavPadRight: NavRight}[n]
	order := u.tabOrder() // enabled, inside the top modal
	if len(order) == 0 {
		return false
	}
	cur := u.focusedEl()
	if cur == nil {
		u.setFocusIdx(order[0])
		u.focusVisible = true
		return true
	}
	if m := metaOf(cur); m != nil && m.nav[dir] != "" {
		if u.FocusID(m.nav[dir]) {
			u.focusVisible = true
			return true
		}
	}
	cb := cur.bounds()
	cx, cy := cb.X+cb.W/2, cb.Y+cb.H/2
	best, bestScore := -1, float32(math32.MaxFloat32)
	for _, i := range order {
		if i == u.focusIdx {
			continue
		}
		b := u.ctx.focusables[i].bounds()
		dx, dy := b.X+b.W/2-cx, b.Y+b.H/2-cy
		var along, across float32
		switch dir {
		case NavUp:
			along, across = -dy, dx
		case NavDown:
			along, across = dy, dx
		case NavLeft:
			along, across = -dx, dy
		case NavRight:
			along, across = dx, dy
		}
		if along <= 0 {
			continue
		}
		if s := along + 2*math32.Abs(across); s < bestScore {
			best, bestScore = i, s
		}
	}
	if best < 0 {
		return false
	}
	u.setFocusIdx(best)
	u.focusVisible = true
	return true
}

// Gamepad turns a pad's change since the previous poll into navigation:
// D-pad presses (or the left stick crossing half way) move, A confirms, B
// cancels. Each press acts once; holding repeats nothing.
func (u *UI) Gamepad(prev, cur app.GamepadState) {
	pressed := func(b int) bool { return cur.Pressed(b) && !prev.Pressed(b) }
	crossed := func(axis int, sign float32) bool {
		return cur.Axes[axis]*sign > 0.5 && prev.Axes[axis]*sign <= 0.5
	}
	if pressed(app.PadUp) || crossed(1, -1) {
		u.Navigate(NavPadUp)
	}
	if pressed(app.PadDown) || crossed(1, 1) {
		u.Navigate(NavPadDown)
	}
	if pressed(app.PadLeft) || crossed(0, -1) {
		u.Navigate(NavPadLeft)
	}
	if pressed(app.PadRight) || crossed(0, 1) {
		u.Navigate(NavPadRight)
	}
	if pressed(app.PadA) {
		u.Navigate(NavConfirm)
	}
	if pressed(app.PadB) {
		u.Navigate(NavCancel)
	}
}
