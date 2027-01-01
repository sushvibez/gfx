//go:build linux || windows

package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// holding opens a project folder with these repositories in it, each with an
// author and a file a.txt that has changed since its only commit.
func holding(t *testing.T, o Options, own bool, names ...string) *window {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(t.TempDir(), "plant")
	write(t, dir, map[string]string{"loose.txt": "l\n"})
	if own {
		names = append([]string{"."}, names...)
	}
	for _, n := range names {
		changedRepo(t, filepath.Join(dir, filepath.FromSlash(n)))
	}
	o.Project = dir
	return withGit(t, o)
}

func changedRepo(t *testing.T, at string) {
	t.Helper()
	newRepo(t, at, map[string]string{"a.txt": "one\n", "sub/b.txt": "b\n"})
	mustGit(t, at, "config", "user.name", "Some One")
	mustGit(t, at, "config", "user.email", "one@example.com")
	write(t, at, map[string]string{"a.txt": "two\n"})
}

func withGit(t *testing.T, o Options) *window {
	t.Helper()
	w := open(t, o)
	w.register(GitTool(), FileTool(), DiffTool())
	w.s.Refresh()
	w.frame()
	w.frame()
	return w
}

func (w *window) at(rel string) string { return filepath.Join(w.s.project, filepath.FromSlash(rel)) }

// works checks which repository Git works with, "-" for none, and what the
// title bar says of it.
func (w *window) works(what, rel, label string) {
	w.t.Helper()
	w.frame()
	want := ""
	if rel != "-" {
		want = w.at(rel)
	}
	dir, _ := w.s.gitHere()
	if got, _ := w.s.branchText(); dir != want || got != label {
		w.t.Errorf("%s: %q with %q, not %q with %q", what, dir, got, want, label)
	}
}

func (w *window) choose(rel string) {
	w.t.Helper()
	f := w.s.panes[FilesID].pane.(*files)
	f.Rows.Selected = w.at(rel)
	w.frame()
}

func head(t *testing.T, dir string) string {
	return strings.TrimSpace(mustGit(t, dir, "log", "-1", "--format=%s"))
}

// TestRepoBelow: the project's folder is in no repository, and one lies in it.
// Everything works with that one.
func TestRepoBelow(t *testing.T) {
	for _, place := range []string{"part", "deep/er/part"} {
		t.Run(place, func(t *testing.T) {
			w := holding(t, Options{}, false, place)
			if !w.s.git.none {
				t.Fatal("the folder is in a repository")
			}
			w.works("at the start", place, "main")
			w.press("Branch main of part")
			if got := w.lines(); got[0] != "Update..." || slices.Contains(got, "Repository") {
				t.Errorf("the menu: %q", got)
			}
			w.key(0, app.KeyEscape, "")

			// The Git window.
			p := w.gitPane()
			if len(p.commits) != 1 || p.commits[0].Subject != "Begin" {
				t.Fatalf("the log: %+v", p.commits)
			}
			p.show(tabChanges)
			if rows := p.changes(); len(rows) != 3 || rows[2].Label != "a.txt" {
				t.Fatalf("the changes: %+v", rows)
			} else {
				rows[2].Open()
			}
			w.frame()
			d, ok := w.s.panes[w.s.diffTab].pane.(*diffPane)
			if !ok || d.err != "" || d.text == nil || d.text.Added != 1 || d.text.Removed != 1 {
				t.Fatalf("the difference: %+v", d)
			}

			// A file's own commands, and the marks beside its lines.
			w.s.OpenFile(w.at(place + "/a.txt"))
			w.frame()
			w.frame()
			wantKinds(t, "marks", w.document(w.s.fileID(w.at(place+"/a.txt"))), "made 1-1")
			if !w.s.RunCommand("git.last") {
				t.Fatalf("compare: %s", w.s.WhyNot("git.last"))
			}
			w.frame()
			if d := w.s.panes[w.s.diffTab].pane.(*diffPane); d.err != "" || d.text == nil || d.text.Added != 1 {
				t.Errorf("with the last commit: %+v", d)
			}
			w.s.OpenFile(w.at(place + "/a.txt"))
			w.frame()
			if !w.s.RunCommand("git.history") {
				t.Fatalf("history: %s", w.s.WhyNot("git.history"))
			}
			w.frame()
			if p.query.Path != "a.txt" || len(p.commits) != 1 {
				t.Errorf("its history: %+v %d", p.query, len(p.commits))
			}

			// A commit says where it goes.
			dlg := w.ask("commit")
			contains(t, dlg.title, "Commit to main in part")
			w.s.commitText.SetText("Two")
			w.yes()
			contains(t, w.s.message, "Committed to main in part: Two")
			if got := head(t, w.at(place)); got != "Two" {
				t.Errorf("the last commit is %q", got)
			}
			if f := w.at("loose.txt"); w.s.CompareWith(f, "HEAD") {
				t.Error("compared a file that is in no repository")
			}
			if s := gitSays(w.s.project, w.at(place+"/sub/n.txt"), false); s != "" {
				t.Errorf("of nothing: %q", s)
			}
			write(t, w.at(place), map[string]string{"sub/n.txt": "n"})
			if s := gitSays(w.s.project, w.at(place+"/sub/n.txt"), false); s != "It is not in Git." {
				t.Errorf("before it is deleted: %q", s)
			}
		})
	}
}

// TestRepoSeveral: which one of several is worked with.
func TestRepoSeveral(t *testing.T) {
	cfg := t.TempDir()
	w := holding(t, Options{ConfigDir: cfg}, false, "gears", "more/motor")
	mustGit(t, w.at("more/motor"), "checkout", "-qb", "coil")
	w.s.Refresh()
	w.works("nothing says which", "-", "2 repositories")
	if why := w.s.WhyNot("git.commit"); why != "Choose a repository first" {
		t.Errorf("a commit: %q", why)
	}
	w.gitPane() // which offers to choose
	w.press("Choose...")
	if n := len(w.s.palette.hits); n != 2 {
		t.Errorf("%d to choose from", n)
	}
	w.key(0, app.KeyEscape, "")

	w.press("Choose the repository to work with")
	if got := w.lines(); !slices.Equal(got, []string{"Repository", "gears", "motor"}) {
		t.Errorf("the menu: %q", got)
	}
	if it := w.line("motor"); it.Detail != "coil" || it.Checked {
		t.Errorf("motor: %+v", it)
	}
	w.pressMenu("motor")
	w.works("the user's choice", "more/motor", "motor: coil")
	p := w.gitPane()
	if len(p.commits) != 1 || p.repo.Dir != w.at("more/motor") {
		t.Errorf("the window is about %s", p.repo.Dir)
	}

	// The file in front goes first, and the choice in the tree without one.
	w.s.OpenFile(w.at("gears/a.txt"))
	w.works("a file in front", "gears", "gears: main")
	if p.repo.Dir != w.at("gears") {
		t.Errorf("the window stays with %s", p.repo.Dir)
	}
	w.choose("more/motor")
	w.works("the tree beside a file", "gears", "gears: main")
	w.press("Branch main of gears")
	if got := w.lines(); !slices.Equal(got[:5], []string{"Repository", "gears", "motor", "-", "Update..."}) {
		t.Errorf("the menu: %q", got)
	}
	w.pressMenu("motor")
	w.works("the user beside a file", "more/motor", "motor: coil")
	w.s.OpenFile(w.at("loose.txt"))
	w.works("a file in none", "more/motor", "motor: coil")
	w.s.OpenFile(w.at("gears/a.txt"))
	w.works("the file again", "gears", "gears: main")
	w.s.ClosePane("file:loose.txt")
	w.s.ClosePane(w.s.fileID(w.at("gears/a.txt")))
	if d := w.s.diffTab; d != "" {
		w.s.ClosePane(d)
	}
	w.works("no file any more", "gears", "gears: main")
	w.choose("gears")
	w.choose("more/motor")
	w.works("a choice in the tree", "more/motor", "motor: coil")

	// A question stays with its repository, whatever comes to the front.
	dlg := w.ask("commit")
	contains(t, dlg.title, "Commit to coil in motor")
	w.s.commitText.SetText("Wind it")
	w.s.OpenFile(w.at("gears/a.txt"))
	w.frame()
	w.yes()
	contains(t, w.s.message, "Committed to coil in motor: Wind it")
	if a, b := head(t, w.at("more/motor")), head(t, w.at("gears")); a != "Wind it" || b != "Begin" {
		t.Errorf("motor has %q, gears %q", a, b)
	}
	w.works("after it", "gears", "gears: main")

	// So does a menu.
	w.press("Branch main of gears")
	w.s.OpenFile(w.at("more/motor/sub/b.txt"))
	w.pressMenu("Commit...")
	contains(t, w.question().title, "Commit to main in gears")
	w.s.commitText.SetText("Not yet")
	w.key(0, app.KeyEscape, "")

	// Each keeps the message of a commit that was not made.
	write(t, w.at("more/motor"), map[string]string{"a.txt": "three\n"})
	w.s.useRepo(w.at("more/motor"))
	w.s.Refresh()
	w.ask("commit")
	if got := w.s.commitText.Text.Get(); got != "" {
		t.Errorf("motor's message is %q", got)
	}
	w.key(0, app.KeyEscape, "")
	w.s.useRepo(w.at("gears"))
	w.ask("commit")
	if got := w.s.commitText.Text.Get(); got != "Not yet" {
		t.Errorf("gears' message is %q", got)
	}
	w.key(0, app.KeyEscape, "")

	// A branch goes to the one that the list was read of.
	mustGit(t, w.at("gears"), "branch", "try")
	w.s.RunCommand("git.branch")
	w.frame()
	w.pressMenu("try")
	contains(t, w.question().title, "Switch to try in gears")
	contains(t, w.question().text, "The folder gears goes from main to try")
	w.yes()
	if got := strings.TrimSpace(mustGit(t, w.at("gears"), "branch", "--show-current")); got != "try" {
		t.Errorf("gears is on %s", got)
	}

	// The next start goes on with it.
	for _, id := range w.s.TabIDs() {
		w.s.ClosePane(id)
	}
	dir := w.s.project
	w.s.Close()
	w = withGit(t, Options{Project: dir, ConfigDir: cfg})
	w.works("at the next start", "gears", "gears: try")

	// And its name follows a folder that is renamed.
	c := config{dir: cfg}
	if err := c.moveGitPlaces(dir, dir+"-2"); err != nil || c.gitPlace(dir) != "" || c.gitPlace(dir+"-2") != filepath.Join(dir+"-2", "gears") {
		t.Errorf("%v %q", err, c.gitPlace(dir+"-2"))
	}
}

// TestRepoInRepo: a repository with others inside, one of them a submodule.
func TestRepoInRepo(t *testing.T) {
	w := holding(t, Options{}, true)
	w.works("alone", ".", "main") // as ever
	w.press("Branch main")
	if got := w.lines(); got[0] != "Update..." {
		t.Errorf("the menu: %q", got)
	}
	w.key(0, app.KeyEscape, "")
	if it := w.s.gitMenu()[0]; it.Label != "Changes" {
		t.Errorf("the Git menu begins with %q", it.Label)
	}

	part := filepath.Join(filepath.Dir(w.s.project), "part")
	newRepo(t, part, map[string]string{"a.txt": "a\n"})
	mustGit(t, w.s.project, "submodule", "--quiet", "add", "../part", "libs/one")
	mustGit(t, w.s.project, "commit", "-qm", "A part")
	changedRepo(t, w.at("libs/plant")) // a clone in it, named as the project
	w.s.Refresh()
	w.works("the project's own goes first", ".", "plant: main")
	for _, x := range [][3]string{{"libs/one/a.txt", "libs/one", "one: main"}, {"a.txt", ".", "plant: main"}, {"libs/plant/a.txt", "libs/plant", "libs/plant: main"}} {
		w.s.OpenFile(w.at(x[0]))
		w.works(x[0], x[1], x[2])
	}
	if it := w.s.gitMenu()[0]; it.Label != "Repository" || it.Detail != "libs/plant" || len(it.Items) != 3 {
		t.Errorf("the Git menu begins with %+v", it)
	}

	// One that is gone when the answer comes: Git would take the one around it.
	dlg := w.ask("newBranch")
	contains(t, dlg.title, "New branch in libs/plant")
	contains(t, dlg.text, "the folder libs/plant goes over to it")
	dlg.line.SetText("lost")
	if err := os.Rename(w.at("libs/plant/.git"), w.at("libs/plant/was")); err != nil {
		t.Fatal(err)
	}
	w.yes()
	contains(t, w.question().text, "There is no repository in plant any more")
	if got := mustGit(t, w.s.project, "branch", "--list", "lost"); got != "" {
		t.Errorf("the branch was made in the one around it: %q", got)
	}
	w.key(0, app.KeyEscape, "")
	w.s.Refresh()
	w.works("after that", ".", "plant: main")
}

// TestRepoNotAllowed: the question is asked for each, when it is worked with,
// and Git is not run in one before.
func TestRepoNotAllowed(t *testing.T) {
	cfg, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	w := holding(t, Options{ConfigDir: cfg}, false, "gears", "motor")
	dir := w.s.project
	w.s.Close()
	own := filepath.Join(dir, "motor")
	write(t, own, map[string]string{".gitattributes": "*.txt filter=own\n"})
	mustGit(t, own, "config", "filter.own.clean", "touch '"+filepath.ToSlash(marker)+"' && cat")
	ran := func() bool { _, err := os.Stat(marker); return err == nil }

	w = withGit(t, Options{Project: dir, ConfigDir: cfg})
	w.gitPane()
	w.s.useRepo(w.at("gears"))
	w.send(nil)
	if w.s.dialog != nil || ran() {
		t.Fatalf("asked, or run, before it is worked with: %v", ran())
	}
	w.works("the other one", "gears", "gears: main")
	w.s.useRepo(own)
	w.send(nil)
	if d := w.s.dialog; d == nil || d.title != "May Git start programs of the folder motor?" || !strings.Contains(d.text, "filter.own.clean: touch") {
		t.Fatalf("the question: %+v", d)
	}
	w.press("Don't use Git here")
	w.works("not allowed", "motor", "motor")
	if why := w.s.WhyNot("git.commit"); why != "Git is not used here" || ran() {
		t.Errorf("a commit: %q, run %v", why, ran())
	}
	w.s.innerSoon(news{paths: map[string]bool{pathKey(w.at("motor/a.txt")): true}}) // a file changes in it
	if ran() {
		t.Error("run after a change")
	}
	w.press("Repository motor") // from the window's own list
	w.key(0, app.KeyEscape, "")
	w.press("Show them...")
	w.send(nil)
	w.press("Let them run")
	w.send(nil)
	w.works("allowed", "motor", "motor: main")
	if !ran() {
		t.Error("the filter has not run")
	}
}

// TestRepoSynced: a cloud drive's folder in a project that is not in one is
// not searched, and what the tree finds there is read when the user says so.
func TestRepoSynced(t *testing.T) {
	w := holding(t, Options{}, false, "gears", "cloud/deep/motor")
	dir := w.s.project
	w.s.Close()
	t.Setenv("OneDrive", filepath.Join(dir, "cloud"))
	was := runGit
	defer func() { runGit = was }()
	var asked []string
	runGit = func(d string, ignored bool) ([]byte, error) { asked = append(asked, d); return was(d, ignored) }
	w = withGit(t, Options{Project: dir})
	w.works("the search", "gears", "main")
	motor := w.at("cloud/deep/motor")
	w.s.foundRepos(filepath.Dir(motor), map[string][]string{motor: gitDirs(motor)}) // the user expands it
	w.s.useRepo(motor)
	w.gitPane()
	w.works("chosen", "cloud/deep/motor", "motor")
	if slices.Contains(asked, motor) {
		t.Fatal("Git was asked there")
	}
	w.press("Read status")
	w.works("read", "cloud/deep/motor", "motor: main")
}

// TestBranchByItself: the branch shows while nothing with marks is open, after
// a start, for a repository of the project and for one inside it, and is up to
// date when the project comes back to the front.
func TestBranchByItself(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dirs := folders(t, "alpha", "beta")
	changedRepo(t, dirs[0])
	changedRepo(t, filepath.Join(dirs[1], "deep", "motor"))
	x := newSite(t, dirs[0])
	for _, d := range dirs {
		x.win.OpenProject(d)
		x.frame()
		x.s.hide(FilesID)
		x.frame()
	}
	if err := x.win.Close(); err != nil {
		t.Fatal(err)
	}
	x.start(t) // the layouts are kept, what was known of the repositories is not
	for range 2 {
		x.win.OpenProject(dirs[0])
		x.frame()
		x.works("its own", ".", "main")
		x.win.OpenProject(dirs[1])
		x.frame()
		x.works("inside", "deep/motor", "main")
		if x.s.wantsMarks() || x.s.panes[GitID] != nil {
			t.Fatal("something with marks is open")
		}
	}
	mustGit(t, dirs[0], "checkout", "-qb", "round")
	mustGit(t, filepath.Join(dirs[1], "deep", "motor"), "checkout", "-qb", "square")
	x.win.OpenProject(dirs[0])
	x.frame()
	x.works("its own, later", ".", "round")
	x.win.OpenProject(dirs[1])
	x.frame()
	x.works("inside, later", "deep/motor", "square")
}

// TestNoRepoWithoutProject: a window without a project names no repository.
func TestNoRepoWithoutProject(t *testing.T) {
	w := watching(t, Options{})
	w.register(GitTool())
	w.ready()
	if label, _ := w.s.branchText(); label != "" {
		t.Errorf("without a project it says %q", label)
	}
}

// TestRepoLater:one that is made or cloned, moved in, and taken away.
func TestRepoLater(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := filepath.Join(t.TempDir(), "plant")
	write(t, dir, map[string]string{"loose.txt": "l\n", "more/x.txt": "x\n"})
	w := watching(t, Options{Project: dir})
	w.register(GitTool())
	w.s.Refresh()
	w.ready()
	none := func(what string) {
		t.Helper()
		if label, _ := w.s.branchText(); label != "" {
			t.Errorf("%s: %q", what, label)
		}
	}
	none("at the start")
	is := func(what, rel, label string) {
		t.Helper()
		w.within(2*longestRest, what+": "+label, func() bool {
			got, _ := w.s.branchText()
			at, _ := w.s.gitHere()
			return got == label && (rel == "-" || at == w.at(rel))
		})
	}
	elsewhere := filepath.Join(filepath.Dir(dir), "gears")
	changedRepo(t, elsewhere)
	mustGit(t, dir, "clone", "-q", elsewhere, "more/motor")
	if !w.s.watch.none {
		is("cloned", "more/motor", "main")
		w.s.RunCommand("git.branch") // it is used, so it stays when there are more
		w.key(0, app.KeyEscape, "")
		if err := os.Rename(elsewhere, w.at("more/gears")); err != nil {
			t.Fatal(err)
		}
		is("moved in", "more/motor", "motor: main") // it stays with the one
		w.s.useRepo(w.at("more/gears"))
		w.works("chosen", "more/gears", "gears: main")
		w.ready()
		if err := os.RemoveAll(w.at("more/gears")); err != nil {
			t.Fatal(err)
		}
		is("deleted while it is chosen", "more/motor", "main")
		if err := os.RemoveAll(w.at("more/motor")); err != nil {
			t.Fatal(err)
		}
		is("the last one deleted", ".", "")
	}
}

// TestRepoPictures draws the label and the menu with two repositories.
func TestRepoPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	w := holding(t, Options{}, false, "gearbox", "motor")
	dir := w.s.project
	mustGit(t, filepath.Join(dir, "gearbox"), "branch", "wider-teeth")
	mustGit(t, filepath.Join(dir, "motor"), "checkout", "-qb", "coil")
	for _, theme := range []string{"dark", "light"} {
		s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
		for _, x := range []Tool{GitTool(), FileTool(), DiffTool()} {
			if err := s.Register(x); err != nil {
				t.Fatal(err)
			}
		}
		c, err := NewCapture(s, 1100, 620, 1)
		if err != nil {
			t.Skip(err)
		}
		shot := func(name string) {
			t.Helper()
			for range 2 {
				s.Redraw()
				if err := c.Frame(); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Save(filepath.Join(out, "repos-"+name+"-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		c.Frame()
		s.Open(GitID)
		s.Refresh()
		shot("none")
		s.RunCommand("git.branch")
		shot("none-menu")
		s.closeMenu()
		s.OpenFile(filepath.Join(dir, "gearbox", "a.txt"))
		shot("file")
		s.RunCommand("git.branch")
		shot("menu")
		s.closeMenu()
		s.openBar(true)
		s.barTo(2, true)
		shot("git-menu")
		s.closeMenu()
		s.bar = nil
		s.RunCommand("git.commit")
		s.commitText.SetText("Cut the teeth wider")
		shot("commit")
		s.commitText.SetText("")
		c.Close()
		s.Close()
	}
}
