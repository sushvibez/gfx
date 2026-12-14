// Package appinput turns app mouse events into the abstract input the
// camera models take: which button is dragging and how far the pointer
// went, with the edge cases (a drag cancelled when focus leaves, a
// release of some other button) handled once.
package appinput

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/camera"
)

// Mouse tracks one pointer drag across events. The zero value is ready.
type Mouse struct {
	// Buttons limits which buttons start a drag, as a bit set (bit n−1
	// for button n). Zero accepts every button.
	Buttons uint32

	button       int
	shift        bool
	lastX, lastY float32
}

// Motion is what one event amounted to.
type Motion struct {
	// Button is the button of the drag in progress (0: none) and Shift
	// whether Shift was held when it began. DX and DY are how far the
	// pointer moved in this event while dragging (pixels, y down).
	Button int
	Shift  bool
	DX, DY float32
	// ScrollX and ScrollY are the event's wheel travel.
	ScrollX, ScrollY float32
	// X and Y are the pointer's position.
	X, Y float32
}

// Dragging is the button of the drag in progress, 0 when there is none.
func (m *Mouse) Dragging() int { return m.button }

// Event feeds one event and returns what it amounted to. A press starts
// a drag (and restarts one already running from the new position); the
// release of that button, or any cancel, ends it.
func (m *Mouse) Event(e app.MouseEvent) Motion {
	out := Motion{X: e.X, Y: e.Y}
	switch e.Kind {
	case app.MouseDown:
		if e.Button >= 1 && (m.Buttons == 0 || e.Button <= 32 && m.Buttons&(1<<uint(e.Button-1)) != 0) {
			m.button, m.shift = e.Button, e.Shift
			m.lastX, m.lastY = e.X, e.Y
		}
	case app.MouseUp:
		if e.Button == m.button {
			m.button = 0
		}
	case app.MouseCancel:
		m.button = 0
	case app.MouseMove:
		if m.button != 0 {
			out.DX, out.DY = e.X-m.lastX, e.Y-m.lastY
			m.lastX, m.lastY = e.X, e.Y
		}
	case app.MouseScroll:
		out.ScrollX, out.ScrollY = e.ScrollX, e.ScrollY
	}
	out.Button, out.Shift = m.button, m.shift
	return out
}

// OrbitBinding is how Orbit maps the mouse to an orbit camera.
type OrbitBinding struct {
	// RotateSpeed is radians per pixel dragged; negative turns the
	// other way. (Positive: dragging right carries the eye toward +X
	// from the front, dragging down raises it.)
	RotateSpeed float32
	// ZoomSpeed is the fraction the distance changes by per unit of
	// wheel travel (ScrollY).
	ZoomSpeed float32
	// ViewHeight is the view's height in pixels, for the pan (0: 600).
	ViewHeight float32
}

// Orbit is a frame's events as input for camera.Orbit.Update: a primary
// drag rotates, a Shift+primary, middle or secondary drag pans, the
// wheel dollies.
func (m *Mouse) Orbit(events []app.MouseEvent, b OrbitBinding) camera.OrbitInput {
	var in camera.OrbitInput
	h := b.ViewHeight
	if h <= 0 {
		h = 600
	}
	for _, e := range events {
		mo := m.Event(e)
		switch {
		case mo.Button == 1 && !mo.Shift:
			in.Rotate = in.Rotate.Add(core.V2(mo.DX*b.RotateSpeed, mo.DY*b.RotateSpeed))
		case mo.Button != 0:
			in.Pan = in.Pan.Add(core.V2(mo.DX/h, mo.DY/h))
		}
		if mo.ScrollY != 0 {
			in.Dolly += math32.Log(max(1+mo.ScrollY*b.ZoomSpeed, 0.05))
		}
	}
	in.Held = m.button != 0
	return in
}

// Look is a frame's events as the Look of a camera.LookInput: the
// captured pointer's relative motion (app.Window.SetPointerCapture)
// when the events carry it, the travel of a drag otherwise.
func (m *Mouse) Look(events []app.MouseEvent) core.Vec2 {
	var d core.Vec2
	for _, e := range events {
		mo := m.Event(e)
		if e.Kind == app.MouseMove && (e.DX != 0 || e.DY != 0) {
			d = d.Add(core.V2(e.DX, e.DY))
		} else {
			d = d.Add(core.V2(mo.DX, mo.DY))
		}
	}
	return d
}
