package app

// FileDrop is files that the user has dragged from another program and let
// go over the window, at a point in logical pixels. A window reports them
// once it has been told to take them (Window.AcceptFiles); Windows only so
// far.
type FileDrop struct {
	Paths []string
	X, Y  float32
}

// DropFiles injects a drop of files.
func (h *Headless) DropFiles(d FileDrop) { h.drops = append(h.drops, d) }

// AcceptFiles is for windows with a display; a headless one takes every
// drop.
func (h *Headless) AcceptFiles(bool) {}

// FileDrops returns and clears the drops since the last call.
func (h *Headless) FileDrops() []FileDrop {
	d := h.drops
	h.drops = nil
	return d
}
