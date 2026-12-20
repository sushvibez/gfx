package render

// Clustered punctual lights, the CPU half (roadmap G3-12): the view is cut
// into screen tiles times depth slices, and every point and spot light is
// put on the list of each cluster its volume can reach. A shaded pixel then
// reads only its own cluster's list. This file is pure Go with no GPU in
// it: it is the oracle the tests hold the shader to, and what fills the
// shader's buffers.
//
// A cluster is named from a world point alone, the same way here and in
// WGSL: the tile from the point's clip position (view_proj · p, so any
// projection works, perspective or orthographic, at any target size), the
// slice from its distance to the eye on a logarithmic scale between Near
// and Far (nearer than Near is slice 0, beyond Far the last).
//
// Assignment is conservative: a light is tested against a tile's four
// side planes (the planes clip.x = t·clip.w and clip.y = t·clip.w, which
// are planes in world space) as a sphere of its range, a spot also as the
// cone round its beam, and against a slice as the span of eye distances
// its sphere covers. It may list a light on a cluster it does not reach
// (at tile corners); it never leaves one off a cluster it does.
//
// Overflow: a cluster keeps at most MaxPerCluster lights, the first by
// the caller's order (so the caller's order is the priority, as it was
// under the 16-light cap); the rest are counted in LightStats and not
// shaded there. Lights past MaxLights are dropped whole and counted. The
// work is bounded by MaxLights · clusters on the CPU and MaxPerCluster a
// pixel on the GPU.

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// LightClusterConfig sizes the cluster grid and its budgets. Zero fields
// take the defaults of DefaultLightClusterConfig.
type LightClusterConfig struct {
	// TilesX, TilesY and Slices are the grid: screen tiles across and
	// down, and depth slices by distance from the eye.
	TilesX, TilesY, Slices int
	// MaxLights is how many point and spot lights a frame holds; the ones
	// submitted past it are dropped (LightStats.Dropped).
	MaxLights int
	// MaxPerCluster bounds one cluster's list, and with it the lights a
	// pixel shades.
	MaxPerCluster int
	// Near and Far are the eye distances the slices span.
	Near, Far float32
}

// DefaultLightClusterConfig is 16×9 tiles by 24 slices from 0.1 to 1000
// units, 256 lights a frame and 32 a cluster.
func DefaultLightClusterConfig() LightClusterConfig {
	return LightClusterConfig{TilesX: 16, TilesY: 9, Slices: 24, MaxLights: 256, MaxPerCluster: 32, Near: 0.1, Far: 1000}
}

// normalized fills the zero fields and clamps the rest to what the grid
// can be.
func (c LightClusterConfig) normalized() LightClusterConfig {
	d := DefaultLightClusterConfig()
	if c.TilesX <= 0 {
		c.TilesX = d.TilesX
	}
	if c.TilesY <= 0 {
		c.TilesY = d.TilesY
	}
	if c.Slices <= 0 {
		c.Slices = d.Slices
	}
	if c.MaxLights <= 0 {
		c.MaxLights = d.MaxLights
	}
	if c.MaxPerCluster <= 0 {
		c.MaxPerCluster = d.MaxPerCluster
	}
	if c.Near <= 0 {
		c.Near = d.Near
	}
	if c.Far <= c.Near {
		c.Far = max(d.Far, c.Near*2)
	}
	return c
}

// Clusters is how many clusters the grid has.
func (c LightClusterConfig) Clusters() int { return c.TilesX * c.TilesY * c.Slices }

// LightStats is what one frame's assignment did.
type LightStats struct {
	Submitted int // lights given to the frame
	Dropped   int // lights past MaxLights, not shaded anywhere
	Culled    int // kept lights that reach no cluster (outside the view)
	Clusters  int // clusters in the grid
	Used      int // clusters with at least one light
	// Assignments is the total length of the lists, MaxInCluster the
	// longest one.
	Assignments, MaxInCluster int
	// Overflowed is how many clusters had more lights than MaxPerCluster,
	// OverflowDropped how many list entries that cut in all.
	Overflowed, OverflowDropped int
}

// clusterLight is a light as the assignment sees it: a sphere, and for a
// spot (Angle > 0) the cone of half-angle Angle round Dir (unit length).
type clusterLight struct {
	Pos   core.Vec3
	Range float32
	Dir   core.Vec3
	Angle float32
}

// lightClusters is one frame's assignment. Cells holds an (offset, count)
// pair per cluster into Indices, which holds light indices, ascending
// within a cluster. The slices are reused from frame to frame.
type lightClusters struct {
	Cfg     LightClusterConfig
	Cells   []uint32
	Indices []uint32
	Stats   LightStats

	slots  []uint32 // MaxPerCluster per cluster, while assigning
	counts []uint32 // lights wanted per cluster (may pass MaxPerCluster)
	okX    []bool
	okY    []bool
}

// clusterSlack widens every test by a part in a thousand, so that a
// rounding difference between this code and the shader's float32 cannot
// put a pixel in a cluster its light was left off.
const clusterSlack = 1e-3

// clusterSlice names the slice of an eye distance.
func clusterSlice(cfg LightClusterConfig, dist float32) int {
	if dist <= cfg.Near {
		return 0
	}
	s := int(math32.Log(dist/cfg.Near) / math32.Log(cfg.Far/cfg.Near) * float32(cfg.Slices))
	return min(max(s, 0), cfg.Slices-1)
}

// clusterOf names the cluster of a world point as the shader does: -1 for
// a point that is not on screen (behind the eye or outside the view).
func clusterOf(cfg LightClusterConfig, vp core.Mat4, eye, p core.Vec3) int {
	cx := vp[0]*p.X + vp[4]*p.Y + vp[8]*p.Z + vp[12]
	cy := vp[1]*p.X + vp[5]*p.Y + vp[9]*p.Z + vp[13]
	cw := vp[3]*p.X + vp[7]*p.Y + vp[11]*p.Z + vp[15]
	if cw <= 0 {
		return -1
	}
	nx, ny := cx/cw, cy/cw
	if nx < -1 || nx > 1 || ny < -1 || ny > 1 {
		return -1
	}
	tx := min(int((nx*0.5+0.5)*float32(cfg.TilesX)), cfg.TilesX-1)
	ty := min(int((ny*0.5+0.5)*float32(cfg.TilesY)), cfg.TilesY-1)
	dx, dy, dz := p.X-eye.X, p.Y-eye.Y, p.Z-eye.Z
	s := clusterSlice(cfg, math32.Sqrt(dx*dx+dy*dy+dz*dz))
	return (s*cfg.TilesY+ty)*cfg.TilesX + tx
}

// lightReaches is whether the light can light the point at all: inside
// its range and, for a spot, inside its cone.
func (l clusterLight) lightReaches(p core.Vec3) bool {
	dx, dy, dz := p.X-l.Pos.X, p.Y-l.Pos.Y, p.Z-l.Pos.Z
	d := math32.Sqrt(dx*dx + dy*dy + dz*dz)
	if d >= l.Range {
		return false
	}
	if l.Angle > 0 && d > 1e-6 {
		return (dx*l.Dir.X+dy*l.Dir.Y+dz*l.Dir.Z)/d >= math32.Cos(l.Angle)
	}
	return true
}

// span is the interval of signed distances the light's volume covers
// along a plane's unit normal n, where s is the distance of its position.
func (l clusterLight) span(s, nx, ny, nz float32) (lo, hi float32) {
	lo, hi = s-l.Range, s+l.Range
	if l.Angle > 0 && l.Angle < 1.4 {
		// The beam lies inside the flat cone of height Range and base
		// radius Range·tan(Angle): its extremes are the apex and the two
		// ends of the base's diameter along the normal.
		nd := nx*l.Dir.X + ny*l.Dir.Y + nz*l.Dir.Z
		rb := l.Range * math32.Tan(l.Angle) * math32.Sqrt(max(1-nd*nd, 0))
		base := s + l.Range*nd
		lo = max(lo, min(s, base-rb))
		hi = min(hi, max(s, base+rb))
	}
	pad := clusterSlack * l.Range
	return lo - pad, hi + pad
}

// tileSpans marks, along one screen axis, the tiles the light's volume
// overlaps: tile i lies between the planes clip.a = t(i)·clip.w and
// clip.a = t(i+1)·clip.w, with a the axis row of vp and t from -1 to 1.
func (l clusterLight) tileSpans(vp core.Mat4, axis, tiles int, ok []bool) {
	// phi is the light's far end against the boundary before j: the side of positive
	// distance is the side of greater t.
	var phi float32
	for j := 0; j <= tiles; j++ {
		t := -1 + 2*float32(j)/float32(tiles)
		nx := vp[axis] - t*vp[3]
		ny := vp[4+axis] - t*vp[7]
		nz := vp[8+axis] - t*vp[11]
		nw := vp[12+axis] - t*vp[15]
		ln := math32.Sqrt(nx*nx + ny*ny + nz*nz)
		lo, hi := float32(-1), float32(1) // a degenerate plane cuts nothing off
		if ln > 1e-12 {
			nx, ny, nz = nx/ln, ny/ln, nz/ln
			lo, hi = l.span((nx*l.Pos.X+ny*l.Pos.Y+nz*l.Pos.Z)+nw/ln, nx, ny, nz)
		}
		if j > 0 {
			// Tile j-1: some of the light is on the greater side of its
			// lower boundary and some on the lesser side of this one.
			ok[j-1] = phi >= 0 && lo <= 0
		}
		phi = hi
	}
}

// assign builds the frame's lists: lights[i] goes on the list of every
// cluster it may reach, as index i. Lights past cfg.MaxLights are dropped.
func (g *lightClusters) assign(cfg LightClusterConfig, vp core.Mat4, eye core.Vec3, lights []clusterLight) {
	cfg = cfg.normalized()
	g.Cfg = cfg
	nc := cfg.Clusters()
	g.Stats = LightStats{Submitted: len(lights), Clusters: nc}
	if len(lights) > cfg.MaxLights {
		g.Stats.Dropped = len(lights) - cfg.MaxLights
		lights = lights[:cfg.MaxLights]
	}
	g.slots = grow(g.slots, nc*cfg.MaxPerCluster)
	g.counts = grow(g.counts, nc)
	clear(g.counts)
	g.okX = grow(g.okX, cfg.TilesX)
	g.okY = grow(g.okY, cfg.TilesY)

	for i, l := range lights {
		if !(l.Range > 0) {
			g.Stats.Culled++
			continue
		}
		dx, dy, dz := l.Pos.X-eye.X, l.Pos.Y-eye.Y, l.Pos.Z-eye.Z
		d := math32.Sqrt(dx*dx + dy*dy + dz*dz)
		pad := l.Range * (1 + clusterSlack)
		s0 := clusterSlice(cfg, (d-pad)*(1-clusterSlack))
		s1 := clusterSlice(cfg, (d+pad)*(1+clusterSlack))
		l.tileSpans(vp, 0, cfg.TilesX, g.okX)
		l.tileSpans(vp, 1, cfg.TilesY, g.okY)
		hit := false
		// The tile planes also bound the mirror image of the view behind
		// the eye, so a light wholly behind the plane clip.w = 0 (where
		// nothing is drawn) is left out first. An orthographic w is 1
		// everywhere: no such plane.
		if wl := math32.Sqrt(vp[3]*vp[3] + vp[7]*vp[7] + vp[11]*vp[11]); wl > 1e-12 {
			nx, ny, nz := vp[3]/wl, vp[7]/wl, vp[11]/wl
			if _, hi := l.span(nx*l.Pos.X+ny*l.Pos.Y+nz*l.Pos.Z+vp[15]/wl, nx, ny, nz); hi < 0 {
				clear(g.okY)
			}
		}
		for ty := 0; ty < cfg.TilesY; ty++ {
			if !g.okY[ty] {
				continue
			}
			for tx := 0; tx < cfg.TilesX; tx++ {
				if !g.okX[tx] {
					continue
				}
				hit = true
				for s := s0; s <= s1; s++ {
					c := (s*cfg.TilesY+ty)*cfg.TilesX + tx
					if n := g.counts[c]; int(n) < cfg.MaxPerCluster {
						g.slots[c*cfg.MaxPerCluster+int(n)] = uint32(i)
					}
					g.counts[c]++
				}
			}
		}
		if !hit {
			g.Stats.Culled++
		}
	}

	g.Cells = grow(g.Cells, 2*nc)
	g.Indices = g.Indices[:0]
	for c := 0; c < nc; c++ {
		want := int(g.counts[c])
		n := min(want, cfg.MaxPerCluster)
		g.Cells[2*c], g.Cells[2*c+1] = uint32(len(g.Indices)), uint32(n)
		g.Indices = append(g.Indices, g.slots[c*cfg.MaxPerCluster:c*cfg.MaxPerCluster+n]...)
		if n > 0 {
			g.Stats.Used++
		}
		g.Stats.MaxInCluster = max(g.Stats.MaxInCluster, n)
		if want > n {
			g.Stats.Overflowed++
			g.Stats.OverflowDropped += want - n
		}
	}
	g.Stats.Assignments = len(g.Indices)
}

// list is the light indices of one cluster.
func (g *lightClusters) list(c int) []uint32 {
	o, n := g.Cells[2*c], g.Cells[2*c+1]
	return g.Indices[o : o+n]
}

// grow returns s with length n, reusing its memory when it is enough.
func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}
