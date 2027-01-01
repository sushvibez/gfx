package workbench

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

// The branch in the title bar opens a menu: what is done most with a branch,
// and the ones used last. Its entries are the Git menu's own commands.

// lastBranches is how many of them the menu has.
const lastBranches = 5

// gitBranches is what the menu shows of the branches. It is read while the
// menu is open.
type gitBranches struct {
	dir     string // of the repository
	read    bool
	reading bool
	last    []git.Ref
	err     string
}

// branchName is what is checked out: a branch, or a commit by the start of its
// hash; "" when that is not known.
func (s *Workbench) branchName() string {
	_, g := s.gitHere()
	return shownBranch(g)
}

// branchText is what the title bar says of the branch, with the repository's
// name when there are several, and the same in words; "" without any.
func (s *Workbench) branchText() (label, tip string) {
	dir, g := s.gitHere()
	name, many := shownBranch(g), s.manyRepos()
	repo, of := "", ""
	if dir != "" && s.namesRepo(dir) {
		repo = s.repoName(dir)
		of = " of " + repo
	}
	switch {
	case s.project == "":
		return "", ""
	case dir == "":
		return strconv.Itoa(len(s.repoDirs())) + " repositories", "Choose the repository to work with"
	case name == "" && many: // it is being read, or is not to be
		return repo, "Repository " + repo
	case name == "":
		return "", ""
	case g.branch == "detached":
		tip = "Commit " + name + of + ", in no branch"
	default:
		tip = "Branch " + name + of
	}
	if many {
		return s.elide(repo, 120) + ": " + name, tip
	}
	return name, tip
}

// pillText is the most room that the label takes.
const pillText = 260

// branchPill is the button in the title bar, nil without a branch to show,
// and the width of its text.
func (s *Workbench) branchPill(pill func(tip string, open func(x, y float32), els ...ui.Element) *ui.DivEl) (ui.Element, float32) {
	if s.tools[GitID] == nil {
		return nil, 0
	}
	label, tip := s.branchText()
	if label == "" {
		return nil, 0
	}
	most := float32(200)
	if s.manyRepos() {
		most = pillText
	}
	label = s.elide(label, most)
	s.gitPill = pill(tip, s.openBranchMenu, Icon("git", 16, s.colors.Muted), s.text(label, s.colors.Text), Icon("down", 16, s.colors.Muted))
	return s.tip(s.gitPill, tip), s.textWidth(label)
}

func (s *Workbench) openBranchMenu(x, y float32) {
	dir, _ := s.gitHere()
	if s.branches.dir != dir {
		s.branches = gitBranches{dir: dir}
	}
	s.usedRepo(dir)
	if s.manyRepos() {
		s.readBranchesOfAll()
	}
	s.OpenMenu(x, y, s.branchMenu())
	s.menu.again = s.branchMenu
	s.readBranches()
}

// branchMenuKeys opens it from the keyboard, with its first entry chosen.
func (s *Workbench) branchMenuKeys() {
	var x float32 = 10
	if s.gitPill != nil && s.w >= branchWide {
		x = s.gitPill.Rect().X
	}
	s.openBranchMenu(x, titleH-2)
	s.menu.step(1)
}

// branchWide is the least width of a window that shows the branch above.
const branchWide = 860

func (s *Workbench) branchMenu() []MenuItem {
	var out []MenuItem
	if s.manyRepos() {
		out = s.repoItems()
		if dir, _ := s.gitHere(); dir == "" {
			return out
		}
		out = append(out, MenuItem{})
	}
	out = append(out, s.gitItem("pull"), s.gitItem("commit"), s.gitItem("push"), MenuItem{}, s.gitItem("newBranch"), s.gitItem("switch"), s.gitItem("fetch"), MenuItem{})
	b := &s.branches
	switch {
	case b.err != "":
		out = append(out, MenuItem{Label: "The branches can't be read", Disabled: true, Why: b.err})
	case !b.read:
		out = append(out, MenuItem{Label: "Reading the branches"})
	case len(b.last) > 0:
		out = append(out, MenuItem{Label: "Used last"})
	}
	busy, dir := s.gitJob != nil, b.dir
	for _, r := range b.last {
		it := MenuItem{Label: r.Name, Icon: "git", Disabled: busy, Run: func() { s.gitSwitch(dir, r) }}
		if busy {
			it.Why = "Git is at work"
		}
		if r.Worktree != "" {
			it.Detail = "in " + filepath.Base(filepath.FromSlash(r.Worktree))
		}
		out = append(out, it)
	}
	return append(out, s.gitItem("branches"))
}

// gitItem is one of the Git commands as a line of a menu, with how much there
// is to do where that is known without asking.
func (s *Workbench) gitItem(id string) MenuItem {
	it := s.commandItem("git." + id)
	_, g := s.gitHere()
	run := it.Run
	it.Run = func() { s.stayHere(); run() }
	if it.Disabled || !g.read {
		return it
	}
	switch {
	case id == "pull" && g.tracked && g.behind > 0:
		it.Detail = count(g.behind, "commit")
	case id == "push" && g.tracked && g.ahead > 0:
		it.Detail = count(g.ahead, "commit")
	case id == "commit" && len(g.files) > 0:
		it.Detail = count(len(g.files), "change")
	}
	return it
}

// readBranches reads which branches were used last, from what Git has written
// down here: nobody else is asked, and no program of the folder runs.
func (s *Workbench) readBranches() {
	b := &s.branches
	if b.reading || s.noGit() != "" {
		return
	}
	if g := s.stateOf(b.dir); synced(b.dir) && (g == nil || !g.read) {
		b.read = true // the Git window asks first
		return
	}
	b.reading = true
	dir := b.dir
	s.background(func() func() {
		s.allowGit(dir)
		repo := git.Repo{Dir: dir}
		last, err := repo.LastBranches(lastBranches)
		return func() {
			if s.branches.dir != dir {
				return
			}
			s.branches = gitBranches{dir: dir, read: true, last: last}
			if err != nil {
				s.branches.err, _, _ = strings.Cut(err.Error(), "\n")
			}
			s.branchMenuAgain()
			s.Redraw()
		}
	})
}

// branchMenuAgain renews the menu when something was read for it. The lines
// above the branches stay as they are, so what the keys are on does, too.
func (s *Workbench) branchMenuAgain() {
	if m := s.menu; m != nil && m.again != nil && s.bar == nil {
		m.items = m.again()
		m.hl = min(m.hl, len(m.items)-1)
	}
}
