//go:build !js

package workbench

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// heavyPane has a content that outlives it, and things in graphics memory.
type heavyPane struct {
	demoPane
	did *[]string
	err error
}

func (p *heavyPane) TabClosed()       { *p.did = append(*p.did, "tab closed") }
func (p *heavyPane) LetGo()           { *p.did = append(*p.did, "let go") }
func (p *heavyPane) MakeAgain() error { *p.did = append(*p.did, "again"); return p.err }

func heavyTool(did *[]string, err error) Tool {
	return Tool{ID: canvasID, Title: "Canvas", New: func(c Context) (Pane, error) {
		return &heavyPane{demoPane{id: c.ID, title: "Canvas", s: c.Shell}, did, err}, nil
	}}
}

// TestTabCloser: a pane hears of the user closing its tab, and not of the end
// of its project.
func TestTabCloser(t *testing.T) {
	var did []string
	w := open(t, Options{})
	w.register(heavyTool(&did, nil))
	w.s.Open(canvasID)
	w.frame()
	w.s.ClosePane(canvasID)
	w.frame()
	if !slices.Equal(did, []string{"tab closed"}) {
		t.Errorf("closing the tab: %q", did)
	}
	did = nil
	w.s.Open(canvasID)
	w.frame()
	w.s.OpenProject(t.TempDir())
	w.frame()
	if len(did) != 0 {
		t.Errorf("another project: %q", did)
	}
}

// TestWindowRepack: the window looks the same after it, and a pane that could
// not make its things again says why.
func TestWindowRepack(t *testing.T) {
	var did []string
	win, err := NewWindow(WindowConfig{Project: t.TempDir(), New: func(project string) (*Workbench, error) {
		s := New(withTools(Options{Project: project, Sync: true}))
		return s, s.Register(heavyTool(&did, errors.New("no memory for the picture")))
	}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewWindowCapture(win, 900, 500, 1)
	if err != nil {
		t.Skip(err)
	}
	defer c.Close()
	s := win.Current()
	s.Open(canvasID)
	picture := func() []byte {
		core.BumpRevision()
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		img, err := c.Image()
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	before := picture()
	win.Repack()
	if !slices.Equal(did, []string{"let go", "again"}) {
		t.Errorf("the pane: %q", did)
	}
	if s.message != "no memory for the picture" {
		t.Errorf("it says %q", s.message)
	}
	s.message = ""
	if !bytes.Equal(before, picture()) {
		t.Error("the window looks different")
	}
}
