//go:build linux || windows

package workbench

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

func TestNewProjectForm(t *testing.T) {
	in := t.TempDir()
	if err := os.MkdirAll(filepath.Join(in, "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	put := func(dir, name string) error {
		return os.WriteFile(filepath.Join(dir, "main.txt"), []byte(name), 0o600)
	}
	started := ""
	o := Options{Project: filepath.Join(in, "old"), NewProjects: &NewProjects{
		Kinds: []ProjectKind{{Name: "Empty", About: "A folder."},
			{Name: "Text", About: "One file.", Make: put, Open: func(string) string { return "main.txt" }},
			{Name: "Broken", About: "It fails.", Make: func(string, string) error { return errors.New("no such thing") }}},
		Goal: "What is it for?", StartTitle: "Start the helper", StartWhy: "It gets this text.", MaxText: 200,
		Text:  func(name string, k ProjectKind, goal string) string { return name + ", " + k.Name + ": " + goal },
		Start: func(s *Workbench, text string) { started = s.Project() + "|" + text },
	}}
	_, err := exec.LookPath("git")
	hasGit := err == nil

	t.Run("plain", func(t *testing.T) {
		w := open(t, o)
		w.s.RunCommand("project.new")
		w.frame()
		w.typed("old")
		w.key(0, app.KeyEnter, "")
		if w.s.dialog == nil || w.s.dialog.wrong == "" {
			t.Fatal("a folder that is there was accepted")
		}
		w.key(0, app.KeyBackspace, "")
		w.typed("er")
		w.key(0, app.KeyEnter, "")
		dir := filepath.Join(in, "oler")
		if !SamePath(w.s.Project(), dir) {
			t.Fatalf("%s is open", w.s.Project())
		}
		if _, err := os.Stat(filepath.Join(dir, ".git", "HEAD")); (err == nil) != hasGit {
			t.Errorf("the repository: %v", err)
		}
		if started != "" {
			t.Errorf("started without being asked: %s", started)
		}
	})
	t.Run("all", func(t *testing.T) {
		w := open(t, o)
		w.register(FileTool())
		w.s.RunCommand("project.new")
		w.frame()
		w.typed("fresh")
		w.press("Text")
		if hasGit {
			w.press("Git repository")
		}
		w.press("Start the helper")
		w.press("Create")
		dir := filepath.Join(in, "fresh")
		if want := dir + "|fresh, Text:"; started != want {
			t.Errorf("started with %q, want %q", started, want)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			t.Error("a repository that was not wanted")
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "main.txt")); string(b) != "fresh" {
			t.Errorf("the file: %q", b)
		}
		if l := w.tabs(); len(l) != 1 {
			t.Errorf("tabs %q", l)
		}
	})
	t.Run("broken", func(t *testing.T) {
		started = ""
		w := open(t, o)
		w.s.RunCommand("project.new")
		w.frame()
		w.typed("half")
		w.press("Broken")
		w.press("Start the helper")
		w.press("Create")
		if w.s.dialog == nil || !strings.Contains(w.s.dialog.text, "no such thing") || started != "" {
			t.Errorf("a failure: %+v, started %q", w.s.dialog, started)
		}
	})
}

// TestFillText: what the user has changed in the text stays.
func TestFillText(t *testing.T) {
	w := open(t, Options{Project: t.TempDir(), NewProjects: &NewProjects{Text: func(name string, _ ProjectKind, _ string) string { return "for " + name }}})
	f := &newForm{name: ui.NewInput("a"), goal: ui.NewInput(""), text: ui.NewInput("")}
	w.s.fillText(f)
	f.name.SetText("b")
	if w.s.fillText(f); f.text.Text.Get() != "for b" {
		t.Errorf("%q", f.text.Text.Get())
	}
	f.text.SetText("mine")
	f.name.SetText("c")
	if w.s.fillText(f); f.text.Text.Get() != "mine" {
		t.Errorf("%q", f.text.Text.Get())
	}
}
