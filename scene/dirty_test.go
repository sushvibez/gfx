package scene

import (
	"math/rand"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// fullWorld is a node's world matrix worked out from the root down, with
// nothing remembered.
func fullWorld(tr *Tree, n Node) core.Mat4 {
	local := trs(tr.transforms.Get(n))
	if p := tr.links.Get(n).parent; tr.transforms.Has(p) {
		return fullWorld(tr, p).Mul(local)
	}
	return local
}

// Whatever is moved, spawned and despawned between updates, and in whatever
// order, every world matrix is the one a full recompute gives.
func TestUpdateMatchesFullRecompute(t *testing.T) {
	for seed := range 20 {
		rng := rand.New(rand.NewSource(int64(seed)))
		v := func() core.Vec3 { return core.V3(rng.Float32()*4-2, rng.Float32()*4-2, rng.Float32()*4-2) }
		tr := NewTree()
		var nodes []Node
		spawn := func() {
			parent := Node{}
			if len(nodes) > 0 && rng.Intn(10) > 0 {
				parent = nodes[rng.Intn(len(nodes))] // now and then one that is gone
			}
			nodes = append(nodes, tr.Spawn(parent))
		}
		for range 200 {
			spawn()
		}
		var small, full int
		for step := range 400 {
			// Most steps only move nodes: few, many, or none.
			moves := []int{0, 1, 2, 5, 150}[rng.Intn(5)]
			for range moves {
				n := nodes[rng.Intn(len(nodes))]
				if rng.Intn(2) == 0 {
					tr.SetLocal(n, v(), core.QuatAxisAngle(v().Normalize(), rng.Float32()*6), core.V3(1, 1+rng.Float32(), 1))
				} else if l := tr.Local(n); l != nil {
					l.Pos = v()
				}
			}
			switch rng.Intn(12) {
			case 0:
				spawn()
			case 1:
				tr.World.Despawn(nodes[rng.Intn(len(nodes))])
			case 2: // the count stays the same, and the slot is used again
				tr.World.Despawn(nodes[rng.Intn(len(nodes))])
				spawn()
			case 3: // an entity that is no node takes the freed slot
				tr.World.Despawn(nodes[rng.Intn(len(nodes))])
				tr.World.Spawn()
			}
			if tr.inOrder() && len(tr.dirty) <= len(tr.order)/8 {
				small++
			} else {
				full++
			}
			tr.Update()
			for _, n := range nodes {
				if tr.transforms.Has(n) && tr.WorldMatrix(n) != fullWorld(tr, n) {
					t.Fatalf("seed %d, step %d: node %v is at\n%v, a full recompute gives\n%v", seed, step, n, tr.WorldMatrix(n), fullWorld(tr, n))
				}
			}
		}
		if small < 50 || full < 50 {
			t.Fatalf("%d updates of subtrees and %d of everything: the test proves nothing", small, full)
		}
	}
}

// Update leaves alone what did not move: only the moved node and what is
// below it are written.
func TestUpdateTouchesDirtySubtreesOnly(t *testing.T) {
	tr := NewTree()
	var nodes []Node
	for range 10 {
		root := tr.Spawn(Node{})
		mid := tr.Spawn(root)
		nodes = append(nodes, root, mid, tr.Spawn(mid), tr.Spawn(mid))
	}
	tr.Update()
	mark := core.Mat4{0: 42}
	for _, n := range nodes {
		tr.transforms.Get(n).world = mark
	}
	moved := nodes[4*3+1] // the fourth root's child, with two below it
	tr.transforms.Get(nodes[4*3]).world = core.Mat4Identity()
	tr.SetLocal(moved, core.V3(1, 0, 0), core.QuatIdentity(), core.V3(1, 1, 1))
	tr.Update()
	for i, n := range nodes {
		if below := i >= 4*3+1 && i < 4*4; i != 4*3 && (tr.WorldMatrix(n) != mark) != below {
			t.Errorf("node %d: written %v, want %v", i, !below, below)
		}
	}
}

// tree100k is 100 roots of 37 nodes of 26 leaves each: 100 000 nodes.
func tree100k() (tr *Tree, root, leaf Node, all []Node) {
	tr = NewTree()
	for range 100 {
		root = tr.Spawn(Node{})
		all = append(all, root)
		for range 37 {
			mid := tr.Spawn(root)
			all = append(all, mid)
			for range 26 {
				leaf = tr.Spawn(mid)
				all = append(all, leaf)
			}
		}
	}
	tr.Update()
	return tr, root, leaf, all
}

func BenchmarkUpdate100k(b *testing.B) {
	tr, root, leaf, all := tree100k()
	for _, c := range []struct {
		name  string
		moved []Node
	}{{"still", nil}, {"leaf", []Node{leaf}}, {"root", []Node{root}}, {"all", all}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			x := float32(0)
			for b.Loop() {
				x++
				for _, n := range c.moved {
					tr.SetLocal(n, core.V3(x, 0, 0), core.QuatIdentity(), core.V3(1, 1, 1))
				}
				tr.Update()
			}
		})
	}
	b.Run("spawn", func(b *testing.B) {
		for b.Loop() {
			tr.World.Despawn(tr.Spawn(root))
			tr.Update()
		}
	})
}
