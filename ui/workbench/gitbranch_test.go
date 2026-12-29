//go:build !js

package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// lines are the labels of the open menu, a separator as "-".
func (w *window) lines() (out []string) {
	w.t.Helper()
	if w.s.menu == nil {
		w.t.Fatal("no menu is open")
	}
	for _, it := range w.s.menu.items {
		label := it.Label
		if label == "" {
			label = "-"
		}
		out = append(out, label)
	}
	return out
}

func (w *window) line(label string) MenuItem {
	w.t.Helper()
	i := slices.Index(w.lines(), label)
	if i < 0 {
		w.t.Fatalf("no %q in %q", label, w.lines())
	}
	return w.s.menu.items[i]
}

// TestBranchMenu: the branch in the title bar opens a menu with what is done
// most, how much there is of it, and the branches used last.
func TestBranchMenu(t *testing.T) {
	plain := open(t, Options{}) // a folder without a repository
	plain.register(GitTool())
	plain.s.Refresh()
	plain.frame()
	if plain.s.gitPill != nil {
		t.Error("a branch without a repository")
	}
	if why := plain.s.WhyNot("git.branch"); why != "Not in a Git repository" {
		t.Errorf("without a repository: %q", why)
	}

	w, run := gitWindow(t, Options{})
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		run("branch", name)
	}
	run("stash", "-qu") // to move between them
	for _, name := range []string{"c", "a", "main"} {
		run("checkout", "-q", name)
	}
	run("stash", "pop", "-q")
	there := filepath.Join(filepath.Dir(w.s.project), "there.git")
	run("clone", "-q", "--bare", ".", there)
	run("remote", "add", "origin", there)
	run("push", "-qu", "origin", "main")
	run("commit", "-qam", "Name the language")
	w.s.Refresh()
	w.frame()

	w.press("Branch main")
	want := []string{"Update...", "Commit...", "Push...", "-", "New branch...", "Switch branch...", "Look for new commits", "-",
		"Used last", "a", "c", "square", "b", "d", "All branches"}
	if got := w.lines(); !slices.Equal(got, want) {
		t.Errorf("the menu is\n%q, not\n%q", got, want)
	}
	if it := w.line("Push..."); it.Disabled || it.Detail != "1 commit" || it.Keys != "Ctrl+Shift+K" {
		t.Errorf("push: %+v", it)
	}
	if it := w.line("Commit..."); it.Disabled || it.Detail != "1 change" {
		t.Errorf("commit: %+v", it)
	}
	if it := w.line("Update..."); it.Disabled || it.Detail != "" {
		t.Errorf("update: %+v", it)
	}
	if it := w.line("square"); it.Detail != "in shapes-square" {
		t.Errorf("a branch of another folder: %+v", it)
	}

	// A click on a branch asks as "Switch branch..." does.
	w.pressMenu("a")
	contains(t, w.question().title, "Switch to a")
	w.yes()
	if got := run("branch", "--show-current"); got != "a" {
		t.Fatalf("it is on %s", got)
	}
	w.s.Refresh()
	w.frame()
	w.press("Branch a")
	if got := w.lines(); got[9] != "main" {
		t.Errorf("after the switch: %q", got)
	}
	if it := w.line("Update..."); it.Why != "It follows no other branch" {
		t.Errorf("update of a branch without an upstream: %+v", it)
	}

	// With the keys: open, down, Enter.
	w.key(0, app.KeyEscape, "")
	if w.s.menu != nil {
		t.Fatal("Esc leaves the menu open")
	}
	w.s.RunCommand("git.branch")
	w.frame()
	if m := w.s.menu; m == nil || m.items[max(m.hl, 0)].Label != "Commit..." { // the first that can be done
		t.Fatalf("from the keyboard: %q", w.lines())
	}
	for w.s.menu.items[w.s.menu.hl].Label != "main" {
		w.key(0, app.KeyDown, "")
	}
	w.key(0, app.KeyEnter, "")
	contains(t, w.question().title, "Switch to main")
	w.yes()

	// A commit in no branch shows its hash.
	run("checkout", "-q", "--detach")
	hash := run("rev-parse", "HEAD")[:7]
	w.s.Refresh()
	w.frame()
	w.press("Commit " + hash + ", in no branch")
	if it := w.line("Push..."); it.Why != "No branch is checked out" {
		t.Errorf("push: %+v", it)
	}
	w.s.closeMenu()
}

func TestBranchMenuPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, run := repository(t)
	run("branch", "try-something-else")
	run("checkout", "-qb", "a-branch-with-a-name-that-is-"+strings.Repeat("far-", 8)+"too-long")
	there := filepath.Join(filepath.Dir(dir), "there.git")
	run("clone", "-q", "--bare", ".", there)
	run("remote", "add", "origin", there)
	run("push", "-qu", "origin", "HEAD")
	run("commit", "-q", "--allow-empty", "-m", "Another")
	for _, theme := range []string{"dark", "light"} {
		s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
		c, err := NewCapture(s, 1100, 560, 1)
		if err != nil {
			t.Skip(err)
		}
		s.Open(GitID)
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		s.RunCommand("git.branch")
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		if err := c.Save(filepath.Join(out, "branch-"+theme+".png")); err != nil {
			t.Fatal(err)
		}
		c.Close()
		s.Close()
	}
}
