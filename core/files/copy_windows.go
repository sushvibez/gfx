package files

import (
	"errors"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

var copyFileEx = kernel32.NewProc("CopyFileExW")

func full(err error) bool {
	const handleFull, diskFull = syscall.Errno(39), syscall.Errno(112)
	return errors.Is(err, handleFull) || errors.Is(err, diskFull)
}

// copies are the copies that go on, by the number that Windows hands back.
var copies struct {
	sync.Mutex
	last  uintptr
	moved map[uintptr]func(int64) bool
}

// copyProgress is called by Windows on the copy's own thread. A callback is
// never freed, so there is one for all.
var copyProgress = sync.OnceValue(func() uintptr {
	return syscall.NewCallback(func(_, done, _, _, _, _, _, _, data uintptr) uintptr {
		copies.Lock()
		f := copies.moved[data]
		copies.Unlock()
		if f != nil && !f(int64(done)) {
			return 1 // PROGRESS_CANCEL: it takes away what is there
		}
		return 0
	})
})

func copyFile(from, to string, moved func(int64) bool) error {
	f, err := wide(from)
	if err != nil {
		return err
	}
	t, err := wide(to)
	if err != nil {
		return err
	}
	copies.Lock()
	copies.last++
	id := copies.last
	if copies.moved == nil {
		copies.moved = map[uintptr]func(int64) bool{}
	}
	copies.moved[id] = moved
	copies.Unlock()
	defer func() {
		copies.Lock()
		delete(copies.moved, id)
		copies.Unlock()
	}()
	progress := uintptr(0)
	if unsafe.Sizeof(progress) == 8 { // the sizes come as 64 bits each
		progress = copyProgress()
	}
	const failIfExists, aborted = 1, syscall.Errno(1235)
	ok, _, err := copyFileEx.Call(uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(t)), progress, id, 0, failIfExists)
	switch {
	case ok != 0:
		return nil
	case err == aborted:
		return ErrStopped
	}
	return &os.LinkError{Op: "copy", Old: from, New: to, Err: err}
}
