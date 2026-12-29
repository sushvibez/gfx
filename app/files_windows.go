package app

import (
	"sync"
	"syscall"

	"github.com/sushvibez/gfx/ffi"
)

const (
	wmDropFiles = 0x0233
	cfHDrop     = 15
)

var shellFiles struct {
	dragAcceptFiles func(hwnd uintptr, accept int32)
	dragQueryFileW  func(drop uintptr, index uint32, buf *uint16, n uint32) uint32
	dragQueryPoint  func(drop uintptr, pt *winPoint) int32
	dragFinish      func(drop uintptr)
}

var loadShellFiles = sync.OnceValue(func() error {
	shell32, err := ffi.Open("shell32.dll")
	if err != nil {
		return err
	}
	shell32.Bind(&shellFiles.dragAcceptFiles, "DragAcceptFiles")
	shell32.Bind(&shellFiles.dragQueryFileW, "DragQueryFileW")
	shell32.Bind(&shellFiles.dragQueryPoint, "DragQueryPoint")
	shell32.Bind(&shellFiles.dragFinish, "DragFinish")
	return nil
})

// AcceptFiles says whether files can be dropped on the window; at first
// they cannot. Call it on the window's goroutine.
func (w *Window) AcceptFiles(on bool) {
	if loadShellFiles() != nil {
		return
	}
	if on && w.startDrops() {
		return
	}
	w.stopDrops()
	n := int32(0)
	if on { // the older way, which says nothing before the files are let go
		n = 1
	}
	shellFiles.dragAcceptFiles(w.hwnd, n)
}

// FileDrops returns and clears the drops since the last call.
func (w *Window) FileDrops() []FileDrop {
	d := w.drops
	w.drops = nil
	return d
}

// FileDrag is what is being dragged over the window, and whether that is news
// since the last call.
func (w *Window) FileDrag() (d FileDrag, news bool) {
	news = w.dragNews
	w.dragNews = false
	return w.fileDrag, news
}

// TakesFiles says whether the place that FileDrag last named takes the files:
// the pointer shows it.
func (w *Window) TakesFiles(on bool) { w.dragTakes = on }

// dropped is a WM_DROPFILES.
func (w *Window) dropped(drop uintptr) {
	if loadShellFiles() != nil {
		return
	}
	defer shellFiles.dragFinish(drop)
	pt := new(winPoint)
	shellFiles.dragQueryPoint(drop, pt)
	if paths := hdropPaths(drop); len(paths) > 0 {
		w.drops = append(w.drops, FileDrop{Paths: paths, X: float32(pt.x) / w.scaleF, Y: float32(pt.y) / w.scaleF})
	}
}

func hdropPaths(drop uintptr) []string {
	var out []string
	n := shellFiles.dragQueryFileW(drop, 0xFFFFFFFF, nil, 0)
	for i := range n {
		buf := make([]uint16, shellFiles.dragQueryFileW(drop, i, nil, 0)+1)
		shellFiles.dragQueryFileW(drop, i, &buf[0], uint32(len(buf)))
		if s := syscall.UTF16ToString(buf); s != "" {
			out = append(out, s)
		}
	}
	return out
}
