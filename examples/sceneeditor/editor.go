//go:build linux || windows || js

// Command sceneeditor is the scene editor slice (roadmap G-12, G-13): an
// outliner and an inspector over a saved scene document (scene/scenefile),
// selecting objects by their stable IDs; position edited through the
// inspector or by dragging in the 3D viewport; undo and redo; and a
// reimport of the scenes the document instances. A node can carry a
// particle emitter resource (roadmap G3-30), whose rate and bounds the
// inspector edits and the viewport runs: emitter.go has its rules.
//
// The rules:
//
//   - The document (scenefile.Doc) is the saved data; the live scene (a
//     scenefile.Live over a scene.Tree) is the preview. Every edit goes
//     through Editor.SetPosition, which writes both, so what the viewport
//     draws and what Save writes are the same value.
//   - Objects are named by their content IDs everywhere: the outliner's
//     items, the selection, viewport picking (a ray against each object's
//     box, so it needs no GPU) and the inspector. A node an instance
//     brings has the ID scenefile.InstanceNodeID gives it, stable across
//     loads and reimports.
//   - Moving a node the document owns edits its position. Moving a node an
//     instance brings is a local override on that instance (the instanced
//     scene itself is not changed).
//   - The inspector edits the selected object's local position; a field
//     applies on Enter. A value that is not a finite number is refused and
//     the field shows the position again.
//   - Edits are commands (history.go): each undoes in one step, a drag is
//     one transaction however many moves it made, and a new edit clears
//     redo. Reimport reloads an instanced scene from its source and is a
//     command too.
//
// Usage:
//
//	go run ./sceneeditor                       # edit the built-in scene
//	go run ./sceneeditor -scene in.json -save out.json
//	go run ./sceneeditor -emitter ../slice/content/fx/sparks.emitter.json
//	go run ./sceneeditor -screenshot out.png
package main

import (
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/particles"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

// Editor is one open scene.
type Editor struct {
	Doc *scenefile.Doc
	// Library is each instanced scene as last imported; Sources is where
	// Reimport reads one again (a scenefile document on disk).
	Library map[content.ID]*scenefile.Doc
	Sources map[content.ID]string
	// Emitters is each emitter resource the document's nodes name, as
	// opened or last edited (emitter.go); its source is in Sources too.
	Emitters map[content.ID]*particles.EmitterParams
	// SavePath is the file the "save" action (Ctrl+S) writes the scene
	// to ("": the scene is not written).
	SavePath string

	Tree    *scene.Tree
	Outline ui.Outline
	Status  string // the last refusal or message, for the inspector

	live   *scenefile.Live
	index  map[content.ID]int     // document node index
	inst   map[content.ID]instRef // instanced node -> its instance and inner ID
	order  []content.ID           // every node in display order
	fields [3]*ui.InputState      // the inspector's x, y, z
	shown  string                 // the selection the fields were filled for
	hist   history
	drag   *dragState
	keymap *ui.Keymap

	emSaved  map[content.ID]particles.EmitterParams // each emitter as its source holds it
	emRev    int                                    // counts changes to any emitter, for the preview
	emFields [emitterFieldCount]*ui.InputState      // the inspector's rate and bounds
}

// instRef names a node an instance brought.
type instRef struct{ owner, inner content.ID }

// NewEditor opens a document; library supplies the scenes it instances.
func NewEditor(doc *scenefile.Doc, library map[content.ID]*scenefile.Doc) (*Editor, error) {
	if library == nil {
		library = map[content.ID]*scenefile.Doc{}
	}
	e := &Editor{Doc: doc, Library: library, Sources: map[content.ID]string{}}
	e.Outline.Expanded = map[string]bool{}
	if err := e.rebuild(); err != nil {
		return nil, err
	}
	for i := range e.fields {
		axis := i
		e.fields[i] = &ui.InputState{}
		e.fields[i].OnSubmit(func(s string) { e.applyField(axis, s) })
	}
	for i := range e.emFields {
		field := i
		e.emFields[i] = &ui.InputState{}
		e.emFields[i].OnSubmit(func(s string) { e.applyEmitterField(field, s) })
	}
	e.keymap = ui.NewKeymap()
	e.keymap.Bind("undo", "Ctrl+Z")
	e.keymap.Bind("redo", "Ctrl+Y", "Ctrl+Shift+Z")
	e.keymap.Bind("save", "Ctrl+S")
	return e, nil
}

// rebuild instantiates the document (and its instances) into a fresh
// preview and relists the outliner, keeping selection and expansion by ID.
func (e *Editor) rebuild() error {
	tree := scene.NewTree()
	live := scenefile.NewLive(tree, func(id content.ID) (*scenefile.Doc, error) {
		if d, ok := e.Library[id]; ok {
			return d, nil
		}
		return nil, fmt.Errorf("scene %s is not in the library", id)
	})
	if err := live.Add(e.Doc, content.ID{}); err != nil {
		return err
	}
	tree.Update()
	e.Tree, e.live = tree, live
	e.index = map[content.ID]int{}
	e.inst = map[content.ID]instRef{}
	e.order = e.order[:0]
	items := map[content.ID]*ui.OutlineItem{}
	item := func(id content.ID) *ui.OutlineItem {
		n, _, _ := live.Node(id)
		label := n.Name
		if label == "" {
			label = id.String()[:8]
		}
		it := &ui.OutlineItem{ID: id.String(), Label: label}
		items[id] = it
		return it
	}
	var roots []*ui.OutlineItem
	attach := func(id, parent content.ID) {
		it := item(id)
		e.order = append(e.order, id)
		if p, ok := items[parent]; ok {
			p.Children = append(p.Children, it)
			if _, seen := e.Outline.Expanded[p.ID]; !seen {
				e.Outline.Expanded[p.ID] = true
			}
		} else {
			roots = append(roots, it)
		}
	}
	for i := range e.Doc.Nodes {
		n := &e.Doc.Nodes[i]
		e.index[n.ID] = i
		attach(n.ID, n.Parent)
		inst, ok := instanceOf(n)
		if !ok {
			continue
		}
		sub := e.Library[inst.Scene]
		for j := range sub.Nodes {
			in := &sub.Nodes[j]
			id := scenefile.InstanceNodeID(n.ID, in.ID)
			e.inst[id] = instRef{owner: n.ID, inner: in.ID}
			parent := n.ID
			if !in.Parent.IsZero() {
				parent = scenefile.InstanceNodeID(n.ID, in.Parent)
			}
			attach(id, parent)
		}
	}
	e.Outline.Roots = roots
	if _, ok := items[e.Selected()]; !ok {
		e.Outline.Selected = ""
	}
	e.shown = ""
	return nil
}

func instanceOf(n *scenefile.Node) (scenefile.Instance, bool) {
	for _, c := range n.Components {
		if inst, ok := c.(scenefile.Instance); ok {
			return inst, true
		}
	}
	return scenefile.Instance{}, false
}

// Selected is the selected object's ID (zero: none).
func (e *Editor) Selected() content.ID {
	id, err := content.ParseID(e.Outline.Selected)
	if err != nil {
		return content.ID{}
	}
	return id
}

// Select selects an object by ID, reporting whether there is one.
func (e *Editor) Select(id content.ID) bool {
	if _, _, ok := e.live.Node(id); !ok {
		return false
	}
	e.Outline.Selected = id.String()
	e.syncFields()
	return true
}

// Node is a document node's saved data (false for nodes an instance
// brings, which the document does not hold).
func (e *Editor) Node(id content.ID) (*scenefile.Node, bool) {
	i, ok := e.index[id]
	if !ok {
		return nil, false
	}
	return &e.Doc.Nodes[i], true
}

// Object is any live node's data as the preview has it (overrides
// applied for instanced nodes).
func (e *Editor) Object(id content.ID) (scenefile.Node, bool) {
	n, _, ok := e.live.Node(id)
	return n, ok
}

// Position is an object's local position in the preview.
func (e *Editor) Position(id content.ID) (core.Vec3, bool) {
	_, nd, ok := e.live.Node(id)
	if !ok {
		return core.Vec3{}, false
	}
	return e.Tree.Local(nd).Pos, true
}

// World is the object's world matrix in the preview.
func (e *Editor) World(id content.ID) core.Mat4 {
	_, nd, _ := e.live.Node(id)
	return e.Tree.WorldMatrix(nd)
}

// SetPosition moves an object to a local position, as one undoable step
// (or part of the open drag).
func (e *Editor) SetPosition(id content.ID, pos core.Vec3) error {
	if _, _, ok := e.live.Node(id); !ok {
		return fmt.Errorf("sceneeditor: no object %s", id)
	}
	for _, v := range []float32{pos.X, pos.Y, pos.Z} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("sceneeditor: position %v is not finite", pos)
		}
	}
	before := e.snapshot(id)
	if err := e.place(id, pos); err != nil {
		return err
	}
	e.hist.moved(id, before, e.snapshot(id))
	return nil
}

// place writes a position without recording it: a document node's own
// position, or an instanced node's override.
func (e *Editor) place(id content.ID, pos core.Vec3) error {
	if n, ok := e.Node(id); ok {
		n.Pos = pos
		_, nd, _ := e.live.Node(id)
		e.Tree.SetLocal(nd, n.Pos, n.Rot, n.Scale)
		e.Tree.Update()
		e.shown = ""
		return nil
	}
	ref, ok := e.inst[id]
	if !ok {
		return fmt.Errorf("sceneeditor: no object %s", id)
	}
	ov, _ := e.override(ref)
	if ov == nil {
		ov = &scenefile.Override{Node: ref.inner}
	}
	p := [3]float32{pos.X, pos.Y, pos.Z}
	ov.Pos = &p
	return e.setOverride(ref, ov)
}

// override is the instance's override of a node, a copy (nil: none).
func (e *Editor) override(ref instRef) (*scenefile.Override, int) {
	n, _ := e.Node(ref.owner)
	inst, _ := instanceOf(n)
	for i, o := range inst.Overrides {
		if o.Node == ref.inner {
			cp := o
			return &cp, i
		}
	}
	return nil, -1
}

// setOverride replaces (nil: removes) the instance's override of a node
// and rebuilds the preview.
func (e *Editor) setOverride(ref instRef, ov *scenefile.Override) error {
	n, _ := e.Node(ref.owner)
	for ci, c := range n.Components {
		inst, ok := c.(scenefile.Instance)
		if !ok {
			continue
		}
		var out []scenefile.Override
		done := false
		for _, o := range inst.Overrides {
			if o.Node != ref.inner {
				out = append(out, o)
				continue
			}
			if ov != nil {
				out = append(out, *ov)
			}
			done = true
		}
		if !done && ov != nil {
			out = append(out, *ov)
		}
		inst.Overrides = out
		comps := append([]scenefile.Component(nil), n.Components...)
		comps[ci] = inst
		n.Components = comps
		return e.rebuild()
	}
	return fmt.Errorf("sceneeditor: %s has no instance", ref.owner)
}

// Save encodes the document.
func (e *Editor) Save() ([]byte, error) { return e.Doc.Encode() }

// Reimport reads an instanced scene from its source again and swaps it in,
// as one undoable step. Nodes keep their IDs, so selection and every
// reference by ID survive, and the document's overrides apply to the new
// version; one that names a node the new version lacks refuses the
// reimport and keeps the old version.
func (e *Editor) Reimport(sceneID content.ID) error {
	path, ok := e.Sources[sceneID]
	if !ok {
		return fmt.Errorf("sceneeditor: no source for scene %s", sceneID)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	next, err := scenefile.Decode(b)
	if err != nil {
		return err
	}
	c := &reimportCmd{scene: sceneID, before: e.Library[sceneID], after: next}
	if err := c.apply(e, false); err != nil {
		return err
	}
	e.hist.push(c)
	return nil
}

// Drawable is one object the viewport draws: a unit cube under World.
type Drawable struct {
	ID       content.ID
	World    core.Mat4
	Selected bool
}

// Preview lists what the viewport draws, in display order: every object
// with a mesh component.
func (e *Editor) Preview() []Drawable {
	sel := e.Selected()
	var out []Drawable
	for _, id := range e.order {
		n, _ := e.Object(id)
		if !hasMesh(&n) {
			continue
		}
		out = append(out, Drawable{ID: id, World: e.World(id), Selected: id == sel})
	}
	return out
}

func hasMesh(n *scenefile.Node) bool {
	for _, c := range n.Components {
		if c.Kind() == "mesh" {
			return true
		}
	}
	return false
}

// Pick returns the nearest object whose box the ray o + t·d crosses, and
// the ray parameter there.
func (e *Editor) Pick(o, d core.Vec3) (content.ID, float32, bool) {
	best, found := float32(math32.MaxFloat32), false
	var id content.ID
	for _, dr := range e.Preview() {
		inv, ok := dr.World.Inverse()
		if !ok {
			continue
		}
		if t, ok := rayUnitBox(inv.MulPoint(o), inv.MulDir(d)); ok && t < best {
			best, id, found = t, dr.ID, true
		}
	}
	return id, best, found
}

// PickScreen picks through the viewport: (x, y) in viewport-local
// logical pixels, viewProj the camera's.
func (e *Editor) PickScreen(viewProj core.Mat4, x, y, w, h float32) (content.ID, bool) {
	o, d, ok := screenRay(viewProj, x, y, w, h)
	if !ok {
		return content.ID{}, false
	}
	id, _, ok := e.Pick(o, d)
	return id, ok
}

// rayUnitBox intersects a ray with the box [-0.5, 0.5]³ (slab method); the
// parameter is in units of d — the same along the world ray, since the
// box's transform is affine — so it compares across objects.
func rayUnitBox(o, d core.Vec3) (float32, bool) {
	t0, t1 := float32(-math32.MaxFloat32), float32(math32.MaxFloat32)
	for _, ax := range [3][2]float32{{o.X, d.X}, {o.Y, d.Y}, {o.Z, d.Z}} {
		if ax[1] == 0 {
			if ax[0] < -0.5 || ax[0] > 0.5 {
				return 0, false
			}
			continue
		}
		a, b := (-0.5-ax[0])/ax[1], (0.5-ax[0])/ax[1]
		if a > b {
			a, b = b, a
		}
		t0, t1 = math32.Max(t0, a), math32.Min(t1, b)
	}
	if t1 < t0 || t1 < 0 {
		return 0, false
	}
	return math32.Max(t0, 0), true
}

// screenRay is render.ScreenRay, kept here so the editor model needs no
// GPU package: unproject the near and far points.
func screenRay(viewProj core.Mat4, x, y, w, h float32) (core.Vec3, core.Vec3, bool) {
	inv, ok := viewProj.Inverse()
	if !ok || w <= 0 || h <= 0 {
		return core.Vec3{}, core.Vec3{}, false
	}
	nx, ny := 2*x/w-1, 1-2*y/h
	un := func(z float32) core.Vec3 {
		p := inv.MulVec4(core.Vec4{X: nx, Y: ny, Z: z, W: 1})
		return core.V3(p.X/p.W, p.Y/p.W, p.Z/p.W)
	}
	near, far := un(0), un(1)
	return near, far.Sub(near).Normalize(), true
}

// syncFields fills the inspector from the selection when it changed.
func (e *Editor) syncFields() {
	sel := e.Outline.Selected
	if sel == e.shown {
		return
	}
	e.shown = sel
	pos, ok := e.Position(e.Selected())
	for i, f := range e.fields {
		if !ok {
			f.SetText("")
			continue
		}
		f.SetText(formatCoord([3]float32{pos.X, pos.Y, pos.Z}[i]))
	}
	e.syncEmitterFields()
}

func formatCoord(v float32) string { return strconv.FormatFloat(float64(v), 'g', -1, 32) }

// applyField applies an inspector field: the selected object's position
// with that axis replaced.
func (e *Editor) applyField(axis int, s string) {
	id := e.Selected()
	pos, ok := e.Position(id)
	if !ok {
		return
	}
	v, err := strconv.ParseFloat(s, 32)
	switch axis {
	case 0:
		pos.X = float32(v)
	case 1:
		pos.Y = float32(v)
	default:
		pos.Z = float32(v)
	}
	if err == nil {
		err = e.SetPosition(id, pos)
	}
	if err != nil {
		e.Status = fmt.Sprintf("%q is not a position", s)
	} else {
		e.Status = ""
	}
	e.shown = "" // show the position (again)
	e.syncFields()
}

// Keymap is the editor's key bindings (undo, redo), for the UI.
func (e *Editor) Keymap() *ui.Keymap { return e.keymap }

// View is the editor's layout: toolbar, outliner, viewport, inspector.
func (e *Editor) View(vp ui.Element) ui.Element {
	e.syncFields()
	tm := ui.CurrentTheme()
	button := func(name, label string, enabled bool, fn func()) ui.Element {
		b := ui.Div().P(6).Rounded(4).Bg(tm.Field).ObjectName(name).Focusable().
			Access(ui.Access{Role: ui.RoleButton, Name: label, Disabled: !enabled}).
			Children(ui.Text(label, tm.Text))
		if enabled {
			b.OnClick(fn)
		}
		return b
	}
	tools := ui.Div().Row().Gap(6).P(6).Children(
		button("undo", "Undo", e.hist.canUndo(), func() { e.Undo() }),
		button("redo", "Redo", e.hist.canRedo(), func() { e.Redo() }),
	)
	for _, id := range e.instancedScenes() {
		id := id
		button := button("reimport", "Reimport "+e.sceneName(id), e.Sources[id] != "", func() {
			if err := e.Reimport(id); err != nil {
				e.Status = err.Error()
			}
		})
		tools.Children(button)
	}
	insp := ui.Div().Col().Gap(6).P(12).W(220).Bg(tm.Surface).Children(ui.Text("Inspector", tm.Text).Bold())
	if n, ok := e.Object(e.Selected()); ok {
		name := n.Name
		if name == "" {
			name = n.ID.String()
		}
		insp.Children(
			ui.Text(name, tm.Text).ObjectName("inspector-name"),
			ui.Text(e.Selected().String()[:16]+"…", tm.Dim).SizePx(11),
			ui.Text("Position", tm.Dim),
		)
		for i, axis := range []string{"x", "y", "z"} {
			insp.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(
				ui.Text(axis, tm.Dim).W(14),
				ui.Input(e.fields[i], 150).FocusID("pos-"+axis),
			))
		}
		e.emitterInspector(insp)
	} else {
		insp.Children(ui.Text("Select an object", tm.Dim))
	}
	if e.Status != "" {
		insp.Children(ui.Text(e.Status, ui.RGB(0xff8a80)).ObjectName("inspector-status"))
	}
	out := ui.Div().Col().W(200).P(8).Bg(tm.Surface).Children(ui.Text("Scene", tm.Text).Bold(), ui.Outliner(&e.Outline))
	return ui.Div().Col().Grow().Bg(tm.Window).
		Action("undo", e.Undo).Action("redo", e.Redo).Action("save", e.saveAction).
		Children(tools, ui.Div().Row().Grow().Gap(8).P(8).Children(out, ui.Div().Grow().Children(vp), insp))
}

// instancedScenes lists the scenes the document instances, in document
// order, each once.
func (e *Editor) instancedScenes() []content.ID {
	var out []content.ID
	seen := map[content.ID]bool{}
	for i := range e.Doc.Nodes {
		if inst, ok := instanceOf(&e.Doc.Nodes[i]); ok && !seen[inst.Scene] {
			seen[inst.Scene] = true
			out = append(out, inst.Scene)
		}
	}
	return out
}

// sceneName names an instanced scene after the first node instancing it.
func (e *Editor) sceneName(id content.ID) string {
	for i := range e.Doc.Nodes {
		n := &e.Doc.Nodes[i]
		if inst, ok := instanceOf(n); ok && inst.Scene == id && n.Name != "" {
			return n.Name
		}
	}
	return id.String()[:8]
}

// defaultScene is the built-in scene: a ground, a crate on a table (the
// crate a child of the table), a lamp post, a shelf instanced from a
// scene of its own, and a fountain of sparks (a node with an emitter
// resource, defaultEmitter), with fixed IDs.
func defaultScene() (*scenefile.Doc, map[content.ID]*scenefile.Doc) {
	id := func(s string) content.ID { return content.PathID("sceneeditor/" + s) }
	mesh := scenefile.Mesh{Asset: content.PathID("meshes/cube.gltf")}
	node := func(name string, parent content.ID, pos, scale core.Vec3) scenefile.Node {
		return scenefile.Node{ID: id(name), Parent: parent, Name: name, Pos: pos, Rot: core.QuatIdentity(), Scale: scale,
			Components: []scenefile.Component{mesh}}
	}
	shelf := scenefile.Node{ID: id("shelf"), Name: "shelf", Pos: core.V3(-0.4, 0, -2.6), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
		Components: []scenefile.Component{scenefile.Instance{Scene: shelfSceneID}}}
	doc := &scenefile.Doc{Nodes: []scenefile.Node{
		node("ground", content.ID{}, core.V3(0, -0.15, 0), core.V3(8, 0.3, 8)),
		node("table", content.ID{}, core.V3(-1, 0.4, 0), core.V3(1.6, 0.8, 1)),
		node("crate", id("table"), core.V3(0, 0.8, 0), core.V3(0.4, 0.6, 0.6)),
		node("lamp", content.ID{}, core.V3(1.6, 1, -0.8), core.V3(0.3, 2, 0.3)),
		shelf,
		{ID: id("sparks"), Name: "sparks", Pos: core.V3(1.2, 0, 1.6), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
			Components: []scenefile.Component{Emitter{Asset: sparksEmitterID}}},
	}}
	return doc, map[content.ID]*scenefile.Doc{shelfSceneID: shelfScene(0.6)}
}

// shelfSceneID names the instanced shelf scene.
var shelfSceneID = content.PathID("sceneeditor/shelf.scene")

// shelfScene is a frame with a board at the given height and a box on the
// board (the box a child of the board).
func shelfScene(board float32) *scenefile.Doc {
	id := func(s string) content.ID { return content.PathID("sceneeditor/shelf/" + s) }
	mesh := scenefile.Mesh{Asset: content.PathID("meshes/cube.gltf")}
	node := func(name string, parent content.ID, pos, scale core.Vec3) scenefile.Node {
		return scenefile.Node{ID: id(name), Parent: parent, Name: name, Pos: pos, Rot: core.QuatIdentity(), Scale: scale,
			Components: []scenefile.Component{mesh}}
	}
	return &scenefile.Doc{Nodes: []scenefile.Node{
		node("frame", content.ID{}, core.V3(0, 0.8, 0), core.V3(1.2, 1.6, 0.4)),
		node("board", content.ID{}, core.V3(0, board, 0.3), core.V3(1.2, 0.06, 0.4)),
		node("box", id("board"), core.V3(0.2, 3, 0), core.V3(0.25, 4, 0.8)),
	}}
}
