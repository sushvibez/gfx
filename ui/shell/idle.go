//go:build linux || windows || js

package shell

import (
	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

// FrameInputs is what a frame of an event-driven UI loop knows when it
// decides whether to render (roadmap UI-04).
type FrameInputs struct {
	Rendered     int  // frames rendered so far; the first always renders
	MaxFrames    bool // a bounded run (screenshots, tests) renders every frame
	Splash       bool // a splash is fading over the window
	Hooked       bool // the app drives frames itself (FrameStart without EventDriven, or Encode3D)
	Events       int  // input this frame that can have changed something (ui.UI.TakeInput)
	Dragging     bool // the window is being moved or resized by its own chrome
	Resized      bool
	Exposed      bool // the platform asked for a repaint
	TimeDriven   bool // the UI's time-driven content wants a frame (a GIF, a held press) and the window has focus
	LastRevision uint64
}

// IdleFrame reports whether an event-driven loop may skip this frame:
// nothing it knows of can have changed what is on screen. This is the
// decision RunUI makes every frame; it reads core's animation and
// revision state as well as the inputs.
func IdleFrame(f FrameInputs) bool {
	return f.Rendered > 0 && !f.MaxFrames && !f.Splash && !f.Hooked &&
		f.Events == 0 && !f.Dragging && !f.Resized && !f.Exposed && !f.TimeDriven &&
		!core.AnimationsRunning() && !core.ExternalAnimating() && core.Revision() == f.LastRevision
}

// Driver runs a UI the way RunUI's event-driven loop does, with no
// window and no GPU: input goes in, IdleFrame decides, and a frame that
// is not idle builds and lays the tree out (it has no renderer, so it does
// not paint). It counts presents; the UI counts its own work (ui.Work).
// It is how the idle-redraw and stress checks measure work.
type Driver struct {
	UI            *ui.UI
	Width, Height float32
	Presented     int
	lastRev       uint64
}

// NewDriver wraps a GPU-free UI of the given view.
func NewDriver(view func() ui.Element, w, h float32) *Driver {
	return &Driver{UI: ui.New(nil, nil, view), Width: w, Height: h}
}

// events is 1 when the input given to the UI needs a frame.
func (d *Driver) events() int {
	if d.UI.TakeInput() {
		return 1
	}
	return 0
}

// Frame runs one frame with the given input (either may be nil) and
// reports whether it rendered.
func (d *Driver) Frame(keys []app.KeyEvent, mouse []app.MouseEvent, resized bool) bool {
	for _, k := range keys {
		d.UI.Key(k)
	}
	// Always, as the live loop does: an empty pointer frame is how a
	// stationary press's timers (press-and-hold) mature.
	d.UI.Mouse(mouse)
	if IdleFrame(FrameInputs{Rendered: d.Presented, Events: d.events(), Resized: resized,
		TimeDriven: d.UI.WantsFrame(), LastRevision: d.lastRev}) {
		return false
	}
	d.UI.Layout(d.Width, d.Height)
	d.lastRev = core.Revision()
	d.Presented++
	return true
}
