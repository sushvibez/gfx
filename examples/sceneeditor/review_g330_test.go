//go:build linux || windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// Reviewer's tests for roadmap G3-30, round 1: the designer's path in the
// editor (the outliner, the inspector's fields, the save key) with bad
// input, with undo and redo across saves and moves, with files that
// cannot be written, and the preview's emitter when its node stops being
// one.

// rvStatus is the inspector's status line ("" when there is none).
func (h *harness) rvStatus() string {
	o, _ := h.object("inspector-status")
	return o.Text
}

func slicesIndex(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// rvTypeOnly types into a field and does not press Enter.
func (h *harness) rvTypeOnly(field, text string) {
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

// TestReviewG330BadInput: what a designer can type that is not a rate or
// not a box. For each: the open resource, the history, what the preview
// is given (its revision too: a refused edit must not make the viewport's
// emitter take its description again) and the source file are as they
// were; the status names the field and what was typed; the field shows
// the resource's value again.
func TestReviewG330BadInput(t *testing.T) {
	orig := defaultEmitter()
	path := writeEmitter(t, orig)
	before, _ := os.ReadFile(path)
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	h.selectInOutliner("sparks")
	// One good edit first, so that there is a history and a status to keep.
	h.typeInto("emitter-rate", "300")
	want := orig
	want.Rate = 300
	rev := h.e.EmitterPreviews()[0].Rev
	steps := len(h.e.hist.done)
	for _, c := range []struct{ field, label, text string }{
		{"emitter-rate", "rate", ""},
		{"emitter-rate", "rate", " "},
		{"emitter-rate", "rate", "x"},
		{"emitter-rate", "rate", "1,5"},
		{"emitter-rate", "rate", "1.5.2"},
		{"emitter-rate", "rate", "--1"},
		{"emitter-rate", "rate", "-1"},
		{"emitter-rate", "rate", "-1e-30"},
		{"emitter-rate", "rate", "1e40"},
		{"emitter-rate", "rate", "-1e40"},
		{"emitter-rate", "rate", "1e"},
		{"emitter-rate", "rate", "nan"},
		{"emitter-rate", "rate", "NaN"},
		{"emitter-rate", "rate", "inf"},
		{"emitter-rate", "rate", "+Infinity"},
		{"emitter-rate", "rate", "-Inf"},
		{"emitter-rate", "rate", "300 "},
		{"emitter-rate", "rate", "٣٠٠"},
		{"emitter-rate", "rate", "three hundred"},
		{"emitter-lo-x", "lo x", "2"},
		{"emitter-lo-y", "lo y", "1.5000001"},
		{"emitter-lo-z", "lo z", "1e30"},
		{"emitter-hi-x", "hi x", "-1.5000001"},
		{"emitter-hi-y", "hi y", "-0.001"},
		{"emitter-hi-z", "hi z", "-1e30"},
		{"emitter-hi-z", "hi z", "NaN"},
		{"emitter-lo-x", "lo x", "-Inf"},
		{"emitter-hi-x", "hi x", "Inf"},
		{"emitter-lo-y", "lo y", ""},
	} {
		if c.text == "" {
			// Emptied: select all, Backspace, Enter.
			h.u.FocusID(c.field)
			h.u.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: 'a'})
			h.u.Key(app.KeyEvent{Down: true, Key: app.KeyBackspace})
			if got := h.u.FocusID(c.field) && h.e.emFields[slicesIndex(emitterFieldIDs[:], c.field)].Text.Get() == ""; !got {
				t.Fatalf("%s was not emptied", c.field)
			}
			h.u.Key(app.KeyEvent{Down: true, Key: app.KeyEnter})
			h.layout()
		} else {
			h.typeInto(c.field, c.text)
		}
		if got := *h.e.Emitters[sparksEmitterID]; got != want {
			t.Fatalf("%s %q changed the resource to %+v", c.field, c.text, got)
		}
		if n := len(h.e.hist.done); n != steps {
			t.Errorf("%s %q made a history step", c.field, c.text)
			steps = n
		}
		if p := h.e.EmitterPreviews()[0]; p.Rev != rev || p.Params != want {
			t.Errorf("%s %q: the preview is given a new revision (%d, was %d) or description", c.field, c.text, p.Rev, rev)
			rev = p.Rev
		}
		st := h.rvStatus()
		if st == "" || !strings.Contains(st, c.label+" ") || !strings.Contains(st, `"`+c.text+`"`) || !strings.Contains(st, "refused") {
			t.Errorf("%s %q: the status is %q, want one that names the field and what was typed", c.field, c.text, st)
		}
		if got := h.emitterFieldsText(); got != "300 -1.5 0 -1.5 1.5 1.5 1.5" {
			t.Errorf("%s %q: the inspector shows %q, want the resource again", c.field, c.text, got)
		}
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, before) {
		t.Error("the source file changed without a save")
	}
	// Undo takes back the one good edit and nothing else; nothing can be
	// redone that was refused.
	h.u.FocusID("")
	h.layout()
	h.ctrl('z', false)
	if got := *h.e.Emitters[sparksEmitterID]; got != orig || len(h.e.hist.done) != 0 {
		t.Fatalf("undo after the refusals: %+v, %d steps left", got, len(h.e.hist.done))
	}
	h.ctrl('y', false)
	h.ctrl('y', false)
	if got := *h.e.Emitters[sparksEmitterID]; got != want {
		t.Fatalf("redo after the refusals: %+v", got)
	}
	// What is taken that a designer may not expect, to have it said.
	for _, text := range []string{"0x10", "1_000", "+5", ".5", "5.", "1e2", "1e-50", "-0", "3.4e38"} {
		h.typeInto("emitter-rate", text)
		t.Logf("rate %q: taken as %v (status %q)", text, h.e.Emitters[sparksEmitterID].Rate, h.rvStatus())
	}
}

// TestReviewG330TypedNotEntered: a number typed into a field and not
// entered is not in the resource (a field applies on Enter). Ctrl+S then
// must not say the file is saved, or that there is nothing to save, while
// the field on screen shows a number the file does not hold.
func TestReviewG330TypedNotEntered(t *testing.T) {
	path := writeEmitter(t, defaultEmitter())
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	h.selectInOutliner("sparks")
	h.rvTypeOnly("emitter-rate", "450")
	h.ctrl('s', false)
	shown, saved, st := h.e.emFields[0].Text.Get(), readEmitter(t, path).Rate, h.rvStatus()
	t.Logf("typed 450 without Enter, then Ctrl+S: the field shows %q, the file holds rate %v, the status is %q", shown, saved, st)
	if shown == "450" && saved != 450 && (st == "nothing to save" || strings.HasPrefix(st, "saved")) {
		t.Errorf("after Ctrl+S the rate field shows %q, the file holds %v and the status says %q: the designer is not told that what they see was not saved", shown, saved, st)
	}
}

// TestReviewG330UndoAcrossSavesAndMoves: emitter edits and moves of the
// emitter's node and of another object in one history, with saves in
// between. Each undo takes back the last edit of either kind and no
// other; a save after undos writes what is open then; redo returns each;
// the preview's emitter stands where the node does at every step; and an
// undo of an emitter edit works with another object selected.
func TestReviewG330UndoAcrossSavesAndMoves(t *testing.T) {
	orig := defaultEmitter()
	path := writeEmitter(t, orig)
	first, _ := os.ReadFile(path)
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	lamp := content.PathID("sceneeditor/lamp")
	type state struct {
		rate   float32
		hiY    float32
		sparkX float32
		lampX  float32
	}
	now := func() state {
		p := *h.e.Emitters[sparksEmitterID]
		sp, _ := h.e.Position(sparksNode)
		lp, _ := h.e.Position(lamp)
		prev := h.e.EmitterPreviews()
		if len(prev) != 1 || prev[0].Params != p || !near(prev[0].Origin, sp) {
			t.Fatalf("the preview is given %+v; the resource is %+v and the node stands at %v", prev, p, sp)
		}
		return state{p.Rate, p.BoundsHi[1], sp.X, lp.X}
	}
	var states []state
	states = append(states, now()) // {240 1.5 1.2 1.6}
	h.selectInOutliner("sparks")
	h.typeInto("emitter-rate", "500")
	states = append(states, now())
	h.typeInto("pos-x", "2.5")
	states = append(states, now())
	h.ctrl('s', false)
	if got := readEmitter(t, path); got.Rate != 500 {
		t.Fatalf("the first save: %+v", got)
	}
	h.typeInto("emitter-hi-y", "3")
	states = append(states, now())
	h.selectInOutliner("lamp")
	h.typeInto("pos-x", "-1")
	states = append(states, now())
	h.selectInOutliner("sparks")
	h.typeInto("emitter-rate", "60")
	states = append(states, now())
	want := []state{{240, 1.5, 1.2, 1.6}, {500, 1.5, 1.2, 1.6}, {500, 1.5, 2.5, 1.6}, {500, 3, 2.5, 1.6}, {500, 3, 2.5, -1}, {60, 3, 2.5, -1}}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("after edit %d the state is %+v, want %+v", i, states[i], want[i])
		}
	}
	if n := len(h.e.hist.done); n != 5 {
		t.Fatalf("five edits made %d history steps", n)
	}
	// Undo with the lamp selected (the emitter's fields are not on screen).
	h.selectInOutliner("lamp")
	h.u.FocusID("")
	h.layout()
	for i := len(want) - 2; i >= 0; i-- {
		h.ctrl('z', false)
		if got := now(); got != want[i] {
			t.Fatalf("undo to step %d: %+v, want %+v", i, got, want[i])
		}
		if i == 2 {
			// In the middle: saved, the file holds this state's emitter (the
			// rate of the first save, the bounds from before the second edit).
			h.ctrl('s', false)
			if got := readEmitter(t, path); got.Rate != 500 || got.BoundsHi[1] != 1.5 {
				t.Fatalf("a save in mid-undo wrote %+v", got)
			}
			if st := h.rvStatus(); st != "nothing to save" {
				// Step 2 is what the first save wrote: the emitter is unchanged
				// against the file.
				t.Errorf("a save in mid-undo, the emitter as the file has it: status %q", st)
			}
		}
	}
	h.ctrl('s', false)
	if b, _ := os.ReadFile(path); !bytes.Equal(b, first) {
		t.Fatalf("everything undone and saved, the source is\n%s\nwant the first file\n%s", b, first)
	}
	for i := 1; i < len(want); i++ {
		h.ctrl('y', false)
		if got := now(); got != want[i] {
			t.Fatalf("redo to step %d: %+v, want %+v", i, got, want[i])
		}
	}
	if h.e.Redo() {
		t.Error("a sixth redo")
	}
	h.ctrl('s', false)
	if got := readEmitter(t, path); got.Rate != 60 || got.BoundsHi[1] != 3 {
		t.Fatalf("the last save wrote %+v", got)
	}
	// The emitter's fields show the redone values when it is selected again.
	h.selectInOutliner("sparks")
	if got := h.emitterFieldsText(); got != "60 -1.5 0 -1.5 1.5 3 1.5" {
		t.Errorf("the inspector after the redos: %q", got)
	}
}

// TestReviewG330SaveErrors: a source that cannot be written. The designer
// is told (the status holds the file and the reason), the resource stays
// unsaved (the next Ctrl+S, the file writable again, writes it), and the
// file that could not be written holds what it held.
func TestReviewG330SaveErrors(t *testing.T) {
	path := writeEmitter(t, defaultEmitter())
	before, _ := os.ReadFile(path)
	h := newHarnessEmitter(t, path)
	h.u.SetKeymap(h.e.Keymap())
	h.selectInOutliner("sparks")
	h.typeInto("emitter-rate", "450")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0o644)
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Skip("a read-only file can be written here (root?)")
	}
	h.ctrl('s', false)
	st := h.rvStatus()
	t.Logf("a read-only source: status %q", st)
	if st == "" || strings.HasPrefix(st, "saved") || st == "nothing to save" || !strings.Contains(st, filepath.Base(path)) {
		t.Errorf("a save that failed: status %q, want the file and why", st)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, before) {
		t.Errorf("the read-only source changed:\n%s", now)
	}
	os.Chmod(path, 0o644)
	h.ctrl('S', false) // Caps Lock on: the window loop's old special case took 's' and 'S'
	if got := readEmitter(t, path); got.Rate != 450 || h.rvStatus() != "saved sparks.emitter.json" {
		t.Errorf("the save after the file is writable again: rate %v, status %q", got.Rate, h.rvStatus())
	}

	// A scene that cannot be written (its directory is gone) and an emitter
	// that can: what happens to the emitter?
	h.e.SavePath = filepath.Join(t.TempDir(), "gone", "scene.json")
	h.typeInto("emitter-rate", "600")
	h.ctrl('s', false)
	st = h.rvStatus()
	wrote := readEmitter(t, path).Rate == 600
	t.Logf("the scene's directory is missing: status %q; the changed emitter was written: %v", st, wrote)
	if st == "" || strings.HasPrefix(st, "saved") || st == "nothing to save" {
		t.Errorf("a scene that could not be written: status %q", st)
	}
	if !wrote {
		// Not written is defensible only if it is still to be written.
		if err := os.MkdirAll(filepath.Dir(h.e.SavePath), 0o755); err != nil {
			t.Fatal(err)
		}
		h.ctrl('s', false)
		if got := readEmitter(t, path); got.Rate != 600 {
			t.Errorf("after the scene's directory exists the emitter is still not saved: rate %v, status %q", got.Rate, h.rvStatus())
		}
	}
}

// TestReviewG330BuiltInSparksSurviveARestart: with no -scene and no
// -emitter the editor writes the built-in sparks to a file in the
// temporary directory and says that Ctrl+S saves there. An edit saved
// there is what the editor shows when it is started again the same way.
func TestReviewG330BuiltInSparksSurviveARestart(t *testing.T) {
	tmp := t.TempDir()
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(k, tmp)
	}
	if got := filepath.Clean(os.TempDir()); got != filepath.Clean(tmp) {
		t.Skipf("the temporary directory is %s, not the test's", got)
	}
	open := func() *harness {
		doc, lib := defaultScene()
		e, err := NewEditor(doc, lib)
		if err != nil {
			t.Fatal(err)
		}
		if err := openEmitters(e, "", "", true); err != nil {
			t.Fatal(err)
		}
		h := &harness{t: t, e: e}
		return h
	}
	h := open()
	path := h.e.Sources[sparksEmitterID]
	if filepath.Dir(path) != filepath.Clean(tmp) {
		t.Fatalf("the sparks' source is %q", path)
	}
	p := defaultEmitter()
	p.Rate = 777
	if err := h.e.SetEmitter(sparksEmitterID, p); err != nil {
		t.Fatal(err)
	}
	if wrote, err := h.e.SaveFiles(); err != nil || len(wrote) != 1 {
		t.Fatalf("SaveFiles: %v %v", wrote, err)
	}
	if got := readEmitter(t, path).Rate; got != 777 {
		t.Fatalf("the saved rate is %v", got)
	}
	again := open()
	if got := again.e.Emitters[sparksEmitterID].Rate; got != 777 {
		t.Errorf("started again, the editor shows rate %v and the file it said it saved to holds %v: the saved edit is gone", got, readEmitter(t, path).Rate)
	}
}

// TestReviewG330DocsExampleIsTheEditorsFile: the file docs/3d.md shows
// under "Emitter files" is an emitter file in the one form (it decodes,
// and encoding it gives the same text).
func TestReviewG330DocsExampleIsTheEditorsFile(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "3d.md"))
	if err != nil {
		t.Skip(err)
	}
	text := strings.ReplaceAll(string(doc), "\r\n", "\n")
	at := strings.Index(text, "### Emitter files")
	if at < 0 {
		t.Fatal("docs/3d.md has no Emitter files section")
	}
	m := regexp.MustCompile("(?s)```json\n(.*?)```").FindStringSubmatch(text[at:])
	if m == nil {
		t.Fatal("the section has no JSON example")
	}
	p, err := render.DecodeEmitter([]byte(m[1]))
	if err != nil {
		t.Fatalf("the documented file does not decode: %v", err)
	}
	if again, _ := render.EncodeEmitter(p); string(again) != m[1] {
		t.Errorf("the documented file is not in the one form:\n%s\nEncodeEmitter writes\n%s", m[1], again)
	}
	if p != defaultEmitter() {
		t.Logf("the documented file is not the editor's built-in sparks: %+v", p)
	}
}

// TestReviewG330PreviewLifetime: the viewport's emitter over its node's
// life, on the program's session. A refused edit does not touch it (no
// restart, the same description). When the node stops carrying an
// emitter the session releases the renderer's emitter and the device has
// its bytes back; carrying it again makes a new one; doing so twenty
// times leaves the device where it was. Two nodes that name one resource
// each run it, and one edit reaches both.
func TestReviewG330PreviewLifetime(t *testing.T) {
	path := writeEmitter(t, defaultEmitter())
	g := newGPUHarness(t, path)
	if err := g.s.stepEmitters(30); err != nil {
		t.Fatal(err)
	}
	g.frame()
	em := g.s.emitters[sparksNode].em
	g.selectInOutliner("sparks")

	// The session's own keys (the test installs no keymap: newSession
	// does): Ctrl+S from the field saves, Ctrl+Z out of it undoes.
	g.typeInto("emitter-hi-z", "1.75")
	g.ctrl('s', false)
	if got := readEmitter(t, path).BoundsHi[2]; got != 1.75 || g.rvStatus() != "saved sparks.emitter.json" {
		t.Fatalf("Ctrl+S in the program's session: the file holds hi z %v, the status is %q", got, g.rvStatus())
	}
	g.u.FocusID("")
	g.layout()
	g.ctrl('z', false)
	g.ctrl('s', false)
	if got := readEmitter(t, path).BoundsHi[2]; got != 1.5 {
		t.Fatalf("Ctrl+Z then Ctrl+S in the program's session: the file holds hi z %v", got)
	}
	g.selectInOutliner("sparks")

	// Refused edits: the running emitter is as it was.
	tick := em.Stats().Tick
	for _, c := range [][2]string{{"emitter-rate", "-5"}, {"emitter-rate", "abc"}, {"emitter-lo-y", "9"}, {"emitter-hi-x", "NaN"}} {
		g.typeInto(c[0], c[1])
		g.frame()
		if st := em.Stats(); st.Tick != tick || em.Params() != defaultEmitter() || g.s.emitters[sparksNode].em != em {
			t.Fatalf("%s %q, refused, reached the preview's emitter: tick %d (was %d), %+v", c[0], c[1], st.Tick, tick, em.Params())
		}
	}
	// A bounds edit does not restart; a rate edit does; undoing the rate
	// restarts again (the rate changed back).
	g.typeInto("emitter-hi-y", "2")
	g.frame()
	if st := em.Stats(); st.Tick != tick || em.Params().BoundsHi[1] != 2 {
		t.Fatalf("a bounds edit: tick %d (was %d), bounds %v", st.Tick, tick, em.Params().BoundsHi)
	}
	g.typeInto("emitter-rate", "100")
	g.frame()
	if st := em.Stats(); st.Tick != 0 || em.Params().Rate != 100 {
		t.Fatalf("a rate edit: %+v", st)
	}
	if err := g.s.stepEmitters(10); err != nil {
		t.Fatal(err)
	}
	g.u.FocusID("")
	g.layout()
	g.ctrl('z', false)
	g.frame()
	if st := em.Stats(); st.Tick != 0 || em.Params().Rate != 240 || em.Params().BoundsHi[1] != 2 {
		t.Fatalf("the rate edit undone: %+v, %+v", st, em.Params())
	}

	// The node stops being an emitter.
	i := g.e.index[sparksNode]
	comps := g.e.Doc.Nodes[i].Components
	slots := int64(em.Stats().Capacity) * 48
	with := g.dev.AllocatedBytes()
	carry := func(on bool) {
		t.Helper()
		g.e.Doc.Nodes[i].Components = nil
		if on {
			g.e.Doc.Nodes[i].Components = comps
		}
		if err := g.e.rebuild(); err != nil {
			t.Fatal(err)
		}
		g.frame()
	}
	carry(false)
	without := g.dev.AllocatedBytes()
	if len(g.s.emitters) != 0 || em.Stats().Capacity != 0 || em.Stats().GPU {
		t.Fatalf("the node carries no emitter and the session still has %d (the old one's stats: %+v)", len(g.s.emitters), em.Stats())
	}
	if with-without < slots {
		t.Errorf("releasing the preview's emitter gave back %d bytes; its slots alone are %d", with-without, slots)
	}
	carry(true)
	if err := g.s.stepEmitters(5); err != nil {
		t.Fatal(err)
	}
	g.frame()
	base := g.dev.AllocatedBytes()
	for k := 0; k < 20; k++ {
		carry(false)
		carry(true)
		if err := g.s.stepEmitters(5); err != nil {
			t.Fatal(err)
		}
		g.frame()
	}
	if now := g.dev.AllocatedBytes(); now != base {
		t.Errorf("twenty times off and on: the device holds %d bytes, held %d", now, base)
	}
	t.Logf("device bytes: %d with the emitter, %d without, %d after twenty rounds (was %d)", with, without, g.dev.AllocatedBytes(), base)

	// A second node naming the same resource.
	second := g.e.Doc.Nodes[i]
	second.ID, second.Name, second.Pos = content.PathID("sceneeditor/sparks-2"), "sparks two", core.V3(-1.5, 0, 1)
	g.e.Doc.Nodes = append(g.e.Doc.Nodes, second)
	if err := g.e.rebuild(); err != nil {
		t.Fatal(err)
	}
	g.frame()
	if len(g.s.emitters) != 2 {
		t.Fatalf("two nodes name the resource and the session runs %d emitters", len(g.s.emitters))
	}
	g.selectInOutliner("sparks two")
	g.typeInto("emitter-rate", "333")
	g.frame()
	for node, pe := range g.s.emitters {
		if pe.em.Params().Rate != 333 {
			t.Errorf("the emitter of node %s has rate %v after the resource's rate was typed as 333", node, pe.em.Params().Rate)
		}
	}
}
