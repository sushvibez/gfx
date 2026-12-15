// Package play runs saved scenes (scene/scenefile): it adds a document's
// nodes to a scene.Tree and makes an object for each of their components,
// which follows its node until the node goes. DESIGN.md §4.1.
//
// What a component becomes is up to the Maker its type has. "collider" comes
// with a Scene: a body in its physics world. "mesh" and "light" come with a
// Drawing, which a program that only simulates does not make. A game adds its
// own types; a type without a Maker is passed over.
//
// The game owns the loop: each frame it moves nodes through Tree, then calls
// Update, then Drawing.Draw. All of a Scene belongs to one goroutine.
package play

import (
	"fmt"
	"slices"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/physics/p3"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// Part is the object a component became.
type Part interface {
	// Update brings the part in line with its node. It comes once a frame,
	// after the world matrices are made, a parent's before its children's.
	Update() error
	// Destroy releases what the part holds, as its node is removed.
	Destroy()
}

// Maker makes the part of a component on node n. The node's world matrix is
// up to date. c is the node's own copy.
type Maker func(s *Scene, id content.ID, n scene.Node, c scenefile.Component) (Part, error)

// Scene is a scene being played.
type Scene struct {
	Tree  *scene.Tree // move nodes here; add and remove them with Add and Remove
	World *p3.World   // the colliders' bodies

	live   *scenefile.Live
	makers map[string]Maker
	parts  []*part // in the order they were made, parents first
	gone   bool    // some of parts are
	byNode map[content.ID][]*part
	owners map[p3.BodyID]content.ID

	added []content.ID // by the Add under way
}

type part struct {
	Part
	id   content.ID
	kind string
	gone bool
}

// New returns an empty scene. load finds the scenes that documents instance;
// nil if none do.
func New(load func(content.ID) (*scenefile.Doc, error)) *Scene {
	s := &Scene{
		Tree:   scene.NewTree(),
		World:  p3.NewWorld(),
		makers: map[string]Maker{},
		byNode: map[content.ID][]*part{},
		owners: map[p3.BodyID]content.ID{},
	}
	s.live = scenefile.NewLive(s.Tree, load)
	s.live.Hooks.Create = func(id content.ID, _ *scenefile.Node) { s.added = append(s.added, id) }
	s.live.Hooks.Destroy = s.destroyed
	s.Handle(scenefile.Collider{}.Kind(), makeCollider)
	return s
}

// Handle sets what makes the parts of a component type, in place of what did.
// It is for the documents added from then on.
func (s *Scene) Handle(kind string, mk Maker) { s.makers[kind] = mk }

// Add adds a document, its roots under parent (the zero ID: as roots), with
// the scenes it instances, and makes their parts. On an error nothing stays.
func (s *Scene) Add(d *scenefile.Doc, parent content.ID) error {
	outer := s.added // a Maker may add a scene of its own
	s.added = nil
	err := s.live.Add(d, parent)
	added := s.added
	s.added = outer
	if err != nil {
		return err
	}
	s.Tree.Update()
	for _, id := range added { // parents first
		n, node, ok := s.live.Node(id)
		if !ok {
			continue // removed by a part before it
		}
		for _, c := range n.Components {
			mk := s.makers[c.Kind()]
			if mk == nil {
				continue
			}
			p, err := mk(s, id, node, c)
			if err != nil {
				for _, n := range d.Nodes {
					if n.Parent.IsZero() {
						s.Remove(n.ID)
					}
				}
				return fmt.Errorf("play: node %s (%q), %s: %w", id, n.Name, c.Kind(), err)
			}
			made := &part{Part: p, id: id, kind: c.Kind()}
			s.parts = append(s.parts, made)
			s.byNode[id] = append(s.byNode[id], made)
		}
	}
	return nil
}

// Remove removes a node and everything below it, children first, with their
// parts. Nodes must not be despawned through Tree: their parts would stay.
func (s *Scene) Remove(id content.ID) { s.live.Remove(id) }

// destroyed is called for every node that is removed.
func (s *Scene) destroyed(id content.ID) {
	ps := s.byNode[id]
	for _, p := range slices.Backward(ps) {
		p.Destroy()
		p.gone, s.gone = true, true
	}
	delete(s.byNode, id)
}

// Update makes the world matrices of the nodes that moved, then updates the
// parts. A part that cannot follow its node stays as it was; the first such
// error is returned, and the others are updated all the same.
func (s *Scene) Update() error {
	s.Tree.Update()
	if s.gone {
		s.gone = false
		s.parts = slices.DeleteFunc(s.parts, func(p *part) bool { return p.gone })
	}
	var first error
	for _, p := range s.parts {
		if p.gone {
			continue // removed by a part before it
		}
		if err := p.Update(); err != nil && first == nil {
			first = fmt.Errorf("play: node %s, %s: %w", p.id, p.kind, err)
		}
	}
	return first
}

// Node returns the tree's node of a document's node, by its ID; for one of an
// instanced scene, that is scenefile.InstanceNodeID.
func (s *Scene) Node(id content.ID) (scene.Node, bool) {
	_, n, ok := s.live.Node(id)
	return n, ok
}

// Data returns what a node was made from: its document node, or for one of an
// instanced scene, that scene's node with the instance's overrides applied.
func (s *Scene) Data(id content.ID) (scenefile.Node, bool) {
	n, _, ok := s.live.Node(id)
	return n, ok
}

// Parts returns the parts of a node, in the order of its components.
func (s *Scene) Parts(id content.ID) []Part {
	var out []Part
	for _, p := range s.byNode[id] {
		out = append(out, p.Part)
	}
	return out
}

// Owner returns the node whose collider made a body, such as one a ray met.
func (s *Scene) Owner(b p3.BodyID) (content.ID, bool) {
	id, ok := s.owners[b]
	return id, ok
}
