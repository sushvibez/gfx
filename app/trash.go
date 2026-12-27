package app

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ErrNoTrash is Trash's answer when what it was given could only be deleted
// for good: there is no bin on that drive, or it does not fit in. Nothing
// has been deleted then.
var ErrNoTrash = errors.New("app: there is no bin for this file")

// HasTrash reports whether files at path can go to the system's bin, as far
// as can be told beforehand. A network drive has none.
func HasTrash(path string) bool { return hasTrash(path) }

// Trash moves a file or a folder to the system's bin, from where the user
// can bring it back: the recycle bin on Windows, the desktop's trash on
// Linux. It shows nothing. It never deletes for good: that is ErrNoTrash.
// Links are refused, since only the link would be meant; os.Remove takes one
// away.
func Trash(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if IsLink(path, st) {
		return &fs.PathError{Op: "trash", Path: path, Err: errors.New("it is a link")}
	}
	return trash(path)
}

// InUse is the first file, at path or below it, that a program has open so
// that path can't be moved or deleted, "" for none. Only Windows holds open
// files fast.
func InUse(path string) string { return inUse(path) }

// IsLink reports whether a file, of which os.Lstat gave st, stands for
// another: a symbolic link, or on Windows a junction or a mounted drive.
func IsLink(path string, st fs.FileInfo) bool {
	switch m := st.Mode(); {
	case m&fs.ModeSymlink != 0:
		return true
	case runtime.GOOS != "windows" || m&fs.ModeIrregular == 0:
		return false
	case m.IsDir():
		_, err := os.Readlink(path)
		return err == nil
	default: // a junction, and also a file that a cloud drive keeps elsewhere
		if _, err := os.Readlink(path); err == nil {
			return true
		}
		to, err := os.Stat(path)
		return err == nil && to.IsDir()
	}
}

// moveToTrash puts a file into a trash folder as the freedesktop.org trash
// specification 1.0 says: its record first, under a name nobody has, then
// the file. from is how the record names the file.
func moveToTrash(trash, path, from string, at time.Time) error {
	info, files := filepath.Join(trash, "info"), filepath.Join(trash, "files")
	for _, d := range []string{info, files} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 10000; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s.%d%s", stem, i, ext)
		}
		record, to := filepath.Join(info, name+".trashinfo"), filepath.Join(files, name)
		f, err := os.OpenFile(record, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n",
			(&url.URL{Path: filepath.ToSlash(from)}).EscapedPath(), at.Format("2006-01-02T15:04:05"))
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			if _, e := os.Lstat(to); e == nil { // one that has lost its record
				os.Remove(record)
				continue
			}
			err = os.Rename(path, to)
		}
		if err != nil {
			os.Remove(record)
		}
		return err
	}
	return errors.New("app: the trash has too many files of this name")
}
