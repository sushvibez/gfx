package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Rewrite puts data in place of what is in a file, or makes the file: it is
// written beside it, to the disk, and then moved over it, so that there is
// always either the old file or the new one. The new one has the permissions
// of the old: its mode and, where that is allowed, its owner on Unix; its
// access list and whether it is hidden on Windows. A link stays one, and what
// it points to is written.
//
// A read-only file is refused with fs.ErrPermission. Other names of the file
// (hard links) keep the old contents.
func Rewrite(path string, data []byte) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if to, e := os.Readlink(path); e == nil { // a link to nothing yet
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(path), to)
		}
		path = to
	}
	old, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	case err != nil:
		return err
	case !old.Mode().IsRegular():
		return &fs.PathError{Op: "write", Path: path, Err: errors.New("not a regular file")}
	case old.Mode()&0o200 == 0:
		return &fs.PathError{Op: "write", Path: path, Err: fs.ErrPermission}
	}
	f, err := beside(path)
	if err != nil {
		return err
	}
	if old != nil { // before there is anything in it that others may not read
		err = keep(path, f.Name(), old)
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = Replace(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
