package workbench

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

// The file tree and the tabs say what Git says of a file. One look at a
// repository (git.go) gives the marks of all its files; no file is asked for
// by itself. Repositories inside the project, submodules among them, have a
// look of their own as soon as the tree shows their folder, or the Git menu
// works with them (gitrepo.go).

// mark is what Git says of a file or folder; the greater counts for a folder
// with several in it.
type mark uint8

const (
	markNone mark = iota
	markIgnored
	markNew
	markChanged
	markConflict
)

// markSay is how a mark is written and explained.
var markSay = [...]struct{ letter, word, means string }{
	markIgnored:  {"i", "ignored", "Git is told to leave it out."},
	markNew:      {"N", "new", "It is in no commit yet."},
	markChanged:  {"M", "changed", "It differs from the last commit, or has another name."},
	markConflict: {"C", "in conflict", "A merge left two versions to choose from."},
}

func (m mark) color(c ui.RGBA, of *Workbench) ui.RGBA {
	switch m {
	case markIgnored:
		return of.colors.Muted
	case markNew:
		return of.colors.New
	case markChanged:
		return of.colors.Changed
	case markConflict:
		return of.colors.Conflict
	}
	return c
}

func (f gitFile) mark() mark {
	switch {
	case f.index == 'U':
		return markConflict
	case f.index == '?', f.index == 'A', f.worktree == 'A':
		return markNew
	}
	return markChanged
}

// marks are those of one repository. Paths are from its root, as pathKey
// writes them, with slashes.
type marks struct {
	at    map[string]mark // of files, and of folders that Git takes as one
	whole map[string]mark // of folders with all that is in them
	in    map[string]mark // of folders: the greatest of what is in them
}

func newMarks(files []gitFile, ignored []string) *marks {
	m := &marks{at: make(map[string]mark, len(files)+len(ignored)), whole: map[string]mark{}, in: map[string]mark{}}
	above := func(p string, x mark) {
		for p != "" {
			if p = path.Dir(p); p == "." {
				p = ""
			}
			if m.in[p] >= x {
				return // and so have those above
			}
			m.in[p] = x
		}
	}
	put := func(name string, x mark) string {
		p := pathKey(strings.TrimSuffix(name, "/"))
		m.at[p] = max(m.at[p], x)
		if strings.HasSuffix(name, "/") {
			m.whole[p] = x
		}
		return p
	}
	for _, f := range files {
		x := f.mark()
		above(put(f.path, x), x)
		if f.index == 'R' || f.worktree == 'R' {
			above(pathKey(f.from), x)
		}
	}
	for _, name := range ignored {
		put(name, markIgnored)
	}
	return m
}

// of is the mark of a path itself, and for a folder that of what is in it.
func (m *marks) of(p string) (own, in mark) {
	if m == nil {
		return
	}
	in = m.in[p]
	if own = m.at[p]; own == markNone {
		own = m.under(p)
	}
	return own, in
}

// under is the mark of the nearest folder above that Git takes as a whole.
func (m *marks) under(p string) mark {
	for m != nil && len(m.whole) > 0 && p != "" {
		if p = path.Dir(p); p == "." {
			p = ""
		}
		if x, ok := m.whole[p]; ok {
			return x
		}
	}
	return markNone
}

// ---- where repositories are ------------------------------------------------

// repoAt reports whether a folder is the root of a repository, of a worktree
// or of a submodule: whether git, asked there, would speak of that folder and
// not of one above.
func repoAt(dir string) bool {
	at := filepath.Join(dir, ".git")
	st, err := os.Lstat(at)
	if err != nil {
		return false
	}
	if !st.IsDir() {
		return gitDirs(dir) != nil
	}
	_, err = os.Lstat(filepath.Join(at, "HEAD"))
	return err == nil && isDir(filepath.Join(at, "objects")) && isDir(filepath.Join(at, "refs"))
}

// placeInRepo is the path of a folder from the root of the repository that it
// is in, "" for the root itself.
func placeInRepo(dir string) (string, bool) {
	for up := dir; ; up = filepath.Dir(up) {
		if repoAt(up) {
			rel, err := filepath.Rel(up, dir)
			if rel == "." {
				rel = ""
			}
			return filepath.ToSlash(rel), err == nil
		}
		if filepath.Dir(up) == up {
			break
		}
	}
	// It is reached through a link: git knows the way behind that.
	out, err := git.Repo{Dir: dir}.Run("", "rev-parse", "--show-prefix")
	return strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "/"), err == nil
}

// ---- repositories inside the project ------------------------------------------

const (
	// maxInner is how many of them are looked at.
	maxInner = 64
	// maxProbe is how many folders of one folder are looked into for a .git.
	maxProbe = 2000
)

// innerRepo is a repository in a folder of the project.
type innerRepo struct {
	root  string
	dirs  []string // where Git keeps its files
	git   gitState
	shown bool // the tree has listed its folder
	want  bool // it is to be looked at
	full  bool // and its branches, if the Git window is about it
	asked bool // by the user, who may have files fetched for it
	pace  gitPace
}

// innerRepos are those that the tree or the search has come by, by pathKey.
type innerRepos struct {
	list map[string]*innerRepo
	busy bool // one is being looked at: never two at a time

	// The search for them.
	looked bool   // it was begun once
	stop   func() // ends the one that is going on
	refind bool   // asked for meanwhile
	pace   pace
	came   map[string]bool // paths that have come or gone, still to be looked at
	nearby bool            // some are being looked at
	near   pace
}

// dropInner forgets them, for another project. unwatch has stopped them.
func (s *Workbench) dropInner() {
	s.inner.stopFinding()
	s.inner = innerRepos{}
	s.marksNew++
	s.watch.mu.Lock()
	s.watch.inner = nil
	s.watch.mu.Unlock()
}

// foundRepos says which folders in dir, which the tree has listed, are
// repositories.
func (s *Workbench) foundRepos(dir string, found map[string][]string) {
	var gone []string
	for _, x := range s.inner.list {
		if _, ok := found[x.root]; !ok && pathKey(filepath.Dir(x.root)) == pathKey(dir) {
			gone = append(gone, x.root)
		}
	}
	s.addRepos(found, gone, true)
}

// addRepos adds some and takes others away. Those that the tree shows are
// looked at.
func (s *Workbench) addRepos(found map[string][]string, gone []string, shown bool) {
	r, news := &s.inner, false
	drop := func(k string) {
		r.list[k].pace.stop()
		delete(r.list, k)
		s.marksNew++
		news = true
	}
	for _, root := range gone {
		if k := pathKey(root); r.list[k] != nil {
			drop(k)
		}
	}
	look := false
	for _, root := range slices.Sorted(maps.Keys(found)) {
		k := pathKey(root)
		x := r.list[k]
		if x == nil {
			if len(r.list) >= maxInner && shown { // the tree goes before the search
				for o, y := range r.list {
					if !y.shown && y.root != s.here.dir {
						drop(o)
						break
					}
				}
			}
			if len(r.list) >= maxInner {
				continue
			}
			if r.list == nil {
				r.list = map[string]*innerRepo{}
			}
			x = &innerRepo{root: root, dirs: found[root]}
			r.list[k] = x
			news = true
		}
		if shown && !x.shown {
			x.shown, x.want, look = true, true, true
		}
	}
	if look && !news {
		s.readInner()
	}
	if !news {
		return
	}
	s.here.again = true
	s.Redraw()
	var dirs []innerDir
	for k, x := range r.list {
		for _, d := range x.dirs {
			dirs = append(dirs, innerDir{d, k})
		}
	}
	s.watch.mu.Lock()
	s.watch.inner = dirs
	s.watch.mu.Unlock()
	if s.watch.w != nil {
		s.setWatch(false)
	}
	s.readInner()
}

// follows reports whether the state of one of them is kept up to date.
func (s *Workbench) follows(x *innerRepo) bool { return x.shown || x.root == s.here.dir }

// innerAll has all of them looked at that something shows.
func (s *Workbench) innerAll() {
	for _, x := range s.inner.list {
		if s.follows(x) {
			x.want, x.full = true, true
		}
	}
	s.readInner()
}

// refreshRepo looks at a repository again, and at its branches.
func (s *Workbench) refreshRepo(dir string) {
	if x := s.inner.list[pathKey(dir)]; x != nil {
		x.want, x.full, x.asked = true, true, true
		s.readInner()
		return
	}
	s.refreshGit()
}

// refreshHere does so with the one that Git works with now.
func (s *Workbench) refreshHere() {
	dir, _ := s.gitHere()
	s.refreshRepo(dir)
}

// readInner looks at the next repository that wants it.
func (s *Workbench) readInner() {
	r := &s.inner
	if r.busy || s.hidden || web {
		return
	}
	next := ""
	for k, x := range r.list {
		if x.want && (next == "" || k < next) && (x.asked || !synced(x.root)) {
			next = k
		}
	}
	x := r.list[next]
	if x == nil {
		return
	}
	project, full := s.project, x.full
	r.busy, x.want, x.full, x.asked, x.git.reading = true, false, false, false, true
	s.background(func() func() {
		began := time.Now()
		s.allowGit(x.root) // what was said about it, also when it was opened by itself
		var out []byte
		err := errGone(x.root)
		if err == nil {
			out, _, err = askStatus(x.root, true)
		}
		took := time.Since(began)
		var found gitState
		if err == nil {
			found = parseStatus(out)
			found.marks = newMarks(found.files, found.ignored)
		}
		g := stateAfter(found, err)
		return func() {
			if s.project != project {
				return
			}
			r.busy = false
			was := x.git
			x.git = g
			marked := !g.marks.equal(was.marks)
			news := marked || !slices.Equal(was.files, g.files) || was.stands() != g.stands()
			if marked {
				s.marksNew++
			}
			if news || !was.read {
				s.Redraw()
			}
			x.pace.looked(took, news)
			if x.root == s.here.dir {
				if g.programs != nil {
					s.askGit(x.root, g.programs, false)
				}
				s.gitLooked(x.root, news, full, err == nil)
			}
			if news || !was.read {
				s.branchMenuAgain()
			}
			s.readInner()
		}
	})
}

// errGone says so when a folder is no repository any more: Git would take the
// one above it.
func errGone(dir string) error {
	if repoAt(dir) {
		return nil
	}
	return errors.New("there is no repository in " + filepath.Base(dir) + " any more")
}

func (m *marks) equal(o *marks) bool {
	if m == nil || o == nil {
		return m == o
	}
	return maps.Equal(m.at, o.at) && maps.Equal(m.whole, o.whole) && maps.Equal(m.in, o.in)
}

// innerOf is the innermost of them that a path is in, and the path from
// there.
func (s *Workbench) innerOf(path string) (x *innerRepo, rel string) {
	if len(s.inner.list) == 0 {
		return nil, ""
	}
	key := pathKey(path)
	for up := key; len(up) >= len(s.project); up = filepath.Dir(up) {
		if x := s.inner.list[up]; x != nil {
			return x, filepath.ToSlash(strings.TrimPrefix(key[len(up):], string(filepath.Separator)))
		}
		if filepath.Dir(up) == up {
			break
		}
	}
	return nil, ""
}

// ---- what shows ---------------------------------------------------------------

// inRepo is a path in the project from the root of its repository.
func (s *Workbench) inRepo(p string) (string, bool) {
	rel, err := filepath.Rel(s.project, p)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	if rel = path.Join(s.git.prefix, filepath.ToSlash(rel)); rel == "." {
		rel = ""
	}
	return pathKey(rel), true
}

// markOf is what a file or folder of the project is marked with. in says
// that it is a folder's mark for what is in it, and not its own.
func (s *Workbench) markOf(path string, dir bool) (m mark, in bool) {
	var own, below mark
	x, rel := s.innerOf(path)
	if x != nil && rel != "" {
		own, below = x.git.marks.of(rel)
	} else {
		if at, ok := s.inRepo(path); ok {
			own, below = s.git.marks.of(at)
		}
		if x != nil {
			_, below = x.git.marks.of("")
		}
	}
	if !dir {
		return own, false
	}
	for _, o := range s.inner.list { // Git does not speak of these with the rest
		if o != x && within(path, o.root) && o.git.marks != nil {
			if at, ok := s.inRepo(o.root); ok {
				if m, _ := s.git.marks.of(at); m == markIgnored {
					continue
				}
			}
			below = max(below, o.git.marks.in[""])
		}
	}
	if below > own {
		return below, true
	}
	return own, false
}

// wantsMarks reports whether something on screen has marks.
func (s *Workbench) wantsMarks() bool {
	for _, id := range s.shownNow() {
		if id == FilesID {
			return true // also while it is being made
		}
		if h := s.panes[id]; h != nil && h.pane != nil {
			if _, ok := h.pane.(Filer); ok {
				return true
			}
		}
	}
	return false
}

// tells reports whether a change of a path can change what Git says of the
// project: not deep in something that is ignored, nor in a repository inside
// that is no part of this one.
func (s *Workbench) tells(p string) bool {
	if s.git.marks == nil {
		return true
	}
	if at, ok := s.inRepo(p); ok && s.git.marks.under(at) == markIgnored {
		return false
	}
	if x, rel := s.innerOf(p); x != nil && rel != "" {
		at, ok := s.inRepo(x.root)
		return !ok || s.git.marks.whole[at] == markNone
	}
	return true
}

// tabMark is the mark of a tab's file.
func (s *Workbench) tabMark(id string) mark {
	if h := s.panes[id]; h != nil && h.pane != nil {
		if f, ok := h.pane.(Filer); ok && f.File() != "" {
			m, _ := s.markOf(f.File(), false)
			return m
		}
	}
	return markNone
}

// openLegend explains the marks.
func (s *Workbench) openLegend() {
	s.Ask("Git marks", "", "Close", func() {})
	s.dialog.view = func(w float32) ui.Element {
		c := s.colors
		box := ui.Div().Col().Gap(2)
		line := func(sign ui.Element, name string, col ui.RGBA, means string) {
			box.Children(ui.Div().Row().H(26).Gap(10).ItemsCenter().Children(
				ui.Div().W(16).Row().JustifyCenter().Children(sign),
				ui.Div().W(90).Row().Children(s.text(name, col)), s.text(means, c.Muted)))
		}
		for m := markNew; m <= markConflict; m++ {
			x := markSay[m]
			line(s.text(x.letter, m.color(c.Text, s)), x.word, m.color(c.Text, s), x.means)
		}
		x := markSay[markIgnored]
		line(s.text(x.letter, c.Muted), x.word, c.Muted, x.means)
		line(markDot(c.Changed), "folder", c.Text, "Something in it has the mark of that colour.")
		return box
	}
}

func markDot(c ui.RGBA) ui.Element { return ui.Div().Size(7, 7).Rounded(3.5).Bg(c) }

// slowIgnored is how long a look may take before what is ignored is asked
// for only when the window comes to the front, or the branch changes.
const slowIgnored = 3 * time.Second

// askStatus asks for the status, with what is ignored if that is wanted and
// can be had; with says whether it was.
func askStatus(dir string, ignored bool) (out []byte, with bool, err error) {
	out, err = runGit(dir, ignored)
	if own := new(git.ProgramsError); err != nil && ignored && !errors.As(err, &own) && !errors.Is(err, git.ErrNone) && !errors.Is(err, exec.ErrNotFound) {
		out, err = runGit(dir, false) // the list may have been too long
		return out, false, err
	}
	return out, ignored, err
}
