//go:build !js

package workbench

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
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
	d := s.Device()
	const size = 32 << 20
	a := d.CreateBuffer(gpu.BufferCopySrc|gpu.BufferCopyDst, size)
	defer a.Release()
	b := d.CreateBuffer(gpu.BufferCopySrc|gpu.BufferCopyDst, size)
	defer b.Release()
	q := d.Queue()
	defer q.Release()
	busy := func() bool {
		enc := d.CreateCommandEncoder()
		for range 64 {
			enc.CopyBufferToBuffer(a, 0, b, 0, size)
		}
		q.Submit(enc.Finish())
		return win.Repack()
	}
	for i := 1; i < repackPutOff; i++ {
		if busy() || len(did) > 0 {
			t.Fatalf("call %d didn't leave a busy graphics card alone: %q", i, did)
		}
	}
	if !busy() || len(did) != 2 {
		t.Fatalf("a card that is always busy puts it off for good: %q", did)
	}
	did = nil
	if busy() || len(did) > 0 {
		t.Errorf("after that it doesn't wait again: %q", did)
	}
	d.WaitIdle()
	if !win.Repack() {
		t.Error("it did nothing with an idle graphics card")
	}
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
	for range 3 * framesAhead {
		core.BumpRevision()
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		if len(c.ahead) > framesAhead {
			t.Fatalf("%d frames are ahead of the graphics card", len(c.ahead))
		}
	}
}
