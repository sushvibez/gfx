package workbench

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/core/folder"
)

// A project can hold several repositories: its own and those in folders of
// it, or only such. The title bar, the Git menu and the Git window work with
// one of them at a time: that of the file in front; without one, that of what
// is chosen in the file tree; else the one that was used last. A new file in
// front or a new choice in the tree says anew which it is, and the user can
// choose another one meanwhile. What is asked and done names the repository,
// and stays with it.

// gitChoice says which one it is.
type gitChoice struct {
	dir    string // its folder; "" for none, of several
	firm   bool   // the user, a file or the tree has said so, not only the order below
	user   bool   // it was the user
	file   string // what was in front then,
	chosen string // and chosen in the tree
	again  bool   // the repositories are others now
	last   string // that of the last time
}

const (
	gitPlaces = "git-repositories.json"
	// mostPlaces is how many projects are remembered.
	mostPlaces = 200
)

// gitPlace is the repository that was used last in a project, as the path of
// its folder from there.
type gitPlace struct {
	Folder string `json:"folder"`
	Used   string `json:"used"`
}

func (c config) gitPlace(project string) string {
	var list []gitPlace
	if c.read(gitPlaces, &list) != nil {
		return ""
	}
	for _, p := range list {
		if rel := filepath.FromSlash(p.Used); SamePath(p.Folder, project) && filepath.IsLocal(rel) {
			return filepath.Join(project, rel)
		}
	}
	return ""
}

func (c config) keepGitPlace(project, dir string) error {
	rel, err := filepath.Rel(project, dir)
	if err != nil {
		return err
	}
	var list []gitPlace
	if err := c.read(gitPlaces, &list); err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(p gitPlace) bool { return SamePath(p.Folder, project) })
	list = append(list, gitPlace{project, filepath.ToSlash(rel)})
	return c.write(gitPlaces, list[max(len(list)-mostPlaces, 0):])
}

// moveGitPlaces has them follow a folder that was renamed.
func (c config) moveGitPlaces(from, to string) error {
	var list []gitPlace
	if err := c.read(gitPlaces, &list); err != nil {
		return err
	}
	news := false
	var out []gitPlace
	for _, p := range list {
		if now, ok := Moved(p.Folder, from, to); ok {
			p.Folder, news = now, true
			out = slices.DeleteFunc(out, func(x gitPlace) bool { return SamePath(x.Folder, now) })
		} else if slices.ContainsFunc(out, func(x gitPlace) bool { return SamePath(x.Folder, p.Folder) }) {
			continue // of a folder that is gone
		}
		out = append(out, p)
	}
	if !news {
		return nil
	}
	return c.write(gitPlaces, out)
}

// ---- which one --------------------------------------------------------------------

// gitHere is the repository that Git works with now, and what is known of it.
// dir is "" while there are several and none has been chosen. Without any it
// is the project's folder.
func (s *Workbench) gitHere() (dir string, g *gitState) {
	s.chooseRepo()
	if g = s.stateOf(s.here.dir); g == nil {
		g = &gitState{}
	}
	return s.here.dir, g
}

// stateOf is what is known of the repository in a folder, nil when there is
// none.
func (s *Workbench) stateOf(dir string) *gitState {
	if dir == "" {
		return nil
	}
	if x := s.inner.list[pathKey(dir)]; x != nil {
		return &x.git
	}
	if SamePath(dir, s.project) {
		return &s.git
	}
	return nil
}

// ownRepo reports whether the project's folder is in a repository itself, as
// far as is known.
func (s *Workbench) ownRepo() bool { return !s.git.none }

func (s *Workbench) hasRepo(dir string) bool {
	return dir != "" && (s.inner.list[pathKey(dir)] != nil || s.ownRepo() && SamePath(dir, s.project))
}

// repoDirs are the folders of all of them, the project's own first.
func (s *Workbench) repoDirs() (out []string) {
	for _, k := range slices.Sorted(maps.Keys(s.inner.list)) {
		out = append(out, s.inner.list[k].root)
	}
	if s.ownRepo() {
		out = append([]string{s.project}, out...)
	}
	return out
}

func (s *Workbench) manyRepos() bool {
	n := len(s.inner.list)
	return n > 1 || n == 1 && s.ownRepo()
}

// repoDir is the folder of the repository that a path is in, "" for none.
func (s *Workbench) repoDir(path string) string {
	if x, _ := s.innerOf(path); x != nil {
		return x.root
	}
	if s.ownRepo() && within(s.project, path) {
		return s.project
	}
	return ""
}

// repoPlace is a path in the project from the root of its repository, "" for
// the root itself, and the folder that Git is asked in.
func (s *Workbench) repoPlace(file string) (dir, rel string, ok bool) {
	if dir = s.repoDir(file); dir == "" {
		return "", "", false
	}
	rel, err := filepath.Rel(dir, file)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", false
	}
	if rel = filepath.ToSlash(rel); rel == "." {
		rel = ""
	}
	if g := s.stateOf(dir); g != nil && g.prefix != "" {
		rel = strings.TrimSuffix(g.prefix+"/"+rel, "/")
	}
	return dir, rel, true
}

// inTreeChosen is the path that is chosen in the file tree, "" for none.
func (s *Workbench) inTreeChosen() string {
	h := s.panes[FilesID]
	if h == nil {
		return ""
	}
	f, ok := h.pane.(*files)
	if !ok {
		return ""
	}
	path, _ := f.Rows.Selected.(string)
	if path == "" || strings.Contains(path, "\x00") {
		return ""
	}
	return path
}

// chooseRepo brings the choice up to date.
func (s *Workbench) chooseRepo() {
	c := &s.here
	if len(s.inner.list) == 0 {
		if c.dir != s.project {
			c.dir, c.firm, c.user = s.project, false, false
		}
		return
	}
	there := s.hasRepo(c.dir)
	if there && s.popup() {
		return // what is open is about this one
	}
	file, chosen := s.fileOf(s.frontTab()), s.inTreeChosen()
	if there && file == c.file && chosen == c.chosen && !c.again {
		return
	}
	if !there {
		c.firm, c.user = false, false
	}
	dir := ""
	switch {
	case file != "":
		if file != c.file || !c.user {
			dir = s.repoDir(file)
		}
	case chosen != "" && (chosen != c.chosen || !c.firm):
		dir = s.repoDir(chosen)
	}
	c.file, c.chosen, c.again = file, chosen, false
	switch {
	case dir != "":
		s.setRepo(dir, true, false)
	case c.firm:
	case s.hasRepo(c.last):
		s.setRepo(c.last, false, false)
	case s.ownRepo():
		s.setRepo(s.project, false, false)
	case len(s.inner.list) == 1:
		s.setRepo(s.repoDirs()[0], false, false)
	default:
		s.setRepo("", false, false)
	}
}

func (s *Workbench) setRepo(dir string, firm, user bool) {
	c := &s.here
	news := !SamePath(cmp.Or(dir, "?"), cmp.Or(c.dir, "?"))
	c.dir, c.firm, c.user = dir, firm, user
	if firm {
		s.usedRepo(dir)
	}
	if !news {
		return
	}
	if x := s.inner.list[pathKey(dir)]; x != nil {
		switch {
		case !x.git.read:
			x.want, x.full = true, true
			s.readInner()
		case x.git.programs != nil:
			s.askGit(x.root, x.git.programs, false)
		}
	}
	s.Redraw()
}

// usedRepo remembers the one that was used last, also for the next start.
func (s *Workbench) usedRepo(dir string) {
	c := &s.here
	if dir == "" || c.last != "" && SamePath(dir, c.last) || c.last == "" && SamePath(dir, s.project) {
		return // the project's own is what is taken without
	}
	c.last = dir
	_ = s.cfg.keepGitPlace(s.project, dir) // the next start guesses then
}

// useRepo is the user's own choice.
func (s *Workbench) useRepo(dir string) {
	if !s.hasRepo(dir) {
		return
	}
	s.stayHere()
	s.setRepo(dir, true, true)
}

// stayHere leaves out what has come to the front while a menu was open: its
// entries are about the repository that it was opened for.
func (s *Workbench) stayHere() {
	c := &s.here
	if s.hasRepo(c.dir) {
		c.file, c.chosen, c.again = s.fileOf(s.frontTab()), s.inTreeChosen(), false
	}
}

// ---- its name ------------------------------------------------------------------------

// repoName is the name of a repository's folder; with another one of that
// name, its path in the project.
func (s *Workbench) repoName(dir string) string {
	name := filepath.Base(dir)
	for _, d := range s.repoDirs() {
		if d != dir && strings.EqualFold(filepath.Base(d), name) {
			if rel, err := filepath.Rel(s.project, dir); err == nil && rel != "." {
				return filepath.ToSlash(rel)
			}
		}
	}
	return name
}

// namesRepo reports whether what is said of a repository has to name it: not
// where it is the project's and the only one.
func (s *Workbench) namesRepo(dir string) bool { return s.manyRepos() || !SamePath(dir, s.project) }

// inRepoName is " in gearbox" for the end of a title, "" where there is no
// doubt which one it is.
func (s *Workbench) inRepoName(dir string) string {
	if !s.namesRepo(dir) {
		return ""
	}
	return " in " + s.repoName(dir)
}

// thisFolder is what a question calls the folder of a repository.
func (s *Workbench) thisFolder(dir string) string {
	if !s.namesRepo(dir) {
		return "this folder"
	}
	return "the folder " + s.repoName(dir)
}

func capital(t string) string { return strings.ToUpper(t[:1]) + t[1:] }

// repoItems are the repositories to choose from, as lines of a menu.
func (s *Workbench) repoItems() []MenuItem {
	const most = 8
	here, _ := s.gitHere()
	all := s.repoDirs()
	out := []MenuItem{{Label: "Repository"}}
	if len(all) > most {
		if here != "" {
			out = append(out, MenuItem{Label: s.repoName(here), Icon: "projects", Checked: true, Run: func() {}})
		}
		return append(out, MenuItem{Label: "Choose from " + strconv.Itoa(len(all)) + "...", Run: s.pickRepo})
	}
	for _, d := range all {
		out = append(out, MenuItem{Label: s.repoName(d), Detail: shownBranch(s.stateOf(d)), Icon: "projects", Checked: d == here, Run: func() { s.useRepo(d) }})
	}
	return out
}

func (s *Workbench) pickRepo() {
	s.readBranchesOfAll()
	var items []paletteItem
	for _, d := range s.repoDirs() {
		detail := shownBranch(s.stateOf(d))
		if rel, err := filepath.Rel(s.project, d); err == nil && rel != "." && filepath.ToSlash(rel) != s.repoName(d) {
			detail = strings.TrimSpace(detail + "   " + filepath.ToSlash(rel))
		}
		items = append(items, paletteItem{title: s.repoName(d), detail: detail, icon: "projects", run: func() { s.useRepo(d) }})
	}
	s.pickOne("Choose the repository to work with", items)
}

// readBranchesOfAll looks at those that nothing has asked for yet, so that a
// list can say what they are on.
func (s *Workbench) readBranchesOfAll() {
	for _, x := range s.inner.list {
		x.want = x.want || !x.git.read
	}
	s.readInner()
}

// shownBranch is what is checked out: a branch, or a commit by the start of
// its hash; "" when that is not known.
func shownBranch(g *gitState) string {
	if g.branch == "detached" && len(g.head) >= 7 {
		return g.head[:7]
	}
	return g.branch
}

// ---- finding them ----------------------------------------------------------------------

// findRepos looks for the repositories in the project's folders, also those
// that the tree has not shown. Their state is read when something shows it.
func (s *Workbench) findRepos() {
	r := &s.inner
	if web || s.hidden || s.project == "" || s.tools[GitID] == nil || cloudSynced(s.project, cloudRoots()) {
		return
	}
	r.looked = true
	if r.stop != nil {
		r.refind = true
		return
	}
	s.soon(&r.pace, func() {
		if r.stop != nil || s.hidden {
			return
		}
		ctx, stop := context.WithTimeout(context.Background(), findTime)
		r.stop = stop
		project := s.project
		var known []string
		for _, x := range r.list {
			known = append(known, x.root)
		}
		s.background(func() func() {
			began := time.Now()
			list, _, err := folder.Repos(ctx, project, folder.RepoLimits{Found: maxInner, Skip: synced}, repoAt)
			found := map[string][]string{}
			for _, d := range list {
				found[d] = gitDirs(d)
			}
			known = slices.DeleteFunc(known, repoAt)
			took := time.Since(began)
			return func() {
				if errors.Is(ctx.Err(), context.Canceled) {
					return // for another project, or none
				}
				stop()
				r.stop = nil
				r.pace.rest(max(10*took, gitRest))
				if err == nil || len(found) > 0 {
					s.addRepos(found, known, false)
				}
				if r.refind {
					r.refind = false
					s.findRepos()
				}
			}
		})
	})
}

// synced reports whether a folder is kept in a cloud drive. One can lie in a
// project that is not.
func synced(dir string) bool { return cloudSynced(dir, cloudRoots()) }

// findTime is how long a search may take.
const findTime = 30 * time.Second

// stopFinding ends the search.
func (r *innerRepos) stopFinding() {
	if r.stop != nil {
		r.stop()
	}
	rest := r.pace.next // also for a project that goes and comes often
	r.pace.stop()
	r.pace.next = rest
	r.near.stop()
	r.stop, r.refind, r.looked, r.came, r.nearby = nil, false, false, nil, false
}

// reposSoon looks for them again when a change may have brought one, or taken
// one away.
func (s *Workbench) reposSoon(n news) {
	r := &s.inner
	if !r.looked {
		return
	}
	if n.All || n.begun {
		s.findRepos()
		return
	}
	names := map[string]bool{}
	for _, d := range n.Names {
		names[pathKey(d)] = true
	}
	for _, p := range n.Paths {
		if k := pathKey(p); n.paths[k] && names[filepath.Dir(k)] {
			if r.came == nil {
				r.came = map[string]bool{}
			}
			r.came[p] = true
		}
	}
	if len(r.came) > 0 {
		s.lookNear()
	}
}

// lookNear looks whether what has come or gone was a folder with a repository
// in it, and then for all of them.
func (s *Workbench) lookNear() {
	r := &s.inner
	s.soon(&r.near, func() {
		if r.nearby || len(r.came) == 0 {
			return
		}
		came, project := r.came, s.project
		r.came = nil
		const most = 200
		if len(came) > most {
			s.findRepos()
			return
		}
		r.nearby = true
		known := map[string]bool{}
		for _, x := range r.list {
			known[x.root] = true
		}
		s.background(func() func() {
			began := time.Now()
			news := false
			for d := range known {
				news = news || !repoAt(d)
			}
			for p := range came {
				if news || synced(p) {
					continue
				}
				if st, err := os.Lstat(p); err != nil || !st.IsDir() {
					continue
				}
				in, _, _ := folder.Repos(context.Background(), p, folder.RepoLimits{Folders: 2000, Skip: synced}, repoAt)
				if repoAt(p) {
					in = append(in, p)
				}
				news = slices.ContainsFunc(in, func(d string) bool { return !known[d] })
			}
			took := time.Since(began)
			return func() {
				if s.project != project {
					return
				}
				r.nearby = false
				r.near.rest(max(10*took, gitRest))
				if news {
					s.findRepos()
				}
				if len(r.came) > 0 {
					s.lookNear()
				}
			}
		})
	})
}
