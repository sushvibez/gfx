//go:build linux || windows

package workbench

import (
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/git"
)

// repository makes one with a merge, a worktree and changes in the folder.
func repository(t *testing.T) (dir string, run func(args ...string) string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir = filepath.Join(t.TempDir(), "shapes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	day := 0
	run = func(args ...string) string {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		at := "2020-01-02T03:04:" + strconv.Itoa(10+day) + "Z"
		if args[0] == "commit" || args[0] == "merge" {
			day++
		}
		c.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+at, "GIT_COMMITTER_DATE="+at, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=Some One", "GIT_AUTHOR_EMAIL=one@example.com", "GIT_COMMITTER_NAME=Some One", "GIT_COMMITTER_EMAIL=one@example.com")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	write(t, dir, map[string]string{"go.mod": "module shapes\n", "src/round/circle.go": "package round\n\nfunc Area(r float64) float64 {\n\treturn 3 * r * r\n}\n"})
	run("add", ".")
	run("commit", "-qm", "Add the circle")
	run("checkout", "-qb", "square")
	write(t, dir, map[string]string{"src/square.go": "package src\n"})
	run("add", ".")
	run("commit", "-qm", "Add the square")
	run("checkout", "-q", "main")
	write(t, dir, map[string]string{"src/round/circle.go": "package round\n\nimport \"math\"\n\nfunc Area(r float64) float64 {\n\treturn math.Pi * r * r\n}\n"})
	run("commit", "-qam", "Measure the circle\n\nThree was not enough.")
	run("merge", "-q", "--no-ff", "-m", "Merge the square", "square")
	run("tag", "v1.0")
	run("worktree", "add", "-q", filepath.Join(filepath.Dir(dir), "shapes-square"), "square")
	write(t, dir, map[string]string{"go.mod": "module shapes\n\ngo 1.27\n", "notes.txt": "x\n"})
	return dir, run
}

func (w *window) gitPane() *gitPane {
	w.t.Helper()
	w.s.Open(GitID)
	w.frame()
	w.frame() // the first one asks for the log
	return w.s.panes[GitID].pane.(*gitPane)
}

func (w *window) register(ts ...Tool) {
	w.t.Helper()
	for _, x := range ts {
		if err := w.s.Register(x); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestGitWindow(t *testing.T) {
	dir, run := repository(t)
	before := run("rev-parse", "HEAD") + run("for-each-ref")
	w := open(t, Options{Project: dir})
	w.register(FileTool(), DiffTool())
	p := w.gitPane()
	subjects := func() string {
		var out []string
		for _, c := range p.commits {
			out = append(out, c.Subject)
		}
		return strings.Join(out, ", ")
	}
	const all = "Merge the square, Measure the circle, Add the square, Add the circle"
	if subjects() != all || len(p.nodes) != 4 || p.nodes[1].Width() != 2 {
		t.Fatalf("the log: %s %+v", subjects(), p.nodes)
	}
	if p.detail.Subject != "Merge the square" || len(p.detail.Files) != 1 {
		t.Errorf("detail: %+v", p.detail)
	}
	// A commit, its message, and what it changed in a file.
	w.press("Measure the circle")
	if !strings.Contains(p.detail.Message, "Three was not enough.") {
		t.Fatalf("detail: %+v", p.detail)
	}
	x, y := w.find("circle.go")
	w.click(x, y)
	if p.part != fileList {
		t.Error("the files do not have the keys")
	}
	w.key(0, app.KeyEnter, "")
	w.frame()
	d, ok := w.s.panes[w.s.diffTab].pane.(*diffPane)
	if !ok || d.text.Added != 3 || d.text.Removed != 1 || !strings.HasPrefix(d.Title(), "circle.go (") {
		t.Fatalf("the difference: %+v", d)
	}
	rows := d.text.Rows()
	w.press("Whole file")
	if d.text.Rows() < rows || d.text.Added != 3 {
		t.Error("the whole file")
	}
	d.view.SetMark(0)
	d.jump(1)
	first := d.view.Mark()
	d.jump(1)
	if second := d.view.Mark(); first == 0 || second <= first {
		t.Errorf("next change: %d %d", first, second)
	}
	d.jump(-1)
	if d.view.Mark() != first {
		t.Error("previous change")
	}

	// Filters.
	p = w.gitPane()
	p.query.Path = "src/square.go"
	p.reload()
	if subjects() != "Add the square" || p.nodes != nil {
		t.Errorf("by path: %s", subjects())
	}
	w.frame()
	w.press("Show everything")
	if subjects() != all {
		t.Errorf("everything: %s", subjects())
	}
	w.press("square")
	if subjects() != "Add the square, Add the circle" {
		t.Errorf("a branch: %s", subjects())
	}
	w.press("All branches")
	w.s.ShowHistory(filepath.Join(dir, "src", "round"))
	w.frame()
	if subjects() != "Measure the circle, Add the circle" {
		t.Errorf("history: %s", subjects())
	}
	w.press("Show everything")

	// The keys go through the log.
	w.press("Merge the square")
	w.key(0, app.KeyDown, "")
	if p.detail.Subject != "Measure the circle" {
		t.Errorf("down: %s", p.detail.Subject)
	}

	// Changes in the folder, and a new commit made elsewhere.
	w.press("Changes  2")
	p.Rows.Selected = [2]string{"Changed", "go.mod"} // the project tree has one too
	p.HandleKey(app.KeyEvent{Down: true, Key: app.KeyEnter})
	w.frame()
	d = w.s.panes[w.s.diffTab].pane.(*diffPane)
	if d.text.Added != 2 || d.spec.Which != git.Changed {
		t.Errorf("changed: %+v", d.text)
	}
	open := 0
	for id := range w.s.panes {
		if strings.HasPrefix(id, DiffID+":") {
			open++
		}
	}
	if open != 1 {
		t.Errorf("%d tabs of differences", open)
	}
	if after := run("rev-parse", "HEAD") + run("for-each-ref"); after != before {
		t.Error("the repository was changed")
	}
	run("commit", "-qam", "Name the language")
	w.frame()
	if len(p.commits) != 4 {
		t.Error("read again without a reason")
	}
	w.s.Refresh()
	w.frame()
	if len(p.commits) != 5 || p.commits[0].Subject != "Name the language" {
		t.Errorf("after a commit: %s", subjects())
	}
	if p.detail.Subject != "Measure the circle" {
		t.Error("the chosen commit was left")
	}
	w.gitPane()
	w.press("Worktrees")
	rowsNow := p.treeRows()
	if len(rowsNow) != 2 || rowsNow[0].Chip != "This one" || rowsNow[1].Label != "shapes-square" || rowsNow[1].Open == nil {
		t.Errorf("worktrees: %+v", rowsNow)
	}
}

// A log longer than a page is read as it is scrolled.
func TestLongLog(t *testing.T) {
	dir, run := repository(t)
	var in strings.Builder
	for i := range logPage + 40 {
		msg, from := "Step "+strconv.Itoa(i), ""
		if i == 0 {
			from = "from " + run("rev-parse", "HEAD") + "\n"
		}
		fmt.Fprintf(&in, "commit refs/heads/main\ncommitter Some One <one@example.com> %d +0000\ndata %d\n%s\n%s\n", 1600000000+i, len(msg), msg, from)
	}
	c := exec.Command("git", "fast-import", "--quiet")
	c.Dir, c.Stdin = dir, strings.NewReader(in.String())
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w := open(t, Options{Project: dir})
	p := w.gitPane()
	if len(p.commits) != logPage || !p.more {
		t.Fatalf("%d commits at first", len(p.commits))
	}
	p.list.ScrollToRow(logPage - 1)
	for range 4 {
		w.send(nil)
	}
	if len(p.commits) != logPage+44 || p.more || len(p.nodes) != len(p.commits) {
		t.Errorf("%d commits after scrolling", len(p.commits))
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	for want, d := range map[string]time.Duration{"just now": time.Second, "1 minute ago": time.Minute, "today 08:00": 2 * time.Hour,
		"yesterday 20:00": 14 * time.Hour, "1 Mar 10:00": 96 * time.Hour, "5 Mar 2025": 365 * 24 * time.Hour} {
		if got := ago(now.Add(-d), now); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// TestGitScreens draws the Git window over a real history: this repository's,
// or that of GIT_TEST_REPO. WORKBENCH_SHOTS keeps the pictures.
func TestGitScreens(t *testing.T) {
	dir := os.Getenv("GIT_TEST_REPO")
	if dir == "" {
		dir, _ = filepath.Abs("../..")
	}
	if refs, err := (git.Repo{Dir: dir}).Refs(); err != nil || refs.Head == "" {
		t.Skip("no history")
	}
	for name, show := range map[string]func(s *Workbench, p *gitPane){
		"log-dark":  func(*Workbench, *gitPane) {},
		"log-light": func(*Workbench, *gitPane) {},
		"diff-dark": func(s *Workbench, p *gitPane) {
			for _, c := range p.commits {
				p.pick(c.Hash)
				for _, f := range p.detail.Files {
					if f.Status == 'M' && strings.HasSuffix(f.Path, ".go") {
						s.ShowDiff(git.Spec{Hash: c.Hash, Path: f.Path})
						return
					}
				}
			}
		},
		"merges-dark": func(s *Workbench, p *gitPane) {
			for i, n := range p.nodes {
				if n.Width() > 3 {
					p.pick(p.commits[i].Hash)
					p.list.ScrollToRow(min(i+12, len(p.nodes)-1))
					return
				}
			}
		},
		"trees-dark": func(_ *Workbench, p *gitPane) { p.tab = tabWorktrees },
	} {
		t.Run(name, func(t *testing.T) {
			s := New(withTools(Options{Project: dir, Theme: name[strings.Index(name, "-")+1:], Sync: true}))
			for _, x := range []Tool{FileTool(), DiffTool()} {
				if err := s.Register(x); err != nil {
					t.Fatal(err)
				}
			}
			s.Open(GitID)
			s.MovePane(GitID, dock.Bottom)
			c, err := NewCapture(s, 1600, 1300, 1)
			if err != nil {
				t.Skip("no GPU to draw with: ", err)
			}
			defer c.Close()
			for _, sp := range s.arr.Splitters { // the Git window's upper edge
				if sp.Rect.W > 1000 {
					s.layout.Resize(sp, dock.Rect{X: railW, Y: titleH, W: s.w - 2*railW, H: s.h - titleH - statusH}, 0, -260)
				}
			}
			show(s, s.panes[GitID].pane.(*gitPane))
			s.Redraw()
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
			img, err := c.Image()
			if err != nil {
				t.Fatal(err)
			}
			if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
				f, err := os.Create(filepath.Join(out, "git-"+name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
