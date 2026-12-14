package scene

import (
	"errors"
	"math/rand"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ecs"
)

// plainTree is the tree the obvious way: each node's parent, and a list of
// children for each node and, under the zero Node, for the roots.
type plainTree struct {
	parent map[Node]Node
	kids   map[Node][]Node
}

func (p *plainTree) put(n, parent Node) {
	p.parent[n] = parent
	p.kids[parent] = append(p.kids[parent], n)
}

func (p *plainTree) take(n Node) {
	up := p.parent[n]
	p.kids[up] = slices.DeleteFunc(p.kids[up], func(k Node) bool { return k == n })
	delete(p.parent, n)
}

func (p *plainTree) despawn(n Node) {
	p.take(n)
	for _, k := range p.kids[n] {
		p.put(k, Node{})
	}
	delete(p.kids, n)
}

func (p *plainTree) free(n Node) {
	for len(p.kids[n]) > 0 {
		p.free(p.kids[n][0])
	}
	p.take(n)
	delete(p.kids, n)
}

func (p *plainTree) under(n, above Node) bool {
	for ; n != (Node{}); n = p.parent[n] {
		if n == above {
			return true
		}
	}
	return false
}

// Whatever is spawned, despawned, freed and moved, parents, children, their
// order and the world matrices are those of the plain tree.
func TestFamiliesMatchAPlainTree(t *testing.T) {
	var cycles, moves int
	for seed := range 20 {
		rng := rand.New(rand.NewSource(int64(seed)))
		tr := NewTree()
		plain := &plainTree{parent: map[Node]Node{}, kids: map[Node][]Node{}}
		var nodes []Node // every one there ever was
		pick := func() Node {
			if len(nodes) == 0 || rng.Intn(8) == 0 {
				return Node{}
			}
			return nodes[rng.Intn(len(nodes))]
		}
		lives := func(n Node) bool { _, ok := plain.parent[n]; return ok }
		for step := range 1500 {
			switch n := pick(); rng.Intn(12) {
			case 0:
				if lives(n) {
					plain.despawn(n)
				}
				tr.World.Despawn(n)
			case 1:
				if rng.Intn(4) == 0 {
					if lives(n) {
						plain.free(n)
					}
					tr.Free(n)
				}
			case 2, 3, 4, 5:
				parent := pick()
				var want error
				switch {
				case !lives(n) || parent != (Node{}) && !lives(parent):
					want = ErrNoNode
				case plain.under(parent, n):
					want = ErrCycle
					cycles++
				default:
					plain.take(n)
					plain.put(n, parent)
					moves++
				}
				if err := tr.SetParent(n, parent); !errors.Is(err, want) {
					t.Fatalf("seed %d, step %d: SetParent gives %v, want %v", seed, step, err, want)
				}
			case 6:
				tr.SetLocal(n, core.V3(rng.Float32(), 0, 1), core.QuatAxisAngle(core.V3(0, 1, 0), rng.Float32()), core.V3(1, 1, 1))
			default:
				s := tr.Spawn(n)
				if !lives(n) {
					n = Node{}
				}
				plain.put(s, n)
				nodes = append(nodes, s)
			}
			if rng.Intn(3) == 0 {
				tr.Update()
			}
			if step%10 != 0 {
				continue
			}
			tr.Update()
			for _, n := range append(nodes, Node{}) {
				if got := slices.Collect(tr.Children(n)); !slices.Equal(got, plain.kids[n]) {
					t.Fatalf("seed %d, step %d: children of %v are %v, want %v", seed, step, n, got, plain.kids[n])
				}
				if got := tr.Parent(n); got != plain.parent[n] {
					t.Fatalf("seed %d, step %d: parent of %v is %v, want %v", seed, step, n, got, plain.parent[n])
				}
				if tr.World.Alive(n) != lives(n) {
					t.Fatalf("seed %d, step %d: %v alive: %v, want %v", seed, step, n, !lives(n), lives(n))
				}
				if lives(n) && tr.WorldMatrix(n) != fullWorld(tr, n) {
					t.Fatalf("seed %d, step %d: %v is not where a full recompute puts it", seed, step, n)
				}
			}
		}
	}
	if cycles < 100 || moves < 1000 {
		t.Errorf("%d cycles and %d moves: the test proves nothing", cycles, moves)
	}
}

// SetParentInPlace leaves a node where it is, going by the transforms as they
// are and not as of the last Update.
func TestSetParentInPlace(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	v := func() core.Vec3 { return core.V3(rng.Float32()*10-5, rng.Float32()*10-5, rng.Float32()*10-5) }
	for range 500 {
		tr := NewTree()
		var n [5]Node // a over b, c over d, and e below b
		n[0], n[2] = tr.Spawn(Node{}), tr.Spawn(Node{})
		n[1], n[3] = tr.Spawn(n[0]), tr.Spawn(n[2])
		n[4] = tr.Spawn(n[1])
		for _, m := range n {
			k := 0.2 + 3*rng.Float32()
			scale := core.V3(k, k, k) // even, so that there is no shear
			if rng.Intn(4) == 0 {
				scale.X = -k
			}
			tr.SetLocal(m, v(), core.QuatAxisAngle(v().Normalize(), rng.Float32()*6), scale)
		}
		want := fullWorld(tr, n[4])
		to := []Node{n[3], {}}[rng.Intn(2)]
		if err := tr.SetParentInPlace(n[1], to); err != nil {
			t.Fatal(err)
		}
		tr.Update()
		for i, x := range tr.WorldMatrix(n[4]) {
			if d := x - want[i]; d > 2e-3 || d < -2e-3 {
				t.Fatalf("the node went from\n%v to\n%v", want, tr.WorldMatrix(n[4]))
			}
		}
	}
}

// A move that cannot be made changes nothing.
func TestSetParentErrors(t *testing.T) {
	tr := NewTree()
	a := tr.Spawn(Node{})
	b := tr.Spawn(a)
	flat := tr.Spawn(Node{})
	tr.SetLocal(flat, core.Vec3{}, core.QuatIdentity(), core.V3(1, 0, 1))
	gone := tr.Spawn(Node{})
	tr.Free(gone)
	tr.Update()
	for _, c := range []struct {
		n, parent Node
		want      error
	}{{a, b, ErrCycle}, {a, a, ErrCycle}, {a, gone, ErrNoNode}, {gone, a, ErrNoNode}, {Node{}, a, ErrNoNode}, {b, flat, ErrNoInverse}} {
		if c.want != ErrNoInverse {
			if err := tr.SetParent(c.n, c.parent); !errors.Is(err, c.want) {
				t.Errorf("SetParent(%v, %v) = %v, want %v", c.n, c.parent, err, c.want)
			}
		}
		if err := tr.SetParentInPlace(c.n, c.parent); !errors.Is(err, c.want) {
			t.Errorf("SetParentInPlace(%v, %v) = %v, want %v", c.n, c.parent, err, c.want)
		}
	}
	if tr.Parent(b) != a || tr.Parent(a) != (Node{}) || tr.changed {
		t.Error("a refused move changed the tree")
	}
}

// Free takes the whole subtree, children before their parents, so that what
// hangs on a node can still look at its parent as it goes.
func TestFreeTakesChildrenFirst(t *testing.T) {
	tr := NewTree()
	ids := ecs.NewComponent[int](tr.World)
	root := tr.Spawn(Node{})
	nodes := []Node{root}
	for i := range 50 {
		nodes = append(nodes, tr.Spawn(nodes[i/3]))
	}
	for i, n := range nodes {
		ids.Add(n, i)
	}
	other := tr.Spawn(Node{})
	var freed int
	ids.OnRemove(func(_ Node, i *int) {
		freed++
		if *i > 0 && !tr.World.Alive(nodes[(*i-1)/3]) {
			t.Errorf("node %d outlived its parent", *i)
		}
	})
	tr.Free(root)
	if freed != len(nodes) || tr.transforms.Len() != 1 || !tr.World.Alive(other) {
		t.Errorf("%d of %d freed, %d left", freed, len(nodes), tr.transforms.Len())
	}
}

// The child in hand may go, or move, while the children are gone through.
func TestChildrenWhileTheyLeave(t *testing.T) {
	tr := NewTree()
	a, b := tr.Spawn(Node{}), tr.Spawn(Node{})
	for range 6 {
		tr.Spawn(a)
	}
	i := 0
	for c := range tr.Children(a) {
		if i++; i%2 == 0 {
			tr.Free(c)
		} else if err := tr.SetParent(c, b); err != nil {
			t.Fatal(err)
		}
	}
	if na, nb := len(slices.Collect(tr.Children(a))), len(slices.Collect(tr.Children(b))); i != 6 || na != 0 || nb != 3 {
		t.Errorf("%d visited, %d left, %d moved; want 6, 0, 3", i, na, nb)
	}
}

// A name goes with its node, and the slot's next node has none.
func TestNames(t *testing.T) {
	tr := NewTree()
	a := tr.Spawn(Node{})
	tr.SetName(a, "lamp")
	if got := tr.Name(a); got != "lamp" {
		t.Errorf("name %q", got)
	}
	tr.Free(a)
	b := tr.Spawn(Node{})
	tr.SetName(a, "ghost")
	if tr.Name(a) != "" || tr.Name(b) != "" {
		t.Errorf("names %q and %q after the node went", tr.Name(a), tr.Name(b))
	}
	tr.SetName(b, "x")
	tr.SetName(b, "")
	if tr.Name(b) != "" || tr.names.Len() != 0 {
		t.Error("an empty name is still kept")
	}
}
