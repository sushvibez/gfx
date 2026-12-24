//go:build linux || windows || js

package main

import (
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/examples/internal/orbit"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

// harness is the editor's UI without a GPU: the viewport element sizes a
// View3D with no device, which is all picking needs.
type harness struct {
	t   *testing.T
	e   *Editor
	u   *ui.UI
	v3  *render.View3D
	vp  *ui.Viewport3DEl
	cam *orbit.Camera
}

func newHarness(t *testing.T) *harness { return newHarnessEmitter(t, "") }

// newHarnessEmitter is newHarness with the scene's emitter opened from a
// source file, as -emitter does ("": the built-in sparks, unsaved).
func newHarnessEmitter(t *testing.T, emitterPath string) *harness {
	doc, lib := defaultScene()
	e, err := NewEditor(doc, lib)
	if err != nil {
		t.Fatal(err)
	}
	if err := openEmitters(e, "", emitterPath, false); err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, e: e, v3: render.NewView3D(nil, nil, gpu.TextureFormat(gpu.FormatRGBA8Unorm)),
		cam: &orbit.Camera{Target: core.V3(0, 0.5, 0), Distance: 7, Yaw: 0.6, Pitch: 0.45}}
	h.vp = ui.Viewport3D(h.v3).Grow().OnTap(func(x, y float32) {
		w, hh := h.v3.Size()
		vp, _ := h.cam.ViewProj(w, hh)
		if id, ok := e.PickScreen(vp, x, y, float32(w), float32(hh)); ok {
			e.Select(id)
		}
	})
	h.u = ui.New(&render.Renderer2D{}, nil, func() ui.Element { return e.View(h.vp) })
	h.layout()
	return h
}

func (h *harness) layout() { h.u.Layout(1100, 680) }

func (h *harness) click(x, y float32) {
	h.u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, X: x, Y: y, Button: 1}, {Kind: app.MouseUp, X: x, Y: y, Button: 1}})
	h.layout()
}

// screenOf is where a world point appears in the window.
func (h *harness) screenOf(p core.Vec3) (float32, float32) {
	w, hh := h.v3.Size()
	vp, _ := h.cam.ViewProj(w, hh)
	c := vp.MulVec4(core.Vec4{X: p.X, Y: p.Y, Z: p.Z, W: 1})
	r := h.vp.Rect()
	return r.X + (c.X/c.W+1)/2*float32(w), r.Y + (1-c.Y/c.W)/2*float32(hh)
}

// typeInto replaces a field's text by typing, then presses Enter.
func (h *harness) typeInto(field, text string) {
	if !h.u.FocusID(field) {
		h.t.Fatalf("no field %s", field)
	}
	h.u.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: 'a'})
	for _, r := range text {
		h.u.Key(app.KeyEvent{Down: true, Rune: r})
	}
	h.u.Key(app.KeyEvent{Down: true, Key: app.KeyEnter})
	h.layout()
}

func (h *harness) object(name string) (ui.Object, bool) {
	for _, o := range h.u.Objects() {
		if o.Name == name {
			return o, true
		}
	}
	return ui.Object{}, false
}

func translation(m core.Mat4) core.Vec3 { return core.V3(m[12], m[13], m[14]) }

func near(a, b core.Vec3) bool {
	d := a.Sub(b)
	return d.Dot(d) < 1e-8
}

// saved decodes what Save writes and returns the node.
func saved(t *testing.T, e *Editor, id content.ID) scenefile.Node {
	b, err := e.Save()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := scenefile.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range doc.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("saved document lacks %s", id)
	return scenefile.Node{}
}

// TestEditorPickEditPreviewAndSaveAgree: the acceptance run. Click the
// lamp in the viewport (picked by stable ID), type a new x into the
// inspector, and the viewport's draw, the preview tree and the saved
// document all hold that value.
func TestEditorPickEditPreviewAndSaveAgree(t *testing.T) {
	h := newHarness(t)
	lamp := content.PathID("sceneeditor/lamp")
	x, y := h.screenOf(translation(h.e.World(lamp)))
	h.click(x, y)
	if h.e.Selected() != lamp || h.e.Outline.Selected != lamp.String() {
		t.Fatalf("the click at the lamp selected %q", h.e.Outline.Selected)
	}
	if o, ok := h.object("inspector-name"); !ok || o.Text != "lamp" {
		t.Fatalf("inspector shows %+v", o)
	}

	h.typeInto("pos-x", "2.5")
	want := core.V3(2.5, 1, -0.8)
	if n, _ := h.e.Node(lamp); !near(n.Pos, want) {
		t.Errorf("document position %v, want %v", n.Pos, want)
	}
	if p, _ := h.e.Position(lamp); !near(p, want) {
		t.Errorf("preview tree position %v, want %v", p, want)
	}
	var drawn core.Vec3
	for _, d := range h.e.Preview() {
		if d.ID == lamp {
			drawn = translation(d.World)
			if !d.Selected {
				t.Error("the viewport does not draw the lamp as selected")
			}
		}
	}
	if !near(drawn, want) {
		t.Errorf("the viewport draws the lamp at %v, want %v", drawn, want)
	}
	if s := saved(t, h.e, lamp); !near(s.Pos, want) {
		t.Errorf("saved position %v, want %v", s.Pos, want)
	}
	// The lamp is where the viewport now picks it.
	h.e.Select(content.PathID("sceneeditor/ground"))
	x, y = h.screenOf(drawn)
	h.click(x, y)
	if h.e.Selected() != lamp {
		t.Errorf("clicking the moved lamp selected %q", h.e.Outline.Selected)
	}
}

// TestEditorOutlinerSelectsChildAndEditsLocal: a child selected in the
// outliner edits its local position; the preview's world transform is the
// parent's composed with it and the saved data holds the local value.
func TestEditorOutlinerSelectsChildAndEditsLocal(t *testing.T) {
	h := newHarness(t)
	crate, table := content.PathID("sceneeditor/crate"), content.PathID("sceneeditor/table")
	var row ui.Object
	for _, o := range h.u.Objects() {
		if o.Name == "outline-row" && strings.Contains(o.Text, "crate") {
			row = o
		}
	}
	if row.Name == "" {
		t.Fatal("the outliner lists no crate")
	}
	h.click(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
	if h.e.Selected() != crate {
		t.Fatalf("outliner click selected %q", h.e.Outline.Selected)
	}
	h.typeInto("pos-y", "1.25")
	local := core.V3(0, 1.25, 0)
	if s := saved(t, h.e, crate); !near(s.Pos, local) || s.Parent != table {
		t.Errorf("saved crate %v (parent %v), want local %v under the table", s.Pos, s.Parent, local)
	}
	wantWorld := h.e.World(table).MulPoint(local)
	if got := translation(h.e.World(crate)); !near(got, wantWorld) {
		t.Errorf("preview world %v, want the table's transform of %v = %v", got, local, wantWorld)
	}
}

// TestEditorRefusesBadInput: a field that is not a finite number changes
// nothing and shows the position again.
func TestEditorRefusesBadInput(t *testing.T) {
	h := newHarness(t)
	lamp := content.PathID("sceneeditor/lamp")
	h.e.Select(lamp)
	h.layout()
	before := saved(t, h.e, lamp).Pos
	for _, bad := range []string{"abc", "NaN", "1e99"} {
		h.typeInto("pos-z", bad)
		if s := saved(t, h.e, lamp); s.Pos != before {
			t.Errorf("%q changed the saved position to %v", bad, s.Pos)
		}
		if o, ok := h.object("inspector-status"); !ok || !strings.Contains(o.Text, bad) {
			t.Errorf("%q: status %+v", bad, o)
		}
	}
	if got := h.e.fields[2].Text.Get(); got != "-0.8" {
		t.Errorf("the z field shows %q, want the position again", got)
	}
}
