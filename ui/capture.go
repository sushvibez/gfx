package ui

// Pointer capture across rebuilds (roadmap UI-11). The tree is rebuilt
// every frame, so the element a press landed on is a new value by the
// release, and it may have moved (a list reordered) or gone (a row was
// deleted). A press therefore remembers who it landed on, not where.
//
// The rules:
//
//   - An element's pointer identity is its Key, else its FocusID, else its
//     text field's state. A press on an element with an identity captures
//     that identity; the release clicks it only if the element under the
//     pointer then has the same identity, wherever it now is. Elements
//     without an identity keep the old rule: same bounds at press and
//     release.
//   - If a rebuild no longer contains the captured identity, the press is
//     cancelled: the element's OnPointerCancel runs (the handler from the
//     tree it was pressed in), the release clicks nothing.
//   - A cancel from the window (app.MouseCancel: focus lost mid-press)
//     cancels the same way.
//   - Releasing away from the pressed element clicks nothing; a drag that
//     leaves a viewport and comes back to the element still clicks it.

// Key gives the box a stable identity across rebuilds (a row's model
// key), so a press on it follows it when it moves.
func (d *DivEl) Key(k any) *DivEl { d.key = k; return d }

// OnPointerCancel runs when a press on this box ends without a release:
// the box was removed while pressed, or the window lost the pointer.
func (d *DivEl) OnPointerCancel(fn func()) *DivEl { d.cancelFn = fn; return d }

// pointerIdentity is el's identity for capture, or nil.
func pointerIdentity(el Element) any {
	if d, ok := el.(*DivEl); ok && d.key != nil {
		return d.key
	}
	return focusIdentity(el)
}

// capture records the press target.
func (u *UI) capture(el Element) {
	u.pressTarget = el.bounds()
	u.pressID = pointerIdentity(el)
	u.pressCancel = nil
	if d, ok := el.(*DivEl); ok {
		u.pressCancel = d.cancelFn
	}
}

// release clears the capture without cancelling.
func (u *UI) releaseCapture() {
	u.pressTarget, u.pressID, u.pressCancel = Rect{}, nil, nil
}

// cancelCapture ends the capture with a cancellation.
func (u *UI) cancelCapture() {
	fn := u.pressCancel
	u.releaseCapture()
	if fn != nil {
		fn()
	}
}

// releaseHits reports whether a release on el clicks the captured press.
func (u *UI) releaseHits(el Element) bool {
	if u.pressID != nil {
		return pointerIdentity(el) == u.pressID
	}
	return el.bounds() == u.pressTarget
}

// checkCapture cancels the press when the rebuilt tree no longer holds
// the captured element.
func (u *UI) checkCapture() {
	if u.pressID == nil || u.root == nil {
		return
	}
	var found func(e Element) bool
	found = func(e Element) bool {
		if e == nil {
			return false
		}
		if pointerIdentity(e) == u.pressID {
			return true
		}
		for _, c := range Children(e) {
			if found(c) {
				return true
			}
		}
		return false
	}
	if !found(u.root) {
		u.cancelCapture()
	}
}
