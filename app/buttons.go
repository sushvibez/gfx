package app

// heldButtons tracks the mouse buttons a window saw go down and not up,
// so a focus loss can end them (MouseCancel) when their release goes to
// another window: the browser never sends a canvas the mouseup of a press
// released elsewhere, and Win32 delivers a button-up only to the window
// under the pointer unless it captured the mouse.
type heldButtons uint8

// note updates the set from one event.
func (h *heldButtons) note(e MouseEvent) {
	if e.Button < 1 || e.Button > 8 {
		return
	}
	bit := heldButtons(1) << (e.Button - 1)
	switch e.Kind {
	case MouseDown:
		*h |= bit
	case MouseUp, MouseCancel:
		*h &^= bit
	}
}

// cancel returns a MouseCancel for each held button, in button order, and
// forgets them.
func (h *heldButtons) cancel() []MouseEvent {
	var out []MouseEvent
	for b := 1; *h != 0 && b <= 8; b++ {
		if *h&(1<<(b-1)) != 0 {
			out = append(out, MouseEvent{Kind: MouseCancel, Button: b})
		}
	}
	*h = 0
	return out
}
