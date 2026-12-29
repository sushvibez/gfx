package app

import (
	"sync"
	"syscall"
	"unsafe"
)

// Files that are dragged over the window, by OLE's IDropTarget: the window
// hears of them before they are let go, and can say where they are taken.
// What it says is only ever "copy". A program that hears "move" may delete
// what it gave.

var (
	oleInitialize    = ole32.NewProc("OleInitialize")
	oleUninitialize  = ole32.NewProc("OleUninitialize")
	registerDragDrop = ole32.NewProc("RegisterDragDrop")
	revokeDragDrop   = ole32.NewProc("RevokeDragDrop")
	releaseStgMedium = ole32.NewProc("ReleaseStgMedium")

	iidDropTarget = syscall.GUID{Data1: 0x00000122, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// dropTargets are the windows by their object's address, which is all that
// the system calls it with. They are used on the windows' goroutine alone.
var dropTargets = map[uintptr]*Window{}

// The structures GetData works with. They are here because the system must not
// be given an address on a goroutine's stack.
var dragData struct {
	format struct {
		format uint16
		device uintptr
		aspect uint32
		index  int32
		medium uint32
	}
	medium struct {
		kind   uint32
		handle uintptr
		owner  uintptr
	}
}

var dropTable = sync.OnceValue(func() *[32]uintptr {
	count := syscall.NewCallback(func(uintptr) uintptr { return 1 }) // the window keeps it
	return &[32]uintptr{
		syscall.NewCallback(func(this uintptr, iid *syscall.GUID, out *uintptr) uintptr {
			if *iid == iidUnknown || *iid == iidDropTarget {
				*out = this
				return 0
			}
			*out = 0
			return hrNoInterface
		}), count, count,
		syscall.NewCallback(func(this uintptr, data *comObject, _, at uintptr, effect *uint32) uintptr { // DragEnter
			if w := dropTargets[this]; w != nil {
				w.fileDrag, w.dragTakes = FileDrag{FileDrop: FileDrop{Paths: draggedPaths(data)}}, false
				w.dragOver(at, effect)
			}
			return 0
		}),
		syscall.NewCallback(func(this, _, at uintptr, effect *uint32) uintptr { // DragOver
			if w := dropTargets[this]; w != nil {
				w.dragOver(at, effect)
			}
			return 0
		}),
		syscall.NewCallback(func(this uintptr) uintptr { // DragLeave
			if w := dropTargets[this]; w != nil {
				w.dragEnds()
			}
			return 0
		}),
		syscall.NewCallback(func(this uintptr, data *comObject, _, at uintptr, effect *uint32) uintptr { // Drop
			w := dropTargets[this]
			if w == nil {
				return 0
			}
			w.dragOver(at, effect)
			if *effect == effectCopy {
				d := w.fileDrag.FileDrop
				if paths := draggedPaths(data); len(paths) > 0 {
					d.Paths = paths
				}
				w.drops = append(w.drops, d)
			}
			w.dragEnds()
			return 0
		}),
	}
})

// dragOver notes where the files are. at is a POINTL, by value: two numbers
// of 32 bits in one of 64.
func (w *Window) dragOver(at uintptr, effect *uint32) {
	pt := new(point32)
	pt.x, pt.y = int32(uint32(uint64(at))), int32(uint32(uint64(at)>>32))
	screenToClient(w.hwnd, pt)
	d := &w.fileDrag
	x, y := float32(pt.x)/w.Scale(), float32(pt.y)/w.Scale()
	if has := len(d.Paths) > 0; has && (!d.Over || x != d.X || y != d.Y) {
		d.Over, d.X, d.Y, w.dragNews = true, x, y, true
	}
	allowed := *effect
	*effect = 0
	if w.dragTakes && allowed&effectCopy != 0 {
		*effect = effectCopy
	}
}

func (w *Window) dragEnds() {
	if w.fileDrag.Over {
		w.dragNews = true
	}
	w.fileDrag, w.dragTakes = FileDrag{}, false
}

// draggedPaths are the files that an IDataObject has, nil if it is something
// else.
func draggedPaths(data *comObject) []string {
	const contents, inMemory = 1, 1
	f, m := &dragData.format, &dragData.medium
	f.format, f.device, f.aspect, f.index, f.medium = cfHDrop, 0, contents, -1, inMemory
	m.kind, m.handle, m.owner = 0, 0, 0
	const getData = 3
	if hr := data.call(getData, uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(m))); int32(hr) < 0 || m.handle == 0 {
		return nil
	}
	defer releaseStgMedium.Call(uintptr(unsafe.Pointer(m)))
	return hdropPaths(m.handle)
}

// startDrops registers the window, false if that can't be done.
func (w *Window) startDrops() bool {
	if w.dropper != nil {
		return true
	}
	if unsafe.Sizeof(uintptr(0)) != 8 || screenToClient == nil {
		return false
	}
	if hr, _, _ := oleInitialize.Call(0); int32(hr) < 0 {
		return false
	}
	o := &comObject{vtbl: dropTable()}
	p := uintptr(unsafe.Pointer(o))
	dropTargets[p] = w
	if hr, _, _ := registerDragDrop.Call(w.hwnd, p); int32(hr) < 0 {
		delete(dropTargets, p)
		oleUninitialize.Call()
		return false
	}
	w.dropper = o
	return true
}

// stopDrops takes that back. It has to be before the window goes.
func (w *Window) stopDrops() {
	if w.dropper == nil {
		return
	}
	revokeDragDrop.Call(w.hwnd)
	delete(dropTargets, uintptr(unsafe.Pointer(w.dropper)))
	w.dropper = nil
	oleUninitialize.Call()
}
