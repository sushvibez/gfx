// Package nav bakes a navigation mesh from level boxes and finds paths on
// it (roadmap G3-18).
//
// The rules:
//
//   - Bake samples the floor's top faces on a grid of CellSize (x and z).
//     A cell is walkable when its centre stands on a floor and no wall
//     comes within AgentRadius of it; cells inside a Door's footprint are
//     the door's, walkable only while it is open.
//   - Walkable cells merge into rectangles (greedy: along x, then down z,
//     never mixing a door's cells with others), the mesh's regions;
//     regions sharing an edge are joined by a portal, the shared segment.
//   - Path finds the regions with A* (cost: straight distance between
//     portal midpoints) and straightens the way through the portals
//     (the funnel algorithm), so a path hugs corners rather than cell
//     centres. Closed doors' regions are impassable. Every choice is
//     ordered (regions by index), so a query always gives the same path.
//   - A point not over a region, or a goal no route reaches, fails with
//     ErrOffMesh or ErrNoPath, saying which point.
//   - An Agent walks a path at Speed per fixed tick. When a door changes
//     (the mesh's Version moves) it plans again from where it stands: it
//     reroutes if another way exists, else it stops and reports
//     ErrNoPath, keeping its place.
package nav

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/sushvibez/gfx/core"
)

// Box is an axis-aligned box.
type Box struct{ Min, Max core.Vec3 }

// Door is a doorway: its footprint's cells are passable only while open.
type Door struct {
	Name string
	Box  Box
}

// Input is what Bake reads.
type Input struct {
	Floors      []Box // walkable on top
	Walls       []Box
	Doors       []Door
	CellSize    float32 // 0: 0.25
	AgentRadius float32
}

// Region is one rectangle of the mesh.
type Region struct {
	Min, Max core.Vec2 // x, z
	Y        float32   // the floor height
	Door     int       // -1, or the door it belongs to
	links    []link
}

type link struct {
	to   int
	a, b core.Vec2 // the portal, x/z
}

// Mesh is a baked navigation mesh.
type Mesh struct {
	Regions []Region
	Doors   []Door
	open    []bool
	Version int // moves when a door opens or closes
}

// Errors.
var (
	ErrOffMesh = errors.New("nav: point is not on the mesh")
	ErrNoPath  = errors.New("nav: no path")
)

// Bake builds the mesh.
func Bake(in Input) *Mesh {
	c := in.CellSize
	if c <= 0 {
		c = 0.25
	}
	if len(in.Floors) == 0 {
		return &Mesh{Doors: in.Doors, open: make([]bool, len(in.Doors))}
	}
	lo, hi := in.Floors[0].Min, in.Floors[0].Max
	for _, f := range in.Floors {
		lo = core.V3(min(lo.X, f.Min.X), 0, min(lo.Z, f.Min.Z))
		hi = core.V3(max(hi.X, f.Max.X), 0, max(hi.Z, f.Max.Z))
	}
	nx, nz := int(math.Ceil(float64((hi.X-lo.X)/c))), int(math.Ceil(float64((hi.Z-lo.Z)/c)))
	const blocked = -2
	tag := make([]int, nx*nz) // -2 blocked, -1 open floor, k door k
	ys := make([]float32, nx*nz)
	r := in.AgentRadius
	for iz := 0; iz < nz; iz++ {
		for ix := 0; ix < nx; ix++ {
			x, z := lo.X+(float32(ix)+0.5)*c, lo.Z+(float32(iz)+0.5)*c
			i := iz*nx + ix
			tag[i] = blocked
			for _, f := range in.Floors {
				if x >= f.Min.X && x <= f.Max.X && z >= f.Min.Z && z <= f.Max.Z {
					tag[i], ys[i] = -1, max(ys[i], f.Max.Y)
				}
			}
			if tag[i] == blocked {
				continue
			}
			for _, w := range in.Walls {
				if x > w.Min.X-r && x < w.Max.X+r && z > w.Min.Z-r && z < w.Max.Z+r {
					tag[i] = blocked
					break
				}
			}
			if tag[i] == blocked {
				continue
			}
			for k, d := range in.Doors {
				if x >= d.Box.Min.X && x <= d.Box.Max.X && z >= d.Box.Min.Z && z <= d.Box.Max.Z {
					tag[i] = k
					break
				}
			}
		}
	}
	m := &Mesh{Doors: in.Doors, open: make([]bool, len(in.Doors))}
	for k := range m.open {
		m.open[k] = true
	}
	used := make([]bool, nx*nz)
	for iz := 0; iz < nz; iz++ {
		for ix := 0; ix < nx; ix++ {
			i := iz*nx + ix
			if used[i] || tag[i] == blocked {
				continue
			}
			t, y := tag[i], ys[i]
			w := 1
			for ix+w < nx && !used[i+w] && tag[i+w] == t && ys[i+w] == y {
				w++
			}
			h := 1
		grow:
			for iz+h < nz {
				for k := 0; k < w; k++ {
					j := (iz+h)*nx + ix + k
					if used[j] || tag[j] != t || ys[j] != y {
						break grow
					}
				}
				h++
			}
			for dz := 0; dz < h; dz++ {
				for k := 0; k < w; k++ {
					used[(iz+dz)*nx+ix+k] = true
				}
			}
			m.Regions = append(m.Regions, Region{
				Min: core.V2(lo.X+float32(ix)*c, lo.Z+float32(iz)*c),
				Max: core.V2(lo.X+float32(ix+w)*c, lo.Z+float32(iz+h)*c),
				Y:   y, Door: t,
			})
		}
	}
	// Portals: shared edges.
	const eps = 1e-4
	for i := range m.Regions {
		for j := i + 1; j < len(m.Regions); j++ {
			a, b := &m.Regions[i], &m.Regions[j]
			var p, q core.Vec2
			ok := false
			switch {
			case abs(a.Max.X-b.Min.X) < eps || abs(b.Max.X-a.Min.X) < eps:
				x := a.Max.X
				if abs(b.Max.X-a.Min.X) < eps {
					x = a.Min.X
				}
				z0, z1 := max(a.Min.Y, b.Min.Y), min(a.Max.Y, b.Max.Y)
				p, q, ok = core.V2(x, z0), core.V2(x, z1), z1-z0 > eps
			case abs(a.Max.Y-b.Min.Y) < eps || abs(b.Max.Y-a.Min.Y) < eps:
				z := a.Max.Y
				if abs(b.Max.Y-a.Min.Y) < eps {
					z = a.Min.Y
				}
				x0, x1 := max(a.Min.X, b.Min.X), min(a.Max.X, b.Max.X)
				p, q, ok = core.V2(x0, z), core.V2(x1, z), x1-x0 > eps
			}
			if ok {
				a.links = append(a.links, link{to: j, a: p, b: q})
				b.links = append(b.links, link{to: i, a: p, b: q})
			}
		}
	}
	return m
}

func abs(v float32) float32 { return float32(math.Abs(float64(v))) }

// SetDoor opens or closes a door by name, reporting whether it exists.
func (m *Mesh) SetDoor(name string, open bool) bool {
	for k, d := range m.Doors {
		if d.Name == name {
			if m.open[k] != open {
				m.open[k] = open
				m.Version++
			}
			return true
		}
	}
	return false
}

func (m *Mesh) passable(i int) bool {
	d := m.Regions[i].Door
	return d < 0 || m.open[d]
}

// RegionAt is the region under an x/z point (-1 if none).
func (m *Mesh) RegionAt(p core.Vec3) int {
	for i, r := range m.Regions {
		if p.X >= r.Min.X && p.X <= r.Max.X && p.Z >= r.Min.Y && p.Z <= r.Max.Y {
			return i
		}
	}
	return -1
}

// Path is the straightened path from one point to another (both
// included, at the floor's height).
func (m *Mesh) Path(from, to core.Vec3) ([]core.Vec3, error) {
	s, g := m.RegionAt(from), m.RegionAt(to)
	if s < 0 || !m.passable(s) {
		return nil, fmt.Errorf("%w: start %v", ErrOffMesh, from)
	}
	if g < 0 {
		return nil, fmt.Errorf("%w: goal %v", ErrOffMesh, to)
	}
	f2, t2 := core.V2(from.X, from.Z), core.V2(to.X, to.Z)
	// A* over regions; a node's position is where it was entered.
	type node struct {
		cost   float32
		at     core.Vec2
		parent int
		via    link
		closed bool
	}
	nodes := map[int]*node{s: {at: f2, parent: -1}}
	q := &pq{}
	heap.Push(q, item{s, f2.Sub(t2).Length()})
	for q.Len() > 0 {
		it := heap.Pop(q).(item)
		n := nodes[it.r]
		if n.closed {
			continue
		}
		n.closed = true
		if it.r == g {
			var portals []link
			for r := g; nodes[r].parent >= 0; r = nodes[r].parent {
				portals = append(portals, nodes[r].via)
			}
			for i, j := 0, len(portals)-1; i < j; i, j = i+1, j-1 {
				portals[i], portals[j] = portals[j], portals[i]
			}
			pts := funnel(f2, t2, portals)
			out := make([]core.Vec3, len(pts))
			for i, p := range pts {
				y := to.Y
				if r := m.RegionAt(core.V3(p.X, 0, p.Y)); r >= 0 {
					y = m.Regions[r].Y
				}
				out[i] = core.V3(p.X, y, p.Y)
			}
			return out, nil
		}
		links := append([]link(nil), m.Regions[it.r].links...)
		sort.Slice(links, func(a, b int) bool { return links[a].to < links[b].to })
		for _, l := range links {
			if !m.passable(l.to) {
				continue
			}
			mid := l.a.Add(l.b).Scale(0.5)
			cost := n.cost + n.at.Sub(mid).Length()
			o := nodes[l.to]
			if o != nil && (o.closed || o.cost <= cost) {
				continue
			}
			nodes[l.to] = &node{cost: cost, at: mid, parent: it.r, via: l}
			heap.Push(q, item{l.to, cost + mid.Sub(t2).Length()})
		}
	}
	return nil, fmt.Errorf("%w from %v to %v", ErrNoPath, from, to)
}

type item struct {
	r int
	f float32
}

type pq []item

func (q pq) Len() int { return len(q) }
func (q pq) Less(i, j int) bool {
	if q[i].f != q[j].f {
		return q[i].f < q[j].f
	}
	return q[i].r < q[j].r
}
func (q pq) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *pq) Push(x any)   { *q = append(*q, x.(item)) }
func (q *pq) Pop() any {
	o := *q
	it := o[len(o)-1]
	*q = o[:len(o)-1]
	return it
}

func cross(a, b, c core.Vec2) float32 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

// funnel straightens a path through portals (the simple stupid funnel
// algorithm). Each portal's ends are ordered left/right as the path
// crosses it.
func funnel(start, goal core.Vec2, portals []link) []core.Vec2 {
	type portal struct{ left, right core.Vec2 }
	var ps []portal
	prev := start
	for _, p := range portals {
		mid := p.a.Add(p.b).Scale(0.5)
		l, r := p.a, p.b
		if cross(prev, mid, l) < 0 { // l must be on the left of the direction of travel
			l, r = r, l
		}
		ps = append(ps, portal{l, r})
		prev = mid
	}
	ps = append(ps, portal{goal, goal})
	out := []core.Vec2{start}
	apex, left, right := start, start, start
	ai, li, ri := 0, 0, 0
	for i := 0; i < len(ps); i++ {
		pl, pr := ps[i].left, ps[i].right
		// Tighten the right side.
		if cross(apex, right, pr) >= 0 {
			if apex == right || cross(apex, left, pr) < 0 {
				right, ri = pr, i
			} else {
				out = append(out, left)
				apex, ai = left, li
				left, right, li, ri = apex, apex, ai, ai
				i = ai
				continue
			}
		}
		// Tighten the left side.
		if cross(apex, left, pl) <= 0 {
			if apex == left || cross(apex, right, pl) > 0 {
				left, li = pl, i
			} else {
				out = append(out, right)
				apex, ai = right, ri
				left, right, li, ri = apex, apex, ai, ai
				i = ai
				continue
			}
		}
	}
	if out[len(out)-1] != goal {
		out = append(out, goal)
	}
	return out
}

// Agent walks the mesh.
type Agent struct {
	Mesh  *Mesh
	Pos   core.Vec3
	Speed float32 // per tick
	Goal  core.Vec3
	Err   error // why it stopped short (nil while it can go on or has arrived)

	path    []core.Vec3
	version int
	planned bool
}

// SetGoal plans a path to the goal.
func (a *Agent) SetGoal(g core.Vec3) error {
	a.Goal = g
	return a.plan()
}

func (a *Agent) plan() error {
	a.version, a.planned = a.Mesh.Version, true
	p, err := a.Mesh.Path(a.Pos, a.Goal)
	a.Err = err
	if err != nil {
		a.path = nil
		return err
	}
	a.path = p[1:]
	return nil
}

// Arrived reports whether the agent is at its goal.
func (a *Agent) Arrived() bool { return a.planned && a.Err == nil && len(a.path) == 0 }

// Step moves the agent one tick along its path, planning again first if a
// door changed.
func (a *Agent) Step() {
	if a.planned && a.Mesh.Version != a.version {
		a.plan()
	}
	left := a.Speed
	for left > 0 && len(a.path) > 0 {
		next := a.path[0]
		d := next.Sub(a.Pos)
		l := d.Length()
		if l <= left {
			a.Pos, left = next, left-l
			a.path = a.path[1:]
			continue
		}
		a.Pos = a.Pos.Add(d.Scale(left / l))
		left = 0
	}
}

// Remaining is the path still ahead.
func (a *Agent) Remaining() []core.Vec3 { return a.path }
