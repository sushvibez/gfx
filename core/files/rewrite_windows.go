package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	advapi32             = syscall.NewLazyDLL("advapi32.dll")
	getNamedSecurityInfo = advapi32.NewProc("GetNamedSecurityInfoW")
	setNamedSecurityInfo = advapi32.NewProc("SetNamedSecurityInfoW")
	getSecurityControl   = advapi32.NewProc("GetSecurityDescriptorControl")

	moveFile        = kernel32.NewProc("MoveFileExW")
	findFirstStream = kernel32.NewProc("FindFirstStreamW")
	findNextStream  = kernel32.NewProc("FindNextStreamW")
)

const (
	attrCompressed = 0x800
	attrEncrypted  = 0x4000
)

// losing: a file that Windows encrypts would be written unencrypted for a
// moment, or with a key that others who may read it don't have.
func losing(fi fs.FileInfo) error {
	if attributes(fi)&attrEncrypted != 0 {
		return errors.New("it is encrypted by Windows, which saving could not keep")
	}
	return nil
}

// wide is a path for the system, which takes long ones only like this.
func wide(path string) (*uint16, error) {
	if full, err := filepath.Abs(path); err == nil && len(full) >= 248 && !strings.HasPrefix(full, `\\?\`) {
		if rest, ok := strings.CutPrefix(full, `\\`); ok {
			path = `\\?\UNC\` + rest
		} else {
			path = `\\?\` + full
		}
	}
	return syscall.UTF16PtrFromString(path)
}

// keep gives the new file the access list, the attributes, the creation time
// and the streams of the old, and has it compressed if that was.
func keep(path, to string, old fs.FileInfo) error {
	const (
		fileObject  = 1
		dacl        = 4
		protected   = 0x80000000 // it takes nothing over from the folder
		unprotected = 0x20000000
		isProtected = 0x1000
	)
	from, err := wide(path)
	if err != nil {
		return err
	}
	dest, err := wide(to)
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
	if err := keepStreams(path, to); err != nil {
		return err
	}
	st, ok := old.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return nil
	}
	const all = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE | syscall.FILE_SHARE_DELETE
	if h, err := syscall.CreateFile(dest, syscall.GENERIC_READ|syscall.GENERIC_WRITE, all, nil, syscall.OPEN_EXISTING, 0, 0); err == nil {
		_ = syscall.SetFileTime(h, &st.CreationTime, nil, nil)
		if st.FileAttributes&attrCompressed != 0 {
			const setCompression, byDefault = 0x9C040, 1
			how, n := uint16(byDefault), uint32(0)
			_ = syscall.DeviceIoControl(h, setCompression, (*byte)(unsafe.Pointer(&how)), 2, nil, 0, &n, nil)
		}
		syscall.CloseHandle(h)
	}
	const kept = syscall.FILE_ATTRIBUTE_HIDDEN | syscall.FILE_ATTRIBUTE_SYSTEM | syscall.FILE_ATTRIBUTE_ARCHIVE
	if a := st.FileAttributes & kept; a&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0 {
		return syscall.SetFileAttributes(dest, a)
	}
	return nil
}

// exchange puts from at path, and what was there at aside: that gets a second
// name, and the new file is moved over the first. ReplaceFile would do more,
// but in two steps: for a moment there is no file, and a program that is
// killed then leaves none. What this can miss is another program that moves a
// file of its own to path between the two calls.
func exchange(from, path, aside string) error {
	for wait := time.Millisecond; ; wait *= 2 {
		err := os.Link(path, aside)
		linked := err == nil
		if linked {
			if err = os.Rename(from, path); err == nil {
				return nil
			}
			remove(aside)
		}
		switch {
		case busy(err) && wait < 200*time.Millisecond:
			time.Sleep(wait) // and then with what is there by then
		case linked, errors.Is(err, fs.ErrNotExist):
			return err
		default:
			return errNoExchange // a drive without second names
		}
	}
}

// place moves a file to where there is none: fs.ErrExist.
func place(from, path string) error {
	for wait := time.Millisecond; ; wait *= 2 {
		err := moveOnce(from, path)
		if err == nil || !busy(err) || wait > 100*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}

// moveOnce is place without a second try. MoveFile would copy a file to
// another drive and delete the old one for good; this fails there.
func moveOnce(from, path string) error {
	f, err := wide(from)
	if err != nil {
		return err
	}
	p, err := wide(path)
	if err != nil {
		return err
	}
	if ok, _, err := moveFile.Call(uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(p)), 0); ok == 0 {
		return &os.LinkError{Op: "rename", Old: from, New: path, Err: err}
	}
	return nil
}

// settled is the sum of a file that was taken away, once nobody writes to it
// any more. A program that keeps it open for longer is not waited for.
func settled(path string) (Sum, error) {
	p, err := wide(path)
	if err != nil {
		return Sum{}, err
	}
	for wait := time.Millisecond; wait < 200*time.Millisecond; wait *= 2 {
		h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, 0, 0)
		if err == nil {
			f := os.NewFile(uintptr(h), path)
			defer f.Close()
			return sumFrom(f)
		}
		if !busy(err) {
			break
		}
		time.Sleep(wait)
	}
	return sumOf(path)
}

func copyStream(from, to string) error {
	r, err := Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	if e := w.Close(); err == nil {
		err = e
	}
	return err
}

// keepStreams copies what else a file holds beside its contents.
func keepStreams(path, to string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	p, err := wide(path)
	if err != nil {
		return err
	}
	var data struct {
		size int64
		name [260 + 36]uint16
	}
	h, _, _ := findFirstStream.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&data)), 0)
	if syscall.Handle(h) == syscall.InvalidHandle {
		return nil // there are none on this drive
	}
	defer syscall.FindClose(syscall.Handle(h))
	for {
		if name := syscall.UTF16ToString(data.name[:]); name != "::$DATA" {
			if err := copyStream(path+name, to+name); err != nil {
				return fmt.Errorf("the stream %s can't be kept: %w", name, err)
			}
		}
		if ok, _, _ := findNextStream.Call(h, uintptr(unsafe.Pointer(&data))); ok == 0 {
			return nil
		}
	}
}
