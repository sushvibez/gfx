package workbench

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sushvibez/gfx/core/watch"
	"github.com/sushvibez/gfx/ui/git"
)

// The project that shows is watched (core/watch): the tree, open files, tabs
// of files that are gone and the state of the repository follow what other
// programs do. Where the system has no notices, or refuses them for a drive,
// all of it is looked at when the window comes to the front, as before.

const (
	// watchRest is how long notices are gathered.
	watchRest = 200 * time.Millisecond
	// gitRest is the least time between two looks at the repository.
	gitRest = 500 * time.Millisecond
	// longestRest is the most that anything is put off.
	longestRest = 10 * time.Second
)

// watchSync lets a test watch with Options.Sync, which otherwise doesn't.
var watchSync = false

// fileWatch belongs to the UI goroutine, but for what the lock keeps.
type fileWatch struct {
	w       *watch.Watcher
	none    bool // there are no notices here
	want    []watch.Folder
	setting bool
	again   bool // want has changed meanwhile

	gitFull bool // the branches and the log are to be looked at too
	git     gitPace

	mu       sync.Mutex
	gitDirs  []string   // where the repository keeps its own files
	inner    []innerDir // and those inside the project
	notesPad string
}

// innerDir is a folder in which the repository with that key keeps its files.
type innerDir struct{ path, key string }

// news is a watch.Change sorted by what it means.
type news struct {
	watch.Change
	paths map[string]bool // by pathKey, without the repository's own
	files bool            // there are such
	repo  bool            // the branch, the index or a ref has changed
	begun bool            // a .git has come or gone
	at    []string        // the folders that it is in
	inner map[string]bool // repo, for those inside the project
}

// pathKey is the same for all ways to write a path.
func pathKey(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(p)
	}
	return p
}

// ---- pacing ---------------------------------------------------------------

// pace keeps work that follows changes from taking all the time there is:
// after each turn it rests for a while that follows how long the turn took.
type pace struct {
	next  time.Time
	timer *time.Timer
}

// soon runs f now, or when the rest is over, once however often it is asked.
func (s *Workbench) soon(p *pace, f func()) {
	d := time.Until(p.next)
	if d <= 0 {
		f()
		return
	}
	if p.timer == nil {
		p.timer = time.AfterFunc(d, func() {
			s.Post(func() {
				if p.timer != nil {
					p.timer = nil
					f()
				}
			})
		})
	}
}

func (p *pace) rest(d time.Duration) { p.next = time.Now().Add(min(d, longestRest)) }

// hurry shortens a rest that has been given.
func (p *pace) hurry(d time.Duration) {
	if t := time.Now().Add(d); t.Before(p.next) {
		p.next = t
		if p.timer != nil {
			p.timer.Reset(d)
		}
	}
}

func (p *pace) stop() {
	if p.timer != nil {
		p.timer.Stop()
	}
	*p = pace{}
}

// ---- what is watched --------------------------------------------------------

// unwatch ends the notices.
func (s *Workbench) unwatch() {
	x := &s.watch
	if x.w != nil {
		go x.w.Close() // it may wait for a drive that does not answer
	}
	x.git.stop()
	s.inner.stopFinding()
	for _, r := range s.inner.list {
		r.pace.stop()
	}
	x.w, x.want, x.setting, x.again = nil, nil, false, false
	s.dropNames() // nothing would keep them up to date
}

// watchFiles watches what shows now. It is called after every change of
// that, and does nothing if there was none.
func (s *Workbench) watchFiles() {
	x := &s.watch
	if s.hidden || s.project == "" {
		s.unwatch()
		return
	}
	// The branch shows above and below, whatever is open.
	if !web && (s.tools[GitID] != nil || s.wantsMarks()) && !cloudSynced(s.project, cloudRoots()) {
		if !s.git.read && !s.git.reading {
			s.refreshGit()
		}
		if !s.inner.looked {
			s.findRepos()
		}
	}
	if x.none || s.opts.Sync && !watchSync {
		return
	}
	first := x.w == nil
	if first {
		var w *watch.Watcher
		w, err := watch.New(watchRest, func(c watch.Change) {
			n := x.sort(c)
			s.Post(func() {
				if x.w == w {
					s.noticed(n)
				}
			})
		})
		if err != nil {
			x.none = true
			return
		}
		x.w = w
	}
	if want := s.watched(); first || !slices.Equal(want, x.want) {
		x.want = want
		s.setWatch(first)
	}
}

// watched are the folders to watch: the project, and those of open files
// elsewhere. Where a folder is watched without those below, the ones that are
// expanded in the tree count, and those of all open files.
func (s *Workbench) watched() []watch.Folder {
	deep := runtime.GOOS == "windows"
	out := []watch.Folder{{Path: s.project, Deep: deep, Self: true}}
	seen := map[string]bool{pathKey(s.project): true}
	add := func(dir string) {
		if k := pathKey(dir); !seen[k] && !(deep && within(s.project, dir)) && len(out) < 1000 {
			seen[k] = true
			out = append(out, watch.Folder{Path: dir})
		}
	}
	if h := s.panes[FilesID]; h != nil && !deep {
		if f, ok := h.pane.(*files); ok {
			for _, d := range f.expanded() {
				add(d)
			}
		}
	}
	var dirs []string
	for _, p := range s.openFiles() {
		dirs = append(dirs, filepath.Dir(p))
	}
	slices.Sort(dirs) // so that the same tabs give the same list
	for _, d := range dirs {
		add(d)
	}
	pad := ""
	if s.notes != nil && s.notes.file.pad != "" {
		pad = s.notes.file.pad
		add(filepath.Dir(pad))
	}
	s.watch.mu.Lock()
	s.watch.notesPad = pathKey(pad)
	s.watch.mu.Unlock()
	return out
}

// setWatch hands the folders to the watcher, on another goroutine and once
// at a time.
func (s *Workbench) setWatch(first bool) {
	x := &s.watch
	if x.setting {
		x.again = true
		return
	}
	x.setting = true
	w, want, project := x.w, x.want, s.project
	go func() {
		dirs := gitDirs(project)
		x.mu.Lock()
		x.gitDirs = dirs
		all := slices.Clone(dirs)
		for _, d := range x.inner {
			if !slices.Contains(all, d.path) {
				all = append(all, d.path)
			}
		}
		x.mu.Unlock()
		_ = w.Set(append(slices.Clone(want), gitFolders(project, all)...))
		s.Post(func() {
			if x.w != w {
				return
			}
			x.setting = false
			if x.again {
				x.again = false
				s.setWatch(false)
			}
			if first { // what has changed before there were notices
				s.FilesChanged()
				s.refreshDocuments()
				s.checkGone()
			}
		})
	}()
}

// ---- the repository's own files -----------------------------------------------

// gitDirs are the folders in which the repository of a project keeps its
// files: its .git, and for a worktree the main one's too. Nil without one.
func gitDirs(project string) []string {
	for dir := project; ; dir = filepath.Dir(dir) {
		at := filepath.Join(dir, ".git")
		st, err := os.Stat(at)
		switch {
		case err != nil:
		case st.IsDir():
			return []string{at}
		default: // a worktree or a submodule: the file names the folder
			b, err := os.ReadFile(at)
			to, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
			if err != nil || !ok {
				return nil
			}
			own := resolve(dir, to)
			out := []string{own}
			if b, err := os.ReadFile(filepath.Join(own, "commondir")); err == nil {
				out = append(out, resolve(own, strings.TrimSpace(string(b))))
			}
			return out
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

func resolve(dir, path string) string {
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path)
}

// gitFolders are the folders to watch for a change of branch, head, index
// and refs.
func gitFolders(project string, dirs []string) (out []watch.Folder) {
	for _, d := range dirs {
		if runtime.GOOS == "windows" && within(project, d) {
			continue // the project's notices include it
		}
		out = append(out, watch.Folder{Path: d})
		if refs := filepath.Join(d, "refs"); isDir(refs) {
			out = append(out, watch.Folder{Path: refs, Deep: true})
		}
	}
	return out
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// gitMatters reports whether a file that Git keeps for itself, as a path
// from its folder, says something about branch, head, index or refs. Most
// don't: objects, logs, and the locks that every command takes.
func gitMatters(rel string) bool {
	rel = filepath.ToSlash(rel)
	if strings.HasSuffix(rel, ".lock") {
		return false
	}
	first, rest, more := strings.Cut(rel, "/")
	switch first {
	case "refs":
		return more
	case "worktrees":
		return more && !strings.Contains(rest, "/")
	case "HEAD", "index", "packed-refs", "FETCH_HEAD", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD":
		return !more
	}
	return false
}

// sort says what a change means. It runs on the watcher's goroutine.
func (x *fileWatch) sort(c watch.Change) news {
	x.mu.Lock()
	dirs, inner := x.gitDirs, x.inner
	x.mu.Unlock()
	n := news{Change: c, paths: make(map[string]bool, len(c.Paths))}
	const dotGit = string(filepath.Separator) + ".git"
	for _, p := range c.Paths {
		own := false
		for _, d := range dirs {
			if rel, err := filepath.Rel(d, p); err == nil && filepath.IsLocal(rel) {
				own = true
				n.repo = n.repo || gitMatters(rel)
				break
			}
		}
		if i := strings.LastIndex(p, dotGit); !own && i >= 0 { // of a repository inside, or a new one
			rest := p[i+len(dotGit):]
			own = rest == "" || os.IsPathSeparator(rest[0])
			known := slices.ContainsFunc(inner, func(d innerDir) bool { return d.key == pathKey(p[:i]) })
			// Its HEAD is written a moment after the folder is made.
			if rest == "" || !known && rest[1:] == "HEAD" {
				n.begun, n.at = true, append(n.at, p[:i])
			}
		}
		for _, d := range inner {
			if rel, err := filepath.Rel(d.path, p); err == nil && filepath.IsLocal(rel) && gitMatters(rel) {
				if n.inner == nil {
					n.inner = map[string]bool{}
				}
				n.inner[d.key] = true
			}
		}
		if !own {
			n.files = true
			n.paths[pathKey(p)] = true
		}
	}
	return n
}

// ---- what follows ---------------------------------------------------------------

// noticed follows what has changed.
func (s *Workbench) noticed(n news) {
	x := &s.watch
	x.mu.Lock()
	pad := x.notesPad
	x.mu.Unlock()
	s.namesChanged(n.Change)
	if n.All || n.begun {
		s.setWatch(false) // a folder that was away may be there again
	}
	synced := cloudSynced(s.project, cloudRoots())
	if n.All {
		s.FilesChanged()
		s.checkGone()
		if !synced {
			s.refreshDocuments()
			s.gitSoon(n, true)
			s.innerSoon(n)
			s.reposSoon(n)
		}
		return
	}
	if h := s.panes[FilesID]; h != nil && len(n.Names) > 0 {
		if f, ok := h.pane.(*files); ok {
			f.changed(n.Names)
		}
	}
	if h := s.panes[FilesID]; h != nil && len(n.at) > 0 {
		if f, ok := h.pane.(*files); ok { // which look for repositories
			for _, d := range n.at {
				f.changed([]string{filepath.Dir(d)})
			}
		}
	}
	if n.paths[pad] {
		s.notes.refresh()
	}
	if n.files && len(n.Names) > 0 {
		for _, p := range s.openFiles() {
			if n.touches(p) {
				s.checkGone()
				break
			}
		}
	}
	// Reading a file, or having Git compare it, can download it where a
	// folder is synced: nothing does so only because of a notice.
	if synced {
		return
	}
	if n.repo || len(n.inner) > 0 {
		s.diffsChanged()
	}
	s.tellFollowers(func(file string) bool { return n.touches(file) && !cloudSynced(file, cloudRoots()) })
	for _, id := range s.shownNow() {
		h := s.panes[id]
		if h == nil {
			continue
		}
		switch f := h.pane.(type) {
		case *filePane:
			if f.read && n.touches(f.path) && !cloudSynced(f.path, cloudRoots()) {
				s.soon(&f.pace, f.load)
			}
		case *diffPane:
			if f.spec.Which != git.OfCommit && f.text != nil && (n.repo || len(n.inner) > 0 || n.ends(f.spec.Path)) {
				s.soon(&f.pace, f.load)
			}
		}
	}
	if n.files || n.repo || n.begun {
		s.gitSoon(n, n.repo || n.begun)
	}
	s.innerSoon(n)
	s.reposSoon(n)
}

// tellFollowers tells the FileFollowers whose file may have changed.
func (s *Workbench) tellFollowers(changed func(file string) bool) {
	for _, id := range slices.Sorted(maps.Keys(s.panes)) {
		h := s.panes[id]
		if h == nil {
			continue
		}
		p, ok := h.pane.(FileFollower)
		if !ok {
			continue
		}
		if f, ok := h.pane.(Filer); ok && f.File() != "" && changed(f.File()) {
			p.FileChanged()
		}
	}
}

// touches reports whether a path, or a folder it is in, is among those that
// changed.
func (n news) touches(path string) bool {
	for p := pathKey(path); ; p = filepath.Dir(p) {
		if n.paths[p] {
			return true
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}

// ends reports whether a path that ends like this has changed.
func (n news) ends(rel string) bool {
	end := string(filepath.Separator) + pathKey(filepath.FromSlash(rel))
	for p := range n.paths {
		if strings.HasSuffix(p, end) {
			return true
		}
	}
	return false
}

// gitSoon looks at the repository, once it was looked at at all. A program
// that goes on writing the same files, such as a log, has it looked at less
// and less often while that changes nothing.
func (s *Workbench) gitSoon(n news, full bool) {
	x := &s.watch
	if !s.git.read && !s.git.reading || s.git.none && !n.begun && !n.All {
		return
	}
	if !full && !slices.ContainsFunc(slices.Collect(maps.Keys(n.paths)), s.tells) {
		return
	}
	x.gitFull = x.gitFull || full
	x.git.hear(n.paths, full)
	s.soon(&x.git.pace, s.readGit)
}

// innerSoon looks at the repositories inside the project that something has
// changed in.
func (s *Workbench) innerSoon(n news) {
	if len(s.inner.list) == 0 {
		return
	}
	in := map[*innerRepo]map[string]bool{}
	for p := range n.paths {
		if x, rel := s.innerOf(p); x != nil && x.git.marks.under(rel) != markIgnored {
			if in[x] == nil {
				in[x] = map[string]bool{}
			}
			in[x][p] = true
		}
	}
	for k, x := range s.inner.list {
		if own := n.All || n.inner[k]; s.follows(x) && (own || in[x] != nil) {
			x.pace.hear(in[x], own)
			x.full = x.full || own
			s.soon(&x.pace.pace, func() {
				x.want = true
				s.readInner()
			})
		}
	}
}

// gitPace is the pace of looking at a repository.
type gitPace struct {
	pace
	same  int             // looks that found nothing new
	noise map[string]bool // what had been written before them
}

func (g *gitPace) stop() {
	g.pace.stop()
	g.same, g.noise = 0, nil
}

// hear notes that these files have changed, or with full more than files.
func (g *gitPace) hear(paths map[string]bool, full bool) {
	fresh := full
	for p := range paths {
		if !g.noise[p] && len(g.noise) < 4096 {
			if g.noise == nil {
				g.noise = map[string]bool{}
			}
			g.noise[p], fresh = true, true
		}
	}
	if fresh && g.same > 1 {
		g.same = 1
		g.hurry(gitRest)
	}
}

// looked sets the rest after a look that took d.
func (g *gitPace) looked(d time.Duration, news bool) {
	if g.same++; news {
		g.same, g.noise = 0, nil
	}
	g.rest(max(4*d, gitRest) << min(max(g.same-1, 0), 6))
}
