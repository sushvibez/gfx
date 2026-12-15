//go:build linux || windows || js

package main

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/play"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// press clicks a toolbar button by its object name.
func (h *harness) press(name string) {
	h.t.Helper()
	o, ok := h.object(name)
	if !ok {
		h.t.Fatalf("no button %s", name)
	}
	h.click(o.Bounds.X+o.Bounds.W/2, o.Bounds.Y+o.Bounds.H/2)
}

// counter stands in for play.NewDrawing: it counts the mesh and light parts
// of each scene the editor makes, and the scenes let go of.
type counter struct {
	meshes, lights map[*play.Scene]*int
	released       int
}

func newCounter() *counter {
	return &counter{meshes: map[*play.Scene]*int{}, lights: map[*play.Scene]*int{}}
}

// of is how many parts a scene has; 0 for one the counter never saw.
func of(m map[*play.Scene]*int, s *play.Scene) int {
	if n, ok := m[s]; ok {
		return *n
	}
	return 0
}

type nopPart struct{ n *int }

func (p nopPart) Update() error { return nil }
func (p nopPart) Destroy()      { *p.n-- }

func (c *counter) drawer(s *play.Scene) func() {
	m, l := new(int), new(int)
	c.meshes[s], c.lights[s] = m, l
	count := func(n *int) play.Maker {
		return func(*play.Scene, content.ID, scene.Node, scenefile.Component) (play.Part, error) {
			*n++
			return nopPart{n}, nil
		}
	}
	s.Handle(scenefile.Mesh{}.Kind(), count(m))
	s.Handle(scenefile.Light{}.Kind(), count(l))
	return func() {
		if *m != 0 || *l != 0 {
			panic("released with parts left")
		}
		c.released++
	}
}

// TestPlayLeavesTheDocument is the acceptance run: Play, step two seconds,
// Stop, and the saved bytes equal those from before; the viewport showed the
// played copy meanwhile and shows the preview again after.
func TestPlayLeavesTheDocument(t *testing.T) {
	h := newHarness(t)
	c := newCounter()
	if err := h.e.SetDrawer(c.drawer); err != nil {
		t.Fatal(err)
	}
	preview := h.e.Shown()
	if of(c.meshes, preview) != 7 || of(c.lights, preview) != 1 {
		t.Fatalf("the preview has %d meshes and %d lights through play, want 7 and 1", of(c.meshes, preview), of(c.lights, preview))
	}
	before, err := h.e.Save()
	if err != nil {
		t.Fatal(err)
	}

	h.press("play")
	if playing, _ := h.e.Playing(); !playing {
		t.Fatal("Play did not start")
	}
	if o, _ := h.object("play"); o.Text != "Stop" {
		t.Errorf("the play button says %q while playing", o.Text)
	}
	run := h.e.Shown()
	if run == preview || of(c.meshes, run) != 7 || of(c.lights, run) != 1 {
		t.Fatalf("the played scene: %p (preview %p), %d meshes, %d lights", run, preview, of(c.meshes, run), of(c.lights, run))
	}
	// What a game does to the played scene stays there.
	crate := content.PathID("sceneeditor/crate")
	n, _ := run.Node(crate)
	run.Tree.SetLocal(n, core.V3(3, 3, 3), core.QuatIdentity(), core.V3(1, 1, 1))
	for range 120 {
		if err := h.e.Step(1.0 / 60); err != nil {
			t.Fatal(err)
		}
	}
	if _, secs := h.e.Playing(); secs < 1.99 || secs > 2.01 {
		t.Errorf("played %v s, want 2", secs)
	}
	if err := h.e.SetPosition(crate, core.V3(1, 1, 1)); err == nil {
		t.Error("an edit went through while playing")
	}

	h.press("play")
	if playing, _ := h.e.Playing(); playing {
		t.Fatal("Stop did not stop")
	}
	if h.e.Shown() != preview {
		t.Error("after Stop the viewport does not show the preview")
	}
	if of(c.meshes, run) != 0 || c.released != 1 {
		t.Errorf("the played scene kept %d meshes; %d scenes released", of(c.meshes, run), c.released)
	}
	after, err := h.e.Save()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("playing changed the document:\n%s\n%s", before, after)
	}
	if p, _ := h.e.Position(crate); !near(p, core.V3(0, 0.8, 0)) {
		t.Errorf("the preview's crate is at %v", p)
	}

	// F5 plays and stops too.
	h.u.SetKeymap(h.e.Keymap())
	h.u.Key(app.KeyEvent{Down: true, Key: app.KeyF5})
	if playing, _ := h.e.Playing(); !playing {
		t.Error("F5 did not play")
	}
	h.u.Key(app.KeyEvent{Down: true, Key: app.KeyF5})
	if playing, _ := h.e.Playing(); playing {
		t.Error("F5 did not stop")
	}
}

// TestPreviewFollowsEdits: an edit moves the preview's node, and a reimport,
// which makes the preview again, lets the old one go.
func TestPreviewFollowsEdits(t *testing.T) {
	h := newHarness(t)
	c := newCounter()
	if err := h.e.SetDrawer(c.drawer); err != nil {
		t.Fatal(err)
	}
	lamp := content.PathID("sceneeditor/lamp")
	if err := h.e.SetPosition(lamp, core.V3(2, 1, 0)); err != nil {
		t.Fatal(err)
	}
	s := h.e.Shown()
	n, _ := s.Node(lamp)
	if got := translation(s.Tree.WorldMatrix(n)); !near(got, core.V3(2, 1, 0)) {
		t.Errorf("the shown lamp is at %v", got)
	}
	released := c.released
	h.e.Undo() // a move, not a rebuild
	if c.released != released {
		t.Error("undoing a move made the preview again")
	}
}

// TestEditorSun: a document without a sun is lit by the editor's in the
// preview, which Save does not write and Play does not play.
func TestEditorSun(t *testing.T) {
	doc, lib := defaultScene()
	doc.Nodes = doc.Nodes[:len(doc.Nodes)-1] // without its sun
	e, err := NewEditor(doc, lib)
	if err != nil {
		t.Fatal(err)
	}
	c := newCounter()
	if err := e.SetDrawer(c.drawer); err != nil {
		t.Fatal(err)
	}
	if of(c.lights, e.Shown()) != 1 {
		t.Errorf("the preview has %d lights, want the editor's sun", of(c.lights, e.Shown()))
	}
	if b, _ := e.Save(); bytes.Contains(b, []byte("editor sun")) {
		t.Error("Save wrote the editor's sun")
	}
	if err := e.Play(); err != nil {
		t.Fatal(err)
	}
	if of(c.lights, e.Shown()) != 0 {
		t.Errorf("the played scene has %d lights, want none", of(c.lights, e.Shown()))
	}
	e.Close()
	if c.released != 2 {
		t.Errorf("Close released %d scenes, want 2", c.released)
	}
}
