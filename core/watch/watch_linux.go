package watch

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
)

const (
	namesMask = syscall.IN_CREATE | syscall.IN_DELETE | syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO
	selfMask  = syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF
	mask      = namesMask | selfMask | syscall.IN_MODIFY | syscall.IN_CLOSE_WRITE |
		syscall.IN_ONLYDIR | syscall.IN_EXCL_UNLINK

	// deepLimit is how many folders a Deep one takes: a user has a limited
	// number of watches for all programs together.
	deepLimit = 256
)

type system struct {
	fd   int
	file *os.File // fd, whose reads wait without a thread

	mu    sync.Mutex
	paths map[int]Folder // by watch
}

func (w *Watcher) start() error {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return err
	}
	w.sys.fd, w.sys.file, w.sys.paths = fd, os.NewFile(uintptr(fd), "inotify"), map[int]Folder{}
	go w.loop()
	return nil
}

func (w *Watcher) stop() {
	w.sys.mu.Lock()
	defer w.sys.mu.Unlock()
	w.sys.file.Close()
}

func (w *Watcher) set(folders []Folder) error {
	s := &w.sys
	s.mu.Lock()
	defer s.mu.Unlock()
	w.mu.Lock()
	closed := w.closed
	w.mu.Unlock()
	if closed {
		return errors.New("watch: closed")
	}
	keep := map[int]bool{}
	var errs []error
	for _, f := range folders {
		list := []string{f.Path}
		if f.Deep {
			list = below(f.Path)
		}
		for _, p := range list {
			// The same folder gives the same watch again.
			wd, err := syscall.InotifyAddWatch(s.fd, p, mask)
			if err != nil {
				errs = append(errs, fmt.Errorf("watch %s: %w", p, err))
				if errors.Is(err, syscall.ENOSPC) {
					break // the user's watches are used up
				}
				continue
			}
			x := Folder{Path: p, Deep: f.Deep, Self: f.Self && p == f.Path}
			if keep[wd] {
				x.Deep, x.Self = x.Deep || s.paths[wd].Deep, x.Self || s.paths[wd].Self
			}
			s.paths[wd], keep[wd] = x, true
		}
	}
	for wd := range s.paths {
		if !keep[wd] {
			delete(s.paths, wd)
			_, _ = syscall.InotifyRmWatch(s.fd, uint32(wd))
		}
	}
	return errors.Join(errs...)
}

// below is a folder with those in it, as many as are allowed.
func below(root string) (out []string) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case len(out) == deepLimit:
			return filepath.SkipAll
		case d.IsDir():
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (w *Watcher) loop() {
	buf := make([]byte, 64<<10)
	for {
		n, err := w.sys.file.Read(buf)
		if err != nil {
			return // closed
		}
		w.sys.mu.Lock()
		for b := buf[:n]; len(b) >= syscall.SizeofInotifyEvent; {
			wd := int(int32(binary.NativeEndian.Uint32(b)))
			what := binary.NativeEndian.Uint32(b[4:])
			size := syscall.SizeofInotifyEvent + int(binary.NativeEndian.Uint32(b[12:]))
			name := strings.TrimRight(string(b[syscall.SizeofInotifyEvent:size]), "\x00")
			b = b[size:]
			w.event(wd, what, name)
		}
		w.sys.mu.Unlock()
	}
}

func (w *Watcher) event(wd int, what uint32, name string) {
	s := &w.sys
	if what&syscall.IN_Q_OVERFLOW != 0 {
		w.lost()
		return
	}
	f, ok := s.paths[wd]
	if !ok {
		return
	}
	if what&(selfMask|syscall.IN_IGNORED) != 0 {
		// Its folder above, if that is watched, tells the rest.
		delete(s.paths, wd)
		if what&syscall.IN_MOVE_SELF != 0 {
			_, _ = syscall.InotifyRmWatch(s.fd, uint32(wd))
		}
		if f.Self {
			w.lost()
		}
		return
	}
	path := filepath.Join(f.Path, name)
	w.saw(f.Path, path, what&namesMask != 0)
	if f.Deep && what&syscall.IN_ISDIR != 0 && what&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0 && len(s.paths) < 2*deepLimit {
		for _, p := range below(path) {
			if wd, err := syscall.InotifyAddWatch(s.fd, p, mask); err == nil {
				s.paths[wd] = Folder{Path: p, Deep: true}
				w.saw(p, p, true) // what came before the watch
			}
		}
	}
}
