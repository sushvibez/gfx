// Package files has what the packages that keep files of their own share.
package files

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"time"
)

// Replace renames a file over another, as os.Rename does. Windows refuses
// that for as long as a program reads the old file, often a virus scanner:
// there it tries again for a quarter of a second.
func Replace(from, to string) error {
	err := os.Rename(from, to)
	for wait := time.Millisecond; busy(err) && wait < 200*time.Millisecond; wait *= 2 {
		time.Sleep(wait)
		err = os.Rename(from, to)
	}
	return err
}

func busy(err error) bool {
	const denied, sharing, locked = syscall.Errno(5), syscall.Errno(32), syscall.Errno(33)
	return runtime.GOOS == "windows" && (errors.Is(err, denied) || errors.Is(err, sharing) || errors.Is(err, locked))
}
