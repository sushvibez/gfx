//go:build !windows

package files

import (
	"errors"
	"io"
	"os"
	"syscall"
)

func full(err error) bool { return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) }

func copyFile(from, to string, moved func(int64) bool) (err error) {
	r, err := os.Open(from)
	if err != nil {
		return err
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil {
		return err
	}
	w, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if e := w.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Chtimes(to, st.ModTime(), st.ModTime())
		}
		if err != nil {
			os.Remove(to)
		}
	}()
	buf := make([]byte, 1<<20)
	for done := int64(0); ; {
		n, e := r.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
			if done += int64(n); !moved(done) {
				return ErrStopped
			}
		}
		if e == io.EOF {
			return w.Chmod(st.Mode().Perm())
		}
		if e != nil {
			return e
		}
	}
}
