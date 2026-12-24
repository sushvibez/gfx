//go:build linux || windows || js

package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

// The particle emitter in the editor (roadmap G3-30): a node of the scene
// carries an "emitter" component naming an emitter resource by content
// ID; the resource is a file of its own (render's emitter file,
// <name>.emitter.json), opened beside the scene. Selecting the node shows
// the resource's rate and bounds in the inspector.
//
// The rules:
//
//   - The open resource (Editor.Emitters) is the saved data: SaveEmitter
//     encodes it, and the preview's emitter is given it whenever it
//     changes (EmitterPreviews carries a revision), so what the viewport
//     runs and what the file holds are the same description.
//   - Every edit goes through Editor.SetEmitter, which refuses what
//     render.ValidateEmitter refuses (a rate under zero, bounds inverted,
//     a number not finite) and leaves the resource as it was.
//   - An edit is a command in the scene's own history: one step to undo,
//     and redo puts it back.
//   - The inspector edits the rate and the two corners of the bounds; a
//     field applies on Enter. The other fields of the resource are kept as
//     the file has them.
//   - Ctrl+S (the "save" action) writes the scene to Editor.SavePath, if
//     it has one, and every emitter that changed since it was opened or
//     saved to its source. What is on screen is what is saved: a number
//     typed into a field of the inspector and not entered (a position's
//     as much as an emitter's) is applied first, as Enter would, and if
//     it is refused nothing is written and the status says why.
//   - A file is written whole or not at all (a temporary file beside it,
//     renamed over it), and one that cannot be written does not stop the
//     others: the status names each file that was not saved with the
//     reason, before those that were, and a resource that was not
//     written stays changed for the next save.

// Emitter is the scene component: the node runs an emitter resource. The
// node's place is where the emitter's own frame stands.
type Emitter struct {
	Asset content.ID `json:"asset"`
}

// Kind implements scenefile.Component.
func (Emitter) Kind() string { return "emitter" }

func init() {
	scenefile.Register("emitter", func() scenefile.Component { return &Emitter{} })
}

// emitterOf is the emitter resource a node names (a decoded document
// holds the component by pointer, a built one by value).
func emitterOf(n *scenefile.Node) (content.ID, bool) {
	for _, c := range n.Components {
		switch v := c.(type) {
		case Emitter:
			return v.Asset, true
		case *Emitter:
			return v.Asset, true
		}
	}
	return content.ID{}, false
}

// The inspector's emitter fields: the rate, then the bounds' low and
// high corners.
const emitterFieldCount = 7

var emitterFieldIDs = [emitterFieldCount]string{
	"emitter-rate", "emitter-lo-x", "emitter-lo-y", "emitter-lo-z", "emitter-hi-x", "emitter-hi-y", "emitter-hi-z",
}

var emitterFieldLabels = [emitterFieldCount]string{"rate", "lo x", "lo y", "lo z", "hi x", "hi y", "hi z"}

// emitterField is where field i is in a description.
func emitterField(p *particles.EmitterParams, i int) *float32 {
	switch {
	case i == 0:
		return &p.Rate
	case i <= 3:
		return &p.BoundsLo[i-1]
	}
	return &p.BoundsHi[i-4]
}

// OpenEmitter opens an emitter resource under its content ID; source is
// the file Ctrl+S writes it to ("": none).
func (e *Editor) OpenEmitter(id content.ID, p particles.EmitterParams, source string) error {
	if err := render.ValidateEmitter(p); err != nil {
		return err
	}
	if e.Emitters == nil {
		e.Emitters = map[content.ID]*particles.EmitterParams{}
		e.emSaved = map[content.ID]particles.EmitterParams{}
	}
	e.Emitters[id] = &p
	e.emSaved[id] = p
	if source != "" {
		e.Sources[id] = source
	}
	e.emRev++
	e.shown = ""
	return nil
}

// OpenEmitterFile opens the emitter resource in a source file.
func (e *Editor) OpenEmitterFile(id content.ID, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	p, err := render.DecodeEmitter(b)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return e.OpenEmitter(id, p, path)
}

// SelectedEmitter is the emitter resource the selected object names and
// its description (false: the selection is no emitter, or its resource is
// not open).
func (e *Editor) SelectedEmitter() (content.ID, particles.EmitterParams, bool) {
	n, ok := e.Object(e.Selected())
	if !ok {
		return content.ID{}, particles.EmitterParams{}, false
	}
	id, ok := emitterOf(&n)
	if !ok || e.Emitters[id] == nil {
		return content.ID{}, particles.EmitterParams{}, false
	}
	return id, *e.Emitters[id], true
}

// SetEmitter replaces an open emitter resource's description, as one
// undoable step. One that render.ValidateEmitter refuses changes nothing.
// The capacity is the resource's own: an emitter's slots are fixed when
// it is made, so the editor does not change them.
func (e *Editor) SetEmitter(id content.ID, p particles.EmitterParams) error {
	cur := e.Emitters[id]
	if cur == nil {
		return fmt.Errorf("sceneeditor: no emitter %s is open", id)
	}
	if p.Capacity != cur.Capacity {
		return fmt.Errorf("sceneeditor: an emitter's capacity (%d) is not edited here", cur.Capacity)
	}
	if err := render.ValidateEmitter(p); err != nil {
		return err
	}
	if p == *cur {
		return nil
	}
	c := &emitterCmd{id: id, before: *cur, after: p}
	if err := c.apply(e, false); err != nil {
		return err
	}
	e.hist.push(c)
	return nil
}

// emitterCmd changes an emitter resource.
type emitterCmd struct {
	id            content.ID
	before, after particles.EmitterParams
}

func (c *emitterCmd) apply(e *Editor, undo bool) error {
	cur := e.Emitters[c.id]
	if cur == nil {
		return fmt.Errorf("sceneeditor: no emitter %s is open", c.id)
	}
	*cur = c.after
	if undo {
		*cur = c.before
	}
	e.emRev++
	e.shown = ""
	return nil
}

// SaveEmitter encodes an open emitter resource as its source file.
func (e *Editor) SaveEmitter(id content.ID) ([]byte, error) {
	p := e.Emitters[id]
	if p == nil {
		return nil, fmt.Errorf("sceneeditor: no emitter %s is open", id)
	}
	return render.EncodeEmitter(*p)
}

// SaveFiles writes the scene to SavePath, if there is one, and each
// emitter resource that changed since it was opened or last saved to its
// source. Each file is replaced whole or left as it was (writeFile), and
// one that cannot be written does not stop the others. It returns the
// files written and, if any was not, an error that names each of those
// with its reason; an emitter that was not written stays changed, so the
// next save tries it again.
func (e *Editor) SaveFiles() ([]string, error) {
	wrote, failed := e.saveFiles()
	var errs []error
	for _, f := range failed {
		errs = append(errs, fmt.Errorf("%s: %w", f.path, f.err))
	}
	return wrote, errors.Join(errs...)
}

// saveFailure is a file a save could not write.
type saveFailure struct {
	path string
	err  error
}

func (e *Editor) saveFiles() (wrote []string, failed []saveFailure) {
	save := func(path string, b []byte, err error) bool {
		if err == nil {
			err = writeFile(path, b)
		}
		if err != nil {
			failed = append(failed, saveFailure{path, err})
			return false
		}
		wrote = append(wrote, path)
		return true
	}
	if e.SavePath != "" {
		b, err := e.Save()
		save(e.SavePath, b, err)
	}
	for _, id := range e.emitterIDs() {
		path := e.Sources[id]
		if path == "" || e.emSaved[id] == *e.Emitters[id] {
			continue
		}
		p := *e.Emitters[id]
		b, err := render.EncodeEmitter(p)
		if save(path, b, err) {
			e.emSaved[id] = p
		}
	}
	return wrote, failed
}

// writeFile replaces a file's content whole or not at all: the bytes go
// to a temporary file in the same directory, which is renamed over the
// target, so a write that fails half way (a full disk, the program
// stopped) leaves the file as it was and not cut short. A file that is
// there and may not be written is refused before anything is made: a
// rename alone would replace a read-only file where the directory allows
// it. The new file has the old one's permissions.
func writeFile(path string, b []byte) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		f.Close()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// saveAction is the "save" action: the fields typed into and not entered
// are applied, then SaveFiles; the outcome is in Status. "saved a b" and
// "nothing to save" when every file was written; "not saved: a (why); b
// (why)" first when any was not, then "; saved c" for those that were.
func (e *Editor) saveAction() bool {
	if !e.applyTyped() {
		e.Status += "; nothing was saved"
		return true
	}
	wrote, failed := e.saveFiles()
	names := func(paths []string) string {
		s := ""
		for _, p := range paths {
			s += " " + filepath.Base(p)
		}
		return s
	}
	switch {
	case len(failed) > 0:
		e.Status = "not saved:"
		for i, f := range failed {
			if i > 0 {
				e.Status += ";"
			}
			why := f.err.Error()
			var pe *os.PathError
			if errors.As(f.err, &pe) {
				why = pe.Err.Error() // without the path, which is long and is named already
			}
			e.Status += fmt.Sprintf(" %s (%s)", filepath.Base(f.path), why)
		}
		if len(wrote) > 0 {
			e.Status += "; saved" + names(wrote)
		}
	case len(wrote) == 0:
		e.Status = "nothing to save"
	default:
		e.Status = "saved" + names(wrote)
	}
	return true
}

// applyTyped applies every inspector field whose text is not what it was
// filled with: a number typed and not entered, which the designer sees
// in the field and takes for the value. Each is applied as Enter would
// apply it (applyField, applyEmitterField), an edit of its own in the
// history, in the inspector's order. It reports false, with the refusal
// in Status, when one is refused: that field shows the value again, as
// after Enter, and those after it keep what was typed. Fields that were
// filled for another selection or before an undo (no frame has shown the
// change yet) hold nothing typed.
func (e *Editor) applyTyped() bool {
	if e.shown == "" || e.shown != e.Outline.Selected {
		return true
	}
	type typed struct {
		field *ui.InputState
		apply func(string)
		text  string
	}
	var pending []typed
	if pos, ok := e.Position(e.Selected()); ok {
		for i, f := range e.fields {
			if s := f.Text.Get(); s != formatCoord([3]float32{pos.X, pos.Y, pos.Z}[i]) {
				pending = append(pending, typed{f, func(s string) { e.applyField(i, s) }, s})
			}
		}
	}
	if _, p, ok := e.SelectedEmitter(); ok {
		for i, f := range e.emFields {
			if s := f.Text.Get(); s != formatCoord(*emitterField(&p, i)) {
				pending = append(pending, typed{f, func(s string) { e.applyEmitterField(i, s) }, s})
			}
		}
	}
	for k, t := range pending {
		t.apply(t.text) // fills every field again from what is now so
		if e.Status != "" {
			for _, later := range pending[k+1:] {
				later.field.SetText(later.text)
			}
			return false
		}
	}
	return true
}

// emitterIDs is the open emitter resources in a fixed order.
func (e *Editor) emitterIDs() []content.ID {
	ids := make([]content.ID, 0, len(e.Emitters))
	for id := range e.Emitters {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b content.ID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

// EmitterPreview is one emitter the viewport runs: the node that carries
// it, where the node stands in the world, the resource and its
// description. Rev changes whenever any description may have.
type EmitterPreview struct {
	Node, Asset content.ID
	Origin      core.Vec3
	Params      particles.EmitterParams
	Rev         int
}

// EmitterPreviews lists the emitters the viewport runs, in display
// order: every object with an emitter component whose resource is open.
func (e *Editor) EmitterPreviews() []EmitterPreview {
	var out []EmitterPreview
	for _, id := range e.order {
		n, _ := e.Object(id)
		asset, ok := emitterOf(&n)
		if !ok || e.Emitters[asset] == nil {
			continue
		}
		w := e.World(id)
		out = append(out, EmitterPreview{Node: id, Asset: asset, Origin: core.V3(w[12], w[13], w[14]), Params: *e.Emitters[asset], Rev: e.emRev})
	}
	return out
}

// syncEmitterFields fills the inspector's emitter fields (syncFields,
// when the selection or the resource changed).
func (e *Editor) syncEmitterFields() {
	_, p, ok := e.SelectedEmitter()
	for i, f := range e.emFields {
		if !ok {
			f.SetText("")
			continue
		}
		f.SetText(formatCoord(*emitterField(&p, i)))
	}
}

// applyEmitterField applies an inspector field: the selected emitter's
// description with that number replaced.
func (e *Editor) applyEmitterField(i int, s string) {
	id, p, ok := e.SelectedEmitter()
	if !ok {
		return
	}
	v, err := strconv.ParseFloat(s, 32)
	if errors.Is(err, strconv.ErrRange) {
		// A number, and one a float32 cannot hold. (One nearer zero than
		// a float32 holds is no error: it is 0, and the field shows 0.)
		err = fmt.Errorf("%q is too large for a float32 (at most %g)", s, float32(math.MaxFloat32))
	} else if err != nil {
		err = fmt.Errorf("%q is not a number", s)
	} else {
		*emitterField(&p, i) = float32(v)
		err = e.SetEmitter(id, p)
	}
	if err != nil {
		e.Status = fmt.Sprintf("%s %q refused: %v", emitterFieldLabels[i], s, err)
	} else {
		e.Status = ""
	}
	e.shown = "" // show the resource (again)
	e.syncFields()
}

// emitterInspector is the inspector's rows for the selected emitter.
func (e *Editor) emitterInspector(insp *ui.DivEl) {
	if _, _, ok := e.SelectedEmitter(); !ok {
		return
	}
	tm := ui.CurrentTheme()
	insp.Children(ui.Text("Emitter", tm.Dim).ObjectName("inspector-emitter"))
	for i, label := range emitterFieldLabels {
		if i == 1 {
			insp.Children(ui.Text("Bounds", tm.Dim))
		}
		insp.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(
			ui.Text(label, tm.Dim).W(34),
			ui.Input(e.emFields[i], 130).FocusID(emitterFieldIDs[i]),
		))
	}
}

// sparksEmitterID names the built-in scene's emitter resource.
var sparksEmitterID = content.PathID("sceneeditor/sparks.emitter.json")

// defaultEmitter is the built-in scene's emitter: a small fountain of
// sparks whose particles stay inside its bounds.
func defaultEmitter() particles.EmitterParams {
	return particles.EmitterParams{
		Seed: 16, Capacity: 2048, Rate: 240,
		Pos: [3]float32{0, 0.2, 0}, Extent: [3]float32{0.3, 0, 0.3}, Dir: [3]float32{0, 1, 0}, Cone: 0.35,
		Speed: [2]float32{2, 3.5}, Life: [2]float32{0.8, 1.6},
		Gravity: [3]float32{0, -9.8, 0}, Drag: 0.4, HasGround: true, Ground: 0.03, Bounce: 0.45,
		Kind: particles.Glow, Size: [2]float32{0.04, 0.02}, Emit: [2]float32{3, 1},
		Color:    [2][4]float32{{1, 0.75, 0.35, 1}, {1, 0.25, 0.05, 0}},
		Additive: true,
		BoundsLo: [3]float32{-1.5, 0, -1.5}, BoundsHi: [3]float32{1.5, 1.5, 1.5},
	}
}
