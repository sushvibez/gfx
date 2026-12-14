package scene

import (
	"errors"
	"iter"
	"slices"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ecs"
)

// Tree is the 3D scene graph implemented exactly as DESIGN.md §4.1
// decided: nodes are ecs entities (handles), their data lives in component
// columns, and parent→child world transforms propagate in one pass over
// the transform column's rows taken in tree order — no recursive tree
// walk.
type Tree struct {
	World *ecs.World

	transforms *ecs.Component[Transform]
	links      *ecs.Component[link]

	names *ecs.Component[string] // of the nodes that have one
	top   link                   // its first and last are those of the roots

	// The rows in tree order: every node directly before its descendants,
	// so a subtree is a span. It holds until changed says that nodes were
	// spawned, despawned or moved to another parent.
	order   []treeRow
	place   []int32 // where each node is in order, by entity ID
	changed bool

	// Places of the nodes whose transforms may have changed since the last
	// Update, each once.
	dirty  []int32
	marked []bool // by place: it is in dirty
}

// treeRow is one node in tree order.
type treeRow struct {
	row    int32 // its row in the transform column
	parent int32 // its parent's row, -1 for a root
	end    int32 // where its subtree ends in the order
}

// Transform is a node's local TRS plus its cached world matrix, laid out
// in one column.
type Transform struct {
	Pos   core.Vec3
	Rot   core.Quat
	Scale core.Vec3
	world core.Mat4
}

// link is the structural component: a node's parent, the siblings beside it
// and the ends of its own row of children.
type link struct {
	parent, prev, next, first, last Node
}

func NewTree() *Tree {
	w := ecs.NewWorld()
	t := &Tree{
		World:      w,
		transforms: ecs.NewComponent[Transform](w),
		links:      ecs.NewComponent[link](w),
		names:      ecs.NewComponent[string](w),
	}
	// World is public, so a node can be despawned without the tree being
	// asked. Its children become roots, after those there are.
	t.links.OnRemove(func(n Node, l *link) {
		t.unlink(l)
		for c := l.first; c != (Node{}); {
			cl := t.links.Get(c)
			next := cl.next
			t.append(c, cl, Node{})
			c = next
		}
		t.changed = true
	})
	return t
}

// Node is a scene handle — an entity with transform + link components.
type Node = ecs.Entity

// Spawn creates a node under parent (zero Entity = root). Only a node of
// this tree is a parent: a dead handle, or a live entity of World that was
// not spawned here and so has no transform to inherit, makes a root.
func (t *Tree) Spawn(parent Node) Node {
	e := t.World.Spawn()
	if !t.transforms.Has(parent) {
		parent = Node{}
	}
	t.transforms.Add(e, Transform{Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1)})
	t.links.Add(e, link{})
	t.append(e, t.links.Get(e), parent)
	t.changed = true
	return e
}

// append puts n, whose link is l, last among parent's children. It must not
// be in a row of children.
func (t *Tree) append(n Node, l *link, parent Node) {
	p := t.family(parent)
	l.parent, l.prev, l.next = parent, p.last, Node{}
	if prev := t.links.Get(p.last); prev != nil {
		prev.next = n
	} else {
		p.first = n
	}
	p.last = n
}

// unlink takes the node whose link is l out of its row of siblings.
func (t *Tree) unlink(l *link) {
	p := t.family(l.parent)
	if prev := t.links.Get(l.prev); prev != nil {
		prev.next = l.next
	} else {
		p.first = l.next
	}
	if next := t.links.Get(l.next); next != nil {
		next.prev = l.prev
	} else {
		p.last = l.prev
	}
}

// family is the link holding the ends of n's children, the roots' for the
// zero Node; nil when n is not a node of the tree.
func (t *Tree) family(n Node) *link {
	if n == (Node{}) {
		return &t.top
	}
	return t.links.Get(n)
}

// Parent returns the node's parent: the zero Node for a root, and for a node
// that is gone.
func (t *Tree) Parent(n Node) Node {
	if l := t.links.Get(n); l != nil {
		return l.parent
	}
	return Node{}
}

// Children goes through the node's children, or the roots for the zero Node,
// in order: as they were spawned or moved there. The child in hand may be
// freed or given another parent meanwhile; its siblings may not.
func (t *Tree) Children(n Node) iter.Seq[Node] {
	return func(yield func(Node) bool) {
		p := t.family(n)
		if p == nil {
			return
		}
		for c := p.first; c != (Node{}); {
			next := t.links.Get(c).next
			if !yield(c) {
				return
			}
			c = next
		}
	}
}

// Name returns the name given with SetName, "" without one.
func (t *Tree) Name(n Node) string {
	if s := t.names.Get(n); s != nil {
		return *s
	}
	return ""
}

// SetName names a node. Names need not be unique.
func (t *Tree) SetName(n Node, name string) {
	if !t.transforms.Has(n) {
		return
	}
	if name == "" {
		t.names.Remove(n)
	} else {
		t.names.Add(n, name)
	}
}

// What SetParent and SetParentInPlace return.
var (
	ErrNoNode    = errors.New("scene: not a node of this tree")
	ErrCycle     = errors.New("scene: a node cannot go under itself or its descendants")
	ErrNoInverse = errors.New("scene: a parent scaled to 0 cannot keep a node in place")
)

// SetParent moves a node, with everything below it, under parent, as its
// last child; the zero Node makes it a root. Its own position, rotation and
// scale stay as they are, so in the world it moves with the new parent. On
// an error nothing has changed.
func (t *Tree) SetParent(n, parent Node) error {
	l, p := t.links.Get(n), t.family(parent)
	if l == nil || p == nil {
		return ErrNoNode
	}
	for a := parent; a != (Node{}); a = t.links.Get(a).parent {
		if a == n {
			return ErrCycle
		}
	}
	t.unlink(l)
	t.append(n, l, parent)
	t.changed = true
	return nil
}

// SetParentInPlace is SetParent with the node staying where it is in the
// world, as its transforms are now, not as of the last Update. If the old or
// new ancestors are scaled unevenly and turned against each other, the node
// would need a shear, which a Transform cannot hold, and it changes shape.
func (t *Tree) SetParentInPlace(n, parent Node) error {
	inv, ok := t.worldNow(parent).Inverse()
	if !ok {
		return ErrNoInverse
	}
	world := t.worldNow(n)
	if err := t.SetParent(n, parent); err != nil {
		return err
	}
	tr := t.transforms.Get(n)
	tr.Pos, tr.Rot, tr.Scale = inv.Mul(world).TRS()
	return nil
}

// worldNow is the node's world matrix worked out from the transforms as they
// are, the identity for the zero Node.
func (t *Tree) worldNow(n Node) core.Mat4 {
	m := core.Mat4Identity()
	for tr := t.transforms.Get(n); tr != nil; tr = t.transforms.Get(n) {
		m = trs(tr).Mul(m)
		n = t.links.Get(n).parent
	}
	return m
}

// Free despawns a node and everything below it, children before their
// parents. World.Despawn takes the node alone, and its children become
// roots.
func (t *Tree) Free(n Node) {
	if !t.transforms.Has(n) {
		return
	}
	for at := n; ; {
		l := t.links.Get(at)
		if l.last != (Node{}) {
			at = l.last
			continue
		}
		up := l.parent
		t.World.Despawn(at)
		if at == n {
			return
		}
		at = up
	}
}

// SetLocal updates a node's local transform.
func (t *Tree) SetLocal(n Node, pos core.Vec3, rot core.Quat, scale core.Vec3) {
	if tr := t.transforms.Get(n); tr != nil {
		tr.Pos, tr.Rot, tr.Scale = pos, rot, scale
		t.mark(n)
	}
}

// Local returns a pointer to the node's transform for in-place mutation. It
// is good until the next Update, Spawn, Free or Despawn: Update recomputes only
// the nodes asked for since the last one, so a change made later through a
// kept pointer may go unseen. Take it again each time.
func (t *Tree) Local(n Node) *Transform {
	tr := t.transforms.Get(n)
	if tr != nil {
		t.mark(n)
	}
	return tr
}

// WorldMatrix returns the node's world matrix as of the last Update.
func (t *Tree) WorldMatrix(n Node) core.Mat4 {
	if tr := t.transforms.Get(n); tr != nil {
		return tr.world
	}
	return core.Mat4Identity()
}

// mark notes that a live node's transform may change before the next Update.
func (t *Tree) mark(n Node) {
	if t.changed {
		return // Update will recompute every node
	}
	if p := t.place[n.ID]; !t.marked[p] {
		t.marked[p] = true
		t.dirty = append(t.dirty, p)
	}
}

// Update brings the world matrices up to date: those of the nodes whose
// transforms were changed (SetLocal, Local) and of everything below them,
// or of every node when some were spawned, despawned or given another parent.
func (t *Tree) Update() {
	if t.changed {
		t.makeOrder()
		t.resolve(0, int32(len(t.order)))
	} else if len(t.dirty) > len(t.order)/8 {
		t.resolve(0, int32(len(t.order))) // cheaper than sorting so many
	} else {
		slices.Sort(t.dirty)
		done := int32(0)
		for _, p := range t.dirty {
			if p >= done { // not below one already resolved
				done = t.order[p].end
				t.resolve(p, done)
			}
		}
	}
	for _, p := range t.dirty {
		t.marked[p] = false
	}
	t.dirty = t.dirty[:0]
}

// resolve recomputes the world matrices of a span of the order. Parents
// come first in it.
func (t *Tree) resolve(from, to int32) {
	col := t.transforms.Column()
	for _, r := range t.order[from:to] {
		if r.parent < 0 {
			col[r.row].world = trs(&col[r.row])
		} else {
			col[r.row].world = col[r.parent].world.Mul(trs(&col[r.row]))
		}
	}
}

// makeOrder lists the rows in tree order, linear in the node count.
func (t *Tree) makeOrder() {
	n := t.transforms.Len()
	t.changed = false
	t.dirty = t.dirty[:0]
	t.marked = append(t.marked[:0], make([]bool, n)...)
	for i := range n {
		id := int(t.transforms.EntityAt(i).ID)
		if id >= len(t.place) {
			t.place = append(t.place, make([]int32, id+1-len(t.place))...)
		}
		t.place[id] = int32(i) // its row, until the walk gets to it
	}
	// Walk down to first children, along to siblings, and back up.
	t.order = t.order[:0]
	above := int32(-1) // the place of the node the walk is under
	for e := t.top.first; e != (Node{}); {
		at, l := int32(len(t.order)), t.links.Get(e)
		r := treeRow{row: t.place[e.ID], parent: -1, end: above}
		if above >= 0 {
			r.parent = t.order[above].row
		}
		t.order = append(t.order, r)
		t.place[e.ID] = at
		if l.first != (Node{}) {
			e, above = l.first, at
			continue
		}
		t.order[at].end = at + 1
		for l.next == (Node{}) && above >= 0 {
			// The subtree of the one above is done; until now its end held
			// the place above it.
			l = t.links.Get(l.parent)
			up := above
			above, t.order[up].end = t.order[up].end, int32(len(t.order))
		}
		e = l.next
	}
}

func trs(tr *Transform) core.Mat4 {
	m := tr.Rot.Mat4()
	// Scale the rotation columns, then set translation.
	for c := range 3 {
		s := [3]float32{tr.Scale.X, tr.Scale.Y, tr.Scale.Z}[c]
		m[c*4+0] *= s
		m[c*4+1] *= s
		m[c*4+2] *= s
	}
	m[12], m[13], m[14] = tr.Pos.X, tr.Pos.Y, tr.Pos.Z
	return m
}
