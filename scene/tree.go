package scene

import (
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

	// The rows in tree order: every node directly before its descendants,
	// so a subtree is a span. It holds until a node is spawned or despawned
	// (inOrder).
	order   []treeRow
	place   []int32 // where each node is in order, by entity ID
	built   int     // nodes when the order was made
	changed bool    // nodes were spawned since

	// Places of the nodes whose transforms may have changed since the last
	// Update, each once.
	dirty  []int32
	marked []bool // by place: it is in dirty

	// makeOrder's scratch, by row: the first child and the next sibling.
	child, sibling []int32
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

// link is the structural component.
type link struct {
	parent ecs.Entity
}

func NewTree() *Tree {
	w := ecs.NewWorld()
	return &Tree{
		World:      w,
		transforms: ecs.NewComponent[Transform](w),
		links:      ecs.NewComponent[link](w),
	}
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
	t.links.Add(e, link{parent: parent})
	t.changed = true
	return e
}

// SetLocal updates a node's local transform.
func (t *Tree) SetLocal(n Node, pos core.Vec3, rot core.Quat, scale core.Vec3) {
	if tr := t.transforms.Get(n); tr != nil {
		tr.Pos, tr.Rot, tr.Scale = pos, rot, scale
		t.mark(n)
	}
}

// Local returns a pointer to the node's transform for in-place mutation. It
// is good until the next Update, Spawn or Despawn: Update recomputes only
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
	if !t.inOrder() {
		return // Update will recompute every node
	}
	if p := t.place[n.ID]; !t.marked[p] {
		t.marked[p] = true
		t.dirty = append(t.dirty, p)
	}
}

// inOrder reports whether order still describes the nodes. World is public,
// so a node can be despawned without the tree being told; but only Spawn
// adds nodes, so without one a despawn shows as a smaller count.
func (t *Tree) inOrder() bool { return !t.changed && t.transforms.Len() == t.built }

// Update brings the world matrices up to date: those of the nodes whose
// transforms were changed (SetLocal, Local) and of everything below them,
// or of every node when some were spawned or despawned. A node whose parent
// is gone takes its local matrix as its world matrix.
func (t *Tree) Update() {
	if !t.inOrder() {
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
	t.changed, t.built = false, n
	t.dirty = t.dirty[:0]
	t.marked = append(t.marked[:0], make([]bool, n)...)
	t.child = append(t.child[:0], make([]int32, n)...)
	t.sibling = append(t.sibling[:0], make([]int32, n)...)
	for i := range n {
		id := int(t.transforms.EntityAt(i).ID)
		if id >= len(t.place) {
			t.place = append(t.place, make([]int32, id+1-len(t.place))...)
		}
		t.place[id] = int32(i) // its row for now
		t.child[i] = -1
	}
	// Hang each row under its parent's; from the last, so that siblings
	// keep the order of their rows.
	roots := int32(-1)
	for i := int32(n) - 1; i >= 0; i-- {
		first := &roots
		if p := t.links.Get(t.transforms.EntityAt(int(i))).parent; t.transforms.Has(p) {
			first = &t.child[t.place[p.ID]]
		}
		t.sibling[i] = *first
		*first = i
	}
	// Walk down to first children, along to siblings, and back up.
	t.order = t.order[:0]
	above := int32(-1) // the place of the node the walk is under
	for i := roots; i >= 0; {
		at := int32(len(t.order))
		t.order = append(t.order, treeRow{row: i, parent: -1, end: above})
		if above >= 0 {
			t.order[at].parent = t.order[above].row
		}
		if t.child[i] >= 0 {
			i, above = t.child[i], at
			continue
		}
		next := t.sibling[i]
		up := above
		t.order[at].end = at + 1
		for next < 0 && up >= 0 {
			// The subtree of the one above is done; until now its end held
			// the place above it.
			next, above = t.sibling[t.order[up].row], t.order[up].end
			t.order[up].end = int32(len(t.order))
			up = above
		}
		i = next
	}
	for p, r := range t.order {
		t.place[t.transforms.EntityAt(int(r.row)).ID] = int32(p)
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
