package app

import (
	"errors"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Files on the clipboard.

const hasFileClipboard = true

const (
	effectCopy = 1
	effectMove = 2
	effectLink = 4
)

// dropEffect is the clipboard's format for whether files were copied or cut.
var dropEffect = sync.OnceValue(func() uint32 {
	name, _ := syscall.UTF16PtrFromString("Preferred DropEffect")
	f, _, _ := syscall.NewLazyDLL("user32.dll").NewProc("RegisterClipboardFormatW").Call(uintptr(unsafe.Pointer(name)))
	return uint32(f)
})

// clipboardOpened opens the clipboard, which another program may have open
// for a moment.
func clipboardOpened() bool {
	for range 10 {
		if openClipboard(0) != 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// FilesOnClipboard returns the paths of the files that were copied in a file
// manager, and whether they were cut there: the user then expects them to be
// moved. nil when there are none, and on other platforms than Windows.
func FilesOnClipboard() (paths []string, cut bool) {
	if loadWin32() != nil || loadShellFiles() != nil || !clipboardOpened() {
		return nil, false
	}
	defer closeClipboard()
	h := getClipboardData(cfHDrop)
	if h == 0 {
		return nil, false
	}
	return hdropPaths(h), wasCut(getClipboardData(dropEffect()))
}

var clipboardNumber = syscall.NewLazyDLL("user32.dll").NewProc("GetClipboardSequenceNumber")

// ClipboardCount is another number whenever something else has been put on the
// clipboard, by any program. Always 0 on other platforms than Windows.
func ClipboardCount() uint32 {
	n, _, _ := clipboardNumber.Call()
	return uint32(n)
}

// ClearClipboard takes everything off the clipboard. Windows only so far.
func ClearClipboard() {
	if loadWin32() == nil && clipboardOpened() {
		emptyClipboard()
		closeClipboard()
	}
}

// CtrlHeld reports whether a Ctrl key is down now, also while no event says
// so. known is false on other platforms than Windows.
func CtrlHeld() (down, known bool) {
	if loadWin32() != nil {
		return false, false
	}
	_, ctrl, _ := modifiers()
	return ctrl, true
}

// wasCut reads a preferred effect, 0 for none.
func wasCut(h uintptr) bool {
	if h == 0 {
		return false
	}
	p := globalLock(h)
	if p == 0 {
		return false
	}
	defer globalUnlock(h)
	var v [2]uint16
	rtlCopyToGo(&v[0], p, 4)
	return v[0]&effectMove != 0 && v[0]&effectCopy == 0
}

// SetClipboardFiles puts files and folders on the clipboard, for a file
// manager and other programs to copy.
func SetClipboardFiles(paths []string) error {
	if err := errors.Join(loadWin32(), loadShellFiles()); err != nil {
		return err
	}
	list, err := hdropData(paths, 0, 0)
	if err != nil {
		return err
	}
	if !clipboardOpened() {
		return errors.New("another program keeps the clipboard to itself")
	}
	defer closeClipboard()
	emptyClipboard()
	h := globalCopy(list)
	if h == 0 {
		return errors.New("there is no memory for the clipboard")
	}
	if setClipboardData(cfHDrop, h) == 0 {
		globalFree(h) // the system owns h only on success
		return errors.New("the clipboard did not take the files")
	}
	if h := globalCopy([]uint16{effectCopy | effectLink, 0}); h != 0 && setClipboardData(dropEffect(), h) == 0 {
		globalFree(h)
	}
	return nil
}

// hdropData is a DROPFILES: where the names begin, the point, two flags, the
// second for UTF-16; then the names, each ended, and an end.
func hdropData(paths []string, x, y uint16) ([]uint16, error) {
	data := []uint16{20, 0, x, 0, y, 0, 0, 0, 1, 0}
	for _, s := range paths {
		u, err := syscall.UTF16FromString(s)
		if err != nil {
			return nil, err
		}
		data = append(data, u...)
	}
	return append(data, 0), nil
}

// globalCopy is a copy in memory that the system can pass on, 0 without any.
func globalCopy(data []uint16) uintptr {
	size := uintptr(len(data)) * 2
	h := globalAlloc(gmemMoveable, size)
	if h == 0 {
		return 0
	}
	p := globalLock(h)
	if p == 0 {
		globalFree(h)
		return 0
	}
	rtlCopyFromGo(p, &data[0], size)
	globalUnlock(h)
	return h
}
