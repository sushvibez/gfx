//go:build linux || windows || js

// Command sceneeditor is the scene editor slice (roadmap G-12): an
// outliner and an inspector over a saved scene document (scene/scenefile),
// selecting objects by their stable IDs, and one transform — position —
// edited through the inspector and seen in the 3D viewport.
//
// The rules:
//
//   - The document (scenefile.Doc) is the saved data; the live scene.Tree
//     is the preview. Every edit goes through Editor.SetPosition, which
//     writes both, so what the viewport draws and what Save writes are the
//     same value.
//
//   - Objects are named by their content IDs everywhere: the outliner's
//     items, the selection, viewport picking (a ray against each object's
//     box, so it needs no GPU) and the inspector.
//
//   - The inspector edits the selected object's local position; a field
//     applies on Enter. A value that is not a finite number is refused and
//     the field shows the position again.
//
//     go run ./sceneeditor                       # edit the built-in scene
//     go run ./sceneeditor -scene in.json -save out.json
//     go run ./sceneeditor -screenshot out.png
package main

import (
	"fmt"
	"math"
	"strconv"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

// Editor is one open scene.
type Editor struct {
	Doc     *scenefile.Doc
	Tree    *scene.Tree
	Outline ui.Outline

	live   map[content.ID]scene.Node
	index  map[content.ID]int // node index in Doc.Nodes
	fields [3]*ui.InputState  // the inspector's x, y, z
	shown  string             // the selection the fields were filled for
	Status string             // the last refusal, for the inspector
}

// NewEditor opens a document: its nodes are instantiated into a fresh
// tree, and the outliner lists them by ID in document hierarchy.
func NewEditor(doc *scenefile.Doc) (*Editor, error) {
	e := &Editor{Doc: doc, Tree: scene.NewTree(), index: map[content.ID]int{}}
	live, err := doc.Instantiate(e.Tree, scene.Node{})
	if err != nil {
		return nil, err
	}
	e.live = live
	e.Tree.Update()
	items := map[content.ID]*ui.OutlineItem{}
	for i := range doc.Nodes {
		n := &doc.Nodes[i]
		e.index[n.ID] = i
		label := n.Name
		if label == "" {
			label = n.ID.String()[:8]
		}
		items[n.ID] = &ui.OutlineItem{ID: n.ID.String(), Label: label}
	}
	e.Outline.Expanded = map[string]bool{}
	for i := range doc.Nodes {
		n := &doc.Nodes[i]
		if p, ok := items[n.Parent]; ok && !n.Parent.IsZero() {
			p.Children = append(p.Children, items[n.ID])
			e.Outline.Expanded[p.ID] = true
		} else {
			e.Outline.Roots = append(e.Outline.Roots, items[n.ID])
		}
	}
	for i := range e.fields {
		axis := i
		e.fields[i] = &ui.InputState{}
		e.fields[i].OnSubmit(func(s string) { e.applyField(axis, s) })
	}
	return e, nil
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
	if _, ok := e.index[id]; !ok {
		return false
	}
	e.Outline.Selected = id.String()
	e.syncFields()
	return true
}

// Node is an object's saved data.
func (e *Editor) Node(id content.ID) (*scenefile.Node, bool) {
	i, ok := e.index[id]
	if !ok {
		return nil, false
	}
	return &e.Doc.Nodes[i], true
}

// SetPosition sets an object's local position in the document and in the
// preview tree, the one path every position edit takes.
func (e *Editor) SetPosition(id content.ID, pos core.Vec3) error {
	n, ok := e.Node(id)
	if !ok {
		return fmt.Errorf("sceneeditor: no object %s", id)
	}
	for _, v := range []float32{pos.X, pos.Y, pos.Z} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("sceneeditor: position %v is not finite", pos)
		}
	}
	n.Pos = pos
	e.Tree.SetLocal(e.live[id], n.Pos, n.Rot, n.Scale)
	e.Tree.Update()
	e.shown = "" // refill the fields from the new value
	return nil
}

// PreviewLocal is the local position the preview tree holds for id.
func (e *Editor) PreviewLocal(id content.ID) (core.Vec3, bool) {
	nd, ok := e.live[id]
	if !ok {
		return core.Vec3{}, false
	}
	return e.Tree.Local(nd).Pos, true
}

// World is the object's world matrix in the preview.
func (e *Editor) World(id content.ID) core.Mat4 { return e.Tree.WorldMatrix(e.live[id]) }

// Save encodes the document.
func (e *Editor) Save() ([]byte, error) { return e.Doc.Encode() }

// Drawable is one object the viewport draws: a unit cube under World.
type Drawable struct {
	ID       content.ID
	World    core.Mat4
	Selected bool
}

// Preview lists what the viewport draws, in document order: every object
// with a mesh component.
func (e *Editor) Preview() []Drawable {
	sel := e.Selected()
	var out []Drawable
	for i := range e.Doc.Nodes {
		n := &e.Doc.Nodes[i]
		if !hasMesh(n) {
			continue
		}
		out = append(out, Drawable{ID: n.ID, World: e.World(n.ID), Selected: n.ID == sel})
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

// Pick returns the nearest object whose box the ray o + t·d crosses.
func (e *Editor) Pick(o, d core.Vec3) (content.ID, bool) {
	best, found := float32(math32.MaxFloat32), false
	var id content.ID
	for _, dr := range e.Preview() {
		inv, ok := dr.World.Inverse()
		if !ok {
			continue
		}
		lo, ld := inv.MulPoint(o), inv.MulDir(d)
		if t, ok := rayUnitBox(lo, ld); ok && t < best {
			best, id, found = t, dr.ID, true
		}
	}
	return id, found
}

// PickScreen picks through the viewport: (x, y) in viewport-local
// logical pixels, viewProj the camera's.
func (e *Editor) PickScreen(viewProj core.Mat4, x, y, w, h float32) (content.ID, bool) {
	o, d, ok := screenRay(viewProj, x, y, w, h)
	if !ok {
		return content.ID{}, false
	}
	return e.Pick(o, d)
}

// rayUnitBox intersects a ray with the box [-0.5, 0.5]³ (slab method); the
// parameter is in units of d, so it compares across objects.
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

// screenRay is render.ScreenRay without the render import (kept GPU- and
// cgo-free for the editor model): unproject the near and far points.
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
	n, ok := e.Node(e.Selected())
	for i, f := range e.fields {
		if !ok {
			f.SetText("")
			continue
		}
		f.SetText(formatCoord([3]float32{n.Pos.X, n.Pos.Y, n.Pos.Z}[i]))
	}
}

func formatCoord(v float32) string { return strconv.FormatFloat(float64(v), 'g', -1, 32) }

// applyField applies an inspector field: the selected object's position
// with that axis replaced.
func (e *Editor) applyField(axis int, s string) {
	id := e.Selected()
	n, ok := e.Node(id)
	if !ok {
		return
	}
	v, err := strconv.ParseFloat(s, 32)
	pos := n.Pos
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
		e.shown = "" // show the position again
		e.syncFields()
		return
	}
	e.Status = ""
	e.syncFields()
}

// View is the editor's layout: outliner, viewport, inspector.
func (e *Editor) View(vp ui.Element) ui.Element {
	e.syncFields()
	tm := ui.CurrentTheme()
	insp := ui.Div().Col().Gap(6).P(12).W(220).Bg(tm.Surface).Children(ui.Text("Inspector", tm.Text).Bold())
	if n, ok := e.Node(e.Selected()); ok {
		name := n.Name
		if name == "" {
			name = n.ID.String()
		}
		insp.Children(
			ui.Text(name, tm.Text).ObjectName("inspector-name"),
			ui.Text(n.ID.String()[:16]+"…", tm.Dim).SizePx(11),
			ui.Text("Position", tm.Dim),
		)
		for i, axis := range []string{"x", "y", "z"} {
			insp.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(
				ui.Text(axis, tm.Dim).W(14),
				ui.Input(e.fields[i], 150).FocusID("pos-"+axis),
			))
		}
		if e.Status != "" {
			insp.Children(ui.Text(e.Status, ui.RGB(0xff8a80)).ObjectName("inspector-status"))
		}
	} else {
		insp.Children(ui.Text("Select an object", tm.Dim))
	}
	out := ui.Div().Col().W(200).P(8).Bg(tm.Surface).Children(ui.Text("Scene", tm.Text).Bold(), ui.Outliner(&e.Outline))
	return ui.Div().Row().Grow().Gap(8).P(8).Bg(tm.Window).Children(out, ui.Div().Grow().Children(vp), insp)
}

// defaultScene is the built-in scene: a ground, a crate on a table (the
// crate a child of the table) and a lamp post, with fixed IDs.
func defaultScene() *scenefile.Doc {
	id := func(s string) content.ID { return content.PathID("sceneeditor/" + s) }
	mesh := scenefile.Mesh{Asset: content.PathID("meshes/cube.gltf")}
	node := func(name string, parent content.ID, pos, scale core.Vec3) scenefile.Node {
		return scenefile.Node{ID: id(name), Parent: parent, Name: name, Pos: pos, Rot: core.QuatIdentity(), Scale: scale,
			Components: []scenefile.Component{mesh}}
	}
	return &scenefile.Doc{Nodes: []scenefile.Node{
		node("ground", content.ID{}, core.V3(0, -0.15, 0), core.V3(8, 0.3, 8)),
		node("table", content.ID{}, core.V3(-1, 0.4, 0), core.V3(1.6, 0.8, 1)),
		node("crate", id("table"), core.V3(0, 0.8, 0), core.V3(0.4, 0.6, 0.6)),
		node("lamp", content.ID{}, core.V3(1.6, 1, -0.8), core.V3(0.3, 2, 0.3)),
	}}
}
