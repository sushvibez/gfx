package folder

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/watch"
)

// List is the files of a folder, kept up to date on a goroutine of its own.
type List struct {
	root    string
	o       Options
	changed func()
	ctx     context.Context
	stop    func()
	more    chan struct{} // there is something in the fields below

	mu     sync.Mutex
	all    bool            // look at everything again
	names  map[string]bool // folders whose names are others now
	paths  map[string]bool // what has changed in them
	files  *Names          // nil until the first walk is over
	report Report
	err    error
	eye    *watch.Watcher
}

// NewList begins to walk through a folder. changed, which may be nil, is
// called on another goroutine whenever Files has something new.
func NewList(root string, o Options, changed func()) *List {
	if changed == nil {
		changed = func() {}
	}
	if o.Max <= 0 {
		o.Max = DefaultMax
	}
	l := &List{root: root, o: o, changed: changed, more: make(chan struct{}, 1)}
	l.ctx, l.stop = context.WithCancel(context.Background())
	l.Refresh()
	go l.run()
	return l
}

// Files are the files as last seen, sorted, with how the walk through them
// went; nil until it is over. The error is about the folder itself.
func (l *List) Files() (*Names, Report, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.files, l.report, l.err
}

// Close ends it. Files stays as it is.
func (l *List) Close() {
	l.stop()
	l.mu.Lock()
	eye := l.eye
	l.eye = nil
	l.mu.Unlock()
	if eye != nil {
		eye.Close()
	}
}

// Refresh walks through the folder again.
func (l *List) Refresh() { l.Update(watch.Change{All: true}) }

// Update looks at what a watcher of the folder has told, for a program that
// has one already. Its paths have to begin as root does.
func (l *List) Update(c watch.Change) {
	l.mu.Lock()
	l.all = l.all || c.All
	if !l.all {
		if l.names == nil {
			l.names, l.paths = map[string]bool{}, map[string]bool{}
		}
		for _, p := range c.Names {
			if rel, ok := l.rel(p); ok {
				l.names[rel] = true
			}
		}
		for _, p := range c.Paths {
			rel, ok := l.rel(p)
			if !ok {
				continue
			}
			l.paths[rel] = true
			// New rules can be about any file.
			if name := path.Base(rel); name == ".gitignore" || isGit(name) || strings.HasSuffix(rel, ".git/info/exclude") {
				l.all = true
			}
		}
		// Many folders at once: a walk costs less.
		l.all = l.all || len(l.names) > 200
	}
	if l.all {
		l.names, l.paths = nil, nil
	}
	need := l.all || len(l.names) > 0
	if !need {
		l.names, l.paths = nil, nil // files were written to: the names are the same
	}
	l.mu.Unlock()
	if need {
		select {
		case l.more <- struct{}{}:
		default:
		}
	}
}

func (l *List) rel(p string) (string, bool) {
	r, err := filepath.Rel(l.root, p)
	if err != nil {
		return "", false
	}
	if r = filepath.ToSlash(r); r == "." {
		r = ""
	}
	return r, r != ".." && !strings.HasPrefix(r, "../")
}

// Watch keeps the list up to date by the system's notices. The error is
// watch.ErrNone where there are none; Refresh is what is left then.
func (l *List) Watch() error {
	eye, err := watch.New(300*time.Millisecond, l.Update)
	if err != nil {
		return err
	}
	if deep {
		if err := eye.Set([]watch.Folder{{Path: l.root, Deep: true}}); err != nil {
			eye.Close()
			return err
		}
	}
	l.mu.Lock()
	old := l.eye
	l.eye = eye
	l.mu.Unlock()
	if old != nil {
		old.Close()
	}
	if l.ctx.Err() != nil {
		l.Close()
	}
	l.Refresh() // what has changed until now; and it sets the folders
	return nil
}

// deep: on Windows one notice is for all folders below. On Linux each takes
// one of a limited number, so only those that count are watched.
const (
	deep     = runtime.GOOS == "windows"
	mostEyes = 2048
)

func (l *List) run() {
	files.Quietly()
	var folders []string
	var seen *watch.Watcher // the one that knows of folders
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-l.more:
		}
		l.mu.Lock()
		all, names, paths := l.all, l.names, l.paths
		l.all, l.names, l.paths = false, nil, nil
		old, eye := l.files, l.eye
		l.mu.Unlock()

		w := newWalker(l.root, l.o)
		top, err := w.top()
		var found, dirs []string
		if err == nil && (all || old == nil) {
			w.file = func(p string) bool { found = append(found, p); return true }
			w.dir = func(p string) { dirs = append(dirs, p) }
			err = w.walk(l.ctx, "", top)
			slices.Sort(found)
		} else if err == nil {
			found, dirs, err = w.again(l.ctx, old.paths, names, paths, top)
		}
		if l.ctx.Err() != nil {
			return
		}
		if eye != nil && !deep && err == nil {
			if all {
				folders = nil
			}
			n := len(folders)
			for _, d := range dirs {
				if len(folders) < mostEyes && !slices.Contains(folders[:min(n, len(folders))], d) {
					folders = append(folders, d)
				}
			}
			if len(dirs) > 0 {
				list := make([]watch.Folder, len(folders))
				for i, d := range folders {
					list[i].Path = w.abs(d)
				}
				_ = eye.Set(list)
				if seen != eye {
					seen = eye
					l.Refresh() // what was made before it was watched
				}
			}
		}
		if err == nil && old != nil && slices.Equal(old.paths, found) {
			l.mu.Lock()
			l.err = nil
			l.mu.Unlock()
			continue
		}
		ready := NewNames(found)
		l.mu.Lock()
		l.files, l.err = ready, err
		if r := w.r; all || old == nil {
			l.report = r
		} else {
			l.report.Limited = l.report.Limited || r.Limited
		}
		l.report.Files = len(found)
		l.mu.Unlock()
		l.changed()
	}
}

// again is the files after the names in some folders have changed, and the
// folders that were gone through for it.
func (w *walker) again(ctx context.Context, old []string, names, paths map[string]bool, top *rules) (now, dirs []string, err error) {
	now = slices.Clone(old)
	known := map[string]*level{}
	order := make([]string, 0, len(names))
	for d := range names {
		order = append(order, d)
	}
	slices.Sort(order)
	w.dir = func(p string) { dirs = append(dirs, p) }
	for _, rel := range order {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		pre := rel + "/"
		from, to := 0, len(now)
		if rel == "" {
			pre = ""
		} else {
			from, _ = slices.BinarySearch(now, pre)
			to, _ = slices.BinarySearch(now, rel+"0") // what comes after "/"
		}
		l := w.rulesIn(rel, top, known)
		if l == nil { // gone, or not to be looked at
			now = slices.Delete(now, from, to)
			continue
		}
		list, e := os.ReadDir(w.abs(rel))
		if e != nil {
			if rel == "" {
				return nil, nil, e
			}
			now = slices.Delete(now, from, to)
			continue
		}
		var fresh []string
		w.file = func(p string) bool { fresh = append(fresh, p); return true }
		had := map[string]bool{} // the folders in it with files
		for _, p := range now[from:to] {
			if i := strings.IndexByte(p[len(pre):], '/'); i >= 0 {
				had[p[len(pre):len(pre)+i]] = true
			}
		}
		stays := map[string]bool{}
		for _, d := range list {
			p := pre + d.Name()
			switch w.kind(p, d, l.r) {
			case aFile:
				fresh = append(fresh, p)
			case aFolder:
				if had[d.Name()] && !paths[p] {
					stays[d.Name()] = true
				} else if err := w.in(ctx, p, l.r); err != nil && err != errStop {
					return nil, nil, err
				}
			}
		}
		for _, p := range now[from:to] {
			if i := strings.IndexByte(p[len(pre):], '/'); i >= 0 && stays[p[len(pre):len(pre)+i]] {
				fresh = append(fresh, p)
			}
		}
		slices.Sort(fresh)
		now = slices.Replace(now, from, to, fresh...)
	}
	if len(now) > w.o.Max {
		now, w.r.Limited = now[:w.o.Max], true
	}
	return now, dirs, nil
}
