//go:build linux || windows || js

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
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
		{"emitter-rate", "1e99", "too large for a float32"},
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

// typeOnly types into a field and does not press Enter.
func (h *harness) typeOnly(field, text string) {
	h.t.Helper()
	if !h.u.FocusID(field) {
		h.t.Fatalf("no field %s", field)
	}
	h.u.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: 'a'})
	for _, r := range text {
		h.u.Key(app.KeyEvent{Down: true, Rune: r})
	}
	h.layout()
}

func (h *harness) status() string {
	o, _ := h.object("inspector-status")
	return o.Text
}

// TestEditorSaveAppliesTypedFields: what is on screen is what Ctrl+S
// saves (roadmap G3-30, review round 1). A number typed into a field of
// the inspector and not entered is applied by the save as Enter would
// apply it, one step of the history each, an emitter's field and a
// position's alike, several at once in the inspector's order. One that
// is refused refuses the save: nothing is written, not even an edit that
// was entered before, the status says which field and why and that
// nothing was saved, the refused field shows the value again and a field
// typed after it keeps what was typed. A save straight after an undo,
// with no frame between, applies nothing (the fields still show what was
// undone, and that is not typing).
func TestEditorSaveAppliesTypedFields(t *testing.T) {
	path := writeEmitter(t, defaultEmitter())
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	h.e.SavePath = filepath.Join(t.TempDir(), "scene.json")
	h.selectInOutliner("sparks")

	// An emitter's field.
	h.typeOnly("emitter-rate", "450")
	if got := h.e.Emitters[sparksEmitterID].Rate; got != 240 {
		t.Fatalf("typed and not entered, the rate is %v", got)
	}
	h.ctrl('s', false)
	if got := readEmitter(t, path).Rate; got != 450 || h.status() != "saved scene.json sparks.emitter.json" || len(h.e.hist.done) != 1 {
		t.Fatalf("typed 450, Ctrl+S: the file holds rate %v, the status is %q, %d history steps", got, h.status(), len(h.e.hist.done))
	}
	// A second save has nothing typed: no step, and the emitter is not written again.
	h.ctrl('s', false)
	if h.status() != "saved scene.json" || len(h.e.hist.done) != 1 {
		t.Errorf("a second save: status %q, %d history steps", h.status(), len(h.e.hist.done))
	}

	// A position's field, and two fields at once.
	h.typeOnly("pos-x", "2.5")
	h.typeOnly("emitter-hi-y", "3")
	h.typeOnly("emitter-lo-z", "-2.25")
	h.ctrl('s', false)
	doc, err := os.ReadFile(h.e.SavePath)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := scenefile.Decode(doc)
	if err != nil {
		t.Fatal(err)
	}
	var x float32
	for _, n := range saved.Nodes {
		if n.ID == sparksNode {
			x = n.Pos.X
		}
	}
	got := readEmitter(t, path)
	if x != 2.5 || got.BoundsHi[1] != 3 || got.BoundsLo[2] != -2.25 || got.Rate != 450 || len(h.e.hist.done) != 4 {
		t.Fatalf("three fields typed, Ctrl+S: the scene holds x %v, the emitter hi y %v and lo z %v, %d history steps (want 2.5, 3, -2.25 and 4)",
			x, got.BoundsHi[1], got.BoundsLo[2], len(h.e.hist.done))
	}
	if txt := h.emitterFieldsText(); txt != "450 -1.5 0 -2.25 1.5 3 1.5" {
		t.Errorf("the inspector after the save: %q", txt)
	}

	// A refused field refuses the save, the entered edit with it.
	before, _ := os.ReadFile(path)
	h.typeInto("emitter-hi-x", "4")
	h.typeOnly("emitter-rate", "abc")
	h.typeOnly("emitter-hi-z", "7")
	steps := len(h.e.hist.done)
	h.ctrl('s', false)
	st := h.status()
	if !strings.Contains(st, `rate "abc" refused`) || !strings.HasSuffix(st, "; nothing was saved") {
		t.Errorf("a bad number typed, Ctrl+S: status %q", st)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, before) {
		t.Errorf("a refused save wrote the emitter:\n%s", now)
	}
	if txt := h.emitterFieldsText(); txt != "450 -1.5 0 -2.25 4 3 7" || len(h.e.hist.done) != steps || h.e.Emitters[sparksEmitterID].BoundsHi[2] != 1.5 {
		t.Errorf("after the refusal the inspector shows %q (want the rate again and the 7 still typed), %d history steps (were %d)", txt, len(h.e.hist.done), steps)
	}
	// The next save: the rate field shows the value, the 7 is still typed.
	h.ctrl('s', false)
	if got := readEmitter(t, path); got.BoundsHi != [3]float32{4, 3, 7} || h.status() != "saved scene.json sparks.emitter.json" {
		t.Errorf("the save after it: bounds %v, status %q", got.BoundsHi, h.status())
	}
	// A bad position refuses the save too.
	h.typeOnly("pos-y", "up")
	h.ctrl('s', false)
	if st := h.status(); !strings.Contains(st, `"up" is not a position`) || !strings.HasSuffix(st, "; nothing was saved") {
		t.Errorf("a bad position typed, Ctrl+S: status %q", st)
	}

	// Undo and save in one frame: the fields still show the undone
	// values, and the save must not take them for typing.
	h.u.FocusID("")
	h.layout()
	steps = len(h.e.hist.done)
	h.u.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: 'z'})
	h.u.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: 's'})
	h.layout()
	if got := readEmitter(t, path); got.BoundsHi[2] != 1.5 || len(h.e.hist.done) != steps-1 {
		t.Errorf("Ctrl+Z and Ctrl+S in one frame: the file holds hi z %v (want the undone 1.5), %d history steps (want %d)", got.BoundsHi[2], len(h.e.hist.done), steps-1)
	}
}

// TestEditorSaveWritesWholeFilesAndGoesOn: a save replaces a file whole
// (a temporary file beside it, renamed over it: none is left behind, and
// a file that cannot be replaced holds what it held), and a file that
// cannot be written does not stop the others. The status names what was
// not saved, with the reason, before what was; an emitter that was not
// written is written by the next save that can.
func TestEditorSaveWritesWholeFilesAndGoesOn(t *testing.T) {
	path := writeEmitter(t, defaultEmitter())
	dir := filepath.Dir(path)
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	h.selectInOutliner("sparks")
	only := func(where string, names ...string) {
		t.Helper()
		ents, err := os.ReadDir(where)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range ents {
			got = append(got, e.Name())
		}
		if strings.Join(got, " ") != strings.Join(names, " ") {
			t.Errorf("%s holds %v, want %v (a temporary file left behind?)", where, got, names)
		}
	}

	// The scene cannot be written (its directory is not there); the
	// emitter can, and is.
	sceneDir := filepath.Join(t.TempDir(), "scenes")
	h.e.SavePath = filepath.Join(sceneDir, "scene.json")
	h.typeInto("emitter-rate", "600")
	h.ctrl('s', false)
	st := h.status()
	if !strings.HasPrefix(st, "not saved: scene.json (") || !strings.HasSuffix(st, "); saved sparks.emitter.json") || readEmitter(t, path).Rate != 600 {
		t.Errorf("a scene that cannot be written: status %q, the emitter's file holds rate %v", st, readEmitter(t, path).Rate)
	}
	only(dir, "sparks.emitter.json")
	wrote, err := h.e.SaveFiles()
	if len(wrote) != 0 || err == nil || !strings.Contains(err.Error(), h.e.SavePath) {
		t.Errorf("SaveFiles with the scene's directory missing and the emitter saved: wrote %v, %v", wrote, err)
	}

	// The emitter cannot be written (a directory stands where its file
	// should be); the scene can, and is. The emitter stays changed.
	if err := os.MkdirAll(sceneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "sparks.emitter.json")
	if err := os.Mkdir(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	h.e.Sources[sparksEmitterID] = blocked
	h.typeInto("emitter-rate", "700")
	h.ctrl('s', false)
	st = h.status()
	if !strings.HasPrefix(st, "not saved: sparks.emitter.json (") || !strings.HasSuffix(st, "); saved scene.json") {
		t.Errorf("an emitter that cannot be written: status %q", st)
	}
	only(sceneDir, "scene.json")
	only(filepath.Dir(blocked), "sparks.emitter.json")
	only(blocked)
	if readEmitter(t, path).Rate != 600 {
		t.Error("the emitter's old file changed")
	}
	h.e.Sources[sparksEmitterID] = path
	h.ctrl('s', false)
	if got := readEmitter(t, path).Rate; got != 700 || h.status() != "saved scene.json sparks.emitter.json" {
		t.Errorf("the save after the emitter's file can be written: rate %v, status %q", got, h.status())
	}
	only(dir, "sparks.emitter.json")

	// writeFile itself: a new file, a replaced one, and one refused.
	f := filepath.Join(t.TempDir(), "a.txt")
	if err := writeFile(f, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(f, []byte("two, longer")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != "two, longer" {
		t.Errorf("writeFile left %q", b)
	}
	if err := writeFile(filepath.Join(filepath.Dir(f), "none", "b.txt"), []byte("x")); err == nil {
		t.Error("writeFile into a directory that is not there")
	}
	only(filepath.Dir(f), "a.txt")
}

// TestBuiltInSparksFile: the built-in sparks' file in the temporary
// directory. A start that may write makes it; the next opens it, whatever
// it holds; one that does not read stops the start by name and says how
// to get the built-in sparks back; and a start that may not write (a
// screenshot, a test) neither reads nor makes it.
func TestBuiltInSparksFile(t *testing.T) {
	tmp := t.TempDir()
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(k, tmp)
	}
	if got := filepath.Clean(os.TempDir()); got != filepath.Clean(tmp) {
		t.Skipf("the temporary directory is %s, not the test's", got)
	}
	open := func(write bool) (*Editor, error) {
		doc, lib := defaultScene()
		e, err := NewEditor(doc, lib)
		if err != nil {
			t.Fatal(err)
		}
		return e, openEmitters(e, "", "", write)
	}
	file := filepath.Join(tmp, "sceneeditor-sparks.emitter.json")
	e, err := open(false)
	if _, statErr := os.Stat(file); err != nil || statErr == nil || e.Sources[sparksEmitterID] != "" {
		t.Fatalf("a start that may not write: %v, the file is there: %v, source %q", err, statErr == nil, e.Sources[sparksEmitterID])
	}
	e, err = open(true)
	if err != nil || e.Sources[sparksEmitterID] != file || readEmitter(t, file) != defaultEmitter() {
		t.Fatalf("the first start: %v, source %q", err, e.Sources[sparksEmitterID])
	}
	p := defaultEmitter()
	p.Rate, p.BoundsHi[1] = 90, 4
	b, _ := render.EncodeEmitter(p)
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	e, err = open(true)
	if err != nil || *e.Emitters[sparksEmitterID] != p || e.Sources[sparksEmitterID] != file {
		t.Fatalf("the next start: %v, %+v", err, e.Emitters[sparksEmitterID])
	}
	if e, _ := open(false); *e.Emitters[sparksEmitterID] != defaultEmitter() {
		t.Error("a start that may not write read the kept file")
	}
	if err := os.WriteFile(file, []byte(`{"version": 1, "rate": -1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = open(true)
	if err == nil || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), "rate -1 is negative") || !strings.Contains(err.Error(), "remove the file") {
		t.Errorf("a kept file that does not read: %v", err)
	}
	if now, _ := os.ReadFile(file); string(now) != `{"version": 1, "rate": -1}` {
		t.Errorf("the file that does not read was replaced: %s", now)
	}
}
