package files

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	advapi32             = syscall.NewLazyDLL("advapi32.dll")
	getNamedSecurityInfo = advapi32.NewProc("GetNamedSecurityInfoW")
	setNamedSecurityInfo = advapi32.NewProc("SetNamedSecurityInfoW")
	getSecurityControl   = advapi32.NewProc("GetSecurityDescriptorControl")
)

func beside(path string) (*os.File, error) {
	return os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
}

// keep gives the new file the access list and the attributes of the old.
func keep(path, to string, old fs.FileInfo) error {
	const (
		fileObject  = 1
		dacl        = 4
		protected   = 0x80000000 // it takes nothing over from the folder
		unprotected = 0x20000000
		isProtected = 0x1000
	)
	from, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	dest, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// A drive without access lists has none to keep, and one that may not be
	// read or set is no reason not to save: the folder's then applies.
	var list, desc unsafe.Pointer
	if code, _, _ := getNamedSecurityInfo.Call(uintptr(unsafe.Pointer(from)), fileObject, dacl, 0, 0,
		uintptr(unsafe.Pointer(&list)), 0, uintptr(unsafe.Pointer(&desc))); code == 0 && desc != nil {
		var control uint16
		var revision uint32
		what := uintptr(dacl | unprotected)
		if ok, _, _ := getSecurityControl.Call(uintptr(desc), uintptr(unsafe.Pointer(&control)), uintptr(unsafe.Pointer(&revision))); ok != 0 && control&isProtected != 0 {
			what = dacl | protected
		}
		if list != nil {
			setNamedSecurityInfo.Call(uintptr(unsafe.Pointer(dest)), fileObject, what, 0, 0, uintptr(list), 0)
		}
		syscall.LocalFree(syscall.Handle(desc))
	}
	if st, ok := old.Sys().(*syscall.Win32FileAttributeData); ok {
		const kept = syscall.FILE_ATTRIBUTE_HIDDEN | syscall.FILE_ATTRIBUTE_SYSTEM | syscall.FILE_ATTRIBUTE_ARCHIVE
		if a := st.FileAttributes & kept; a&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0 {
			return syscall.SetFileAttributes(dest, a)
		}
	}
	return nil
}
