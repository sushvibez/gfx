package app

import (
	"runtime"
	"syscall"
	"testing"
)

// Only a window that asks for it keeps the surface children of other
// programs draw to.
func TestEmbedsWindows(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	getLong := syscall.NewLazyDLL("user32.dll").NewProc("GetWindowLongW")
	style := func(o Options) (style, ex uintptr) {
		o.Title, o.Width, o.Height, o.Hidden = "gfx test", 200, 100, true
		w, err := NewWindow(o)
		if err != nil {
			t.Skip("no window here: ", err)
		}
		defer w.Destroy()
		style, _, _ = getLong.Call(w.HWND(), ^uintptr(15)) // GWL_STYLE
		ex, _, _ = getLong.Call(w.HWND(), ^uintptr(19))    // GWL_EXSTYLE
		return style, ex
	}
	if s, ex := style(Options{}); s&wsClipChildren != 0 || (ex&wsExNoRedirBitmap != 0) != noRedirectionBitmap() {
		t.Errorf("a plain window has style %#x, extended %#x", s, ex)
	}
	if s, ex := style(Options{EmbedsWindows: true}); s&wsClipChildren == 0 || ex&wsExNoRedirBitmap != 0 {
		t.Errorf("a window for children has style %#x, extended %#x", s, ex)
	}
}

// A press takes the mouse until the last button is up, or the focus goes.
func TestDragHoldsTheMouse(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewWindow(Options{Title: "gfx test", Width: 200, Height: 100, Hidden: true})
	if err != nil {
		t.Skip("no window here: ", err)
	}
	defer w.Destroy()
	send := func(msg, buttons uintptr) { sendMessageW(w.HWND(), uint32(msg), buttons, 0) }
	for i, step := range []struct {
		msg, buttons uintptr
		held         bool
	}{
		{wmLButtonDown, 1, true}, {wmRButtonDown, 3, true}, {wmLButtonUp, 2, true}, {wmRButtonUp, 0, false},
		{wmLButtonDown, 1, true}, {wmKillFocus, 0, false},
	} {
		send(step.msg, step.buttons)
		if got := getCapture() == w.HWND(); got != step.held {
			t.Errorf("step %d: the mouse is held: %v", i, got)
		}
	}
}
