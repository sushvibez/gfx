// Package scenefile is the saved form of a scene (roadmap G-10): a
// versioned JSON document of nodes with stable IDs, parent links, local
// transforms and typed component payloads, which the editor writes and
// the runtime loads into a scene.Tree. Live .gml scenes stay an authoring
// path; this is what a cooked game ships.
//
// The rules:
//
//   - A node ID is a content.ID (128 bits, 32 hex digits) given when the
//     node is created and never changed: renames, reparenting and edits
//     keep it, so references to a node survive them.
//   - A node names its parent by ID; the empty parent is a root. Nodes are
//     stored parents first, but Decode accepts any order.
//   - Every component has a registered type ("mesh", "light", "collider",
//     or one an application registers). An unknown type is an error, not
//     dropped data.
//   - A document is published only whole: Decode validates everything
//     (version, IDs, duplicates, missing parents, cycles, finite
//     transforms, component types) before returning it, and returns
//     nothing on any error.
//   - Older versions are migrated on Decode, one version at a time;
//     Encode always writes the current version.
package scenefile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
)

// Version is the format Encode writes.
const Version = 2

// Doc is a scene document.
type Doc struct {
	Nodes []Node
}

// Node is one node.
type Node struct {
	ID         content.ID
	Parent     content.ID // zero: a root
	Name       string     // for people; not an identity
	Pos        core.Vec3
	Rot        core.Quat
	Scale      core.Vec3
	Components []Component
}

// Component is a typed payload on a node. Kind names its registered type.
type Component interface{ Kind() string }

// Mesh draws a cooked mesh asset.
type Mesh struct {
	Asset content.ID `json:"asset"`
}

// Light is a light at its node. A spot shines along the node's -Z and so does
// a sun, whose place does not matter; a point light shines every way.
// Intensity multiplies Color, in the units of render's lights: about 3 is a
// sun at noon (render.FrameSettings.Sun), and a lamp's falls off with distance
// to nothing at Range (0: 10). The node's scale changes neither.
type Light struct {
	Type      string     `json:"type"` // "point", "spot", "sun"
	Color     [3]float32 `json:"color"`
	Intensity float32    `json:"intensity"`
	Range     float32    `json:"range,omitempty"`
}

// Collider is a physics shape, centred on its node and turned with it. Size
// is the whole of it, in the node's units:
//
//   - box: width, height and depth;
//   - sphere: the diameter, in the first; the others are not used;
//   - capsule: the diameter in the first and the full height, round ends
//     included, along the node's Y in the second.
//
// The node's scale in the world, its parents' included, scales it. A sphere
// or capsule scaled unevenly has no shape, and neither has a box skewed by
// parents that are scaled unevenly and turned: playing those is an error.
type Collider struct {
	Shape   string     `json:"shape"` // "box", "sphere", "capsule"
	Size    [3]float32 `json:"size"`
	Trigger bool       `json:"trigger,omitempty"`
}

// isNilPointer reports a typed nil (a nil *Mesh in the interface).
func isNilPointer(c Component) bool {
	v := reflect.ValueOf(c)
	return v.Kind() == reflect.Pointer && v.IsNil()
}

// The built-in payloads' own rules, checked by Validate.
func (m Mesh) validate() error {
	if m.Asset.IsZero() {
		return errors.New("mesh has no asset")
	}
	return nil
}

func (l Light) validate() error {
	switch l.Type {
	case "point", "spot", "sun":
	default:
		return fmt.Errorf("light type %q (want point, spot or sun)", l.Type)
	}
	for _, v := range []float32{l.Color[0], l.Color[1], l.Color[2], l.Intensity, l.Range} {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
			return errors.New("light color, intensity and range must be finite and not negative")
		}
	}
	return nil
}

func (c Collider) validate() error {
	switch c.Shape {
	case "box", "sphere", "capsule":
	default:
		return fmt.Errorf("collider shape %q (want box, sphere or capsule)", c.Shape)
	}
	for _, v := range c.Size {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
			return errors.New("collider size must be finite and not negative")
		}
	}
	return nil
}

func (Mesh) Kind() string     { return "mesh" }
func (Light) Kind() string    { return "light" }
func (Collider) Kind() string { return "collider" }

var registry = map[string]func() Component{
	"mesh":     func() Component { return &Mesh{} },
	"light":    func() Component { return &Light{} },
	"collider": func() Component { return &Collider{} },
}

// Register adds a component type; new returns a pointer to a zero value
// that JSON decodes into. Registering a name twice panics.
func Register(kind string, new func() Component) {
	if _, dup := registry[kind]; dup {
		panic("scenefile: component type " + kind + " registered twice")
	}
	registry[kind] = new
}

// Errors Decode and Validate wrap.
var (
	ErrVersion   = errors.New("scenefile: unsupported version")
	ErrInvalid   = errors.New("scenefile: invalid document")
	ErrComponent = errors.New("scenefile: unknown component type")
)

// ---- the wire form (version 2) ----

type wireDoc struct {
	Version int        `json:"version"`
	Nodes   []wireNode `json:"nodes"`
}

type wireNode struct {
	ID         content.ID      `json:"id"`
	Parent     *content.ID     `json:"parent,omitempty"`
	Name       string          `json:"name,omitempty"`
	Pos        [3]float32      `json:"pos"`
	Rot        [4]float32      `json:"rot"` // x, y, z, w
	Scale      [3]float32      `json:"scale"`
	Components []wireComponent `json:"components,omitempty"`
}

type wireComponent struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// Encode validates the document and writes it in the current version,
// nodes parents first (ties in document order), one node per line.
func (d *Doc) Encode() ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\"version\":%d,\"nodes\":[", Version)
	for i, n := range d.ordered() {
		w := wireNode{ID: n.ID, Name: n.Name,
			Pos: [3]float32{n.Pos.X, n.Pos.Y, n.Pos.Z}, Rot: [4]float32{n.Rot.X, n.Rot.Y, n.Rot.Z, n.Rot.W},
			Scale: [3]float32{n.Scale.X, n.Scale.Y, n.Scale.Z}}
		if !n.Parent.IsZero() {
			p := n.Parent
			w.Parent = &p
		}
		for _, c := range n.Components {
			data, err := json.Marshal(c)
			if err != nil {
				return nil, err
			}
			w.Components = append(w.Components, wireComponent{Type: c.Kind(), Data: data})
		}
		line, err := json.Marshal(w)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("\n ")
		b.Write(line)
	}
	b.WriteString("\n]}\n")
	return b.Bytes(), nil
}

// ordered is the nodes with every parent before its children.
func (d *Doc) ordered() []*Node {
	idx := map[content.ID]int{}
	for i := range d.Nodes {
		idx[d.Nodes[i].ID] = i
	}
	depth := func(i int) int {
		n := 0
		for p := d.Nodes[i].Parent; !p.IsZero(); p = d.Nodes[idx[p]].Parent {
			n++
		}
		return n
	}
	order := make([]int, len(d.Nodes))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return depth(a) - depth(b) })
	out := make([]*Node, len(order))
	for k, i := range order {
		out[k] = &d.Nodes[i]
	}
	return out
}

// Decode reads a document of any supported version, migrates it to the
// current one and validates it; on any error it returns no document.
func Decode(b []byte) (*Doc, error) {
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return nil, fmt.Errorf("scenefile: %w", err)
	}
	switch head.Version {
	case 1:
		var err error
		if b, err = migrateV1(b); err != nil {
			return nil, err
		}
	case Version:
	default:
		return nil, fmt.Errorf("%w %d (this build reads 1 and %d)", ErrVersion, head.Version, Version)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var w wireDoc
	if err := dec.Decode(&w); err != nil {
		return nil, fmt.Errorf("scenefile: %w", err)
	}
	d := &Doc{}
	for i, wn := range w.Nodes {
		n := Node{ID: wn.ID, Name: wn.Name,
			Pos: core.V3(wn.Pos[0], wn.Pos[1], wn.Pos[2]), Rot: core.Quat{X: wn.Rot[0], Y: wn.Rot[1], Z: wn.Rot[2], W: wn.Rot[3]},
			Scale: core.V3(wn.Scale[0], wn.Scale[1], wn.Scale[2])}
		if wn.Parent != nil {
			n.Parent = *wn.Parent
		}
		for j, wc := range wn.Components {
			mk, ok := registry[wc.Type]
			if !ok {
				return nil, fmt.Errorf("%w %q on node %d (%s)", ErrComponent, wc.Type, i, wn.ID)
			}
			if d := bytes.TrimSpace(wc.Data); len(d) == 0 || bytes.Equal(d, []byte("null")) {
				return nil, fmt.Errorf("%w: node %d (%s) component %d (%s) has no data", ErrInvalid, i, wn.ID, j, wc.Type)
			}
			c := mk()
			cd := json.NewDecoder(bytes.NewReader(wc.Data))
			cd.DisallowUnknownFields()
			if err := cd.Decode(c); err != nil {
				return nil, fmt.Errorf("scenefile: node %d (%s) component %d (%s): %w", i, wn.ID, j, wc.Type, err)
			}
			n.Components = append(n.Components, deref(c))
		}
		d.Nodes = append(d.Nodes, n)
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return d, nil
}

// deref turns the built-in types' decode pointers back into values, so a
// decoded document compares equal to the one that was encoded.
func deref(c Component) Component {
	switch v := c.(type) {
	case *Mesh:
		return *v
	case *Light:
		return *v
	case *Collider:
		return *v
	case *Instance:
		return *v
	}
	return c
}

// Validate checks IDs, parents, cycles, transforms and components.
func (d *Doc) Validate() error {
	idx := map[content.ID]int{}
	for i, n := range d.Nodes {
		if n.ID.IsZero() {
			return fmt.Errorf("%w: node %d (%q) has no ID", ErrInvalid, i, n.Name)
		}
		if j, dup := idx[n.ID]; dup {
			return fmt.Errorf("%w: nodes %d and %d share the ID %s", ErrInvalid, j, i, n.ID)
		}
		idx[n.ID] = i
		for _, v := range []float32{n.Pos.X, n.Pos.Y, n.Pos.Z, n.Rot.X, n.Rot.Y, n.Rot.Z, n.Rot.W, n.Scale.X, n.Scale.Y, n.Scale.Z} {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return fmt.Errorf("%w: node %s has a non-finite transform", ErrInvalid, n.ID)
			}
		}
		if q := n.Rot; math.Abs(float64(q.X*q.X+q.Y*q.Y+q.Z*q.Z+q.W*q.W)-1) > 1e-3 {
			return fmt.Errorf("%w: node %s's rotation is not a unit quaternion", ErrInvalid, n.ID)
		}
		for j, c := range n.Components {
			if c == nil || isNilPointer(c) {
				return fmt.Errorf("%w: node %s component %d is nil", ErrInvalid, n.ID, j)
			}
			if _, ok := registry[c.Kind()]; !ok {
				return fmt.Errorf("%w %q on node %s", ErrComponent, c.Kind(), n.ID)
			}
			if v, ok := c.(interface{ validate() error }); ok {
				if err := v.validate(); err != nil {
					return fmt.Errorf("%w: node %s component %d (%s): %v", ErrInvalid, n.ID, j, c.Kind(), err)
				}
			}
		}
	}
	for _, n := range d.Nodes {
		if !n.Parent.IsZero() {
			if _, ok := idx[n.Parent]; !ok {
				return fmt.Errorf("%w: node %s's parent %s is not in the document", ErrInvalid, n.ID, n.Parent)
			}
		}
	}
	// Cycles: walk up from each node; more steps than nodes is a loop.
	for _, n := range d.Nodes {
		steps := 0
		for p := n.Parent; !p.IsZero(); p = d.Nodes[idx[p]].Parent {
			if steps++; steps > len(d.Nodes) || p == n.ID {
				return fmt.Errorf("%w: node %s is its own ancestor (a parent cycle)", ErrInvalid, n.ID)
			}
		}
	}
	return nil
}

// Instantiate creates the document's nodes in a tree, under parent (the
// zero Node for the tree's root), and returns each node ID's scene node.
// The document must be valid.
func (d *Doc) Instantiate(t *scene.Tree, parent scene.Node) (map[content.ID]scene.Node, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	out := make(map[content.ID]scene.Node, len(d.Nodes))
	for _, n := range d.ordered() {
		p := parent
		if !n.Parent.IsZero() {
			p = out[n.Parent]
		}
		sn := t.Spawn(p)
		t.SetLocal(sn, n.Pos, n.Rot, n.Scale)
		t.SetName(sn, n.Name)
		out[n.ID] = sn
	}
	return out, nil
}
