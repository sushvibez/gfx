package workbench

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// gitState is what the workbench knows about the open folder's repository. It
// is read when the Git window is first shown and when the user asks.
type gitState struct {
	branch        string
	upstream      string
	ahead, behind int
	files         []gitFile
	read, reading bool
	none          bool   // not in a repository
	err           string // what git said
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
		case strings.HasPrefix(f, "# branch.upstream "):
			g.upstream = strings.TrimPrefix(f, "# branch.upstream ")
		case strings.HasPrefix(f, "# branch.ab "):
			if p := strings.Fields(f); len(p) == 4 {
				g.ahead, _ = strconv.Atoi(strings.TrimPrefix(p[2], "+"))
				g.behind, _ = strconv.Atoi(strings.TrimPrefix(p[3], "-"))
			}
		case strings.HasPrefix(f, "? "):
			g.files = append(g.files, gitFile{path: f[2:], index: '?', worktree: '?'})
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
// nothing, not even a refreshed index.
var runGit = func(dir string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false",
		"status", "--porcelain=v2", "--branch", "-z")
	cmd.Dir = dir
	hideWindow(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil && stderr.Len() > 0 {
		err = errors.New(strings.TrimSpace(stderr.String()))
	}
	return out, err
}

// refreshGit reads the status in the background.
func (s *Workbench) refreshGit() {
	if s.project == "" || s.git.reading {
		return
	}
	dir := s.project
	s.git.reading = true
	s.background(func() func() {
		out, err := runGit(dir)
		return func() {
			if s.project != dir {
				return
			}
			g := gitState{}
			switch {
			case errors.Is(err, exec.ErrNotFound):
				g.err = "Git is not installed, or is not on the PATH."
			case err != nil && strings.Contains(err.Error(), "not a git repository"):
				g.none = true
			case err != nil:
				g.err = err.Error()
			default:
				g = parseStatus(out)
			}
			g.read = true
			s.git = g
		}
	})
	s.Redraw()
}

type gitPane struct{ ListPane }

// GitTool shows the branch and the changed files of the open folder. It
// only reads. The branch also shows in the title bar and the status bar.
func GitTool() Tool {
	t := Tool{ID: GitID, Title: "Git", Icon: "git", Slot: dock.Bottom, New: newGit}
	if web {
		t.New, t.Notice = nil, "Git needs the desktop program."
	}
	return t
}

func newGit(c Context) (Pane, error) {
	p := &gitPane{NewListPane(c, 24)}
	p.Rows.Build = p.list
	if !cloudSynced(c.Project, cloudRoots()) { // git reads the files it compares
		c.Shell.refreshGit()
	}
	return p, nil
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

func (p *gitPane) list() []Row {
	c, g := p.Shell.colors, p.Shell.git
	head := Row{Key: "branch", Icon: "git", Label: g.branch}
	switch {
	case g.upstream == "":
		head.Detail = "no upstream"
	case g.ahead == 0 && g.behind == 0:
		head.Detail = "up to date with " + g.upstream
	default:
		head.Detail = strconv.Itoa(g.ahead) + " ahead, " + strconv.Itoa(g.behind) + " behind " + g.upstream
	}
	out := []Row{head}
	color := func(b byte) ui.RGBA {
		switch b {
		case 'A', 'C':
			return c.Green
		case 'D':
			return c.Muted
		case 'U', '?':
			return c.Red
		}
		return c.Blue
	}
	section := func(title string, state func(gitFile) byte) {
		var rows []Row
		for _, f := range g.files {
			b := state(f)
			if b == 0 || b == '.' {
				continue
			}
			name := strings.TrimSuffix(f.path, "/") // an untracked folder ends in one
			detail := path.Dir(name)
			if detail == "." {
				detail = ""
			}
			detail = strings.TrimSpace(gitWord(b) + "  " + detail)
			if f.from != "" && b == 'R' {
				detail += " (was " + f.from + ")"
			}
			ic := "file"
			if name != f.path {
				ic = "files"
			}
			rows = append(rows, Row{Key: [2]string{title, f.path}, Icon: ic, Label: path.Base(name), LabelColor: color(b), Detail: detail})
		}
		if len(rows) > 0 {
			out = append(append(out, Row{Heading: true, Label: title + "  " + strconv.Itoa(len(rows))}), rows...)
		}
	}
	only := func(b, want byte) byte {
		if b == want {
			return b
		}
		return 0
	}
	change := func(b byte) byte {
		if b == '?' || b == 'U' {
			return 0
		}
		return b
	}
	section("Conflicts", func(f gitFile) byte { return only(f.index, 'U') })
	section("Staged", func(f gitFile) byte { return change(f.index) })
	section("Changed", func(f gitFile) byte { return change(f.worktree) })
	section("Untracked", func(f gitFile) byte { return only(f.index, '?') })
	if len(g.files) == 0 {
		out = append(out, Row{Heading: true, Label: "No changes"})
	}
	return out
}

func (p *gitPane) Actions() []Action {
	if p.Shell.project == "" {
		return nil
	}
	return []Action{{"refresh", "Refresh", p.Shell.refreshGit}}
}

func (p *gitPane) View() ui.Element {
	s, g := p.Shell, p.Shell.git
	switch {
	case s.project == "":
		return s.offerFolder("No folder is open.", "Open a folder to see its changes.")
	case !g.read && g.reading:
		return s.Empty("Reading the status...", "", "", nil)
	case !g.read:
		return s.Empty("This folder is synced to a cloud drive.", "Reading its status can download files.", "Read status", s.refreshGit)
	case g.none:
		return s.Empty("This folder is not in a Git repository.", "", "", nil)
	case g.err != "":
		return s.Empty("Git could not read the status.", g.err, "Try again", s.refreshGit)
	}
	return p.Rows.View(true)
}
