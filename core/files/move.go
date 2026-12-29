package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// Move gives a file or a folder another name or another place on the same
// drive, if nobody has that name; else it is fs.ErrExist. Unlike Place it
// tries once and doesn't wait: see Busy. It never copies: for another drive
// it fails, see OtherDrive. A name that differs only in its capitals is
// another name also where the system takes the two for the same.
func Move(from, to string) error {
	if _, e := os.Lstat(to); e == nil && !sameEntry(from, to) {
		// Windows would drop one of two names of the same file.
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
	}
	err := moveOnce(from, to)
	if !errors.Is(err, fs.ErrExist) || !sameEntry(from, to) {
		return err
	}
	// The name that is in the way is its own.
	aside := ""
	for i := range 100 {
		aside = filepath.Join(filepath.Dir(from), fmt.Sprintf(".%s.%d", filepath.Base(from), i))
		if e := moveOnce(from, aside); e == nil {
			break
		} else if !errors.Is(e, fs.ErrExist) || i == 99 {
			return e
		}
	}
	if err = moveOnce(aside, to); err != nil {
		return errors.Join(err, moveOnce(aside, from))
	}
	return nil
}

// sameEntry reports whether two paths in one folder differ in their capitals
// only and are one file.
func sameEntry(a, b string) bool {
	if a == b || filepath.Dir(a) != filepath.Dir(b) || !strings.EqualFold(a, b) {
		return false
	}
	x, err := os.Lstat(a)
	if err != nil {
		return false
	}
	y, err := os.Lstat(b)
	return err == nil && os.SameFile(x, y)
}

// Busy reports whether an error of Move may be over in a moment: Windows
// refuses while another program looks at the file, often a virus scanner. It
// says the same where the user has no right to it.
func Busy(err error) bool { return busy(err) }

// OtherDrive reports whether an error of Move says that the new place is on
// another drive.
func OtherDrive(err error) bool {
	const notSameDevice = syscall.Errno(17)
	if runtime.GOOS == "windows" {
		return errors.Is(err, notSameDevice)
	}
	return errors.Is(err, syscall.EXDEV)
}
