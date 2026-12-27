package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	ole32                       = syscall.NewLazyDLL("ole32.dll")
	coInitializeEx              = ole32.NewProc("CoInitializeEx")
	coUninitialize              = ole32.NewProc("CoUninitialize")
	coCreateInstance            = ole32.NewProc("CoCreateInstance")
	shCreateItemFromParsingName = syscall.NewLazyDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	getDriveTypeW               = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDriveTypeW")
	getVolumePathNameW          = syscall.NewLazyDLL("kernel32.dll").NewProc("GetVolumePathNameW")
)

// hasTrash: the recycle bin is on fixed drives. One that the user has turned
// off is found out by trash.
func hasTrash(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	root := make([]uint16, syscall.MAX_LONG_PATH)
	if r, _, _ := getVolumePathNameW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&root[0])), uintptr(len(root))); r == 0 {
		return false
	}
	const driveFixed = 3
	kind, _, _ := getDriveTypeW.Call(uintptr(unsafe.Pointer(&root[0])))
	return kind == driveFixed
}

var (
	clsidFileOperation = syscall.GUID{Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	iidFileOperation   = syscall.GUID{Data1: 0x947aab5f, Data2: 0x0a5c, Data3: 0x4c13, Data4: [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8}}
	iidShellItem       = syscall.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
	iidProgressSink    = syscall.GUID{Data1: 0x04b0f1a7, Data2: 0x9490, Data3: 0x44bc, Data4: [8]byte{0x96, 0xe1, 0x42, 0x96, 0xa3, 0x12, 0x52, 0xe2}}
	iidUnknown         = syscall.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

const (
	hrAbort       = 0x80004004
	hrNoInterface = 0x80004002

	fofSilent         = 0x0004
	fofNoConfirmation = 0x0010
	fofAllowUndo      = 0x0040
	fofNoErrorUI      = 0x0400
	fofxRecycle       = 0x00080000
	fofxEarlyFailure  = 0x00100000
	recyclePossible   = 0x80 // TSF_DELETE_RECYCLE_IF_POSSIBLE
)

// comObject is any COM object as it lies in memory.
type comObject struct{ vtbl *[32]uintptr }

// call calls a method. What args point to must not be on a goroutine's stack.
func (o *comObject) call(method int, args ...uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return uint32(r)
}

func (o *comObject) release() { o.call(2) }

func hresult(what string, hr uint32) error {
	if hr>>16 == 0x8007 { // a Windows error in disguise
		return syscall.Errno(hr & 0xffff)
	}
	return fmt.Errorf("%s: error %08x", what, hr)
}

// The sink is told of each item before it is deleted, and stops one that
// would not go to the bin. One operation runs at a time.
var sink struct {
	sync.Mutex
	vtbl    *[32]uintptr
	obj     comObject
	refused bool
	failed  uint32
	aborted int32
}

func sinkTable() *[32]uintptr {
	// Methods that only say yes, by the number of their arguments.
	one := syscall.NewCallback(func(uintptr) uintptr { return 0 })
	two := syscall.NewCallback(func(_, _ uintptr) uintptr { return 0 })
	three := syscall.NewCallback(func(_, _, _ uintptr) uintptr { return 0 })
	four := syscall.NewCallback(func(_, _, _, _ uintptr) uintptr { return 0 })
	five := syscall.NewCallback(func(_, _, _, _, _ uintptr) uintptr { return 0 })
	six := syscall.NewCallback(func(_, _, _, _, _, _ uintptr) uintptr { return 0 })
	seven := syscall.NewCallback(func(_, _, _, _, _, _, _ uintptr) uintptr { return 0 })
	eight := syscall.NewCallback(func(_, _, _, _, _, _, _, _ uintptr) uintptr { return 0 })
	count := syscall.NewCallback(func(uintptr) uintptr { return 1 }) // it lives as long as the program
	return &[32]uintptr{
		syscall.NewCallback(func(this uintptr, iid *syscall.GUID, out *uintptr) uintptr {
			if *iid == iidUnknown || *iid == iidProgressSink {
				*out = this
				return 0
			}
			*out = 0
			return hrNoInterface
		}), count, count,
		one, two, // StartOperations, FinishOperations
		four, six, // PreRenameItem, PostRenameItem
		five, seven, // PreMoveItem, PostMoveItem
		five, seven, // PreCopyItem, PostCopyItem
		syscall.NewCallback(func(_, flags, _ uintptr) uintptr { // PreDeleteItem
			if uint32(flags)&recyclePossible == 0 {
				sink.refused = true
				return hrAbort
			}
			return 0
		}),
		syscall.NewCallback(func(_, _, _, hr, _ uintptr) uintptr { // PostDeleteItem
			if int32(hr) < 0 && sink.failed == 0 {
				sink.failed = uint32(hr)
			}
			return 0
		}),
		four, eight, // PreNewItem, PostNewItem
		three,         // UpdateProgress
		one, one, one, // ResetTimer, PauseTimer, ResumeTimer
	}
}

func trash(path string) error {
	if !hasTrash(path) {
		return ErrNoTrash
	}
	done := make(chan error)
	go func() {
		// The shell wants a thread with an apartment of its own.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		const apartment, noOLE1 = 0x2, 0x4
		if hr, _, _ := coInitializeEx.Call(0, apartment|noOLE1); int32(hr) < 0 {
			done <- hresult("the shell", uint32(hr))
			return
		}
		err := recycle(path)
		coUninitialize.Call()
		done <- err
	}()
	return <-done
}

func recycle(path string) error {
	sink.Lock()
	defer sink.Unlock()
	if sink.vtbl == nil {
		sink.vtbl = sinkTable()
		sink.obj.vtbl = sink.vtbl
	}
	sink.refused, sink.failed, sink.aborted = false, 0, 0

	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var op, item *comObject
	const inProcess = 0x1
	if hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidFileOperation)), 0, inProcess,
		uintptr(unsafe.Pointer(&iidFileOperation)), uintptr(unsafe.Pointer(&op))); int32(hr) < 0 {
		return hresult("the shell", uint32(hr))
	}
	defer op.release()
	if hr, _, _ := shCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
		return hresult("the shell", uint32(hr))
	}
	defer item.release()

	const setFlags, deleteItem, perform, anyAborted = 5, 18, 21, 22
	if hr := op.call(setFlags, fofSilent|fofNoConfirmation|fofAllowUndo|fofNoErrorUI|fofxEarlyFailure|fofxRecycle); int32(hr) < 0 {
		return hresult("the shell", hr)
	}
	if hr := op.call(deleteItem, uintptr(unsafe.Pointer(item)), uintptr(unsafe.Pointer(&sink.obj))); int32(hr) < 0 {
		return hresult("the shell", hr)
	}
	hr := op.call(perform)
	op.call(anyAborted, uintptr(unsafe.Pointer(&sink.aborted)))
	switch {
	case sink.refused:
		return ErrNoTrash
	case sink.failed != 0:
		return hresult("the recycle bin", sink.failed)
	case int32(hr) < 0:
		return hresult("the recycle bin", hr)
	}
	if _, err := os.Lstat(path); err == nil || sink.aborted != 0 {
		return errors.New("the recycle bin did not take it")
	}
	return nil
}

// A folder can't be moved while anything in it is open. Links are not
// followed.
func inUse(path string) string {
	found := ""
	filepath.WalkDir(path, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable: the deleting will say so
		}
		share := uint32(0)
		if p == path {
			share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
		}
		for try := 0; held(p, share); try++ {
			if try == 3 {
				found = p
				return fs.SkipAll
			}
			time.Sleep(60 * time.Millisecond) // a virus scanner may look at it
		}
		return nil
	})
	return found
}

func held(path string, share uint32) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	const toDelete, backup, openLink = 0x00010000, 0x02000000, 0x00200000
	h, err := syscall.CreateFile(p, toDelete, share, nil, syscall.OPEN_EXISTING, backup|openLink, 0)
	if err != nil {
		const sharing, locked = syscall.Errno(32), syscall.Errno(33)
		return err == sharing || err == locked
	}
	syscall.CloseHandle(h)
	return false
}
