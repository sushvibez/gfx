//go:build linux || windows || js

package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// dragAcross drags an object from its drawn centre through steps screen
// points, as the viewport would, and returns where it ended.
func (h *harness) dragAcross(id content.ID, steps [][2]float32) {
	h.dragFrom(id, translation(h.e.World(id)), steps)
}

// dragFrom is dragAcross grabbing the object at a world point.
func (h *harness) dragFrom(id content.ID, at core.Vec3, steps [][2]float32) {
	w, hh := h.v3.Size()
	vp, _ := h.cam.ViewProj(w, hh)
	r := h.vp.Rect()
	x, y := h.screenOf(at)
	if !h.e.BeginDrag(vp, x-r.X, y-r.Y, float32(w), float32(hh)) || h.e.Selected() != id {
		h.t.Fatalf("drag did not start on %s (selected %q)", id, h.e.Outline.Selected)
	}
	for _, s := range steps {
		h.e.DragTo(vp, x-r.X+s[0], y-r.Y+s[1], float32(w), float32(hh))
	}
	h.e.EndDrag()
	h.layout()
}

func (h *harness) ctrl(r rune, shift bool) {
	h.u.Key(app.KeyEvent{Down: true, Ctrl: true, Shift: shift, Rune: r})
	h.layout()
}

// TestEditorDragUndoesInOneStep: a drag of many moves is one transaction —
// one Ctrl+Z puts the object (and the saved data) back where the drag
// began, and Ctrl+Y puts it where the drag ended.
func TestEditorDragUndoesInOneStep(t *testing.T) {
	h := newHarness(t)
	h.u.SetKeymap(h.e.Keymap())
	lamp := content.PathID("sceneeditor/lamp")
	start, _ := h.e.Position(lamp)
	h.dragAcross(lamp, [][2]float32{{5, 0}, {12, 3}, {20, 6}, {31, 9}, {40, 12}})
	end, _ := h.e.Position(lamp)
	if near(start, end) || end.Y != start.Y {
		t.Fatalf("the drag moved the lamp from %v to %v (want a move across its plane)", start, end)
	}
	if len(h.e.hist.done) != 1 {
		t.Fatalf("the drag made %d history steps, want 1", len(h.e.hist.done))
	}
	h.ctrl('z', false)
	if p, _ := h.e.Position(lamp); !near(p, start) {
		t.Errorf("after one undo the lamp is at %v, want %v", p, start)
	}
	if s := saved(t, h.e, lamp); !near(s.Pos, start) {
		t.Errorf("saved after undo %v, want %v", s.Pos, start)
	}
	if h.e.Undo() {
		t.Error("a second undo found another step")
	}
	h.ctrl('y', false)
	if p, _ := h.e.Position(lamp); !near(p, end) {
		t.Errorf("after redo the lamp is at %v, want %v", p, end)
	}
	if s := saved(t, h.e, lamp); !near(s.Pos, end) {
		t.Errorf("saved after redo %v, want %v", s.Pos, end)
	}
	// Ctrl+Shift+Z is redo too; a new edit clears what could be redone.
	h.ctrl('z', false)
	h.ctrl('z', true)
	if p, _ := h.e.Position(lamp); !near(p, end) {
		t.Errorf("Ctrl+Shift+Z: the lamp is at %v, want %v", p, end)
	}
	h.ctrl('z', false)
	if err := h.e.SetPosition(lamp, core.V3(0, 1, 0)); err != nil {
		t.Fatal(err)
	}
	if h.e.Redo() {
		t.Error("redo after a new edit")
	}
}

// TestEditorFieldEditUndoKeepsTextUndo: an inspector edit is one step;
// Ctrl+Z in a focused field is the field's own text undo (ui), not the
// editor's.
func TestEditorFieldEditUndoKeepsTextUndo(t *testing.T) {
	h := newHarness(t)
	h.u.SetKeymap(h.e.Keymap())
	lamp := content.PathID("sceneeditor/lamp")
	h.e.Select(lamp)
	h.layout()
	h.typeInto("pos-x", "3")
	if p, _ := h.e.Position(lamp); p.X != 3 {
		t.Fatalf("x %v", p.X)
	}
	h.ctrl('z', false) // focus is still in the field: its text undo
	if p, _ := h.e.Position(lamp); p.X != 3 {
		t.Errorf("Ctrl+Z in the field undid the editor's move (x %v)", p.X)
	}
	h.u.FocusID("") // nothing focused
	if !h.e.Undo() {
		t.Fatal("no editor step to undo")
	}
	if p, _ := h.e.Position(lamp); p.X != 1.6 {
		t.Errorf("after undo x %v, want 1.6", p.X)
	}
}

// writeScene writes a scene document for the editor to reimport.
func writeScene(t *testing.T, path string, d *scenefile.Doc) {
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestEditorReimportKeepsReferencesAndOverrides: the shelf scene changes
// on disk and is reimported. Its nodes keep their IDs — the selection and
// the document's override still name them — the overridden board stays
// where the override put it while the frame takes the new version's
// position, a node the new version adds appears, and undo and redo swap
// the versions back and forth. A version that drops the overridden node
// is refused and changes nothing.
func TestEditorReimportKeepsReferencesAndOverrides(t *testing.T) {
	h := newHarness(t)
	src := filepath.Join(t.TempDir(), "shelf.scene.json")
	writeScene(t, src, shelfScene(0.6))
	h.e.Sources[shelfSceneID] = src

	shelf := content.PathID("sceneeditor/shelf")
	inner := func(s string) content.ID {
		return scenefile.InstanceNodeID(shelf, content.PathID("sceneeditor/shelf/"+s))
	}
	board, frame, box := inner("board"), inner("frame"), inner("box")

	// A local override: move the instanced board.
	moved := core.V3(0, 1.2, 0.3)
	if err := h.e.SetPosition(board, moved); err != nil {
		t.Fatal(err)
	}
	ownerSaved := saved(t, h.e, shelf)
	inst, _ := instanceOf(&ownerSaved)
	if len(inst.Overrides) != 1 || inst.Overrides[0].Node != content.PathID("sceneeditor/shelf/board") {
		t.Fatalf("saved overrides %+v", inst.Overrides)
	}
	h.e.Select(box)
	boxWorld := translation(h.e.World(box))

	// The source changes: the frame moves, the board's default height
	// changes, and a bracket is added.
	v2 := shelfScene(1.0)
	v2.Nodes[0].Pos = core.V3(0, 0.9, 0)
	v2.Nodes = append(v2.Nodes, scenefile.Node{ID: content.PathID("sceneeditor/shelf/bracket"), Name: "bracket",
		Pos: core.V3(0.5, 0.4, 0.2), Rot: core.QuatIdentity(), Scale: core.V3(0.1, 0.1, 0.1),
		Components: []scenefile.Component{scenefile.Mesh{Asset: content.PathID("meshes/cube.gltf")}}})
	writeScene(t, src, v2)
	if err := h.e.Reimport(shelfSceneID); err != nil {
		t.Fatal(err)
	}
	h.layout()
	if h.e.Selected() != box {
		t.Errorf("selection after reimport %q, want the box %s", h.e.Outline.Selected, box)
	}
	if p, _ := h.e.Position(board); !near(p, moved) {
		t.Errorf("the overridden board is at %v, want the override %v", p, moved)
	}
	if p, _ := h.e.Position(frame); !near(p, core.V3(0, 0.9, 0)) {
		t.Errorf("the frame is at %v, want the new version's (0, 0.9, 0)", p)
	}
	if _, ok := h.e.Object(inner("bracket")); !ok {
		t.Error("the bracket the new version adds is missing")
	}
	if w := translation(h.e.World(box)); !near(w, boxWorld) {
		t.Errorf("the box (on the overridden board) moved from %v to %v", boxWorld, w)
	}
	if s := saved(t, h.e, shelf); len(s.Components) != 1 {
		t.Errorf("saved shelf components %+v", s.Components)
	}

	if !h.e.Undo() {
		t.Fatal("no reimport to undo")
	}
	if p, _ := h.e.Position(frame); !near(p, core.V3(0, 0.8, 0)) {
		t.Errorf("after undo the frame is at %v, want the old version's", p)
	}
	if _, ok := h.e.Object(inner("bracket")); ok {
		t.Error("after undo the bracket is still there")
	}
	if p, _ := h.e.Position(board); !near(p, moved) {
		t.Errorf("after undo the board is at %v, want the override", p)
	}
	if !h.e.Redo() {
		t.Fatal("no reimport to redo")
	}
	if _, ok := h.e.Object(inner("bracket")); !ok {
		t.Error("after redo the bracket is missing")
	}

	// A version without the board would orphan the override: refused.
	v3 := shelfScene(1.0)
	v3.Nodes = []scenefile.Node{v3.Nodes[0]}
	writeScene(t, src, v3)
	if err := h.e.Reimport(shelfSceneID); err == nil {
		t.Error("a version that drops the overridden board was reimported")
	}
	if _, ok := h.e.Object(inner("bracket")); !ok {
		t.Error("the refused reimport changed the scene")
	}

	// Undoing the board's move (the reimports first) removes the override
	// rather than pinning the old value.
	for h.e.Undo() {
	}
	if s := saved(t, h.e, shelf); len(func() []scenefile.Override { i, _ := instanceOf(&s); return i.Overrides }()) != 0 {
		t.Errorf("after undoing everything the shelf still has overrides: %+v", s.Components)
	}
	if p, _ := h.e.Position(board); !near(p, core.V3(0, 0.6, 0.3)) {
		t.Errorf("after undoing everything the board is at %v", p)
	}
}

// TestEditorDragInstancedNodeIsAnOverride: dragging a node an instance
// brings writes an override, in one step, and undo removes it.
func TestEditorDragInstancedNodeIsAnOverride(t *testing.T) {
	h := newHarness(t)
	shelf := content.PathID("sceneeditor/shelf")
	frame := scenefile.InstanceNodeID(shelf, content.PathID("sceneeditor/shelf/frame"))
	// Grab the frame above the board, which hides its centre.
	h.dragFrom(frame, translation(h.e.World(frame)).Add(core.V3(0, 0.6, 0)), [][2]float32{{-10, 0}, {-25, 4}})
	s := saved(t, h.e, shelf)
	inst, _ := instanceOf(&s)
	if len(inst.Overrides) != 1 || inst.Overrides[0].Pos == nil {
		t.Fatalf("after the drag the shelf's overrides are %+v", inst.Overrides)
	}
	if h.e.Library[shelfSceneID].Nodes[0].Pos != core.V3(0, 0.8, 0) {
		t.Error("the drag changed the instanced scene itself")
	}
	if !h.e.Undo() {
		t.Fatal("nothing to undo")
	}
	s = saved(t, h.e, shelf)
	if inst, _ := instanceOf(&s); len(inst.Overrides) != 0 {
		t.Errorf("undo left overrides %+v", inst.Overrides)
	}
}
