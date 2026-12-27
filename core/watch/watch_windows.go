package watch

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	entries  = syscall.FILE_NOTIFY_CHANGE_FILE_NAME | syscall.FILE_NOTIFY_CHANGE_DIR_NAME
	contents = syscall.FILE_NOTIFY_CHANGE_LAST_WRITE | syscall.FILE_NOTIFY_CHANGE_SIZE

	errNotifyEnumDir = syscall.Errno(1022) // more has changed than there is room for

	// bufferSize is what the system keeps notices in while they are not
	// fetched. Network drives take no more.
	bufferSize = 64 << 10
)

// system has one goroutine for all folders, which waits at a completion
// port.
type system struct {
	port syscall.Handle

	mu   sync.Mutex
	next uint32
	dirs map[uint32]*dir // by the key at the port, until the system has let go
	want []Folder
}

// dir is an open folder. The system writes into it, so it stays where it is
// until its last notice has come.
type dir struct {
	Folder
	over   syscall.Overlapped
	handle syscall.Handle
	filter uint32
	parent bool // it is watched only for the names of Folders with Self
	closed bool
	buf    [bufferSize / 4]uint32 // aligned as the notices have to be
}

func (w *Watcher) start() error {
	port, err := syscall.CreateIoCompletionPort(syscall.InvalidHandle, 0, 0, 1)
	if err != nil {
		return err
	}
	w.sys.port, w.sys.dirs = port, map[uint32]*dir{}
	go w.loop()
	return nil
}

func (w *Watcher) stop() {
	s := &w.sys
	s.mu.Lock()
	defer s.mu.Unlock()
	s.want = nil
	for _, d := range s.dirs {
		d.close()
	}
	_ = syscall.PostQueuedCompletionStatus(s.port, 0, 0, nil) // key 0 is the end
}

func (d *dir) close() {
	if !d.closed {
		d.closed = true
		syscall.CloseHandle(d.handle) // its last notice comes now, and says so
	}
}

func same(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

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
	s.want = append([]Folder(nil), folders...)
	return w.match()
}

// match opens what is wanted and not open, and closes what is not wanted.
// The lock is held.
func (w *Watcher) match() error {
	s := &w.sys
	type need struct {
		Folder
		parent bool
	}
	var needs []need
	for _, f := range s.want {
		needs = append(needs, need{Folder: f})
	}
	for _, f := range s.want {
		if up := filepath.Dir(f.Path); f.Self && up != f.Path {
			needs = append(needs, need{Folder{Path: up}, true})
		}
	}
	keep := map[*dir]bool{}
	var errs []error
	for _, n := range needs {
		var have *dir
		for _, d := range s.dirs {
			if !d.closed && d.parent == n.parent && d.Deep == n.Deep && same(d.Path, n.Path) {
				have = d
			}
		}
		if have == nil {
			var err error
			if have, err = w.open(n.Folder, n.parent); err != nil {
				if !n.parent {
					errs = append(errs, err)
				}
				continue
			}
		}
		keep[have] = true
	}
	for _, d := range s.dirs {
		if !keep[d] {
			d.close()
		}
	}
	return errors.Join(errs...)
}

func (w *Watcher) open(f Folder, parent bool) (*dir, error) {
	s := &w.sys
	name, err := syscall.UTF16PtrFromString(f.Path)
	if err != nil {
		return nil, err
	}
	// Shared for everything, deleting and renaming too.
	h, err := syscall.CreateFile(name, syscall.FILE_LIST_DIRECTORY,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("watch %s: %w", f.Path, err)
	}
	s.next++
	key := s.next
	d := &dir{Folder: f, handle: h, parent: parent, filter: entries | contents}
	if parent {
		d.filter = syscall.FILE_NOTIFY_CHANGE_DIR_NAME
	}
	if _, err := syscall.CreateIoCompletionPort(h, s.port, key, 0); err != nil {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("watch %s: %w", f.Path, err)
	}
	if err := d.ask(); err != nil {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("watch %s: %w", f.Path, err)
	}
	s.dirs[key] = d
	return d, nil
}

// ask has the system write the next notices into the buffer.
func (d *dir) ask() error {
	d.over = syscall.Overlapped{}
	return syscall.ReadDirectoryChanges(d.handle, (*byte)(unsafe.Pointer(&d.buf[0])), bufferSize, d.Deep, d.filter, nil, &d.over, 0)
}

func (w *Watcher) loop() {
	s := &w.sys
	ending := false
	for {
		var n, key uint32
		var over *syscall.Overlapped
		err := syscall.GetQueuedCompletionStatus(s.port, &n, &key, &over, syscall.INFINITE)
		if over == nil && err != nil {
			return // the port is gone
		}
		s.mu.Lock()
		if key == 0 {
			ending = true
		}
		if d := s.dirs[key]; d != nil {
			if !d.closed {
				w.took(d, n, err)
			}
			if d.closed {
				delete(s.dirs, key)
			}
		}
		if ending && len(s.dirs) == 0 {
			syscall.CloseHandle(s.port)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
	}
}

// took reads a folder's notices and asks for the next. The lock is held.
func (w *Watcher) took(d *dir, n uint32, err error) {
	moved := false
	switch {
	case err == nil && n > 0:
		moved = w.read(d, n)
	case err == nil || errors.Is(err, errNotifyEnumDir):
		if moved = d.parent; !moved {
			w.lost()
		}
	default: // the folder is deleted, or its drive is gone
		d.close()
		if !d.parent {
			w.lost()
		}
		return
	}
	if err := d.ask(); err != nil {
		d.close()
		// Closing gives no notice when none was asked for.
		for k, x := range w.sys.dirs {
			if x == d {
				delete(w.sys.dirs, k)
			}
		}
		if !d.parent {
			w.lost()
		}
	}
	if moved {
		w.moved()
	}
}

// moved follows a rename in a parent: a folder that is open may have another
// name by now, and one that is wanted may be there again.
func (w *Watcher) moved() {
	s := &w.sys
	for _, d := range s.dirs {
		if d.closed || d.parent || !d.Self {
			continue
		}
		if now, err := id(d.Path); err != nil || now != idOf(d.handle) {
			d.close()
		}
	}
	_ = w.match()
	w.lost()
}

// read goes through the notices in the buffer. moved says that a folder with
// Self has come, gone or changed its name.
func (w *Watcher) read(d *dir, n uint32) (moved bool) {
	base := unsafe.Pointer(&d.buf[0])
	for at := uint32(0); at < n; {
		e := (*syscall.FileNotifyInformation)(unsafe.Add(base, at))
		name := syscall.UTF16ToString(unsafe.Slice(&e.FileName, e.FileNameLength/2))
		path := filepath.Join(d.Path, name)
		if d.parent {
			for _, f := range w.sys.want {
				moved = moved || f.Self && same(f.Path, path)
			}
		} else {
			if strings.Contains(name, "~") {
				path = long(path)
			}
			w.saw(filepath.Dir(path), path, e.Action != syscall.FILE_ACTION_MODIFIED)
		}
		if e.NextEntryOffset == 0 {
			break
		}
		at += e.NextEntryOffset
	}
	return moved
}

// long is the path with the names it is known by, where a program has used
// the short ones ("PROGRA~1"). What is gone keeps its short name.
func long(path string) string {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return path
	}
	buf := make([]uint16, 1024)
	n, err := syscall.GetLongPathName(p, &buf[0], uint32(len(buf)))
	if err != nil || int(n) >= len(buf) {
		return path
	}
	return syscall.UTF16ToString(buf[:n])
}

// fileID says which folder it is, whatever its name.
type fileID struct{ volume, high, low uint32 }

func idOf(h syscall.Handle) fileID {
	var i syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &i) != nil {
		return fileID{}
	}
	return fileID{i.VolumeSerialNumber, i.FileIndexHigh, i.FileIndexLow}
}

func id(path string) (fileID, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fileID{}, err
	}
	h, err := syscall.CreateFile(name, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return fileID{}, err
	}
	defer syscall.CloseHandle(h)
	return idOf(h), nil
}
