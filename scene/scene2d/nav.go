package scene2d

import (
	"container/heap"
	"errors"
	"fmt"
)

// Grid navigation (roadmap G2-22): shortest paths over a tilemap's cells.
//
// The rules:
//
//   - A cell is walkable when it holds a tile that is not Solid (Walkable
//     overrides that); empty cells are outside the authored map and never
//     walkable.
//   - Moves go to the four neighbours, cost 10, and with Diagonal also to
//     the four diagonal ones, cost 14, but only when both cells beside the
//     diagonal are walkable (no cutting corners). Costs are integers, so
//     equal-length paths compare exactly.
//   - The search is A* with an admissible heuristic, so the path is a
//     shortest one. Among shortest paths the choice is fixed: the open
//     cell expanded next is the one with the lowest estimate, then the
//     lowest heuristic (nearest the goal), then the lowest y, then the
//     lowest x; neighbours are tried east, north, west, south (then the
//     diagonals NE, NW, SW, SE), and a cell keeps the first parent that
//     reaches it at its cost. The same map and query give the same path.
//   - The grid reads the map at query time, so an edit (Tilemap.Set) is
//     seen by the next Path.
//   - A start or goal that is not walkable fails with ErrBlocked; a goal
//     that cannot be reached fails with ErrUnreachable once every cell
//     reachable from the start was searched (or ErrSearchLimit past
//     MaxVisit cells).

// Cell is a tilemap cell.
type Cell struct{ X, Y int }

// Navigation errors.
var (
	ErrBlocked     = errors.New("scene2d: nav cell is not walkable")
	ErrUnreachable = errors.New("scene2d: nav goal is unreachable")
	ErrSearchLimit = errors.New("scene2d: nav search limit reached")
)

// NavGrid finds paths over a tilemap.
type NavGrid struct {
	Map      *Tilemap
	Diagonal bool
	// Walkable says whether a cell holding the tile can be walked (nil: a
	// tile that is not Solid).
	Walkable func(id TileID, def TileDef) bool
	MaxVisit int // cells a search may expand (zero: 1 << 20)
	Visited  int // cells the last Path expanded
}

// NewNavGrid returns a navigation grid over m.
func NewNavGrid(m *Tilemap) *NavGrid { return &NavGrid{Map: m} }

// CanWalk reports whether the cell is walkable.
func (g *NavGrid) CanWalk(c Cell) bool {
	id := g.Map.Get(c.X, c.Y)
	def, ok := g.Map.Tileset.Tile(id)
	if !ok {
		return false
	}
	if g.Walkable != nil {
		return g.Walkable(id, def)
	}
	return !def.Solid
}

var navSteps = [8]struct {
	d    Cell
	cost int
}{
	{Cell{1, 0}, 10}, {Cell{0, 1}, 10}, {Cell{-1, 0}, 10}, {Cell{0, -1}, 10},
	{Cell{1, 1}, 14}, {Cell{-1, 1}, 14}, {Cell{-1, -1}, 14}, {Cell{1, -1}, 14},
}

func (g *NavGrid) heuristic(a, b Cell) int {
	dx, dy := abs(a.X-b.X), abs(a.Y-b.Y)
	if !g.Diagonal {
		return 10 * (dx + dy)
	}
	return 10*max(dx, dy) + 4*min(dx, dy)
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Path finds a shortest path from one cell to another: the cells from
// start to goal inclusive, and its cost (10 per straight step, 14 per
// diagonal).
func (g *NavGrid) Path(from, to Cell) ([]Cell, int, error) {
	g.Visited = 0
	if !g.CanWalk(from) {
		return nil, 0, fmt.Errorf("%w: start %v", ErrBlocked, from)
	}
	if !g.CanWalk(to) {
		return nil, 0, fmt.Errorf("%w: goal %v", ErrBlocked, to)
	}
	limit := g.MaxVisit
	if limit <= 0 {
		limit = 1 << 20
	}
	type node struct {
		g      int
		parent Cell
		closed bool
	}
	nodes := map[Cell]*node{from: {g: 0, parent: from}}
	open := &navHeap{}
	heap.Push(open, navItem{c: from, f: g.heuristic(from, to), h: g.heuristic(from, to)})
	steps := 4
	if g.Diagonal {
		steps = 8
	}
	for open.Len() > 0 {
		it := heap.Pop(open).(navItem)
		n := nodes[it.c]
		if n.closed || it.f != n.g+it.h {
			continue // a stale entry: the cell was reached cheaper since
		}
		n.closed = true
		g.Visited++
		if it.c == to {
			var path []Cell
			for c := to; ; c = nodes[c].parent {
				path = append(path, c)
				if c == from {
					break
				}
			}
			for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
				path[i], path[j] = path[j], path[i]
			}
			return path, n.g, nil
		}
		if g.Visited >= limit {
			return nil, 0, fmt.Errorf("%w: %d cells searched from %v towards %v", ErrSearchLimit, g.Visited, from, to)
		}
		for _, s := range navSteps[:steps] {
			c := Cell{it.c.X + s.d.X, it.c.Y + s.d.Y}
			if !g.CanWalk(c) {
				continue
			}
			if s.d.X != 0 && s.d.Y != 0 && (!g.CanWalk(Cell{it.c.X + s.d.X, it.c.Y}) || !g.CanWalk(Cell{it.c.X, it.c.Y + s.d.Y})) {
				continue // no cutting corners
			}
			cost := n.g + s.cost
			m := nodes[c]
			if m == nil {
				m = &node{g: cost, parent: it.c}
				nodes[c] = m
			} else if m.closed || cost >= m.g {
				continue
			} else {
				m.g, m.parent = cost, it.c
			}
			h := g.heuristic(c, to)
			heap.Push(open, navItem{c: c, f: cost + h, h: h})
		}
	}
	return nil, 0, fmt.Errorf("%w: %v from %v (%d cells reachable)", ErrUnreachable, to, from, g.Visited)
}

// WorldPath is a path's cell centres in world units (unit per cell, zero
// meaning 1), as TileCollision and TilemapView place cells.
func WorldPath(path []Cell, unit float32) [][2]float32 {
	u := one(unit)
	out := make([][2]float32, len(path))
	for i, c := range path {
		out[i] = [2]float32{(float32(c.X) + 0.5) * u, (float32(c.Y) + 0.5) * u}
	}
	return out
}

type navItem struct {
	c    Cell
	f, h int
}

// navHeap orders open cells by estimate, heuristic, y, x.
type navHeap []navItem

func (q navHeap) Len() int { return len(q) }
func (q navHeap) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.f != b.f {
		return a.f < b.f
	}
	if a.h != b.h {
		return a.h < b.h
	}
	if a.c.Y != b.c.Y {
		return a.c.Y < b.c.Y
	}
	return a.c.X < b.c.X
}
func (q navHeap) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *navHeap) Push(x any)   { *q = append(*q, x.(navItem)) }
func (q *navHeap) Pop() any {
	old := *q
	it := old[len(old)-1]
	*q = old[:len(old)-1]
	return it
}
