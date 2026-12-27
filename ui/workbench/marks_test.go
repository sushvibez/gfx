//go:build linux || windows

package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sushvibez/gfx/ui/git"
)

// gitIn runs git in a folder and gives its answer, whatever it ends with.
func gitIn(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "core.quotePath=false", "-c", "protocol.file.allow=always"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0",
		"GIT_AUTHOR_NAME=Some One", "GIT_AUTHOR_EMAIL=one@example.com", "GIT_COMMITTER_NAME=Some One", "GIT_COMMITTER_EMAIL=one@example.com")
	out, err := c.Output()
	return string(out), err
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitIn(t, dir, args...)
	if err != nil {
		t.Fatalf("git %v in %s: %v", args, dir, err)
	}
	return out
}

func newRepo(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "init", "-q", "-b", "main")
	write(t, dir, files)
	mustGit(t, dir, "add", ".")
	mustGit(t, dir, "commit", "-qm", "Begin")
}

// everything makes a repository that has files in every state.
func everything(t *testing.T, dir string) {
	t.Helper()
	newRepo(t, dir, map[string]string{
		".gitignore": "*.o\nout/\n", "same.txt": "same", "changed.txt": "a", "staged.txt": "a", "old name.txt": "a long enough text\n",
		"gone/away.txt": "a", "gone/stays.txt": "a", "deep/er/est/x.txt": "a", "deep/er/y.txt": "a", "calm/z.txt": "a", "both.txt": "a\n", "größe/ä b.txt": "a",
	})
	mustGit(t, dir, "checkout", "-qb", "side")
	write(t, dir, map[string]string{"both.txt": "side\n"})
	mustGit(t, dir, "commit", "-qam", "Side")
	mustGit(t, dir, "checkout", "-q", "main")
	write(t, dir, map[string]string{"both.txt": "main\n", "out/kept.txt": "a"})
	mustGit(t, dir, "add", "-f", "both.txt", "out/kept.txt")
	mustGit(t, dir, "commit", "-qm", "Main")
	if _, err := gitIn(t, dir, "merge", "-q", "side"); err == nil {
		t.Fatal("no conflict")
	}
	write(t, dir, map[string]string{
		"changed.txt": "b", "staged.txt": "b", "added.txt": "n", "new.txt": "n", "fresh/one.txt": "n", "fresh/sub/two.txt": "n", "fresh/sub/three.o": "n",
		"x.o": "o", "out/made.txt": "o", "calm/z.o": "o", "calm/out/deep/a.txt": "o", "deep/er/est/x.txt": "b", "only/w.o": "o", "größe/ä b.txt": "b", "größe/new ü.txt": "b",
	})
	mustGit(t, dir, "add", "staged.txt", "added.txt")
	mustGit(t, dir, "mv", "old name.txt", "deep/new name.txt")
	if err := os.Remove(filepath.Join(dir, "gone", "away.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	// What the user has set for the command line changes no mark.
	mustGit(t, dir, "config", "status.showUntrackedFiles", "no")
	mustGit(t, dir, "config", "status.relativePaths", "false")
}

// truth is what git says of a path, asked for it alone, in the repository
// that it is in.
func truth(t *testing.T, repo, p string, dir bool) mark {
	t.Helper()
	rel, err := filepath.Rel(repo, p)
	if err != nil {
		t.Fatal(err)
	}
	out := mustGit(t, repo, "status", "--porcelain=v1", "-z", "--no-renames", "--untracked-files=all", "--ignored=traditional", "--", filepath.ToSlash(rel))
	most, ignored := markNone, false
	for _, f := range strings.Split(out, "\x00") {
		if len(f) < 4 {
			continue
		}
		switch xy := f[:2]; {
		case xy == "!!":
			ignored = true
		case xy == "??", xy[0] == 'A' && xy[1] != 'A' && xy[1] != 'U':
			most = max(most, markNew)
		case strings.Contains(xy, "U"), xy == "AA", xy == "DD":
			most = max(most, markConflict)
		default:
			most = max(most, markChanged)
		}
	}
	if most != markNone {
		return most
	}
	if !dir {
		if ignored {
			return markIgnored
		}
		return markNone
	}
	if _, err := gitIn(t, repo, "check-ignore", "-q", "--", filepath.ToSlash(rel)); err == nil && rel != "." {
		if mustGit(t, repo, "ls-files", "--", filepath.ToSlash(rel)) == "" {
			return markIgnored
		}
	}
	if ignored && rel != "." && mustGit(t, repo, "ls-files", "--", filepath.ToSlash(rel)) == "" {
		return markIgnored
	}
	return markNone
}

// hold expands the whole tree and compares every row with git. renamed are
// files that git, not told to look for new names, calls new.
func (w *window) hold(t *testing.T, repos []string, renamed ...string) {
	t.Helper()
	f := w.s.panes[FilesID].pane.(*files)
	var all func(n *fileNode)
	all = func(n *fileNode) {
		if n.dir {
			f.expand(n)
			for _, k := range n.kids {
				all(k)
			}
		}
	}
	all(f.root)
	w.frame()
	n, seen := 0, map[mark]int{}
	for _, r := range f.list() {
		p, _ := r.Key.(string)
		node := f.node(p)
		if node == nil || strings.Contains(p, "\x00") {
			continue
		}
		repo := ""
		for _, x := range repos {
			if x != p && within(x, p) && len(x) > len(repo) {
				repo = x
			}
		}
		want, ignored := markNone, false
		if repo != "" {
			want = truth(t, repo, p, node.dir)
			ignored = want == markIgnored
		}
		for _, x := range repos {
			if x == p || node.dir && !ignored && within(p, x) {
				want = max(want, truth(t, x, x, true))
			}
		}
		if slices.Contains(renamed, node.name) {
			want = markChanged
		}
		if node.mark != want {
			t.Errorf("%s: %q (in it: %v), git: %q", p, markSay[node.mark].word, node.inside, markSay[want].word)
		}
		if got := r.Mark != ""; got != (node.mark != markNone && !node.inside) || r.Dot.A > 0 != node.inside || !node.dir && node.inside {
			t.Errorf("%s: %+v", p, r)
		}
		seen[node.mark]++
		n++
	}
	t.Logf("%d rows: %v", n, seen)
	if n < 3 {
		t.Error("the tree is empty")
	}
}

// TestMarks holds the tree against git, asked for each path by itself, in
// every kind of project.
func TestMarks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	const renamed = "new name.txt"
	t.Run("plain", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "p")
		everything(t, dir)
		index, _ := os.ReadFile(filepath.Join(dir, ".git", "index"))
		w := open(t, Options{Project: dir})
		w.hold(t, []string{dir}, renamed)
		if now, _ := os.ReadFile(filepath.Join(dir, ".git", "index")); string(now) != string(index) {
			t.Error("the index was written")
		}
		for name, want := range map[string]string{"changed.txt": "M", "added.txt": "N", "new.txt": "N", "fresh": "N", "x.o": "i", "both.txt": "C", "same.txt": "", "deep": "", "gone": ""} {
			n := w.s.panes[FilesID].pane.(*files).node(filepath.Join(dir, name))
			if got := markSay[n.mark].letter; got != want && !n.inside {
				t.Errorf("%s: %q", name, got)
			}
			if n.inside != (name == "deep" || name == "gone") {
				t.Errorf("%s: in it %v", name, n.inside)
			}
		}
	})
	t.Run("part of a repository", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "p")
		everything(t, root)
		w := open(t, Options{Project: filepath.Join(root, "deep")})
		w.hold(t, []string{root}, renamed)
		w = open(t, Options{Project: filepath.Join(root, "fresh")}) // new as a whole
		w.hold(t, []string{root})
	})
	t.Run("worktree", func(t *testing.T) {
		main, _ := repository(t)
		dir := filepath.Join(filepath.Dir(main), "shapes-square")
		write(t, dir, map[string]string{"go.mod": "module other\n", "more/n.txt": "n"})
		w := open(t, Options{Project: dir})
		w.hold(t, []string{dir})
	})
	t.Run("submodules", func(t *testing.T) {
		at := t.TempDir()
		part, dir := filepath.Join(at, "part"), filepath.Join(at, "p")
		newRepo(t, part, map[string]string{"a.txt": "a", "sub/b.txt": "b", ".gitignore": "*.o\n"})
		newRepo(t, dir, map[string]string{"x.txt": "x", "libs/y.txt": "y"})
		mustGit(t, dir, "submodule", "--quiet", "add", "../part", "libs/one")
		mustGit(t, dir, "submodule", "--quiet", "add", "../part", "two")
		mustGit(t, dir, "commit", "-qm", "Parts")
		one, two := filepath.Join(dir, "libs", "one"), filepath.Join(dir, "two")
		write(t, one, map[string]string{"sub/b.txt": "other", "sub/n.txt": "n", "c.o": "o"})
		w := open(t, Options{Project: dir})
		w.hold(t, []string{dir, one, two})
	})
	t.Run("several", func(t *testing.T) {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "group", "b")
		everything(t, a)
		newRepo(t, b, map[string]string{"x.txt": "x"})
		write(t, dir, map[string]string{"loose.txt": "l", "calm/l.txt": "l"})
		write(t, b, map[string]string{"x.txt": "y"})
		w := open(t, Options{Project: dir})
		w.hold(t, []string{a, b}, renamed)
	})
	t.Run("one inside another", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "p")
		newRepo(t, dir, map[string]string{"x.txt": "x", ".gitignore": "vendored/\n"})
		in, out := filepath.Join(dir, "in"), filepath.Join(dir, "vendored", "out")
		newRepo(t, in, map[string]string{"a.txt": "a", "b.txt": "b"})
		newRepo(t, out, map[string]string{"a.txt": "a"})
		write(t, in, map[string]string{"a.txt": "other"})
		write(t, out, map[string]string{"a.txt": "other"})
		w := open(t, Options{Project: dir})
		w.hold(t, []string{dir, in, out})
	})
	t.Run("a broken one inside", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "p")
		newRepo(t, dir, map[string]string{"x.txt": "x", "in/x.txt": "x", "in/y.txt": "y"})
		if err := os.Mkdir(filepath.Join(dir, "in", ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, dir, map[string]string{"x.txt": "y"})
		w := open(t, Options{Project: dir})
		w.hold(t, []string{dir})
	})
	t.Run("a link to it", func(t *testing.T) {
		at := t.TempDir()
		root, link := filepath.Join(at, "p"), filepath.Join(at, "link")
		everything(t, root)
		if runtime.GOOS == "windows" {
			if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, filepath.Join(root, "deep")).CombinedOutput(); err != nil {
				t.Skipf("no links here: %v %s", err, out)
			}
		} else if err := os.Symlink(filepath.Join(root, "deep"), link); err != nil {
			t.Fatal(err)
		}
		w := open(t, Options{Project: link})
		f := w.s.panes[FilesID].pane.(*files)
		f.expand(f.node(filepath.Join(link, "er")))
		w.frame()
		if n := f.node(filepath.Join(link, "er", "est")); n == nil || n.mark != markChanged || !n.inside {
			t.Errorf("%+v", n)
		}
	})
	t.Run("none", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, map[string]string{"a.txt": "a", "sub/b.txt": "b"})
		w := open(t, Options{Project: dir})
		w.hold(t, nil)
		if acts := w.s.panes[FilesID].pane.(*files).Actions(); len(acts) != 2 {
			t.Errorf("%d buttons without Git", len(acts))
		}
	})
}

// TestMarksLarge: where Git's list of what is ignored can't be had, or takes
// long, the rest is there all the same.
func TestMarksLarge(t *testing.T) {
	was := runGit
	defer func() { runGit = was }()
	dir := filepath.Join(t.TempDir(), "p")
	newRepo(t, dir, map[string]string{"a.txt": "a", ".gitignore": "*.o\n"})
	write(t, dir, map[string]string{"a.txt": "b", "x.o": "x"})
	var asked []bool
	long := true
	runGit = func(d string, ignored bool) ([]byte, error) {
		asked = append(asked, ignored)
		if ignored && long {
			return nil, git.ErrLong
		}
		return was(d, ignored)
	}
	w := open(t, Options{Project: dir})
	f := w.s.panes[FilesID].pane.(*files)
	of := func(name string) mark { f.list(); return f.node(filepath.Join(dir, name)).mark }
	if of("a.txt") != markChanged || of("x.o") != markNone || !slices.Equal(asked, []bool{true, false}) || w.s.git.err != "" {
		t.Fatalf("%v %v, asked %v, %q", of("a.txt"), of("x.o"), asked, w.s.git.err)
	}
	asked = nil
	w.s.readGit()
	if !slices.Equal(asked, []bool{false}) {
		t.Errorf("after a change it asked %v", asked)
	}
	long, asked = false, nil
	w.s.Refresh()
	if of("x.o") != markIgnored || !slices.Equal(asked, []bool{true}) {
		t.Errorf("%v, asked %v", of("x.o"), asked)
	}
}

// TestMarksFollow: the marks follow other programs, and Git is not asked for
// what can't change them, nor while the project is hidden.
func TestMarksFollow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	newRepo(t, dir, map[string]string{"a.txt": "a", "sub/b.txt": "b", ".gitignore": "out/\n"})
	in := filepath.Join(dir, "in")
	newRepo(t, in, map[string]string{"c.txt": "c"})
	write(t, dir, map[string]string{"out/log.txt": "x"})
	var looks atomic.Int32
	was := runGit
	runGit = func(d string, ignored bool) ([]byte, error) { looks.Add(1); return was(d, ignored) }
	defer func() { runGit = was }()
	w := watching(t, Options{Project: dir})
	f := w.s.panes[FilesID].pane.(*files)
	of := func(name string) (mark, bool) {
		f.list()
		n := f.node(filepath.Join(dir, filepath.FromSlash(name)))
		if n == nil {
			return markNone, false
		}
		return n.mark, n.inside
	}
	is := func(name string, m mark, inside bool) func() bool {
		return func() bool { a, b := of(name); return a == m && b == inside }
	}
	f.expand(f.node(filepath.Join(dir, "sub")))
	f.expand(f.node(in))
	w.ready()
	w.within(5*time.Second, "what is ignored", is("out", markIgnored, false))
	w.s.OpenFile(filepath.Join(dir, "sub", "b.txt"))
	w.frame()
	other(t, "write", filepath.Join(dir, "sub", "b.txt"), "other")
	w.within(soonIsh, "a change", is("sub/b.txt", markChanged, false))
	if !is("sub", markChanged, true)() {
		t.Error("the folder does not show it")
	}
	if m := w.s.tabMark("file:sub/b.txt"); m != markChanged {
		t.Errorf("the tab: %v, tabs %v", m, w.s.TabIDs())
	}
	mustGit(t, dir, "commit", "-qam", "Other")
	w.within(soonIsh, "the commit", is("sub", markNone, false))

	// A repository inside: its files, its index, and one that begins.
	other(t, "write", filepath.Join(in, "c.txt"), "other")
	w.within(soonIsh, "a change inside", is("in/c.txt", markChanged, false))
	mustGit(t, in, "commit", "-qam", "Other")
	w.within(soonIsh, "the commit inside", is("in/c.txt", markNone, false))
	other(t, "write", filepath.Join(dir, "sub", "n.txt"), "n")
	w.within(soonIsh, "a new file", is("sub/n.txt", markNew, false))

	w.quiet(1500 * time.Millisecond)
	n := looks.Load()
	other(t, "write", filepath.Join(dir, "out", "log.txt"), "more")
	other(t, "write", filepath.Join(dir, "out", "log2.txt"), "more")
	w.quiet(1500 * time.Millisecond)
	if d := looks.Load() - n; d != 0 {
		t.Errorf("Git was asked %d times about what it ignores", d)
	}
	w.s.leave()
	other(t, "write", filepath.Join(dir, "a.txt"), "other")
	time.Sleep(time.Second)
	w.s.runPosted()
	if d := looks.Load() - n; d != 0 {
		t.Errorf("Git was asked %d times while hidden", d)
	}
	w.s.enter()
	w.within(soonIsh, "what was missed", is("a.txt", markChanged, false))
}

// TestLegend: what the marks mean is one click away.
func TestLegend(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "p")
	everything(t, dir)
	w := open(t, Options{Project: dir})
	w.press("What the Git marks mean")
	if w.s.dialog == nil {
		t.Fatal("no legend")
	}
	for _, x := range []string{"in conflict", "ignored", "changed", "new"} {
		w.find(x)
	}
	w.press("Close")
	if w.s.dialog != nil {
		t.Error("it stays")
	}
}

// TestMarksPictures draws the tree, the tabs and the legend in every theme,
// into the folder that WORKBENCH_SHOTS names.
func TestMarksPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	dir := filepath.Join(t.TempDir(), "shapes")
	everything(t, dir)
	s := New(withTools(Options{Project: dir, Sync: true}))
	c, err := NewCapture(s, 1100, 760, 1)
	if err != nil {
		t.Skip("no graphics: ", err)
	}
	defer c.Close()
	if err := s.Register(FileTool()); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(nil, nil); err != nil {
		t.Fatal(err)
	}
	s.hide(chatID)
	f := s.panes[FilesID].pane.(*files)
	for _, n := range []string{"deep", "deep/er", "deep/er/est", "fresh", "gone"} {
		f.expand(f.node(filepath.Join(dir, filepath.FromSlash(n))))
	}
	for _, n := range []string{"same.txt", "new.txt", "changed.txt", "both.txt", "staged.txt"} {
		s.OpenFile(filepath.Join(dir, n))
	}
	f.Rows.Selected = filepath.Join(dir, "changed.txt")
	shot := func(name string) {
		if err := c.Send(nil, nil); err != nil {
			t.Fatal(err)
		}
		if err := c.Save(filepath.Join(out, name+".png")); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range s.Themes() {
		s.SetTheme(p.ID)
		shot("marks-" + p.ID)
		if p.ID == "dark" || p.ID == "light" {
			s.openLegend()
			shot("legend-" + p.ID)
			s.closeDialog()
		}
	}
}
