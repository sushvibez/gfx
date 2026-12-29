//go:build !js

package workbench

import (
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
)

// gitWindow is a window on a repository whose commits have an author, with
// none of the machine's own settings.
func gitWindow(t *testing.T, o Options) (w *window, run func(args ...string) string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, run := repository(t)
	run("config", "user.name", "Some One")
	run("config", "user.email", "one@example.com")
	o.Project = dir
	w = open(t, o)
	w.register(FileTool(), DiffTool())
	w.gitPane()
	return w, run
}

// ask runs a command of the Git menu and returns the question it leads to.
func (w *window) ask(id string) *dialog {
	w.t.Helper()
	if !w.s.RunCommand("git." + id) {
		w.t.Fatalf("%s is not to be had: %s", id, w.s.WhyNot("git."+id))
	}
	w.frame()
	return w.question()
}

func (w *window) question() *dialog {
	w.t.Helper()
	if w.s.dialog == nil {
		w.t.Fatalf("no question; %q", w.s.message)
	}
	return w.s.dialog
}

func (w *window) yes() {
	w.t.Helper()
	w.question()
	w.s.acceptDialog()
	w.frame()
}

// pickBranchNamed chooses in the list of branches.
func (w *window) pickBranchNamed(id, name string) {
	w.t.Helper()
	if !w.s.RunCommand("git."+id) || w.s.palette == nil {
		w.t.Fatalf("%s: no list of branches", id)
	}
	i := slices.IndexFunc(w.s.palette.hits, func(it paletteItem) bool { return it.title == name })
	if i < 0 {
		w.t.Fatalf("%s: %s is not in %+v", id, name, w.s.palette.hits)
	}
	w.frame()
	w.s.pickPalette(i)
	w.frame()
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("%q is not in %q", p, text)
		}
	}
}

func TestGitMenu(t *testing.T) {
	w := open(t, Options{}) // a folder without a repository
	w.gitPane()
	item := func(label string) MenuItem {
		t.Helper()
		for _, it := range w.s.gitMenu() {
			if it.Label == label {
				return it
			}
		}
		t.Fatalf("no entry %q", label)
		return MenuItem{}
	}
	if it := item("Log"); !it.Disabled || it.Why != "Not in a Git repository" {
		t.Errorf("without a repository: %+v", it)
	}
	if i := slices.IndexFunc(w.s.topMenus(), func(m Menu) bool { return m.Title == "Git" }); i != 2 {
		t.Errorf("the menu has place %d", i)
	}

	w, run := gitWindow(t, Options{})
	before := run("rev-parse", "HEAD") + run("for-each-ref") + run("status", "--porcelain")
	for _, it := range w.s.gitMenu() {
		if it.Label != "" && it.Disabled && it.Why == "" {
			t.Errorf("%q is grey without a reason", it.Label)
		}
	}
	if it := item("Update..."); it.Why != "It follows no other branch" {
		t.Errorf("pull: %+v", it)
	}
	if it := item("History of this file"); it.Why != "No file is open or chosen" {
		t.Errorf("history: %+v", it)
	}
	w.s.OpenFile(filepath.Join(w.s.project, "notes.txt"))
	w.frame()
	if it := item("Compare this file with the last commit"); it.Why != "It is in no commit yet" {
		t.Errorf("a new file: %+v", it)
	}
	w.s.OpenFile(filepath.Join(w.s.project, "src", "round", "circle.go"))
	w.frame()
	if it := item("Undo the changes in this file..."); it.Why != "It has no changes" {
		t.Errorf("undo: %+v", it)
	}
	w.s.OpenFile(filepath.Join(w.s.project, "go.mod"))
	w.frame()
	w.s.RunCommand("git.last")
	w.frame()
	d, ok := w.s.panes[w.s.diffTab].pane.(*diffPane)
	if !ok || d.text == nil || d.text.Added != 2 || d.Title() != "go.mod (since the last commit)" {
		t.Errorf("the last commit: %+v", d)
	}
	hash := strings.TrimSpace(run("rev-parse", "HEAD"))
	if !w.s.CompareWith(filepath.Join(w.s.project, "go.mod"), hash) {
		t.Error("a file of the repository is not compared")
	}
	w.frame()
	if d, ok = w.s.panes[w.s.diffTab].pane.(*diffPane); !ok || d.text == nil || d.text.Added != 2 || d.Title() != "go.mod (since "+hash[:8]+")" {
		t.Errorf("a commit by its name: %+v", d)
	}
	if w.s.CompareWith(filepath.Join(filepath.Dir(w.s.project), "x"), hash) {
		t.Error("a file of another folder is compared")
	}
	p := w.gitPane()
	for id, tab := range map[string]gitTab{"changes": tabChanges, "log": tabLog, "compare": tabCompare, "branches": tabLog, "worktrees": tabWorktrees} {
		w.s.RunCommand("git." + id)
		w.frame()
		if p.tab != tab {
			t.Errorf("%s shows %d", id, p.tab)
		}
	}
	if after := run("rev-parse", "HEAD") + run("for-each-ref") + run("status", "--porcelain"); after != before {
		t.Error("what only reads has changed the repository")
	}
}

func TestGitCommit(t *testing.T) {
	w, run := gitWindow(t, Options{})
	d := w.ask("commit")
	if d.title != "Commit to main" {
		t.Fatalf("the question: %+v", d)
	}
	w.yes()
	if w.question().wrong == "" {
		t.Fatal("a commit without a message")
	}
	w.typed("Name the language")
	w.key(0, app.KeyEnter, "") // a line break, not the answer
	w.typed("More")
	w.find("1 of 2 files, as in the folder now")
	w.press("go.mod")
	w.yes()
	if w.question().wrong != "Tick a file." {
		t.Errorf("without a file: %q", w.s.dialog.wrong)
	}
	w.press("go.mod")
	w.key(0, app.KeyEnter, "c")
	if w.s.dialog != nil || run("log", "-1", "--format=%B") != "Name the language\nMore" || run("status", "--porcelain") != "?? notes.txt" {
		t.Fatalf("after the commit: %+v\n%s\n%s", w.s.dialog, run("log", "-1", "--format=%B"), run("status", "--porcelain"))
	}

	// What is staged is taken alone, unless the user chooses the files.
	write(t, w.s.project, map[string]string{"go.mod": "module shapes\n", "src/square.go": "package square\n"})
	run("add", "go.mod")
	w.s.Refresh()
	w.ask("commit")
	if w.s.commitText.Text.Get() != "" {
		t.Error("the old message is still there")
	}
	w.find("1 file, as when staged")
	w.typed("Staged")
	w.s.cancelDialog()
	w.ask("commit")
	if w.s.commitText.Text.Get() != "Staged" {
		t.Error("the message was lost with Cancel")
	}
	w.yes()
	if got := run("show", "--name-only", "--format=%s"); got != "Staged\n\ngo.mod" {
		t.Errorf("staged: %s", got)
	}

	// A hook is asked about first; when it refuses, the message stays.
	hook := filepath.Join(w.s.project, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho the square is not round\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	w.s.Refresh()
	d = w.ask("commit")
	contains(t, d.title+d.text, "May Git start programs", "pre-commit")
	if !d.careful {
		t.Error("Enter lets the programs run")
	}
	w.yes()
	w.typed("Square it")
	head := run("rev-parse", "HEAD")
	w.yes()
	d = w.question()
	contains(t, d.title+d.wrong, "Commit to main", "square is not round")
	if w.s.commitText.Text.Get() != "Square it" || run("rev-parse", "HEAD") != head {
		t.Error("after a commit that was refused")
	}
}

func TestGitBranches(t *testing.T) {
	log, broken := "", error(nil)
	w, run := gitWindow(t, Options{GitInUse: func(*Workbench) string { return "Somebody works here." },
		Log: func(line string) error { log += line + "\n"; return broken }})
	d := w.ask("newBranch")
	contains(t, d.text, "It begins where main is now", "Somebody works here.")
	w.typed("two words")
	w.yes()
	if w.question().wrong == "" {
		t.Fatal("a bad name")
	}
	d.line.SetText("oval")
	w.yes()
	if run("branch", "--show-current") != "oval" || run("status", "--porcelain") != "M go.mod\n?? notes.txt" {
		t.Fatal("a new branch: " + run("status", "--porcelain", "--branch"))
	}
	run("commit", "-qam", "Name the language")
	w.s.Refresh()

	w.pickBranchNamed("switch", "main")
	d = w.question()
	contains(t, d.text, "from oval to main", "1 file changes", "Somebody works here.")
	w.yes()
	if run("branch", "--show-current") != "main" {
		t.Fatal("not switched")
	}

	// A branch with commits that would be lost takes two answers, and says how
	// it can be had back. Enter is Cancel in both questions.
	hash := run("rev-parse", "oval")
	w.pickBranchNamed("delete", "oval")
	d = w.question()
	contains(t, d.text, "1 commit that no other", "Name the language", "merge the branch first")
	if !d.careful {
		t.Error("Enter goes on")
	}
	w.yes()
	d = w.question()
	contains(t, d.title+d.text, "Delete oval and 1 commit?", "is nowhere else", "Name the language", "will be gone")
	if !d.careful || d.yes != "Delete 1 commit" {
		t.Errorf("careful %v, %q", d.careful, d.yes)
	}
	w.key(0, app.KeyEnter, "")
	w.frame()
	if run("rev-parse", "oval") != hash || log != "" {
		t.Fatal("Enter deletes")
	}
	lose := func() {
		w.pickBranchNamed("delete", "oval")
		w.yes()
		w.yes()
	}
	broken = errors.New("the disk is full")
	lose()
	contains(t, w.question().text, "he branch stays", "disk is full")
	w.yes()
	if run("rev-parse", "oval") != hash {
		t.Fatal("deleted without a line in the log")
	}
	broken, log = nil, ""
	lose()
	d = w.question()
	back := "git branch oval " + hash
	contains(t, d.title+d.text, "oval is deleted", hash, back, "log of tests")
	contains(t, log, "oval", "1 commit", back)
	if run("branch", "--list", "oval") != "" {
		t.Error("not deleted")
	}
	copied := ""
	old := copyText
	copyText = func(s string) { copied = s }
	defer func() { copyText = old }()
	w.press("Copy the command")
	w.frame()
	if copied != back || w.s.dialog != nil {
		t.Errorf("copied %q", copied)
	}
	run(strings.Fields(back)[1:]...)
	w.s.Refresh()

	w.pickBranchNamed("merge", "oval")
	d = w.question()
	contains(t, d.text, "main gets 1 commit, and 1 file", "only moves forward", "nothing is sent")
	w.yes()
	if run("log", "-1", "--format=%s") != "Name the language" {
		t.Fatal("not merged")
	}
	w.pickBranchNamed("delete", "oval")
	d = w.question()
	if !d.careful {
		t.Error("Enter deletes")
	}
	w.yes()
	if run("branch", "--list", "oval") != "" {
		t.Error("not deleted")
	}

	// One that is checked out elsewhere is shown where it is.
	w.pickBranchNamed("switch", "square")
	contains(t, w.question().text, "shapes-square")
	w.s.cancelDialog()

	// Work in no commit is not written over, and a conflict is not begun.
	run("checkout", "-q", "-b", "other", "HEAD~1")
	write(t, w.s.project, map[string]string{"go.mod": "module other\n"})
	run("commit", "-qam", "Another name")
	run("checkout", "-q", "main")
	write(t, w.s.project, map[string]string{"go.mod": "module mine\n"})
	w.s.Refresh()
	head := run("rev-parse", "HEAD")
	w.pickBranchNamed("switch", "other")
	contains(t, w.question().text, "changes in no commit", "go.mod", "Nothing has changed.")
	w.yes()
	run("checkout", "-q", "--", "go.mod")
	w.s.Refresh()
	w.pickBranchNamed("merge", "other")
	contains(t, w.question().text, "the same places", "go.mod", "was not begun")
	w.yes()
	if run("rev-parse", "HEAD") != head || run("branch", "--show-current") != "main" || run("status", "--porcelain") != "?? notes.txt" {
		t.Error("the repository was changed")
	}
}

func TestGitRemote(t *testing.T) {
	w, run := gitWindow(t, Options{})
	there := filepath.Join(filepath.Dir(w.s.project), "there.git")
	run("clone", "-q", "--bare", ".", there)
	run("remote", "add", "origin", there)
	run("commit", "-qam", "Name the language")
	w.s.Refresh()
	d := w.ask("push")
	contains(t, d.title+d.text, "Push main", "origin", "there.git", "Name the language", "in no commit stays here")
	w.yes()
	if run("ls-remote", "origin", "refs/heads/main") != run("rev-parse", "main")+"\trefs/heads/main" {
		t.Fatalf("not sent: %q", w.s.message)
	}
	w.s.Refresh()
	if why := w.s.WhyNot("git.push"); why != "Nothing to push" {
		t.Errorf("after the push: %q", why)
	}

	// Somebody else sends a commit.
	other := filepath.Join(filepath.Dir(w.s.project), "other")
	run("clone", "-q", there, other)
	write(t, other, map[string]string{"hers.txt": "x\n"})
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "From elsewhere"}, {"push", "-q"}} {
		run(append([]string{"-C", other}, args...)...)
	}
	w.s.RunCommand("git.fetch") // the first time it hears of square too
	w.frame()
	contains(t, w.s.message, "2 branches have new commits at origin")
	w.s.RunCommand("git.fetch")
	w.frame()
	contains(t, w.s.message, "Nothing new at origin")
	if why := w.s.WhyNot("git.push"); why != "Update first" {
		t.Errorf("push: %q", why)
	}
	d = w.ask("pull")
	contains(t, d.text, "main gets 1 commit", "From elsewhere")
	if run("log", "-1", "--format=%s") != "Name the language" {
		t.Fatal("pulled before the answer")
	}
	w.yes()
	if run("log", "-1", "--format=%s") != "From elsewhere" {
		t.Error("not pulled")
	}
	contains(t, w.ask("pull").text, "has everything")
}

func TestGitCompare(t *testing.T) {
	at := time.Date(2020, 1, 2, 3, 4, 13, 0, time.UTC) // the merge's
	w, run := gitWindow(t, Options{GitSince: func(*Workbench) []GitMoment { return []GitMoment{{"the agent began", at}} }})
	run("checkout", "-qb", "work")
	run("commit", "-qam", "Name the language")
	w.s.Refresh()
	w.s.RunCommand("git.compare")
	w.frame()
	p := w.s.panes[GitID].pane.(*gitPane)
	x := &p.cmp
	if x.name != "main" || x.c.NHere != 1 || x.c.NThere != 0 || len(x.c.Files) != 2 {
		t.Fatalf("against main: %+v", x)
	}
	if got := x.summary(); got != "1 commit only here, 2 files differ" {
		t.Error(got)
	}
	// It follows the folder.
	write(t, w.s.project, map[string]string{"more.txt": "x\n"})
	w.s.Refresh()
	w.frame()
	if len(x.c.Files) != 3 {
		t.Errorf("after a change: %+v", x.c.Files)
	}
	x.rows.Selected = [2]string{"file", "go.mod"}
	p.HandleKey(app.KeyEvent{Down: true, Key: app.KeyEnter})
	w.frame()
	if d := w.s.panes[w.s.diffTab].pane.(*diffPane); d.text == nil || d.text.Added != 2 {
		t.Errorf("the difference: %+v", d)
	}
	w.gitPane()
	// Another branch, and a moment.
	w.press("Compare with")
	w.pressMenu("square")
	if x.name != "square" || x.c.NHere != 3 || x.c.NThere != 0 {
		t.Errorf("against square: %+v", x)
	}
	w.press("Compare with")
	w.pressMenu("Since the agent began")
	if x.err != "" || x.c.NHere != 1 || x.c.Here[0].Subject != "Name the language" {
		t.Errorf("since then: %+v", x)
	}
	p.showCommit(run("rev-parse", "HEAD"))
	w.frame()
	if p.tab != tabLog || p.detail.Subject != "Name the language" {
		t.Errorf("in the log: %+v", p.detail)
	}
}

// pressMenu chooses an entry of the open menu.
func (w *window) pressMenu(label string) {
	w.t.Helper()
	if w.s.menu == nil {
		w.t.Fatal("no menu is open")
	}
	for _, it := range w.s.menu.items {
		if it.Label == label {
			w.s.closeMenu()
			it.Run()
			w.frame()
			return
		}
	}
	w.t.Fatalf("no entry %q", label)
}

func TestGitUndo(t *testing.T) {
	w, run := gitWindow(t, Options{})
	file := filepath.Join(w.s.project, "go.mod")
	w.s.OpenFile(file)
	w.frame()
	d := w.ask("undo")
	contains(t, d.title+d.text, "go.mod", "only when you save it")
	w.yes()
	f := w.s.pane(w.s.fileID(file)).pane.(*filePane)
	if f.doc.String() != "module shapes\n" || !f.doc.Dirty() {
		t.Fatalf("the text: %q", f.doc.String())
	}
	if b, _ := os.ReadFile(file); string(b) != "module shapes\n\ngo 1.27\n" {
		t.Error("the file was written")
	}
	if _, ok := f.doc.Buffer().Undo(); !ok || f.doc.String() != "module shapes\n\ngo 1.27\n" {
		t.Errorf("Undo: %q", f.doc.String())
	}
	if run("status", "--porcelain", "go.mod") != "M go.mod" {
		t.Error("the status")
	}
}

// TestGitMenuScreens draws the menu, a commit, a merge and a comparison.
// WORKBENCH_SHOTS keeps the pictures.
func TestGitMenuScreens(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, run := repository(t)
	run("remote", "add", "origin", "https://example.com/shapes.git")
	run("checkout", "-qb", "oval")
	write(t, dir, map[string]string{"src/oval/area.go": "package oval\n", "src/oval/size.go": "package oval\n"})
	run("add", "src")
	run("commit", "-qm", "Add the oval")
	run("checkout", "-q", "main")
	write(t, dir, map[string]string{"src/round/circle.go": "package round\n", "docs/a-rather-long-name-for-a-file-about-circles.md": "# Circles\n"})
	run("add", "src")
	hash := run("rev-parse", "oval")
	doomed := func(answers int) func(*Workbench) { // "oval", as far as the answers lead
		return func(s *Workbench) {
			run("branch", "-f", "oval", hash)
			s.RunCommand("git.delete")
			s.pickPalette(slices.IndexFunc(s.palette.hits, func(it paletteItem) bool { return it.title == "oval" }))
			for range answers {
				s.acceptDialog()
			}
		}
	}
	defer run("branch", "-f", "oval", hash)
	for _, look := range []string{"dark", "light"} {
		for name, show := range map[string]func(s *Workbench){
			"delete-1": doomed(0), "delete-2": doomed(1), "delete-3": doomed(2),
			"menu": func(s *Workbench) { s.openBar(true); s.barTo(2, true) },
			"commit": func(s *Workbench) {
				s.RunCommand("git.commit")
				s.commitText.SetText("Measure the circle again")
			},
			"commit-files": func(s *Workbench) {
				s.RunCommand("git.commit")
				s.dialog.view(500)
				s.dialog.check()
				s.commitText.SetText("")
			},
			"push": func(s *Workbench) { s.RunCommand("git.push") },
			"merge": func(s *Workbench) {
				s.RunCommand("git.merge")
				s.pickPalette(0)
			},
			"branches": func(s *Workbench) { s.RunCommand("git.switch") },
			"compare": func(s *Workbench) {
				p := s.openGit()
				p.cmp.with = "square"
				p.show(tabCompare)
			},
		} {
			t.Run(name+"-"+look, func(t *testing.T) {
				s := New(withTools(Options{Project: dir, Theme: look, Sync: true, GitInUse: func(*Workbench) string {
					return "An agent is at work in this folder and will see the files change."
				}}))
				defer s.Close()
				for _, x := range []Tool{FileTool(), DiffTool()} {
					if err := s.Register(x); err != nil {
						t.Fatal(err)
					}
				}
				c, err := NewCapture(s, 1200, 800, 1)
				if err != nil {
					t.Skip("no GPU to draw with: ", err)
				}
				defer c.Close()
				c.Frame()
				s.Open(GitID)
				c.Frame()
				if name == "commit-files" {
					run("reset", "-q")
					defer run("add", "src")
					s.Refresh()
				}
				show(s)
				s.Redraw()
				c.Frame()
				if err := c.Frame(); err != nil {
					t.Fatal(err)
				}
				img, err := c.Image()
				if err != nil {
					t.Fatal(err)
				}
				if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
					f, err := os.Create(filepath.Join(out, "gitmenu-"+name+"-"+look+".png"))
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
}

// One job at a time, which shows and holds up closing.
func TestGitJob(t *testing.T) {
	w, _ := gitWindow(t, Options{})
	stopped := false
	w.s.gitJob = &gitJob{doing: "Sending main to origin", stop: func() { stopped = true }}
	w.frame()
	if why := w.s.WhyNot("git.commit"); why != "Git is at work" {
		t.Error(why)
	}
	contains(t, w.s.busy(""), "Sending main to origin")
	w.press("Sending main to origin...")
	w.yes()
	if !stopped {
		t.Error("not stopped")
	}
	w.s.gitJob = nil
}
