//go:build linux || windows

package workbench

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
)

// actEnv makes the test program another one, which changes files.
const actEnv = "WORKBENCH_TEST_ACT"

func act(args []string) error {
	switch args[0] {
	case "write":
		return os.WriteFile(args[1], []byte(args[2]), 0o600)
	case "save": // as an editor does: write another file, and rename it
		if err := os.WriteFile(args[1]+".tmp", []byte(args[2]), 0o600); err != nil {
			return err
		}
		return os.Rename(args[1]+".tmp", args[1])
	case "rename":
		return os.Rename(args[1], args[2])
	case "remove":
		return os.RemoveAll(args[1])
	case "many":
		if err := os.MkdirAll(args[1], 0o700); err != nil {
			return err
		}
		for i := range 10_000 {
			if err := os.WriteFile(filepath.Join(args[1], fmt.Sprintf("f%05d.txt", i)), []byte("x"), 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("%q is nothing to do", args)
}

func begin(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self, args...)
	c.Env = append(os.Environ(), actEnv+"=1")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	return c
}

func other(t *testing.T, args ...string) {
	t.Helper()
	if err := begin(t, args...).Wait(); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
}

// watching opens a workbench that watches its project, and waits until it
// does.
func watching(t *testing.T, o Options) *window {
	t.Helper()
	was := watchSync
	watchSync = true
	t.Cleanup(func() { watchSync = was })
	w := open(t, o)
	w.register(FileTool())
	w.ready()
	return w
}

// turn is a turn of the window's loop.
func (w *window) turn() { w.send(nil) }

func (w *window) ready() {
	w.t.Helper()
	w.within(5*time.Second, "the watch", func() bool {
		w.s.watch.mu.Lock()
		defer w.s.watch.mu.Unlock()
		return w.s.watch.w != nil && !w.s.watch.setting
	})
}

func (w *window) within(d time.Duration, what string, ok func() bool) {
	w.t.Helper()
	began := time.Now()
	for time.Since(began) < d {
		if w.turn(); ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	w.t.Fatalf("not within %v: %s", d, what)
}

// soonIsh is how long the user may wait. The other process has ended by
// then. The machine of a test may be a busy one.
const soonIsh = 2 * time.Second

// quiet lets a while pass.
func (w *window) quiet(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		w.turn()
	}
}

func (w *window) inTree(path string) bool {
	return w.s.panes[FilesID].pane.(*files).node(path) != nil
}

// TestWatchedFiles: what another process does to files shows in the tree and
// in the tabs without the window being asked.
func TestWatchedFiles(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	var long strings.Builder
	for i := range 500 {
		fmt.Fprintf(&long, "line %d\n", i+1)
	}
	write(t, dir, map[string]string{"long.txt": long.String(), "sub/a.txt": "a", "sub/b.txt": "b", "closed/x.txt": "x"})
	w := watching(t, Options{Project: dir})
	f := w.s.panes[FilesID].pane.(*files)
	f.expand(f.node(at("sub")))
	w.ready()
	reads := map[string]int{}
	readDir = func(p string) ([]os.DirEntry, error) { reads[p]++; return os.ReadDir(p) }
	defer func() { readDir = os.ReadDir }()

	other(t, "write", at("new.txt"), "new")
	w.within(soonIsh, "a new file", func() bool { return w.inTree(at("new.txt")) })
	other(t, "write", at("sub/c.txt"), "c")
	w.within(soonIsh, "a new file in an expanded folder", func() bool { return w.inTree(at("sub/c.txt")) })
	other(t, "rename", at("new.txt"), at("newer.txt"))
	w.within(soonIsh, "its new name", func() bool { return w.inTree(at("newer.txt")) && !w.inTree(at("new.txt")) })
	other(t, "remove", at("newer.txt"))
	w.within(soonIsh, "its end", func() bool { return !w.inTree(at("newer.txt")) })
	if n := reads[at("closed")]; n > 0 {
		t.Errorf("a folder that is not expanded was read %d times", n)
	}
	before := reads[at("sub")]
	other(t, "write", at("top.txt"), "top")
	w.within(soonIsh, "another file", func() bool { return w.inTree(at("top.txt")) })
	if reads[at("sub")] != before {
		t.Error("the whole tree was read for one file")
	}

	// An open file is read again.
	w.s.OpenFile(at("long.txt"))
	w.frame()
	d := w.document("file:long.txt")
	other(t, "write", at("long.txt"), long.String()+"one more\n")
	w.within(soonIsh, "the longer text", func() bool { return strings.Contains(d.doc.String(), "one more") })

	// Saved by a rename its tab stays, and shows the new text.
	other(t, "save", at("long.txt"), "short\n")
	w.within(soonIsh, "the saved text", func() bool { return d.doc.String() == "short\n" })
	w.quiet(goneRest + 500*time.Millisecond)
	if !slices.Contains(w.s.TabIDs(), "file:long.txt") {
		t.Fatal("saving it closed its tab")
	}

	// Its folder deleted, a tab closes; another out of sight does as well.
	w.s.OpenFile(at("sub/a.txt"))
	w.s.OpenFile(at("sub/b.txt"))
	w.s.OpenFile(at("long.txt"))
	w.frame()
	other(t, "remove", at("sub"))
	w.within(soonIsh, "the folder's end", func() bool { return !w.inTree(at("sub")) })
	w.within(goneRest+soonIsh, "the end of the tabs", func() bool { return slices.Equal(w.s.TabIDs(), []string{"file:long.txt"}) })
}

type followsFile struct {
	*showsFile
	told int
}

func (p *followsFile) FileChanged() { p.told++ }

// TestFileFollower: a pane of the program's own is told of its file, also
// behind another tab, and not of other files; and when the window looks again.
func TestFileFollower(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	write(t, dir, map[string]string{"design": "x", "a.txt": "a"})
	w := watching(t, Options{Project: dir})
	p := &followsFile{showsFile: &showsFile{demoPane: &demoPane{id: canvasID, title: "Canvas", s: w.s}, file: at("design")}}
	w.register(Tool{ID: canvasID, Title: "Canvas", New: func(Context) (Pane, error) { return p, nil }})
	w.s.Open(canvasID)
	w.frame()
	w.s.OpenFile(at("a.txt"))
	w.quiet(500 * time.Millisecond)

	p.told = 0
	other(t, "write", at("a.txt"), "b")
	w.within(soonIsh, "the other file", func() bool { return w.document("file:a.txt").doc.String() == "b" })
	if p.told != 0 {
		t.Errorf("told %d times of another file", p.told)
	}
	other(t, "save", at("design"), "y")
	w.within(soonIsh, "its file", func() bool { return p.told > 0 })
	p.told = 0
	w.s.Refresh()
	if p.told != 1 {
		t.Errorf("told %d times when the window looks again", p.told)
	}
	p.file = ""
	w.s.Refresh()
	if p.told != 1 {
		t.Error("told without a file")
	}
}

// TestWatchedPlace: a file that is written while it is looked at stays at its
// place, with what is selected in it, as long as that is still the same.
func TestWatchedPlace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.txt")
	var long strings.Builder
	for i := range 500 {
		fmt.Fprintf(&long, "line %d\n", i+1)
	}
	write(t, filepath.Dir(path), map[string]string{"long.txt": long.String()})
	w := watching(t, Options{Project: filepath.Dir(path)})
	c, err := NewCapture(w.s, 1200, 700, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer c.Close()
	w.s.OpenLine(path, 300)
	frame := func() {
		t.Helper()
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	frame()
	d := w.document("file:long.txt")
	line := strings.Index(long.String(), "line 300\n")
	d.text.Select(line, line+len("line 300\n"))
	frame()
	top, selected := d.text.Top(), d.text.Selected()
	if top == 0 || strings.TrimSpace(selected) != "line 300" {
		t.Fatalf("at line %d, selected %q", top, selected)
	}
	for _, x := range []struct{ text, selected string }{
		{long.String() + "one more\n", selected},
		{strings.Replace(long.String(), "line 300\n", "other\n", 1), ""},
	} {
		other(t, "write", path, x.text)
		for end := time.Now().Add(soonIsh); d.doc.String() != x.text; time.Sleep(10 * time.Millisecond) {
			if frame(); time.Now().After(end) {
				t.Fatal("it was not read again")
			}
		}
		frame()
		if got := d.text.Top(); got != top {
			t.Errorf("it shows line %d, and was at %d", got, top)
		}
		if got := d.text.Selected(); got != x.selected {
			t.Errorf("selected is %q, want %q", got, x.selected)
		}
	}
}

// TestWatchedProject: the project's folder can be renamed while it is open,
// closes no tab by that, and is there again when it gets its name back.
func TestWatchedProject(t *testing.T) {
	up := t.TempDir()
	dir, away := filepath.Join(up, "project"), filepath.Join(up, "elsewhere")
	write(t, dir, map[string]string{"sub/a.txt": "a"})
	w := watching(t, Options{Project: dir})
	f := w.s.panes[FilesID].pane.(*files)
	f.expand(f.node(filepath.Join(dir, "sub")))
	w.s.OpenFile(filepath.Join(dir, "sub", "a.txt"))
	w.ready()
	other(t, "rename", dir, away)
	w.within(soonIsh, "that it is gone", func() bool { return f.root.err != "" })
	w.quiet(goneRest + 500*time.Millisecond)
	if len(w.s.TabIDs()) != 1 {
		t.Error("the tab closed")
	}
	other(t, "rename", away, dir)
	if runtime.GOOS != "windows" {
		w.s.Refresh() // the window comes to the front
	}
	w.within(soonIsh, "that it is back", func() bool { return f.root.err == "" && w.inTree(filepath.Join(dir, "sub", "a.txt")) })
	w.ready()
	other(t, "write", filepath.Join(dir, "sub", "b.txt"), "b")
	w.within(soonIsh, "a new file in it", func() bool { return w.inTree(filepath.Join(dir, "sub", "b.txt")) })
}

// TestWatchedGit: the state of the repository follows files, the index and
// the branch, in a plain repository and in a worktree, and looking at it
// does not set it off again.
func TestWatchedGit(t *testing.T) {
	main, run := repository(t)
	tree := filepath.Join(filepath.Dir(main), "shapes-square")
	for name, dir := range map[string]string{"repository": main, "worktree": tree} {
		t.Run(name, func(t *testing.T) {
			var looks atomic.Int32
			was := runGit
			runGit = func(d string, ignored bool) ([]byte, error) { looks.Add(1); return was(d, ignored) }
			defer func() { runGit = was }()
			w := watching(t, Options{Project: dir})
			w.s.Open(GitID)
			w.within(5*time.Second, "the state", func() bool { return w.s.git.read && !w.s.git.reading })
			w.quiet(time.Second)
			n := looks.Load()
			w.quiet(1500 * time.Millisecond)
			if d := looks.Load() - n; d != 0 {
				t.Errorf("it looked %d times while nothing changed", d)
			}
			state := func(path string) string {
				for _, f := range w.s.git.files {
					if f.path == path {
						return string([]byte{f.index, f.worktree})
					}
				}
				return ""
			}
			git := func(args ...string) { t.Helper(); run(append([]string{"-C", dir}, args...)...) }
			other(t, "write", filepath.Join(dir, "fresh.txt"), "fresh")
			w.within(soonIsh, "a new file", func() bool { return state("fresh.txt") == "??" })
			git("add", "fresh.txt")
			w.within(soonIsh, "that it is staged", func() bool { return state("fresh.txt") == "A." })
			git("commit", "-qm", "Add a fresh file")
			w.within(soonIsh, "that it is committed", func() bool { return state("fresh.txt") == "" })
			p := w.gitPane()
			w.within(5*time.Second, "the commit in the log", func() bool { return len(p.commits) > 0 && p.commits[0].Subject == "Add a fresh file" })
			git("checkout", "-qb", "of-"+name)
			w.within(soonIsh, "the branch", func() bool { return w.s.git.branch == "of-"+name })
			w.quiet(1500 * time.Millisecond)
			n = looks.Load()
			w.quiet(1500 * time.Millisecond)
			if d := looks.Load() - n; d != 0 {
				t.Errorf("it looked %d times after all was done", d)
			}
		})
	}
}

// TestWatchMany: ten thousand new files in an expanded folder, in a
// repository, while the window goes on drawing.
func TestWatchMany(t *testing.T) {
	dir, _ := repository(t)
	var looks atomic.Int32
	was := runGit
	runGit = func(d string, ignored bool) ([]byte, error) { looks.Add(1); return was(d, ignored) }
	defer func() { runGit = was }()
	many := filepath.Join(dir, "many")
	if err := os.Mkdir(many, 0o700); err != nil {
		t.Fatal(err)
	}
	w := watching(t, Options{Project: dir})
	w.s.opts.Sync = false // as in a window
	f := w.s.panes[FilesID].pane.(*files)
	f.expand(f.node(many))
	w.s.Open(GitID)
	w.within(5*time.Second, "the state", func() bool { return w.s.git.read && !w.s.git.reading })
	w.ready()
	looks.Store(0)
	reads := 0
	readDir = func(p string) ([]os.DirEntry, error) {
		if p == many {
			reads++
		}
		return os.ReadDir(p)
	}
	defer func() { readDir = os.ReadDir }()

	c := begin(t, "many", many)
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	began := time.Now()
	var turns []time.Duration
	for running := true; running; time.Sleep(5 * time.Millisecond) {
		at := time.Now()
		w.turn()
		turns = append(turns, time.Since(at))
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			running = false
		default:
		}
	}
	took := time.Since(began)
	n := f.node(many)
	w.within(10*time.Second, "all of them", func() bool { return len(n.kids) == 10_000 && !n.reading })
	slices.Sort(turns)
	t.Logf("%v: %d reads, %d looks at the repository; a turn took %v in the middle, %v at 99 %%, %v at most",
		took.Round(time.Millisecond), reads, looks.Load(), turns[len(turns)/2], turns[len(turns)*99/100], turns[len(turns)-1])
	if most := int(took/watchRest) + 5; reads > most || int(looks.Load()) > most {
		t.Errorf("%d reads and %d looks in %v", reads, looks.Load(), took)
	}
}

// TestWatchNotSynced: in a folder that a cloud drive keeps, a notice reads
// folders, but no file and no repository.
func TestWatchNotSynced(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OneDrive", dir)
	write(t, dir, map[string]string{"a.txt": "a"})
	w := watching(t, Options{Project: dir})
	var looks atomic.Int32
	was := runGit
	runGit = func(string, bool) ([]byte, error) { looks.Add(1); return nil, nil }
	defer func() { runGit = was }()
	w.s.git.read = true
	w.s.OpenFile(filepath.Join(dir, "a.txt"))
	w.frame()
	d := w.document("file:a.txt")
	d.load() // the user asked for it
	w.ready()
	other(t, "write", filepath.Join(dir, "a.txt"), "changed")
	other(t, "write", filepath.Join(dir, "b.txt"), "b")
	w.within(soonIsh, "the new file", func() bool { return w.inTree(filepath.Join(dir, "b.txt")) })
	w.quiet(500 * time.Millisecond)
	if d.doc.String() != "a" || looks.Load() != 0 {
		t.Errorf("the file was read (%q), Git was asked %d times", d.doc.String(), looks.Load())
	}
}

// TestWatchInWindow: only the project that shows is watched, and one that
// comes to the front is up to date.
func TestWatchInWindow(t *testing.T) {
	was := watchSync
	watchSync = true
	defer func() { watchSync = was }()
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	x.ready()
	first := x.win.Current()
	x.s.OpenProject(dirs[1])
	x.frame()
	x.ready()
	if first.watch.w != nil {
		t.Error("a project out of sight is watched")
	}
	other(t, "write", filepath.Join(dirs[0], "a.txt"), "a")
	x.win.OpenProject(dirs[0])
	x.frame()
	if !x.inTree(filepath.Join(dirs[0], "a.txt")) {
		t.Error("it is not up to date")
	}
	x.ready()
	other(t, "write", filepath.Join(dirs[0], "b.txt"), "b")
	x.within(soonIsh, "a new file", func() bool { return x.inTree(filepath.Join(dirs[0], "b.txt")) })
}

// TestWatchedNotes: notes that another window has saved.
func TestWatchedNotes(t *testing.T) {
	config := t.TempDir()
	w := watching(t, Options{Project: t.TempDir(), ConfigDir: config})
	w.register(NotesTool(NotesOptions{}))
	w.s.Open(ToolNotes)
	w.typed("mine")
	w.s.pad().save()
	w.s.watchFiles() // its folder is there now
	w.ready()
	other(t, "save", w.s.pad().file.pad, "theirs")
	w.within(soonIsh, "the other text", func() bool { return w.text() == "theirs" })
}

// TestGitMatters: which of Git's own files say something.
func TestGitMatters(t *testing.T) {
	for rel, want := range map[string]bool{"HEAD": true, "index": true, "index.lock": false, "refs/heads/main": true, "refs/heads/main.lock": false,
		"packed-refs": true, "objects/ab/cdef": false, "logs/HEAD": false, "worktrees/x": true, "worktrees/x/index": false, "COMMIT_EDITMSG": false,
		"FETCH_HEAD": true, "refs": false, ".": false} {
		if gitMatters(filepath.FromSlash(rel)) != want {
			t.Errorf("%s: %v", rel, !want)
		}
	}
}

// TestDeleteAfterClick: a click on a row, of a file and of a folder, and then
// the key.
func TestDeleteAfterClick(t *testing.T) {
	bin(t)
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "a", "sub/b.txt": "b"})
	for _, name := range []string{"a.txt", "sub"} {
		w := open(t, Options{Project: dir})
		w.s.Open(chatID) // the keyboard is somewhere else
		w.frame()
		w.press(name)
		w.key(0, app.KeyDelete, "")
		if w.s.dialog == nil || !strings.HasPrefix(w.s.dialog.title, "Delete "+name) {
			t.Fatalf("%s: no question, the keyboard is in %q", name, w.s.Focused())
		}
		w.press("Delete")
		w.frame()
		if there(filepath.Join(dir, name)) {
			t.Errorf("%s is still there", name)
		}
	}
}
