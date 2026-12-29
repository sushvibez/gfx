//go:build !windows

package files

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

func losing(fs.FileInfo) error { return nil }

func settled(path string) (Sum, error) { return sumOf(path) }

// keep gives the new file the owner, the mode and the attributes of the old.
func keep(path, to string, old fs.FileInfo) error {
	if st, ok := old.Sys().(*syscall.Stat_t); ok {
		if os.Chown(to, int(st.Uid), int(st.Gid)) != nil {
			os.Chown(to, -1, int(st.Gid)) // the group alone, if one is in it
		}
	}
	if err := os.Chmod(to, old.Mode()&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		return err
	}
	return keepMore(path, to)
}

// place moves a file to where there is none: fs.ErrExist.
func place(from, path string) error {
	err := os.Link(from, path)
	if err == nil {
		if err = os.Remove(from); err != nil {
			os.Remove(path) // it has one name again
		}
		return err
	}
	if errors.Is(err, fs.ErrExist) {
		return err
	}
	if _, e := os.Lstat(path); e == nil { // there are no hard links here
		return &os.LinkError{Op: "rename", Old: from, New: path, Err: fs.ErrExist}
	}
	return os.Rename(from, path)
}

func moveOnce(from, path string) error { return place(from, path) }
