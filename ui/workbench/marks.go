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
// look of their own as soon as the tree shows their folder.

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
	for len(m.whole) > 0 && p != "" {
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
	marks *marks
	head  string // as in gitState, and so are files
	files []gitFile
	want  bool // it is to be looked at
	pace  gitPace
}

// innerRepos are those that the tree has come by, by pathKey.
type innerRepos struct {
	list map[string]*innerRepo
	busy bool // one is being looked at: never two at a time
}

// dropInner forgets them, for another project. unwatch has stopped them.
func (s *Workbench) dropInner() {
	s.inner = innerRepos{}
	s.marksNew++
	s.watch.mu.Lock()
	s.watch.inner = nil
	s.watch.mu.Unlock()
}

// foundRepos says which folders in dir are repositories.
func (s *Workbench) foundRepos(dir string, found map[string][]string) {
	r, news := &s.inner, false
	for k, x := range r.list {
		if _, ok := found[x.root]; !ok && pathKey(filepath.Dir(x.root)) == pathKey(dir) {
			x.pace.stop()
			delete(r.list, k)
			s.marksNew++
			news = true
		}
	}
	for _, root := range slices.Sorted(maps.Keys(found)) {
		if k := pathKey(root); r.list[k] == nil && len(r.list) < maxInner {
			if r.list == nil {
				r.list = map[string]*innerRepo{}
			}
			r.list[k] = &innerRepo{root: root, dirs: found[root], want: true}
			news = true
		}
	}
	if !news {
		return
	}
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

// innerAll has all of them looked at.
func (s *Workbench) innerAll() {
	for _, x := range s.inner.list {
		x.want = true
	}
	s.readInner()
}

// readInner looks at the next repository that wants it.
func (s *Workbench) readInner() {
	r := &s.inner
	if r.busy || s.hidden || web || cloudSynced(s.project, cloudRoots()) {
		return
	}
	next := ""
	for k, x := range r.list {
		if x.want && (next == "" || k < next) {
			next = k
		}
	}
	x := r.list[next]
	if x == nil {
		return
	}
	project := s.project
	r.busy, x.want = true, false
	s.background(func() func() {
		began := time.Now()
		s.allowGit(x.root) // what was said when it was opened by itself
		out, _, err := askStatus(x.root, true)
		took := time.Since(began)
		var m *marks
		var g gitState
		if err == nil {
			g = parseStatus(out)
			m = newMarks(g.files, g.ignored)
		}
		return func() {
			if s.project != project {
				return
			}
			r.busy = false
			news := !m.equal(x.marks)
			if news || x.head != g.head {
				s.Redraw()
			}
			if x.marks, x.head, x.files = m, g.head, g.files; news {
				s.marksNew++
			}
			x.pace.looked(took, news)
			s.readInner()
		}
	})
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
		own, below = x.marks.of(rel)
	} else {
		if at, ok := s.inRepo(path); ok {
			own, below = s.git.marks.of(at)
		}
		if x != nil {
			_, below = x.marks.of("")
		}
	}
	if !dir {
		return own, false
	}
	for _, o := range s.inner.list { // Git does not speak of these with the rest
		if o != x && within(path, o.root) && o.marks != nil {
			if at, ok := s.inRepo(o.root); ok {
				if m, _ := s.git.marks.of(at); m == markIgnored {
					continue
				}
			}
			below = max(below, o.marks.in[""])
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
