package app

import "errors"

// FileDrop is files that the user has dragged from another program and let
// go over the window, at a point in logical pixels. A window reports them
// once it has been told to take them (Window.AcceptFiles); Windows only so
// far.
type FileDrop struct {
	Paths []string
	X, Y  float32
}

// FileDrag is files that the user is dragging over the window. Over is false
// once they have left it or were let go.
type FileDrag struct {
	FileDrop
	Over bool
}

// ErrNoFileClipboard is SetClipboardFiles's answer where only text can be
// put on the clipboard so far (see HasFileClipboard).
var ErrNoFileClipboard = errors.New("app: files can't be put on this system's clipboard")

// HasFileClipboard reports whether files can be copied to other programs and
// from them. Windows only so far.
const HasFileClipboard = hasFileClipboard

// ClipboardFiles returns the paths of the files that were copied in a file
// manager; nil when there are none, and on other platforms than Windows.
func ClipboardFiles() []string {
	paths, _ := FilesOnClipboard()
	return paths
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
