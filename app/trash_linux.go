//go:build linux && !android

package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func inUse(string) string { return "" }

func hasTrash(path string) bool {
	path, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	_, _, err = trashOf(path, false)
	return err == nil
}

func trash(path string) error {
	dir, from, err := trashOf(path, true)
	if err != nil {
		return err
	}
	err = moveToTrash(dir, path, from, time.Now())
	if errors.Is(err, syscall.EXDEV) {
		return ErrNoTrash
	}
	return err
}

func device(path string) (uint64, bool) {
	st, err := os.Lstat(path)
	if err != nil {
		return 0, false
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(s.Dev), true
}

// writable: the user may make files in the folder.
func writable(dir string) bool {
	const write = 2
	return syscall.Access(dir, write) == nil
}

// trashOf is the trash folder for a file, and how its record names it: the
// user's own for what is on the same file system as the home, else the one
// at the top of the file's file system. With create that one is made.
func trashOf(path string, create bool) (dir, from string, err error) {
	dev, ok := device(filepath.Dir(path))
	if !ok {
		return "", "", ErrNoTrash
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", ErrNoTrash
		}
		data = filepath.Join(home, ".local", "share")
	}
	for near := data; ; near = filepath.Dir(near) { // the folder may not be there yet
		if d, ok := device(near); ok {
			if d == dev {
				return filepath.Join(data, "Trash"), path, nil
			}
			break
		}
		if near == filepath.Dir(near) {
			break
		}
	}

	top := filepath.Dir(path)
	for up := filepath.Dir(top); up != top; up = filepath.Dir(top) {
		if d, ok := device(up); !ok || d != dev {
			break
		}
		top = up
	}
	if from, err = filepath.Rel(top, path); err != nil {
		return "", "", ErrNoTrash
	}
	uid := fmt.Sprint(os.Getuid())
	// A shared .Trash counts only with its sticky bit, and not as a link.
	shared, own := filepath.Join(top, ".Trash"), filepath.Join(top, ".Trash-"+uid)
	if st, err := os.Lstat(shared); err == nil && st.IsDir() && st.Mode()&os.ModeSticky != 0 && writable(shared) {
		own = filepath.Join(shared, uid)
	}
	st, err := os.Lstat(own)
	switch {
	case err == nil && st.IsDir() && writable(own):
	case err == nil || !writable(filepath.Dir(own)):
		return "", "", ErrNoTrash
	case create:
		if err := os.Mkdir(own, 0o700); err != nil {
			return "", "", ErrNoTrash
		}
	}
	return own, from, nil
}
