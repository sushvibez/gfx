package workbench

// Repacker is a pane with things in graphics memory that it can make again,
// such as a 3D view with its meshes. Window.Repack calls both, one after the
// other, between two frames.
type Repacker interface {
	// LetGo releases them.
	LetGo()
	// MakeAgain makes them. After an error the workbench says so, and the pane
	// shows what it can.
	MakeAgain() error
}

const repackPutOff = 10

// Repack gives blocks of graphics memory back that a peak has left, in which
// only small things lie (render.Renderer2D.Repack). It is for a moment when
// nothing goes on and gpu.DriverBlocks is far above what the device has
// allocated, and takes some milliseconds, more with a large 3D view open.
// Panes that hold much there or for long are Repackers. Call it on the
// window's goroutine, from Post: not while a pane is drawn.
//
// It reports whether it did. While the graphics card has something to do it
// does nothing, as the window would stand still until that is done: call it
// again some seconds later. A card that is busy each time doesn't put it off
// for good: the tenth call waits.
func (w *Window) Repack() bool {
	a := w.cur.wb.app
	if a == nil || a.R2 == nil {
		return false
	}
	if a.Device != nil && !a.Device.Idle() {
		if w.putOff++; w.putOff < repackPutOff {
			return false
		}
	}
	w.putOff = 0
	type pane struct {
		s *Workbench
		p Repacker
	}
	var panes []pane
	for _, s := range w.Workbenches() {
		for _, h := range s.panes {
			if p, ok := h.pane.(Repacker); ok {
				panes = append(panes, pane{s, p})
			}
		}
	}
	a.R2.Repack(func() {
		for _, s := range w.Workbenches() {
			if s.mark != nil {
				s.mark.Release()
				s.mark = nil // the next frame makes it
			}
		}
		for _, x := range panes {
			x.p.LetGo()
		}
	}, func() {
		for _, x := range panes {
			if err := x.p.MakeAgain(); err != nil {
				x.s.Say(err.Error())
			}
		}
	})
	w.cur.wb.Redraw()
	return true
}
