//go:build linux || windows

package workbench

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

type ownDiff struct {
	c       Context
	spec    git.Spec
	changed int
}

func (d *ownDiff) ID() string                  { return d.c.ID }
func (d *ownDiff) Title() string               { return DiffTitle(d.spec) }
func (d *ownDiff) View() ui.Element            { return ui.Div() }
func (d *ownDiff) SetFocused(bool)             {}
func (d *ownDiff) HandleKey(app.KeyEvent) bool { return false }
func (d *ownDiff) Close() error                { return nil }
func (d *ownDiff) DiffChanged()                { d.changed++ }

// TestDiffer: a kind of file has its own way to show what changed, from
// wherever that is asked for, and its lines are a click away.
func TestDiffer(t *testing.T) {
	w, run := gitWindow(t, Options{})
	if err := w.s.Register(Tool{ID: "mods", Title: "Modules", Icon: "diff", Hidden: true, New: func(c Context) (Pane, error) {
		spec, ask, err := c.Shell.OpenDiff(c)
		if ask {
			t.Error("the folder is not in a cloud drive")
		}
		return &ownDiff{c: c, spec: spec}, err
	}}); err != nil {
		t.Fatal(err)
	}
	w.s.SetDiffer(".MOD", "mods")
	w.gitPane()
	file := filepath.Join(w.s.project, "go.mod")
	w.s.OpenFile(file)
	w.frame()
	w.s.RunCommand("git.last")
	w.frame()
	own := w.s.diffTab
	d, ok := w.s.panes[own].pane.(*ownDiff)
	if !ok || d.spec != (git.Spec{Which: git.Since, Hash: "HEAD", Path: "go.mod"}) || d.Title() != "go.mod (since the last commit)" {
		t.Fatalf("the menu: %+v", d)
	}
	n := d.changed
	w.s.differPace = pace{}
	w.s.Refresh()
	if d.changed != n+1 {
		t.Errorf("it was told %d times", d.changed-n)
	}

	// The file tree offers it for a file that has changed.
	has := map[string]bool{}
	for _, r := range w.s.pane(FilesID).pane.(*files).list() {
		if r.Menu == nil {
			continue
		}
		for _, it := range r.Menu() {
			if it.Label == "Compare with the last commit" {
				has[r.Label] = true
				w.s.ShowTextDiff(git.Spec{Which: git.Staged, Path: "x"})
				it.Run()
			}
		}
	}
	w.frame()
	if !has["go.mod"] || has["README.md"] || w.s.diffTab != own {
		t.Errorf("the tree: %v, %s", has, w.s.diffTab)
	}
	d = w.s.panes[own].pane.(*ownDiff)

	// The lines take over the tab, and the drawing takes it back.
	w.s.ShowTextDiff(d.spec)
	w.frame()
	x, ok := w.s.panes[w.s.diffTab].pane.(*diffPane)
	if !ok || x.text == nil || x.text.Added != 2 || w.s.panes[own] != nil {
		t.Fatalf("the lines: %+v", x)
	}
	w.press("Show what changed without the lines")
	if w.s.diffTab != own {
		t.Errorf("back: %s", w.s.diffTab)
	}

	// Another kind has its lines, and so does this one without its tool.
	hash := strings.TrimSpace(run("rev-parse", "HEAD"))
	w.s.CompareWith(filepath.Join(w.s.project, "README.md"), hash)
	w.frame()
	if _, ok := w.s.panes[w.s.diffTab].pane.(*diffPane); !ok {
		t.Error("another kind")
	}
	w.s.SetDiffer(".mod", "nothing")
	w.s.CompareWith(file, hash)
	w.frame()
	if _, ok := w.s.panes[w.s.diffTab].pane.(*diffPane); !ok {
		t.Error("a tool that is not there")
	}
}
