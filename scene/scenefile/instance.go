package scenefile

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
)

// Scene instancing (roadmap G-11). A node with an Instance component pulls
// another scene document in under itself; Overrides change that scene's
// nodes for this instance only.
//
// The rules:
//
//   - Identity: each node an instance brings gets the ID
//     InstanceNodeID(instance node, inner node) — a hash of the two, so it
//     is the same on every load of the same documents and different in
//     two instances of one scene. References and overrides survive a
//     reload because nothing about them depends on load order.
//   - Overrides name the inner node by its ID in the instanced scene and
//     replace the fields they set (position, rotation, scale, name). An
//     override of a node the scene no longer has is an error naming both.
//   - Order: Add creates nodes parents first (an instance's root under
//     the instance node, then its children), then runs Ready children
//     first, so a node's subtree is complete and ready before it is
//     (Godot's _ready order). Remove tears a subtree down children first,
//     calling Destroy exactly once per node.
//   - An instance that, directly or through others, instances itself is
//     an error.
//   - Payloads are per node: every live node holds its own deep copy of
//     its components (a JSON round trip through the registered type), so
//     editing one instance's light, in a Create hook or later, changes
//     neither its siblings nor the loaded prefab Doc.

// Instance pulls a scene document in under its node.
type Instance struct {
	Scene     content.ID `json:"scene"`
	Overrides []Override `json:"overrides,omitempty"`
}

// Override changes one node of an instanced scene.
type Override struct {
	Node  content.ID  `json:"node"` // the node's ID in the instanced scene
	Pos   *[3]float32 `json:"pos,omitempty"`
	Rot   *[4]float32 `json:"rot,omitempty"`
	Scale *[3]float32 `json:"scale,omitempty"`
	Name  *string     `json:"name,omitempty"`
}

func (Instance) Kind() string { return "instance" }

func (i Instance) validate() error {
	if i.Scene.IsZero() {
		return errors.New("instance names no scene")
	}
	for _, o := range i.Overrides {
		if o.Node.IsZero() {
			return errors.New("an override names no node")
		}
	}
	return nil
}

func init() { registry["instance"] = func() Component { return &Instance{} } }

// InstanceNodeID is the ID a node of an instanced scene has in the scene
// that instances it.
func InstanceNodeID(instance, inner content.ID) content.ID {
	h := sha256.New()
	h.Write([]byte("gfx-instance\x00"))
	h.Write(instance[:])
	h.Write(inner[:])
	var id content.ID
	copy(id[:], h.Sum(nil))
	return id
}

// Hooks are a live scene's lifecycle callbacks; any may be nil.
type Hooks struct {
	Create  func(id content.ID, n *Node) // as each node is created, parents first
	Ready   func(id content.ID)          // after Add created everything, children first
	Destroy func(id content.ID)          // as Remove tears nodes down, children first
}

// Live is a scene being played: documents added to a scene.Tree, with
// their instances expanded.
type Live struct {
	Tree  *scene.Tree
	Load  func(id content.ID) (*Doc, error) // finds an instanced scene
	Hooks Hooks

	nodes map[content.ID]*liveNode
}

type liveNode struct {
	node     scene.Node
	parent   content.ID
	children []content.ID
	data     Node
}

// NewLive returns an empty live scene over a tree.
func NewLive(t *scene.Tree, load func(content.ID) (*Doc, error)) *Live {
	return &Live{Tree: t, Load: load, nodes: map[content.ID]*liveNode{}}
}

// Node returns a live node's data and its scene node.
func (l *Live) Node(id content.ID) (Node, scene.Node, bool) {
	n, ok := l.nodes[id]
	if !ok {
		return Node{}, scene.Node{}, false
	}
	return n.data, n.node, true
}

// Len is the number of live nodes.
func (l *Live) Len() int { return len(l.nodes) }

// Add instantiates a document (its roots under parent; the zero ID for
// the tree's top), expanding instances. On an error nothing is added.
func (l *Live) Add(d *Doc, parent content.ID) error {
	var plan []Node // the expanded nodes, parents first
	if err := l.expand(d, content.ID{}, parent, nil, &plan); err != nil {
		return err
	}
	for _, n := range plan {
		if _, dup := l.nodes[n.ID]; dup {
			return fmt.Errorf("%w: node %s is already in the live scene", ErrInvalid, n.ID)
		}
	}
	for i := range plan {
		n := plan[i]
		var pnode scene.Node
		if pn := l.nodes[n.Parent]; pn != nil {
			pnode = pn.node
			pn.children = append(pn.children, n.ID)
		}
		sn := l.Tree.Spawn(pnode)
		l.Tree.SetLocal(sn, n.Pos, n.Rot, n.Scale)
		l.Tree.SetName(sn, n.Name)
		l.nodes[n.ID] = &liveNode{node: sn, parent: n.Parent, data: n}
		if l.Hooks.Create != nil {
			l.Hooks.Create(n.ID, &l.nodes[n.ID].data)
		}
	}
	if l.Hooks.Ready != nil {
		for i := len(plan) - 1; i >= 0; i-- { // children before parents
			l.Hooks.Ready(plan[i].ID)
		}
	}
	return nil
}

// expand lists d's nodes (re-identified under instance when it is not
// zero, roots re-parented to parent) and the nodes of its instances,
// parents first.
func (l *Live) expand(d *Doc, instance, parent content.ID, stack []content.ID, plan *[]Node) error {
	if err := d.Validate(); err != nil {
		return err
	}
	rename := func(id content.ID) content.ID {
		if instance.IsZero() {
			return id
		}
		return InstanceNodeID(instance, id)
	}
	for _, n := range d.ordered() {
		out := *n
		out.ID = rename(n.ID)
		if n.Parent.IsZero() {
			out.Parent = parent
		} else {
			out.Parent = rename(n.Parent)
		}
		out.Components = nil
		var inst *Instance
		for _, c := range n.Components {
			switch v := c.(type) {
			case Instance:
				inst = &v
			case *Instance:
				inst = v
			default:
				out.Components = append(out.Components, cloneComponent(c))
			}
		}
		*plan = append(*plan, out)
		if inst == nil {
			continue
		}
		for _, s := range stack {
			if s == inst.Scene {
				return fmt.Errorf("%w: scene %s instances itself (through node %s)", ErrInvalid, inst.Scene, out.ID)
			}
		}
		if l.Load == nil {
			return fmt.Errorf("%w: node %s instances scene %s, but the live scene has no loader", ErrInvalid, out.ID, inst.Scene)
		}
		sub, err := l.Load(inst.Scene)
		if err != nil {
			return fmt.Errorf("scenefile: node %s instances scene %s: %w", out.ID, inst.Scene, err)
		}
		sub, err = applyOverrides(sub, inst)
		if err != nil {
			return fmt.Errorf("scenefile: node %s: %w", out.ID, err)
		}
		if err := l.expand(sub, out.ID, out.ID, append(stack, inst.Scene), plan); err != nil {
			return err
		}
	}
	return nil
}

// applyOverrides returns a copy of d with the instance's overrides set.
func applyOverrides(d *Doc, inst *Instance) (*Doc, error) {
	cp := &Doc{Nodes: append([]Node(nil), d.Nodes...)}
	for _, o := range inst.Overrides {
		i := -1
		for j := range cp.Nodes {
			if cp.Nodes[j].ID == o.Node {
				i = j
			}
		}
		if i < 0 {
			return nil, fmt.Errorf("%w: an override names node %s, which scene %s does not have", ErrInvalid, o.Node, inst.Scene)
		}
		n := &cp.Nodes[i]
		if o.Pos != nil {
			n.Pos = core.V3(o.Pos[0], o.Pos[1], o.Pos[2])
		}
		if o.Rot != nil {
			n.Rot = core.Quat{X: o.Rot[0], Y: o.Rot[1], Z: o.Rot[2], W: o.Rot[3]}
		}
		if o.Scale != nil {
			n.Scale = core.V3(o.Scale[0], o.Scale[1], o.Scale[2])
		}
		if o.Name != nil {
			n.Name = *o.Name
		}
	}
	return cp, nil
}

// Remove tears down a node and everything under it, children first,
// calling Destroy once per node and despawning it from the tree. Removing
// an ID that is not live does nothing.
func (l *Live) Remove(id content.ID) {
	n, ok := l.nodes[id]
	if !ok {
		return
	}
	for len(n.children) > 0 {
		c := n.children[len(n.children)-1]
		n.children = n.children[:len(n.children)-1]
		l.Remove(c)
	}
	if p := l.nodes[n.parent]; p != nil {
		for i, c := range p.children {
			if c == id {
				p.children = append(p.children[:i], p.children[i+1:]...)
				break
			}
		}
	}
	delete(l.nodes, id)
	l.Tree.World.Despawn(n.node)
	if l.Hooks.Destroy != nil {
		l.Hooks.Destroy(id)
	}
}

// cloneComponent is a deep copy of a component for one live node, so
// instances of a prefab (and the prefab's Doc itself) never share a
// mutable payload: a Create hook editing one instance's light leaves the
// sibling and the source alone. A component is what it serializes to (the
// registry's contract), so the copy is a JSON round trip through a fresh
// value of its registered type, in the same form (value or pointer) as
// the original. An unregistered or unencodable payload is copied
// shallowly (one level, by reflection).
func cloneComponent(c Component) Component {
	if c == nil || isNilPointer(c) {
		return c
	}
	ptr := reflect.ValueOf(c).Kind() == reflect.Pointer
	if mk, ok := registry[c.Kind()]; ok {
		if data, err := json.Marshal(c); err == nil {
			fresh := mk()
			if err := json.Unmarshal(data, fresh); err == nil {
				fv := reflect.ValueOf(fresh)
				switch {
				case ptr && fv.Type() == reflect.TypeOf(c):
					return fresh
				case !ptr && fv.Kind() == reflect.Pointer && fv.Elem().Type() == reflect.TypeOf(c):
					return fv.Elem().Interface().(Component)
				}
			}
		}
	}
	v := reflect.ValueOf(c)
	if ptr {
		cp := reflect.New(v.Elem().Type())
		cp.Elem().Set(v.Elem())
		return cp.Interface().(Component)
	}
	return c // a value: the interface already holds its own copy
}
