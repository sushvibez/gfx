package files

import (
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// renameat2 is the number of the system call, which package syscall lacks.
var renameat2 = map[string]uintptr{"amd64": 316, "arm64": 276, "riscv64": 276, "loong64": 276, "arm": 382, "386": 353,
	"ppc64": 357, "ppc64le": 357, "s390x": 347}[runtime.GOARCH]

// exchange puts from at path, and what was there at aside.
func exchange(from, path, aside string) error {
	if renameat2 == 0 {
		return errNoExchange
	}
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	a, err := syscall.BytePtrFromString(aside)
	if err != nil {
		return err
	}
	// First to the name that says what may be in it.
	if err := os.Rename(from, aside); err != nil {
		return err
	}
	const here, swap = ^uintptr(99), 2 // AT_FDCWD, RENAME_EXCHANGE
	_, _, code := syscall.Syscall6(renameat2, here, uintptr(unsafe.Pointer(a)), here, uintptr(unsafe.Pointer(p)), swap, 0)
	if code == 0 {
		return nil
	}
	if err := os.Rename(aside, from); err != nil {
		return err
	}
	switch code {
	case syscall.ENOSYS, syscall.EINVAL, syscall.EPERM, syscall.ENOTSUP: // the kernel, the file system or a sandbox
		return errNoExchange
	}
	return &os.LinkError{Op: "exchange", Old: from, New: path, Err: code}
}

// keepMore copies the extended attributes, the access list among them.
func keepMore(path, to string) error {
	n, err := syscall.Listxattr(path, nil)
	if err != nil || n == 0 {
		return nil // there are none here
	}
	names := make([]byte, n)
	if n, err = syscall.Listxattr(path, names); err != nil {
		return err
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(names[:n]), "\x00"), "\x00") {
		size, err := syscall.Getxattr(path, name, nil)
		if err == nil && size >= 0 {
			value := make([]byte, size)
			if size, err = syscall.Getxattr(path, name, value); err == nil {
				err = syscall.Setxattr(to, name, value[:size], 0)
			}
		}
		// What the system or an administrator has put there an ordinary user
		// may not set; the system does that itself.
		if err != nil && (strings.HasPrefix(name, "user.") || name == "system.posix_acl_access") {
			return &os.PathError{Op: "keep " + name + " of", Path: path, Err: err}
		}
	}
	return nil
}
