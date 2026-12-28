//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/git"
)

// TestGitAsks: a folder whose own Git settings start a program is asked about
// once, nothing runs before the answer, and the answer is kept.
func TestGitAsks(t *testing.T) {
	at := t.TempDir()
	dir, cfg, marker := filepath.Join(at, "p"), filepath.Join(at, "cfg"), filepath.Join(at, "ran")
	newRepo(t, dir, map[string]string{"a.txt": "one\n", ".gitattributes": "*.txt filter=own\n"})
	mustGit(t, dir, "config", "filter.own.clean", "touch '"+filepath.ToSlash(marker)+"' && cat")
	write(t, dir, map[string]string{"a.txt": "two\n"})
	ran := func() bool { _, err := os.Stat(marker); return err == nil }
	begin := func() *window {
		w := open(t, Options{Project: dir, ConfigDir: cfg})
		w.gitPane()
		w.send(nil)
		return w
	}
	asks := func(w *window) bool { return w.s.dialog != nil && strings.HasPrefix(w.s.dialog.title, "May Git start") }

	w := begin()
	if !asks(w) || !strings.Contains(w.s.dialog.text, "filter.own.clean: touch") {
		t.Fatal("not asked")
	}
	w.key(0, app.KeyEscape, "")
	w.s.refreshGit()
	w.send(nil)
	if asks(w) {
		t.Error("asked again right after Cancel")
	}
	if ran() || w.s.git.marks != nil || w.s.git.branch != "" {
		t.Error("Git was asked without a yes")
	}
	if s := gitSays(dir, filepath.Join(dir, "a.txt"), false); !strings.Contains(s, "Git was not asked") {
		t.Errorf("before a file is deleted: %q", s)
	}

	w = begin() // Cancel is not kept
	if !asks(w) {
		t.Fatal("not asked in the next window")
	}
	w.press("Don't use Git here")
	w = begin()
	if asks(w) || ran() {
		t.Error("asked again after a no, or run")
	}
	w.press("Show them...")
	w.send(nil)
	if !asks(w) {
		t.Fatal("the answer cannot be changed")
	}
	w.press("Let them run")
	w.send(nil)
	if m, _ := w.s.markOf(filepath.Join(dir, "a.txt"), false); m != markChanged || w.s.git.branch != "main" || !ran() {
		t.Errorf("allowed: %v on %q, run %v", m, w.s.git.branch, ran())
	}
	w = begin()
	if asks(w) || w.s.git.branch != "main" {
		t.Error("the yes was not kept")
	}

	// Another program is another question.
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "config", "filter.own.clean", "touch  '"+filepath.ToSlash(marker)+"' && cat")
	w.s.refreshGit()
	w.send(nil)
	if !asks(w) || ran() {
		t.Error("another program is not asked about, or runs")
	}
}

// TestGitAnswerMoves: a renamed project is not asked about again, nor is one
// inside it, and an answer for a folder that had the new name before is gone.
func TestGitAnswerMoves(t *testing.T) {
	at := t.TempDir()
	one, two, cfg := filepath.Join(at, "one"), filepath.Join(at, "two"), filepath.Join(at, "cfg")
	newRepo(t, one, map[string]string{"a.txt": "one\n", ".gitattributes": "*.txt filter=own\n"})
	mustGit(t, one, "config", "filter.own.clean", "cat")
	list := []git.Program{{Setting: "filter.own.clean", Command: "cat"}}
	c := config{dir: cfg}
	for _, a := range []gitAnswer{{one, list, true}, {filepath.Join(one, "sub"), list, false}, {two, list, false}, {at, list, false}} {
		if err := c.keepGitAnswer(a); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(one, two); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := MoveProject(cfg, one, two); err != nil {
			t.Fatal(err)
		}
	}
	if err := (git.Repo{Dir: two}).Repair(nil); err != nil {
		t.Errorf("not allowed at once: %v", err)
	}
	var all []gitAnswer
	if err := c.read(gitAnswers, &all); err != nil || len(all) != 3 {
		t.Errorf("%+v, %v", all, err)
	}
	for dir, want := range map[string]bool{two: true, filepath.Join(two, "sub"): false, at: false} {
		if a, ok := c.gitAnswer(dir); !ok || a.Allowed != want {
			t.Errorf("%s: %+v, %v", dir, a, ok)
		}
	}
	w := open(t, Options{Project: two, ConfigDir: cfg})
	w.gitPane()
	w.send(nil)
	if w.s.dialog != nil || w.s.git.branch != "main" {
		t.Errorf("asked again, or no marks: %q", w.s.git.branch)
	}
}

// TestGitAsksPictures keeps pictures of the question where WORKBENCH_SHOTS
// says.
func TestGitAsksPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	dir := filepath.Join(t.TempDir(), "p")
	newRepo(t, dir, map[string]string{"a.txt": "one\n"})
	mustGit(t, dir, "config", "filter.lfs.clean", "git-lfs clean -- %f")
	mustGit(t, dir, "config", "filter.lfs.process", "git-lfs filter-process")
	for _, theme := range []string{"dark", "light"} {
		s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
		c, err := NewCapture(s, 1000, 640, 1)
		if err != nil {
			t.Skip(err)
		}
		s.Open(GitID)
		for range 3 {
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"git-asks-", "git-refused-"} {
			if err := c.Save(filepath.Join(out, name+theme+".png")); err != nil {
				t.Fatal(err)
			}
			if s.dialog != nil {
				s.cancelDialog()
			}
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		c.Close()
		s.Close()
	}
}
