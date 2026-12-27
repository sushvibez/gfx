// Package watch tells when files change, by the system's own notices and not
// by looking again and again: ReadDirectoryChangesW on Windows, inotify on
// Linux. Nothing runs while nothing changes, no file is opened, and nobody is
// kept from renaming or deleting what is watched.
//
// Notices are gathered for a moment, so that a build which writes thousands
// of files gives a few changes and not thousands.
package watch

import (
	"errors"
	"slices"
	"sync"
	"time"
)

// ErrNone is what New returns where the system has no such notices.
var ErrNone = errors.New("watch: this system does not tell of changes")

// Folder is a folder to watch.
type Folder struct {
	Path string
	// Deep includes the folders below. On Windows that costs the same
	// however many there are; on Linux each takes one of the user's watches,
	// and at most deepLimit are taken.
	Deep bool
	// Self also tells when the folder itself is renamed or deleted (as All).
	// On Windows its return is noticed too.
	Self bool
}

// Change is what happened in a moment. The paths begin with those of the
// Folders, as they were given.
type Change struct {
	Names []string // folders in which something was made, renamed or deleted
	Paths []string // what was made, written, renamed or deleted
	// All says that anything may have changed: notices were lost, there were
	// very many, or a folder itself has moved. Names and Paths are empty.
	All bool
}

// most is how many paths a Change lists.
const most = 4096

// Watcher watches folders.
type Watcher struct {
	rest time.Duration
	tell func(Change)
	sys  system

	mu     sync.Mutex
	names  map[string]bool
	paths  map[string]bool
	all    bool
	timer  *time.Timer // set while notices are gathered
	closed bool
	giving sync.Mutex
}

// New makes a watcher that watches nothing yet. tell is called on a goroutine
// of its own, one call at a time, rest after the first notice.
func New(rest time.Duration, tell func(Change)) (*Watcher, error) {
	w := &Watcher{rest: rest, tell: tell}
	if err := w.start(); err != nil {
		return nil, err
	}
	return w, nil
}

// Set watches these folders, and no longer those of before that are not
// among them. The ones that cannot be watched are left out, and the error
// says why; a later Set tries them again. It may take as long as a network
// drive does, so it is not for a user interface's goroutine.
func (w *Watcher) Set(folders []Folder) error { return w.set(folders) }

// Close ends the notices. A call of tell that has begun may still run.
func (w *Watcher) Close() {
	w.mu.Lock()
	was := w.closed
	w.closed = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.mu.Unlock()
	if !was {
		w.stop()
	}
}

// saw notes a change of what is at path in folder; name says that the
// folder's list of names is another one.
func (w *Watcher) saw(folder, path string, name bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	if !w.all {
		if w.paths == nil {
			w.names, w.paths = map[string]bool{}, map[string]bool{}
		}
		if name {
			w.names[folder] = true
		}
		w.paths[path] = true
		if len(w.paths) > most {
			w.all, w.names, w.paths = true, nil, nil
		}
	}
	w.later()
}

// lost notes that anything may have changed.
func (w *Watcher) lost() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.all, w.names, w.paths = true, nil, nil
		w.later()
	}
}

func (w *Watcher) later() {
	if w.timer == nil {
		w.timer = time.AfterFunc(w.rest, w.give)
	}
}

func (w *Watcher) give() {
	w.giving.Lock()
	defer w.giving.Unlock()
	w.mu.Lock()
	c := Change{All: w.all, Names: sorted(w.names), Paths: sorted(w.paths)}
	w.all, w.names, w.paths, w.timer = false, nil, nil, nil
	closed := w.closed
	w.mu.Unlock()
	if !closed {
		w.tell(c)
	}
}

func sorted(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
