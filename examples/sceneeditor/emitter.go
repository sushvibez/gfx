//go:build linux || windows || js

package main

import (
	"fmt"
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
//     saved to its source.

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
// source. It returns the files written.
func (e *Editor) SaveFiles() ([]string, error) {
	var wrote []string
	if e.SavePath != "" {
		b, err := e.Save()
		if err != nil {
			return wrote, err
		}
		if err := os.WriteFile(e.SavePath, b, 0o644); err != nil {
			return wrote, err
		}
		wrote = append(wrote, e.SavePath)
	}
	for _, id := range e.emitterIDs() {
		path := e.Sources[id]
		if path == "" || e.emSaved[id] == *e.Emitters[id] {
			continue
		}
		b, err := e.SaveEmitter(id)
		if err != nil {
			return wrote, err
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			return wrote, err
		}
		e.emSaved[id] = *e.Emitters[id]
		wrote = append(wrote, path)
	}
	return wrote, nil
}

// saveAction is the "save" action: SaveFiles, the outcome in Status.
func (e *Editor) saveAction() bool {
	wrote, err := e.SaveFiles()
	switch {
	case err != nil:
		e.Status = err.Error()
	case len(wrote) == 0:
		e.Status = "nothing to save"
	default:
		e.Status = "saved"
		for _, p := range wrote {
			e.Status += " " + filepath.Base(p)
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
	if err != nil {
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
