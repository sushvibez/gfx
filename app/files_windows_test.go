package app

import (
	"slices"
	"syscall"
	"testing"
)

// TestDroppedFiles sends a window that is never shown what Explorer sends
// when files are let go over it.
func TestDroppedFiles(t *testing.T) {
	w, err := NewWindow(Options{Width: 300, Height: 200, Hidden: true})
	if err != nil {
		t.Skip(err)
	}
	defer w.Destroy()
	w.AcceptFiles(true)
	want := []string{`C:\some folder\a picture.png`, `D:\名前.txt`}
	// DROPFILES: where the names begin, the point, two flags, the second
	// for UTF-16; then the names, each ended, and an end.
	x, y := uint16(30*w.Scale()), uint16(20*w.Scale())
	data := []uint16{20, 0, x, 0, y, 0, 0, 0, 1, 0}
	for _, s := range want {
		u, err := syscall.UTF16FromString(s)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, u...)
	}
	data = append(data, 0)
	size := uintptr(len(data)) * 2
	h := globalAlloc(gmemMoveable, size)
	p := globalLock(h)
	if p == 0 {
		t.Fatal("no memory")
	}
	rtlCopyFromGo(p, &data[0], size)
	globalUnlock(h)
	sendMessageW(w.hwnd, wmDropFiles, h, 0) // the window frees it
	got := w.FileDrops()
	if len(got) != 1 || !slices.Equal(got[0].Paths, want) || got[0].X < 29 || got[0].X > 31 || got[0].Y < 19 || got[0].Y > 21 {
		t.Errorf("dropped %+v", got)
	}
	if w.FileDrops() != nil {
		t.Error("the drop came twice")
	}
}
