package files

import (
	"os"
	"syscall"
)

// Open opens a file to read it, as os.Open does, but keeps nobody from
// renaming or deleting it meanwhile. For a program that reads files which
// others are at work on. Renaming another file over it is still refused by
// Windows for as long as it is open, so don't keep it open.
func Open(path string) (*os.File, error) {
	fail := func(err error) (*os.File, error) { return nil, &os.PathError{Op: "open", Path: path, Err: err} }
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return fail(err)
	}
	return os.NewFile(uintptr(h), path), nil
}
