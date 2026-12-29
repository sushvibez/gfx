package workbench

import (
	"path/filepath"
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
	project string
	read    bool
	reading bool
	last    []git.Ref
	err     string
}

// branchName is what is checked out: a branch, or a commit by the start of its
// hash; "" when that is not known.
func (s *Workbench) branchName() string {
	g := &s.git
	if g.branch == "detached" && len(g.head) >= 7 {
		return g.head[:7]
	}
	return g.branch
}

// branchPill is the button in the title bar, nil without a branch to show.
func (s *Workbench) branchPill(pill func(tip string, open func(x, y float32), els ...ui.Element) *ui.DivEl) ui.Element {
	name := s.branchName()
	if name == "" || s.tools[GitID] == nil {
		return nil
	}
	tip := "Branch " + name
	if s.git.branch == "detached" {
		tip = "Commit " + name + ", in no branch"
	}
	s.gitPill = pill(tip, s.openBranchMenu, Icon("git", 16, s.colors.Muted), s.text(s.elide(name, 200), s.colors.Text), Icon("down", 16, s.colors.Muted))
	return s.tip(s.gitPill, tip)
}

func (s *Workbench) openBranchMenu(x, y float32) {
	if s.branches.project != s.project {
		s.branches = gitBranches{project: s.project}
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
	out := []MenuItem{s.gitItem("pull"), s.gitItem("commit"), s.gitItem("push"), {}, s.gitItem("newBranch"), s.gitItem("switch"), s.gitItem("fetch"), {}}
	b := &s.branches
	switch {
	case b.err != "":
		out = append(out, MenuItem{Label: "The branches can't be read", Disabled: true, Why: b.err})
	case !b.read:
		out = append(out, MenuItem{Label: "Reading the branches"})
	case len(b.last) > 0:
		out = append(out, MenuItem{Label: "Used last"})
	}
	busy := s.gitJob != nil
	for _, r := range b.last {
		it := MenuItem{Label: r.Name, Icon: "git", Disabled: busy, Run: func() { s.gitSwitch(r) }}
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
	it, g := s.commandItem("git."+id), &s.git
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
	b.reading = true
	dir := s.project
	s.background(func() func() {
		repo := git.Repo{Dir: dir}
		last, err := repo.LastBranches(lastBranches)
		return func() {
			if s.branches.project != dir {
				return
			}
			s.branches = gitBranches{project: dir, read: true, last: last}
			if err != nil {
				s.branches.err, _, _ = strings.Cut(err.Error(), "\n")
			}
			// The lines above the branches stay as they are, so what the keys
			// are on does, too.
			if m := s.menu; m != nil && m.again != nil && s.bar == nil {
				m.items = m.again()
				m.hl = min(m.hl, len(m.items)-1)
			}
			s.Redraw()
		}
	})
}
