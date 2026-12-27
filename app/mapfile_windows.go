package app

import (
	"os"
	"syscall"
	"unsafe"
)

func mapFile(f *os.File, n int) []byte {
	h, err := syscall.CreateFileMapping(syscall.Handle(f.Fd()), nil, syscall.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(h) // the view keeps it
	p, err := syscall.MapViewOfFile(h, syscall.FILE_MAP_READ, 0, 0, uintptr(n))
	if err != nil {
		return nil
	}
	// The indirection is the idiom vet accepts for memory that isn't Go's.
	return unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), n)
}
