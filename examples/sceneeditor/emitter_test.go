//go:build linux || windows || js

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

// The emitter in the editor without a GPU (roadmap G3-30): selecting it,
// what the inspector shows, edits through the inspector's fields, save,
// undo and redo, and what is refused. emitter_gpu_test.go has the preview.

var sparksNode = content.PathID("sceneeditor/sparks")

// writeEmitter writes an emitter source into a fresh directory.
func writeEmitter(t *testing.T, p particles.EmitterParams) string {
	t.Helper()
	b, err := render.EncodeEmitter(p)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "sparks.emitter.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// readEmitter decodes an emitter source.
func readEmitter(t *testing.T, path string) particles.EmitterParams {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := render.DecodeEmitter(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// selectInOutliner clicks an object's row in the outliner.
func (h *harness) selectInOutliner(label string) {
	h.t.Helper()
	var row ui.Object
	for _, o := range h.u.Objects() {
		if o.Name == "outline-row" && strings.Contains(o.Text, label) {
			row = o
		}
	}
	if row.Name == "" {
		h.t.Fatalf("the outliner lists no %s", label)
	}
	h.click(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
}

// emitterFieldsText is what the inspector's emitter fields show.
func (h *harness) emitterFieldsText() string {
	var out []string
	for _, f := range h.e.emFields {
		out = append(out, f.Text.Get())
	}
	return strings.Join(out, " ")
}

// changedLines counts the lines of b that are not the same line of a.
func changedLines(a, b []byte) int {
	al, bl := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	if len(al) != len(bl) {
		return -1
	}
	n := 0
	for i := range al {
		if al[i] != bl[i] {
			n++
		}
	}
	return n
}

// TestEditorEmitterEditSaveUndo: the designer's edit. The emitter is
// selected in the outliner and the inspector shows its rate and bounds;
// a new rate and two new bounds typed into the fields are in the open
// resource, in what the preview is given and in what Save writes, and
// nothing else of the resource changed; Ctrl+S writes the source file,
// which then holds the edited values and differs from the old file in
// those three lines alone; each edit is one step of the editor's history,
// undone and redone by Ctrl+Z and Ctrl+Y.
func TestEditorEmitterEditSaveUndo(t *testing.T) {
	orig := defaultEmitter()
	path := writeEmitter(t, orig)
	before, _ := os.ReadFile(path)
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())

	// Nothing of the emitter is in the inspector until it is selected.
	h.e.Select(content.PathID("sceneeditor/lamp"))
	h.layout()
	if _, ok := h.object("inspector-emitter"); ok || h.u.FocusID("emitter-rate") {
		t.Fatal("the inspector shows emitter fields for the lamp")
	}
	h.selectInOutliner("sparks")
	if h.e.Selected() != sparksNode {
		t.Fatalf("the outliner click selected %q", h.e.Outline.Selected)
	}
	if _, ok := h.object("inspector-emitter"); !ok {
		t.Fatal("the inspector has no emitter section for the sparks")
	}
	if got := h.emitterFieldsText(); got != "240 -1.5 0 -1.5 1.5 1.5 1.5" {
		t.Fatalf("the inspector shows rate and bounds %q", got)
	}

	h.typeInto("emitter-rate", "450")
	h.typeInto("emitter-hi-y", "2.5")
	h.typeInto("emitter-lo-x", "-2")
	want := orig
	want.Rate, want.BoundsLo, want.BoundsHi = 450, [3]float32{-2, 0, -1.5}, [3]float32{1.5, 2.5, 1.5}
	if o, ok := h.object("inspector-status"); ok {
		t.Fatalf("the edits left the status %q", o.Text)
	}
	if got := *h.e.Emitters[sparksEmitterID]; got != want {
		t.Fatalf("the open resource is %+v, want %+v", got, want)
	}
	if got := h.emitterFieldsText(); got != "450 -2 0 -1.5 1.5 2.5 1.5" {
		t.Fatalf("after the edits the inspector shows %q", got)
	}
	prev := h.e.EmitterPreviews()
	if len(prev) != 1 || prev[0].Node != sparksNode || prev[0].Asset != sparksEmitterID || prev[0].Params != want {
		t.Fatalf("the preview is given %+v, want the edited resource on the sparks node", prev)
	}
	if o := prev[0].Origin; !near(o, core.V3(1.2, 0, 1.6)) {
		t.Fatalf("the preview's emitter stands at %v, want the node's place", o)
	}
	b, err := h.e.SaveEmitter(sparksEmitterID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := render.DecodeEmitter(b); err != nil || got != want {
		t.Fatalf("Save writes %+v (%v), want %+v", got, err, want)
	}

	// Not saved yet: the file is as it was. Ctrl+S, from inside the field
	// the last edit left the focus in, writes it.
	if now, _ := os.ReadFile(path); !bytes.Equal(now, before) {
		t.Fatal("the source file changed before a save")
	}
	h.ctrl('s', false)
	if got := readEmitter(t, path); got != want {
		t.Fatalf("the saved source holds %+v, want %+v", got, want)
	}
	after, _ := os.ReadFile(path)
	if n := changedLines(before, after); n != 3 {
		t.Fatalf("the save changed %d lines of the source, want the rate's and the two bounds':\n%s", n, after)
	}
	if o, ok := h.object("inspector-status"); !ok || o.Text != "saved sparks.emitter.json" {
		t.Fatalf("after the save the status is %+v", o)
	}
	h.ctrl('s', false)
	if o, _ := h.object("inspector-status"); o.Text != "nothing to save" {
		t.Fatalf("a second save with nothing changed: status %q", o.Text)
	}

	// History: three steps, the last undone first.
	if n := len(h.e.hist.done); n != 3 {
		t.Fatalf("the three edits made %d history steps", n)
	}
	h.u.FocusID("") // out of the field, where Ctrl+Z is the field's own
	h.layout()
	h.ctrl('z', false)
	step := want
	step.BoundsLo[0] = -1.5
	if got := *h.e.Emitters[sparksEmitterID]; got != step {
		t.Fatalf("after one undo the resource is %+v, want %+v", got, step)
	}
	if got := h.emitterFieldsText(); got != "450 -1.5 0 -1.5 1.5 2.5 1.5" {
		t.Fatalf("after one undo the inspector shows %q", got)
	}
	if got := h.e.EmitterPreviews()[0]; got.Params != step || got.Rev == prev[0].Rev {
		t.Fatalf("after one undo the preview is given %+v (revision %d, was %d)", got.Params, got.Rev, prev[0].Rev)
	}
	h.ctrl('y', false)
	if got := *h.e.Emitters[sparksEmitterID]; got != want {
		t.Fatalf("after redo the resource is %+v, want %+v", got, want)
	}
	h.ctrl('z', false)
	h.ctrl('z', false)
	h.ctrl('z', false)
	if got := *h.e.Emitters[sparksEmitterID]; got != orig {
		t.Fatalf("after three undos the resource is %+v, want the original", got)
	}
	if h.e.Undo() {
		t.Error("a fourth undo found another step")
	}
	// Saved again, the file is the one the test began with, byte for byte.
	h.ctrl('s', false)
	if now, _ := os.ReadFile(path); !bytes.Equal(now, before) {
		t.Fatalf("the source after undoing everything and saving:\n%s\nwant\n%s", now, before)
	}
	// A new edit clears what could be redone, as a move does.
	h.typeInto("emitter-rate", "100")
	if h.e.Redo() {
		t.Error("redo after a new edit")
	}
}

// TestEditorEmitterRefusesBadInput: a field that is not a number, a
// negative rate, bounds turned inside out: nothing changes, no history
// step is made, the status says why and the field shows the value again.
func TestEditorEmitterRefusesBadInput(t *testing.T) {
	path := writeEmitter(t, defaultEmitter())
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	h.selectInOutliner("sparks")
	for _, c := range []struct{ field, text, why string }{
		{"emitter-rate", "abc", "not a number"},
		{"emitter-rate", "NaN", "not finite"},
		{"emitter-rate", "-5", "rate -5 is negative"},
		{"emitter-rate", "1e99", "not a number"},
		{"emitter-lo-y", "3", "the bounds are inverted"},
		{"emitter-hi-x", "-1.75", "the bounds are inverted"},
		{"emitter-hi-z", "Inf", "not finite"},
	} {
		h.typeInto(c.field, c.text)
		if got := *h.e.Emitters[sparksEmitterID]; got != defaultEmitter() {
			t.Fatalf("%s %q changed the resource to %+v", c.field, c.text, got)
		}
		if o, ok := h.object("inspector-status"); !ok || !strings.Contains(o.Text, c.why) || !strings.Contains(o.Text, c.text) {
			t.Errorf("%s %q: status %+v, want one that says %q", c.field, c.text, o, c.why)
		}
		if got := h.emitterFieldsText(); got != "240 -1.5 0 -1.5 1.5 1.5 1.5" {
			t.Errorf("%s %q: the inspector shows %q, want the resource again", c.field, c.text, got)
		}
	}
	if n := len(h.e.hist.done); n != 0 {
		t.Errorf("refused edits made %d history steps", n)
	}
	h.ctrl('s', false)
	if o, _ := h.object("inspector-status"); o.Text != "nothing to save" {
		t.Errorf("a save after refused edits: status %q", o.Text)
	}
	// The limits of what is taken: a rate of zero, a flat box.
	h.typeInto("emitter-rate", "0")
	h.typeInto("emitter-hi-y", "0")
	if got := *h.e.Emitters[sparksEmitterID]; got.Rate != 0 || got.BoundsHi[1] != 0 {
		t.Errorf("a rate of zero and a flat box: %+v", got)
	}
	// The capacity is the resource's own.
	p := defaultEmitter()
	p.Capacity = 64
	if err := h.e.SetEmitter(sparksEmitterID, p); err == nil {
		t.Error("SetEmitter changed the capacity")
	}
	if err := h.e.SetEmitter(content.PathID("nowhere"), p); err == nil {
		t.Error("SetEmitter of a resource that is not open")
	}
}

// TestEditorEmitterSceneFile: a saved scene keeps the emitter node and
// the resource it names; opened again (as -scene opens it) its emitter is
// read from <id>.emitter.json beside it, Ctrl+S writes both files, and a
// scene whose emitter has no such file does not open.
func TestEditorEmitterSceneFile(t *testing.T) {
	h := newHarness(t)
	b, err := h.e.Save()
	if err != nil {
		t.Fatal(err)
	}
	doc, err := scenefile.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	var node *scenefile.Node
	for i := range doc.Nodes {
		if doc.Nodes[i].ID == sparksNode {
			node = &doc.Nodes[i]
		}
	}
	if node == nil {
		t.Fatal("the saved scene lacks the sparks")
	}
	if id, ok := emitterOf(node); !ok || id != sparksEmitterID || !near(node.Pos, core.V3(1.2, 0, 1.6)) {
		t.Fatalf("the saved sparks node: %+v", node)
	}

	dir := t.TempDir()
	scenePath := filepath.Join(dir, "scene.json")
	e, err := NewEditor(doc, map[content.ID]*scenefile.Doc{shelfSceneID: shelfScene(0.6)})
	if err != nil {
		t.Fatal(err)
	}
	e.SavePath = scenePath
	emPath := filepath.Join(dir, sparksEmitterID.String()+".emitter.json")
	if err := openEmitters(e, scenePath, "", false); err == nil || !strings.Contains(err.Error(), sparksEmitterID.String()) {
		t.Fatalf("a scene whose emitter has no file opened: %v", err)
	}
	p := defaultEmitter()
	p.Rate = 75
	text, _ := render.EncodeEmitter(p)
	if err := os.WriteFile(emPath, text, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := openEmitters(e, scenePath, "", false); err != nil {
		t.Fatal(err)
	}
	e.Select(sparksNode)
	if id, got, ok := e.SelectedEmitter(); !ok || id != sparksEmitterID || got != p {
		t.Fatalf("the reopened scene's emitter: %+v (%v)", got, ok)
	}
	p.Rate = 90
	if err := e.SetEmitter(sparksEmitterID, p); err != nil {
		t.Fatal(err)
	}
	wrote, err := e.SaveFiles()
	if err != nil || len(wrote) != 2 || wrote[0] != scenePath || wrote[1] != emPath {
		t.Fatalf("SaveFiles wrote %v (%v), want the scene and the emitter", wrote, err)
	}
	if got := readEmitter(t, emPath); got != p {
		t.Fatalf("the saved emitter is %+v", got)
	}
	if sb, err := os.ReadFile(scenePath); err != nil || !bytes.Equal(sb, b) {
		t.Fatalf("the scene written is not the scene saved (%v)", err)
	}
	// A source that is not an emitter file is refused by name.
	if err := os.WriteFile(emPath, []byte(`{"version": 1, "rate": -1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := e.OpenEmitterFile(sparksEmitterID, emPath); err == nil || !strings.Contains(err.Error(), emPath) || !strings.Contains(err.Error(), "rate -1 is negative") {
		t.Fatalf("a bad emitter file opened: %v", err)
	}
	if got := *e.Emitters[sparksEmitterID]; got != p {
		t.Fatalf("the refused file replaced the open resource: %+v", got)
	}
}
