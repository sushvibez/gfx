//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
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
