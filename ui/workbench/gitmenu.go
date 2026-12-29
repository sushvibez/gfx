package workbench

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui/git"
)

// The Git menu. Its first entries only read. The others change the
// repository, each in the same steps: a plan is read beside the window, a
// question says exactly what will be done, and after a yes that is done, or
// refused when the repository is no longer as the question had it. What would
// write over work that is in no commit is not offered: it is said what stands
// against it.

// GitMoment is a time that the folder can be compared with, such as when
// something began to work in it.
type GitMoment struct {
	Label string
	At    time.Time
}

// gitJob is a Git command that is going on. There is one at a time.
type gitJob struct {
	doing string             // "Sending main to origin"
	stop  context.CancelFunc // nil when it can't be broken off without harm
}

// gitTime is how long another computer is waited for.
const gitTime = 10 * time.Minute

func (s *Workbench) gitCommands() []Command {
	file := func() string { p, _ := s.gitFile(); return p }
	reads := func(more func() string) func() string {
		return func() string {
			if why := s.noGit(); why != "" || more == nil {
				return why
			}
			return more()
		}
	}
	changes := func(more func() string) func() string {
		return reads(func() string {
			if s.gitJob != nil {
				return "Git is at work"
			}
			if more == nil {
				return ""
			}
			return more()
		})
	}
	branch := func(more func(g *gitState) string) func() string {
		return changes(func() string {
			g := &s.git
			switch {
			case !g.read: // the command itself will find out
				return ""
			case g.branch == "detached":
				return "No branch is checked out"
			}
			return more(g)
		})
	}
	inCommit := func() string {
		p := file()
		if p == "" {
			_, why := s.gitFile()
			return why
		}
		if m, _ := s.markOf(p, false); m == markNew || m == markIgnored {
			return "It is in no commit yet"
		}
		return ""
	}
	show := func(tab gitTab, part string) func() {
		return func() {
			if p := s.openGit(); p != nil {
				if part != "" {
					p.part = part
				}
				p.show(tab)
			}
		}
	}
	var out []Command
	add := func(id, title, icon, keys string, why func() string, run func()) {
		out = append(out, Command{ID: "git." + id, Title: title, Icon: icon, Keys: keys, Enabled: func() bool { return why() == "" }, Why: why, Run: run})
	}
	add("changes", "Changes", "diff", "", reads(nil), show(tabChanges, ""))
	add("log", "Log", "git", "", reads(nil), show(tabLog, logList))
	add("history", "History of this file", "", "", reads(inCommit), func() { s.ShowHistory(file()) })
	add("last", "Compare this file with the last commit", "", "", reads(inCommit), func() { s.CompareLast(file()) })
	add("compare", "Compare with another branch", "", "", reads(nil), show(tabCompare, ""))
	add("branches", "All branches", "", "", reads(nil), show(tabLog, branches))
	add("worktrees", "Worktrees", "", "", reads(nil), show(tabWorktrees, ""))
	add("fetch", "Look for new commits", "refresh", "", changes(nil), s.gitFetch)
	add("commit", "Commit...", "check", "Ctrl+K", changes(func() string {
		if s.git.read && len(s.git.files) == 0 {
			return "There are no changes"
		}
		return ""
	}), s.gitCommit)
	add("push", "Push...", "up", "Ctrl+Shift+K", branch(func(g *gitState) string {
		switch {
		case g.tracked && g.behind > 0:
			return "Update first"
		case g.tracked && g.ahead == 0:
			return "Nothing to push"
		}
		return ""
	}), s.gitPush)
	add("pull", "Update...", "down", "Ctrl+T", branch(func(g *gitState) string {
		if g.upstream == "" {
			return "It follows no other branch"
		}
		return ""
	}), s.gitPull)
	add("newBranch", "New branch...", "plus", "", changes(nil), func() { s.gitNewBranch("", "") })
	add("switch", "Switch branch...", "", "", changes(nil), func() {
		s.pickBranch("Switch to a branch", func(r git.Ref, all git.Refs) bool {
			// A remote's whose own one here is in the list is left out.
			return r.Kind == git.Local || !slices.ContainsFunc(all.List, func(x git.Ref) bool { return x.Kind == git.Local && x.Upstream == r.Name })
		}, s.gitSwitch)
	})
	add("merge", "Merge a branch into this one...", "", "", branch(func(*gitState) string { return "" }), func() {
		s.pickBranch("Merge a branch into "+s.git.branch, func(git.Ref, git.Refs) bool { return true }, s.gitMerge)
	})
	add("delete", "Delete a branch...", "", "", changes(nil), func() {
		s.pickBranch("Delete a branch", func(r git.Ref, _ git.Refs) bool { return r.Kind == git.Local }, s.gitDelete)
	})
	add("undo", "Undo the changes in this file...", "", "", changes(func() string {
		if why := inCommit(); why != "" {
			return why
		}
		if m, _ := s.markOf(file(), false); s.git.marks != nil && m == markNone {
			return "It has no changes"
		}
		return ""
	}), func() { s.gitUndo(file()) })
	add("branch", "Branch menu", "git", "Ctrl+Alt+B", reads(nil), s.branchMenuKeys)
	return out
}

func (s *Workbench) gitMenu() []MenuItem {
	var out []MenuItem
	for _, id := range []string{"changes", "log", "history", "last", "compare", "branches", "worktrees", "", "pull", "commit", "push", "fetch", "",
		"newBranch", "switch", "merge", "delete", "", "undo"} {
		if id == "" {
			out = append(out, MenuItem{})
			continue
		}
		out = append(out, s.gitItem(id))
	}
	return out
}

// noGit says why there is nothing to be had from Git here, "" if there is or
// nobody has looked yet.
func (s *Workbench) noGit() string {
	switch g := &s.git; {
	case web || s.tools[GitID] == nil:
		return "Needs the desktop program"
	case s.project == "":
		return "Open a folder first"
	case g.none:
		return "Not in a Git repository"
	case g.programs != nil:
		return "Git is not used here"
	case g.err != "":
		return "Git can't read this folder"
	}
	return ""
}

// gitFile is the file that the menu is about: the one chosen in the file tree
// when that has the keyboard, else that of the tab in front; "" with why there
// is none.
func (s *Workbench) gitFile() (file, why string) {
	file = s.chosenFile()
	if file == "" {
		return "", "No file is open or chosen"
	}
	if _, ok := s.repoPath(file); !ok {
		return "", "It is not in this repository"
	}
	return file, ""
}

// repoPath is a file's path from the root of the project's repository.
func (s *Workbench) repoPath(file string) (string, bool) {
	if x, rel := s.innerOf(file); x != nil && rel != "" {
		return "", false // it is another repository's
	}
	rel, err := filepath.Rel(s.project, file)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return "", false
	}
	if rel = filepath.ToSlash(rel); s.git.prefix != "" {
		rel = s.git.prefix + "/" + rel
	}
	return rel, true
}

// CompareLast shows what is in a file and not in the last commit.
func (s *Workbench) CompareLast(file string) { s.CompareWith(file, "HEAD") }

// CompareWith shows what has changed in a file since a commit, which may be
// named as Git's commands take it. It reports false for a file that is not in
// the project's own repository.
func (s *Workbench) CompareWith(file, commit string) bool {
	rel, ok := s.repoPath(file)
	if ok {
		s.ShowDiff(git.Spec{Which: git.Since, Hash: commit, Path: rel})
	}
	return ok
}

// openGit shows the Git window.
func (s *Workbench) openGit() *gitPane {
	if s.tools[GitID] == nil {
		return nil
	}
	s.Open(GitID)
	p, _ := s.pane(GitID).pane.(*gitPane)
	s.Redraw()
	return p
}

// chosenFile is the file chosen in the file tree when that has the keyboard,
// else that of the tab in front, "" for none.
func (s *Workbench) chosenFile() string {
	if h := s.panes[FilesID]; h != nil && s.focus == FilesID {
		if f, ok := h.pane.(*files); ok {
			path, _ := f.Rows.Selected.(string)
			if n := f.node(path); path != "" && n != nil && !n.dir {
				return n.path
			}
		}
	}
	for _, id := range []string{s.focus, s.frontTab()} {
		if p := s.fileOf(id); p != "" {
			return p
		}
	}
	return ""
}

// ---- asking and doing ------------------------------------------------------------

// gitLine is a command of the menu for something else than the menu is about:
// grey when that is, for the same reasons.
func (s *Workbench) gitLine(id, label string, run func()) MenuItem {
	it := s.line("git."+id, label)
	it.Keys, it.Run = "", run
	return it
}

// askGitJob is a click on what Git is doing.
func (s *Workbench) askGitJob() {
	j := s.gitJob
	switch {
	case j == nil:
	case j.stop == nil:
		s.tell(j.doing, "This is not broken off, so that nothing is left half done. It ends by itself.")
	default:
		s.Ask(j.doing, "It goes on until it is done, or for ten minutes at most.", "Stop it", j.stop)
	}
}

// gitWork is something for Git to do beside the window. then, if there is one,
// goes on in the window.
type gitWork struct {
	title, doing string // doing is shown meanwhile
	stops        bool   // the user may end it
	changes      bool   // it changes the repository
	// failed takes the reason in place of a dialog that only says it.
	failed func(why string)
	do     func(ctx context.Context, repo git.Repo) (then func(), err error)
}

// gitRun does it. A repository that would start programs of its own is asked
// about first, and it is begun again after a yes.
func (s *Workbench) gitRun(w gitWork) {
	dir := s.project
	if s.gitJob != nil || dir == "" {
		return
	}
	ctx, stop := context.Background(), context.CancelFunc(func() {})
	job := &gitJob{doing: w.doing}
	if w.stops {
		ctx, stop = context.WithTimeout(ctx, gitTime)
		job.stop = stop
	}
	s.gitJob = job
	s.background(func() func() {
		s.allowGit(dir)
		then, err := w.do(ctx, git.Repo{Dir: dir})
		return func() {
			stop()
			if s.gitJob == job {
				s.gitJob = nil
			}
			if s.project != dir {
				return
			}
			if w.changes || !s.git.read {
				s.refreshGit()
			}
			own := new(git.ProgramsError)
			switch {
			case errors.Is(err, context.Canceled):
				s.Say(w.title + ": stopped.")
			case err != nil && (s.hidden || s.popup()): // the user does something else now
				s.Say(w.title + ": " + oneLine(gitTrouble(err), 200))
			case errors.As(err, &own):
				s.askChange(own.Programs, func() { s.gitRun(w) })
			case err != nil && w.failed != nil:
				w.failed(gitTrouble(err))
			case err != nil:
				s.tell(w.title, gitTrouble(err))
			case then != nil && !w.changes && (s.hidden || s.popup()):
				s.Say(w.title + " is ready. Choose it again to go on.")
			case then != nil:
				then()
			}
		}
	})
	s.Redraw()
}

// gitTrouble is an error in words, with what can be done.
func gitTrouble(err error) string {
	switch {
	case errors.Is(err, git.ErrMoved):
		return "Something has changed in the repository meanwhile, so nothing was done. Look at it again."
	case errors.Is(err, git.ErrBusy):
		return "Another Git command is at work in this repository, and nothing was done. Try again when it has finished.\n" +
			"If there is none, one was broken off and has left its lock file (index.lock) in the .git folder."
	case errors.Is(err, git.ErrWho):
		return "Git does not know your name and e-mail address yet, so nothing was committed. Set them once in a terminal:\n" +
			"git config --global user.name \"Your Name\"\ngit config --global user.email you@example.com"
	case errors.Is(err, git.ErrBehind):
		return "Others have sent commits that are not here, so nothing was sent. Update first."
	case errors.Is(err, git.ErrOld):
		return "To look at a merge beforehand needs Git 2.38 or later."
	case errors.Is(err, git.ErrNone):
		return "This folder is not in a Git repository."
	case errors.Is(err, context.DeadlineExceeded):
		return "There was no answer in ten minutes, and it was ended."
	case errors.Is(err, exec.ErrNotFound):
		return "Git is not installed, or is not on the PATH."
	}
	r := []rune(strings.TrimSpace(err.Error()))
	if len(r) == 0 {
		return "Git gave no reason."
	}
	return strings.ToUpper(string(r[:1])) + string(r[1:])
}

// askChange asks whether the programs may start that the repository names
// itself. The answer yes is kept for these programs in this folder.
func (s *Workbench) askChange(programs []git.Program, again func()) {
	dir := s.project
	s.AskCareful("May Git start programs of this folder?", "For this, Git starts programs that are set up in this folder itself:\n"+programList(programs)+
		"Many projects have such hooks, to check a commit for example. If the folder was copied or downloaded and you don't know them, don't let them run. "+
		"Without them this is not done.", "Let them run", func() {
		if err := s.cfg.keepGitAnswer(gitAnswer{dir, programs, true}); err != nil {
			s.Say("The answer could not be saved: " + err.Error())
		}
		git.Allow(dir, programs)
		again()
	})
}

// programList has a line for each program.
func programList(programs []git.Program) string {
	const most = 6
	text := ""
	for i, p := range programs {
		if i == most {
			return text + listed + "and " + strconv.Itoa(len(programs)-most) + " more.\n"
		}
		text += listed + oneLine(p.Setting, 80) + ": " + oneLine(p.Command, 200) + "\n"
	}
	return text
}

// some lists the first of many, each on a line of its own.
func some[T any](list []T, all int, line func(T) string) string {
	const most = 8
	var b strings.Builder
	for _, x := range list[:min(len(list), most)] {
		b.WriteString("\n" + listed + line(x))
	}
	if n := all - min(len(list), most); n > 0 {
		b.WriteString("\n" + listed + "and " + strconv.Itoa(n) + " more")
	}
	return b.String()
}

func someCommits(list []git.Commit, all int) string {
	return some(list, all, func(c git.Commit) string { return c.Hash[:min(8, len(c.Hash))] + "  " + oneLine(c.Subject, 90) })
}

func someLines(list []string) string {
	return some(list, len(list), func(p string) string { return oneLine(p, 120) })
}

func someFiles(list []git.Change) string {
	return some(list, len(list), func(f git.Change) string { return oneLine(f.Path, 120) })
}

// inUse is what the program says of others at work in the folder, as a line.
func (s *Workbench) inUse() string {
	if s.opts.GitInUse != nil {
		if t := s.opts.GitInUse(s); t != "" {
			return "\n" + t
		}
	}
	return ""
}

// whyNotNow is about what is under way in the folder, "" for nothing.
func whyNotNow(at git.At) string {
	if at.Doing == "" {
		return ""
	}
	return "A " + at.Doing + " was begun in this folder and is not finished. Finish it first, in a terminal or with an agent."
}

// troubleText says what stands against a change of the folder's files.
func troubleText(t git.Trouble) string {
	var out []string
	if len(t.Mine) > 0 {
		out = append(out, "It would change files that have changes in no commit. Commit them first:"+someLines(t.Mine))
	}
	if len(t.InWay) > 0 {
		out = append(out, "It would write over files that Git does not have. Move them away first:"+someLines(t.InWay))
	}
	if t.Staged {
		out = append(out, "Something is staged for a commit, and a merge needs that done first.")
	}
	return strings.Join(out, "\n") + "\n\nNothing has changed."
}

func here(at git.At) string {
	if at.Branch == "" {
		return "the commit " + at.Hash[:min(8, len(at.Hash))]
	}
	return at.Branch
}

func changesWord(n int) string {
	if n == 1 {
		return "changes"
	}
	return "change"
}

// ---- other computers ----------------------------------------------------------------

func (s *Workbench) gitFetch() {
	s.gitRun(gitWork{title: "Look for new commits", doing: "Asking for new commits", stops: true, changes: true, do: func(ctx context.Context, repo git.Repo) (func(), error) {
		list, err := repo.Remotes()
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, errors.New("this repository knows no other one to ask")
		}
		was, err := repo.Refs()
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			if err := repo.Fetch(ctx, r); err != nil {
				return nil, err
			}
		}
		now, err := repo.Refs()
		if err != nil {
			return nil, err
		}
		n := 0
		for _, r := range now.List {
			if r.Kind == git.Remote && !slices.ContainsFunc(was.List, func(x git.Ref) bool { return x.Kind == git.Remote && x.Name == r.Name && x.Hash == r.Hash }) {
				n++
			}
		}
		return func() {
			where := strings.Join(list, ", ")
			switch n {
			case 0:
				s.Say("Nothing new at " + where + ".")
			case 1:
				s.Say("1 branch has new commits at " + where + ". Nothing here has changed.")
			default:
				s.Say(strconv.Itoa(n) + " branches have new commits at " + where + ". Nothing here has changed.")
			}
		}, nil
	}})
}

func (s *Workbench) gitPush() {
	s.gitRun(gitWork{title: "Push", doing: "Looking what there is to push", do: func(_ context.Context, repo git.Repo) (func(), error) {
		p, err := repo.PlanPush()
		return func() { s.askPush(p) }, err
	}})
}

func (s *Workbench) askPush(p git.Push) {
	title := "Push " + p.Branch
	there := p.Remote + "/" + p.To
	switch {
	case p.Behind > 0:
		s.tell(title, there+" has "+count(p.Behind, "commit")+" that "+isAre(p.Behind)+" not here. Update first.")
		return
	case p.N == 0 && !p.New:
		s.tell(title, there+" has everything that is in "+p.Branch+".")
		return
	}
	where := p.Remote + " (" + oneLine(strings.Join(p.Address, ", "), 300) + ")"
	text := "Sends " + count(p.N, "commit") + " to the branch " + p.To + " of " + where + ":"
	if p.New {
		text = "Makes the branch " + p.To + " at " + where
		if p.N == 0 {
			text += ". All its commits are there already."
		} else {
			text += " and sends " + count(p.N, "commit") + ":"
		}
	}
	if p.N > 0 {
		text += someCommits(p.Commits, p.N)
	}
	text += "\n"
	if p.Follow {
		text += p.Branch + " follows it from then on. "
	}
	text += "Nothing is written over there. What is in no commit stays here."
	s.Ask(title, text, "Push", func() {
		s.gitRun(gitWork{title: title, doing: "Sending " + p.Branch + " to " + p.Remote, stops: true, changes: true, do: func(ctx context.Context, repo git.Repo) (func(), error) {
			return func() { s.Say(p.Branch + " is sent to " + there + ".") }, repo.Push(ctx, p)
		}})
	})
}

// gitPull asks the remote first, and then says what would come in.
func (s *Workbench) gitPull() {
	s.gitRun(gitWork{title: "Update", doing: "Asking for new commits", stops: true, do: func(ctx context.Context, repo git.Repo) (func(), error) {
		find := func(is func(git.Ref) bool) (git.Ref, error) {
			refs, err := repo.Refs()
			if i := slices.IndexFunc(refs.List, is); err == nil && i >= 0 {
				return refs.List[i], nil
			}
			return git.Ref{}, err
		}
		at, err := find(func(r git.Ref) bool { return r.Kind == git.Local && r.Head })
		if err != nil {
			return nil, err
		}
		if at.Upstream == "" {
			return nil, errors.New("the branch follows no other one, so there is nothing to update it from")
		}
		remotes, err := repo.Remotes()
		if err != nil {
			return nil, err
		}
		kind := git.Local
		for _, r := range remotes {
			if strings.HasPrefix(at.Upstream, r+"/") {
				kind = git.Remote
				if err := repo.Fetch(ctx, r); err != nil {
					return nil, err
				}
				break
			}
		}
		from, err := find(func(r git.Ref) bool { return r.Kind == kind && r.Name == at.Upstream })
		if err != nil {
			return nil, err
		}
		if from.Hash == "" {
			return nil, errors.New(at.Upstream + " is not there any more")
		}
		m, err := repo.PlanMerge(from)
		return func() { s.askMerge("Update from "+from.Name, "Take them", m) }, err
	}})
}

// ---- branches --------------------------------------------------------------------------

func (s *Workbench) gitMerge(ref git.Ref) {
	s.gitRun(gitWork{title: "Merge", doing: "Looking at the merge", do: func(_ context.Context, repo git.Repo) (func(), error) {
		m, err := repo.PlanMerge(ref)
		return func() { s.askMerge("Merge "+ref.Name, "Merge", m) }, err
	}})
}

func (s *Workbench) askMerge(title, yes string, m git.Merge) {
	to := here(m.At)
	why := whyNotNow(m.At)
	switch {
	case why != "":
	case m.N == 0:
		why = to + " has everything that is in " + m.From + "."
	case len(m.Conflicts) > 0:
		why = to + " and " + m.From + " have changed the same places in these files:" + someLines(m.Conflicts) +
			"\n\nSomebody has to decide what they become, so the merge was not begun, and nothing has changed. Ask an agent to merge " + m.From +
			", or do it in a terminal."
	case m.Trouble.Any():
		why = troubleText(m.Trouble)
	}
	if why != "" {
		s.tell(title, why)
		return
	}
	text := to + " gets " + count(m.N, "commit") + ", and " + count(len(m.Files), "file") + " in this folder " + changesWord(len(m.Files)) + ":\n" +
		someCommits(m.Commits, m.N) + "\n\n"
	if m.Forward {
		text += to + " has nothing of its own beside them, so it only moves forward."
	} else {
		text += "Both sides have commits of their own, so a commit joins them: \"" + m.Message() + "\". No file is in conflict."
	}
	text += " Other changes in the folder stay as they are, and nothing is sent anywhere." + s.inUse()
	s.Ask(title, text, yes, func() {
		s.gitRun(gitWork{title: title, doing: "Merging " + m.From, changes: true, do: func(_ context.Context, repo git.Repo) (func(), error) {
			return func() { s.Say(to + " has " + m.From + " now: " + count(m.N, "commit") + ".") }, repo.Merge(m)
		}})
	})
}

func (s *Workbench) gitSwitch(ref git.Ref) {
	if ref.Worktree != "" && ref.Kind == git.Local {
		dir := filepath.FromSlash(ref.Worktree)
		s.Ask("Switch to "+ref.Name, ref.Name+" is checked out in another folder, and Git has a branch in one folder only:\n"+dir, "Open that folder", func() { s.OpenProject(dir) })
		return
	}
	s.gitRun(gitWork{title: "Switch branch", doing: "Looking at " + ref.Name, do: func(_ context.Context, repo git.Repo) (func(), error) {
		p, err := repo.PlanSwitch(ref)
		return func() { s.askSwitch(p) }, err
	}})
}

func (s *Workbench) askSwitch(p git.Switch) {
	title := "Switch to " + p.To
	why := whyNotNow(p.At)
	switch {
	case why != "":
	case p.Loose > 0:
		why = "No branch is checked out, and " + count(p.Loose, "commit") + " made here " + isAre(p.Loose) + " in none: they would be hard to find again. Make a branch for them first."
	case p.Trouble.Any():
		why = troubleText(p.Trouble)
	}
	if why != "" {
		s.tell(title, why)
		return
	}
	text := "This folder goes from " + here(p.At) + " to " + p.To + ". "
	if n := len(p.Files); n == 0 {
		text += "No file changes."
	} else {
		text += count(n, "file") + " " + changesWord(n) + "."
	}
	if p.Make {
		text += "\n" + p.To + " is made here, and follows " + p.Follow + "."
	}
	if n := len(p.Mine); n > 0 {
		text += "\nChanges that are in no commit come along, in " + count(n, "file") + ":" + someFiles(p.Mine)
	}
	s.Ask(title, text+s.inUse(), "Switch", func() {
		s.gitRun(gitWork{title: title, doing: "Switching to " + p.To, changes: true, do: func(_ context.Context, repo git.Repo) (func(), error) {
			return func() { s.Say("This folder is on " + p.To + " now.") }, repo.Switch(p)
		}})
	})
}

// gitNewBranch asks for the name of a new branch: at a commit, which about
// names, or where the folder stands, which then goes over to it.
func (s *Workbench) gitNewBranch(hash, about string) {
	s.gitRun(gitWork{title: "New branch", doing: "Looking at the repository", do: func(_ context.Context, repo git.Repo) (func(), error) {
		if err := repo.MayChange(); err != nil {
			return nil, err
		}
		at, err := repo.At()
		return func() { s.askNewBranch(repo, at, hash, about) }, err
	}})
}

func (s *Workbench) askNewBranch(repo git.Repo, at git.At, hash, about string) {
	const title = "New branch"
	if at.Hash == "" {
		s.tell(title, "There is no commit yet that a branch could begin at.")
		return
	}
	if why := whyNotNow(at); why != "" && hash == "" {
		s.tell(title, why)
		return
	}
	text := "It begins where " + here(at) + " is now, and this folder goes over to it. No file changes, and what is in no commit stays as it is." + s.inUse()
	if hash != "" {
		text = "It begins at " + about + ". This folder stays on " + here(at) + "."
	}
	s.PromptValid(title, text, "", "Make it", repo.BadName, func(name string) {
		s.gitRun(gitWork{title: title, doing: "Making " + name, changes: true, do: func(_ context.Context, repo git.Repo) (func(), error) {
			return func() {
				if hash == "" {
					s.Say("This folder is on " + name + " now.")
				} else {
					s.Say(name + " is made.")
				}
			}, repo.NewBranch(name, hash)
		}})
	})
}

func (s *Workbench) gitDelete(ref git.Ref) {
	if ref.Worktree != "" {
		s.tell("Delete "+ref.Name, "It is checked out in a folder, and stays as long as that is so:\n"+filepath.FromSlash(ref.Worktree))
		return
	}
	s.gitRun(gitWork{title: "Delete a branch", doing: "Looking at " + ref.Name, do: func(_ context.Context, repo git.Repo) (func(), error) {
		d, err := repo.PlanDelete(ref)
		return func() { s.askDeleteBranch(ref, d) }, err
	}})
}

func (s *Workbench) askDeleteBranch(ref git.Ref, d git.Removal) {
	title := "Delete the branch " + d.Branch + "?"
	if d.NAlone > 0 {
		s.AskCareful(title, d.Branch+" has "+count(d.NAlone, "commit")+" that no other branch or tag has:"+someCommits(d.Alone, d.NAlone)+
			"\n\nTo keep what is in it, merge the branch first. To delete that too, go on: you are asked once more.", "Go on...", func() { s.askLose(d) })
		return
	}
	text := d.Base + " has all its commits, so none is lost."
	if d.N > 0 {
		text = d.Base + " does not have " + count(d.N, "commit") + " of it, but other branches or tags do, so none is lost."
	}
	text += " Only the name goes from this repository"
	if ref.Upstream != "" && !ref.Gone {
		text += ", and " + ref.Upstream + " stays"
	}
	s.AskCareful(title, text+".", "Delete", func() {
		s.gitRun(gitWork{title: "Delete " + d.Branch, doing: "Deleting " + d.Branch, changes: true, do: func(_ context.Context, repo git.Repo) (func(), error) {
			return func() { s.Say("The branch " + d.Branch + " is deleted.") }, repo.Delete(d, false)
		}})
	})
}

// askLose is the second question about a branch whose commits are nowhere
// else.
func (s *Workbench) askLose(d git.Removal) {
	them, are := count(d.NAlone, "commit"), "are"
	if d.NAlone == 1 {
		are = "is"
	}
	s.AskCareful("Delete "+d.Branch+" and "+them+"?", them+" of "+d.Branch+" "+are+" nowhere else in this repository, and will be gone, the newest first:"+
		someCommits(d.Alone, d.NAlone)+"\n\nUntil Git clears such commits away there is a way back, which you are told next.", "Delete "+them, func() {
		back := "git branch " + d.Branch + " " + d.Hash
		s.gitRun(gitWork{title: "Delete " + d.Branch, doing: "Deleting " + d.Branch, changes: true, do: func(_ context.Context, repo git.Repo) (func(), error) {
			where := ""
			if s.opts.Log != nil {
				if err := s.opts.Log("deleting the branch " + d.Branch + " with " + them + " in " + repo.Dir + "; to have it back: " + back); err != nil {
					return nil, fmt.Errorf("the branch stays, for the way back to it could not be written down: %w", err)
				}
				where = "\nIt is in the log of " + s.opts.Name + " too."
			}
			return func() {
				if s.hidden || s.popup() { // the user does something else now
					s.Say("The branch " + d.Branch + " is deleted. This brings it back: " + back)
					return
				}
				s.Choose("The branch "+d.Branch+" is deleted", "Its last commit was\n"+listed+d.Hash+"\nUntil Git clears that away, this brings the branch back:\n"+listed+back+where,
					Choice{Label: "Close", Run: func() {}}, Choice{Label: "Copy the command", Run: func() { copyText(back) }})
				s.dialog.single = true
			}, repo.Delete(d, true)
		}})
	})
}

// copyText puts a text on the clipboard. Tests have their own.
var copyText = app.SetClipboardText

// pickBranch lets the user choose a branch that is not checked out here.
func (s *Workbench) pickBranch(hint string, fits func(git.Ref, git.Refs) bool, run func(git.Ref)) {
	s.gitRun(gitWork{title: hint, doing: "Reading the branches", do: func(_ context.Context, repo git.Repo) (func(), error) {
		refs, err := repo.Refs()
		return func() {
			var items []paletteItem
			for _, r := range refs.List {
				if r.Kind == git.Tag || r.Head || !fits(r, refs) {
					continue
				}
				it := paletteItem{title: r.Name, icon: "git", run: func() { run(r) }}
				switch {
				case r.Worktree != "":
					it.detail = "in " + filepath.Base(filepath.FromSlash(r.Worktree))
				case r.Kind == git.Remote:
					it.detail = "at a remote"
				}
				items = append(items, it)
			}
			if len(items) == 0 {
				s.tell(hint, "There is no other branch.")
				return
			}
			s.pickOne(hint, items)
		}, err
	}})
}

// ---- undo ------------------------------------------------------------------------------

// gitUndo puts a file's text as the last commit has it into its tab. Nothing
// is written: the user saves it, or takes it back with Undo.
func (s *Workbench) gitUndo(file string) {
	title := "Undo the changes in " + filepath.Base(file)
	rel, ok := s.repoPath(file)
	if !ok {
		return
	}
	if s.textless(file) || s.openers[strings.ToLower(filepath.Ext(file))] != nil || s.tools[FileID] == nil || !hasText(file) {
		s.tell(title, "This is only for text, which can be put into the editor.")
		return
	}
	s.gitRun(gitWork{title: title, doing: "Reading the last commit", do: func(_ context.Context, repo git.Repo) (func(), error) {
		b, err := repo.Committed(rel)
		text, _ := textbuf.Decode(b)
		return func() {
			s.Ask(title+"?", "Its text in the editor becomes that of the last commit. The file itself changes only when you save it, and until its tab is closed Ctrl+Z brings your changes back.",
				"Undo them", func() {
					if f := s.openDocument(file); f != nil {
						f.whenRead(func() { f.replaceAll(text) })
					}
				})
		}, err
	}})
}

// whenRead calls do once the file's text is there, or can't be had.
func (f *filePane) whenRead(do func()) {
	if f.read && !f.reading {
		do()
		return
	}
	f.after = do
}

// wasRead goes on with what waited for the file.
func (f *filePane) wasRead() {
	if do := f.after; do != nil && f.read && !f.reading {
		f.after = nil
		do()
	}
}

// replaceAll makes the document's text another one, in one step for Undo. The
// line ends stay as they are in the file.
func (f *filePane) replaceAll(text string) {
	if !f.editable() {
		why := f.locked
		if why == "" {
			why = "It can't be edited here."
		}
		f.s.tell(f.Title(), why)
		return
	}
	old := f.doc.String()
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if endsOf(f.doc) == "CRLF" {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	// Only the lines that differ, so that the view keeps its place.
	from, end := 0, 0
	for from < min(len(old), len(text)) && old[from] == text[from] {
		from++
	}
	from = strings.LastIndexByte(old[:from], '\n') + 1
	for end < min(len(old), len(text))-from && old[len(old)-1-end] == text[len(text)-1-end] {
		end++
	}
	if i := strings.IndexByte(old[len(old)-end:], '\n'); i >= 0 {
		end -= i + 1
	} else {
		end = 0
	}
	if !f.doc.Buffer().Edit(textbuf.Other, nil, nil, textbuf.Edit{From: from, To: len(old) - end, Text: text[from : len(text)-end]}) {
		f.s.Say("It is as in the last commit.")
	}
	f.s.Redraw()
}
