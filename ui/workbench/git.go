package workbench

import (
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/git"
)

// gitState is what the workbench knows about a repository: the open folder's,
// or one inside it (innerRepo). The first is read when the file tree, a file
// or the Git window is first shown, when the user asks, and from then on after
// notices (watch.go) and in Refresh.
type gitState struct {
	branch        string // "detached" for none
	head          string // the hash of the commit that is checked out
	upstream      string
	ahead, behind int
	tracked       bool // ahead and behind are known: the upstream is there
	files         []gitFile
	read, reading bool
	again         bool   // asked for while reading
	none          bool   // not in a repository
	err           string // what git said

	// programs are those of the repository's own settings because of which
	// Git is not asked anything (gitask.go).
	programs []git.Program

	ignored []string
	slow    bool   // finding what is ignored takes long
	prefix  string // the project's path in its repository
	marks   *marks // nil when Git had no answer
}

// stands is where a repository stands, but for its files.
func (g *gitState) stands() [6]string {
	return [6]string{g.branch, g.head, g.upstream, strconv.Itoa(g.ahead), strconv.Itoa(g.behind), g.err}
}

// stateAfter is a look's result: what was found, or why nothing was.
func stateAfter(found gitState, err error) (g gitState) {
	own := new(git.ProgramsError)
	switch {
	case errors.As(err, &own):
		g.programs, g.err = own.Programs, err.Error()
	case errors.Is(err, exec.ErrNotFound):
		g.err = "Git is not installed, or is not on the PATH."
	case errors.Is(err, git.ErrNone):
		g.none = true
	case err != nil:
		g.err = err.Error()
	default:
		g = found
	}
	g.read = true
	return g
}

// gitFile is a changed file: its states in the index and in the folder, as
// git's status letters ('.' for unchanged, '?' for untracked).
type gitFile struct {
	path, from      string
	index, worktree byte
}

// parseStatus reads `git status --porcelain=v2 --branch -z`.
func parseStatus(out []byte) gitState {
	var g gitState
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch {
		case strings.HasPrefix(f, "# branch.head "):
			g.branch = strings.TrimPrefix(f, "# branch.head ")
			if g.branch == "(detached)" {
				g.branch = "detached"
			}
		case strings.HasPrefix(f, "# branch.oid "):
			g.head = strings.TrimPrefix(f, "# branch.oid ")
		case strings.HasPrefix(f, "# branch.upstream "):
			g.upstream = strings.TrimPrefix(f, "# branch.upstream ")
		case strings.HasPrefix(f, "# branch.ab "):
			if p := strings.Fields(f); len(p) == 4 {
				g.tracked = true
				g.ahead, _ = strconv.Atoi(strings.TrimPrefix(p[2], "+"))
				g.behind, _ = strconv.Atoi(strings.TrimPrefix(p[3], "-"))
			}
		case strings.HasPrefix(f, "? "):
			g.files = append(g.files, gitFile{path: f[2:], index: '?', worktree: '?'})
		case strings.HasPrefix(f, "! "):
			g.ignored = append(g.ignored, f[2:])
		case len(f) > 4 && (f[0] == '1' || f[0] == '2' || f[0] == 'u') && f[1] == ' ':
			// The path is what is left after a fixed number of fields.
			n := map[byte]int{'1': 9, '2': 10, 'u': 11}[f[0]]
			p := strings.SplitN(f, " ", n)
			if len(p) < n {
				continue
			}
			x := gitFile{path: p[n-1], index: f[2], worktree: f[3]}
			if f[0] == '2' && i+1 < len(fields) {
				i++
				x.from = fields[i]
			}
			if f[0] == 'u' {
				x.index, x.worktree = 'U', 'U'
			}
			g.files = append(g.files, x)
		}
	}
	return g
}

// runGit asks git for the folder's status. It takes no locks and writes
// nothing, not even a refreshed index. A folder with nothing but new or
// ignored files is one entry, whatever the user's settings say. What changed
// inside a submodule is left out: git would go by the submodule's settings to
// find out, and the tree looks at it by itself.
var runGit = func(dir string, ignored bool) ([]byte, error) {
	args := []string{"status", "--porcelain=v2", "--branch", "-z", "--untracked-files=normal", "--ignore-submodules=dirty"}
	if ignored {
		args = append(args, "--ignored=traditional")
	}
	return git.Repo{Dir: dir}.Run("", args...)
}

// refreshGit reads the status in the background, once at a time, and then
// has the Git window look at the branches again.
func (s *Workbench) refreshGit() {
	s.watch.gitFull = true
	s.readGit()
}

// readGit is refreshGit, but leaves the branches out unless gitFull asks for
// them: a file that was written changes the status only.
func (s *Workbench) readGit() {
	if s.project == "" {
		return
	}
	if s.git.reading {
		s.git.again = true
		return
	}
	dir := s.project
	s.git.reading = true
	full := s.watch.gitFull
	s.watch.gitFull = false
	old := s.git
	s.background(func() func() {
		began := time.Now()
		s.allowGit(dir)
		out, all, err := askStatus(dir, full || !old.slow)
		took := time.Since(began)
		var found gitState
		if err == nil {
			found = parseStatus(out)
			if found.slow = !all || took > slowIgnored; !all {
				found.ignored = old.ignored
			}
			var ok bool
			if found.prefix, ok = placeInRepo(dir); ok {
				found.marks = newMarks(found.files, found.ignored)
			}
		}
		return func() {
			if s.project != dir {
				return
			}
			again := s.git.again
			g := stateAfter(found, err)
			if g.programs != nil {
				s.askGit(dir, g.programs, false)
			}
			was := s.git
			s.git = g
			if was.none != g.none {
				s.here.again = true
			}
			marked := was.prefix != g.prefix || (was.marks == nil) != (g.marks == nil) ||
				!slices.Equal(was.files, g.files) || !slices.Equal(was.ignored, g.ignored)
			if marked {
				s.marksNew++
			}
			s.watch.git.looked(took, marked || was.stands() != g.stands())
			if again {
				s.watch.gitFull = s.watch.gitFull || full
				s.readGit()
				return
			}
			s.gitLooked(dir, marked, full, err == nil)
		}
	})
	s.Redraw()
}

// gitLooked has the Git window follow a look at the repository in dir, if it
// is about that one.
func (s *Workbench) gitLooked(dir string, news, full, ok bool) {
	h := s.panes[GitID]
	if h == nil {
		return
	}
	p, is := h.pane.(*gitPane)
	if !is || p.repo.Dir != dir {
		return
	}
	if ok && full {
		p.refresh()
	}
	if (news || full) && p.tab == tabCompare {
		p.cmp.read(p)
	}
}

// GitTool shows the log with its graph, the branches, commits and what they
// changed, the changed files of the open folder, what sets the folder apart
// from another branch, and the worktrees. What changes the repository is in the
// Git menu, after a question. The branch also shows in the title bar and the
// status bar. DiffTool shows the differences that it opens.
func GitTool() Tool {
	t := Tool{ID: GitID, Title: "Git", Icon: "git", Slot: dock.Bottom, Share: 0.45, New: newGit}
	if web {
		t.New, t.Notice = nil, "Git needs the desktop program."
	}
	return t
}

// gitWord describes a status letter.
func gitWord(b byte) string {
	switch b {
	case 'M':
		return "modified"
	case 'T':
		return "type changed"
	case 'A':
		return "added"
	case 'D':
		return "deleted"
	case 'R':
		return "renamed"
	case 'C':
		return "copied"
	case 'U':
		return "conflict"
	}
	return ""
}
