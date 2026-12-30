//go:build linux && !android

package app

import (
	"os"
	"testing"
	"unsafe"
)

// TestClassProperty reads WM_CLASS back from hidden windows: one with a
// class, its child, which has the same, and a child with its own.
func TestClassProperty(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no X display")
	}
	w, err := NewWindow(Options{Title: "gfx test", Width: 320, Height: 200, Hidden: true, Class: "gfx-test"})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	defer w.Destroy()
	if err := loadClipboardX11(); err != nil {
		t.Skip(err)
	}
	class := func(w *Window) string {
		var typ uintptr
		var format int32
		var n, after uint64
		var data *byte
		if xGetWindowProperty(w.display, w.win, xaWMClass, 0, 256, 0, xaString, &typ, &format, &n, &after, &data) != 0 || data == nil {
			return ""
		}
		defer xFree(unsafe.Pointer(data))
		return string(unsafe.Slice(data, n))
	}
	if got := class(w); got != "gfx-test\x00gfx-test\x00" {
		t.Errorf("WM_CLASS is %q", got)
	}
	for _, x := range []struct{ class, want string }{{"", "gfx-test"}, {"tool", "tool"}} {
		c, err := w.NewChild(Options{Title: "child", Width: 100, Height: 80, Hidden: true, Class: x.class})
		if err != nil {
			t.Fatal(err)
		}
		if got := class(c); got != string(classProperty(x.want)) {
			t.Errorf("the child's WM_CLASS is %q, not of %q", got, x.want)
		}
		w.CloseChild(c)
	}
}
