package render

// Clustered punctual lights, the CPU half (roadmap G3-12): the view is cut
// into screen tiles times depth slices, and every point and spot light is
// put on the list of each cluster its volume can reach. A shaded pixel then
// reads only its own cluster's list. This file is pure Go with no GPU in
// it: it is the oracle the tests hold the shader to (lightcluster_test.go
// has the shader's side of it in Go: clusterOf, clusterHeat), and what
// fills the shader's buffers.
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
//
// The GPU reads the result from one storage buffer (Renderer3D.clusterBuf,
// binding 19 of the material pass's group 0; Clusters in matshader.go): a
// head, then 32-bit words: one per cluster (where its list starts, and how
// long it is), and the lists of light indices. A frame with no light
// writes none of it, and its pixels read none (the frame block says
// whether there are lights). The lights themselves follow the 16-light
// block of lights.go in its buffer, which stays as it was for what reads
// it besides (particles, rain, the haze's lamps) and holds the shadow
// matrices: a binding may be longer than the struct a shader reads it
// through.

import (
	"unsafe"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// LightClusterConfig sizes the cluster grid and its budgets
// (Renderer3D.SetLightClusters). Zero fields take the defaults of
// DefaultLightClusterConfig.
type LightClusterConfig struct {
	// TilesX, TilesY and Slices are the grid: screen tiles across and
	// down, and depth slices by distance from the eye (at most 64 each).
	TilesX, TilesY, Slices int
	// MaxLights is how many point and spot lights a frame holds (at most
	// 4096); the ones submitted past it are dropped (LightStats.Dropped).
	MaxLights int
	// MaxPerCluster bounds one cluster's list, and with it the lights a
	// pixel shades (at most 256, and less on a grid so fine that its full
	// lists would pass 16 MB). A cluster more lights reach keeps the first
	// of them in the order they were given.
	MaxPerCluster int
	// Near and Far are the eye distances the slices span, on a
	// logarithmic scale: nearer than Near is the first slice, beyond Far
	// the last.
	Near, Far float32
	// Plain turns the culling off: the frame keeps its first 16 lights and
	// every pixel loops over all of them, as the renderer did before it
	// had clusters (one cluster holding the whole view, with every light on
	// its list untested). It is a reference the clustered picture is
	// tested against, and what to switch to when a light is suspected of
	// being culled wrongly.
	Plain bool
	// Heat draws, in place of each material pixel's colour, how full its
	// cluster's list is: black for none, then blue, green, yellow and red
	// at MaxPerCluster; white where the cluster had more lights than that
	// and dropped some.
	Heat bool
}

// The most a grid can be asked for: the shader's loop over one list stops
// at clusterListMax whatever the buffer says, and the lists of all the
// clusters together fit clusterWordsMax words (16 MB), which is what a
// cell's 22 bits of offset can name.
const (
	clusterListMax  = 256
	clusterTilesMax = 64
	clusterWordsMax = 1<<clusterCountShift - 1
	// clusterLightsMax is the most MaxLights can be: the light buffer is
	// made once, for this many (256 KB).
	clusterLightsMax = 4096
)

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
	if c.Plain {
		c.TilesX, c.TilesY, c.Slices, c.MaxLights, c.MaxPerCluster = 1, 1, 1, maxLights, maxLights
	}
	c.TilesX, c.TilesY, c.Slices = min(c.TilesX, clusterTilesMax), min(c.TilesY, clusterTilesMax), min(c.Slices, clusterTilesMax)
	c.MaxLights = min(c.MaxLights, clusterLightsMax)
	c.MaxPerCluster = min(c.MaxPerCluster, c.MaxLights, clusterListMax, clusterWordsMax/c.Clusters())
	return c
}

// bufferSize is the bytes the GPU buffer of this (normalized) grid needs
// at most: the head, a cell per cluster and every list full.
func (c LightClusterConfig) bufferSize() int {
	return int(unsafe.Sizeof(clusterHead{})) + 4*(c.Clusters()+c.Clusters()*c.MaxPerCluster)
}

// Clusters is how many clusters the grid has.
func (c LightClusterConfig) Clusters() int { return c.TilesX * c.TilesY * c.Slices }

// LightStats is what one frame's assignment did (Renderer3D.LightStats).
type LightStats struct {
	Submitted int // lights given to the frame
	Dropped   int // lights past MaxLights (past 16 when Plain), not shaded anywhere
	Culled    int // kept lights that reach no cluster (outside the view)
	Clusters  int // clusters in the grid (1 when Plain; 0 in a frame with no light)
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

	baseR float32 // assign's: the radius of the beam's bounding cone at Range (0: tested as a sphere only)
}

// lightClusters is one frame's assignment. Cells holds a word per cluster:
// where its list starts in Indices (the low clusterCountShift bits), how
// long it is (the next 9), and clusterOverflowBit when the cluster dropped
// lights. Indices holds light indices, ascending within a cluster. The
// slices are reused from frame to frame.
type lightClusters struct {
	Cfg     LightClusterConfig
	Cells   []uint32
	Indices []uint32
	Stats   LightStats

	slots  []uint32 // MaxPerCluster per cluster, while assigning
	counts []uint32 // lights wanted per cluster (may pass MaxPerCluster)
	okX    []bool
	okY    []bool
	planes []clusterPlane // the tile boundaries: TilesX+1 across, then TilesY+1 down
}

// A cell's fields (matshader.go reads them the same way).
const (
	clusterCountShift  = 22
	clusterCountMask   = 0x1ff
	clusterOverflowBit = 1 << 31 // the cluster's list was cut
)

// clusterPlane is a tile boundary as a world plane with a unit normal:
// the side of positive distance is the side of greater screen coordinate.
// ok is false for a plane that is none (it then cuts nothing off).
type clusterPlane struct {
	nx, ny, nz, d float32
	ok            bool
}

// clusterHead mirrors the head of the WGSL Clusters block (48 bytes).
type clusterHead struct {
	Grid  [4]uint32  // tiles across, tiles down, slices, the longest list
	Place [4]uint32  // the first word of the lists
	Depth [4]float32 // Near, Slices / ln(Far / Near)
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

// span is the interval of signed distances the light's volume covers
// along a plane's unit normal n, where s is the distance of its position.
func (l clusterLight) span(s, nx, ny, nz float32) (lo, hi float32) {
	lo, hi = s-l.Range, s+l.Range
	if l.baseR > 0 {
		// The beam lies inside the flat cone of height Range and base
		// radius Range·tan(Angle): its extremes are the apex and the two
		// ends of the base's diameter along the normal.
		nd := nx*l.Dir.X + ny*l.Dir.Y + nz*l.Dir.Z
		rb := l.baseR * math32.Sqrt(max(1-nd*nd, 0))
		base := s + l.Range*nd
		lo = max(lo, min(s, base-rb))
		hi = min(hi, max(s, base+rb))
	}
	pad := clusterSlack * l.Range
	return lo - pad, hi + pad
}

// tilePlanes fills the planes of the tile boundaries along one screen
// axis: boundary j is the plane clip.a = t·clip.w with a the axis row of
// vp and t going from -1 to 1 over the tiles.
func tilePlanes(dst []clusterPlane, vp core.Mat4, axis, tiles int) {
	for j := range dst {
		t := -1 + 2*float32(j)/float32(tiles)
		nx := vp[axis] - t*vp[3]
		ny := vp[4+axis] - t*vp[7]
		nz := vp[8+axis] - t*vp[11]
		nw := vp[12+axis] - t*vp[15]
		dst[j] = clusterPlane{}
		if ln := math32.Sqrt(nx*nx + ny*ny + nz*nz); ln > 1e-12 {
			dst[j] = clusterPlane{nx / ln, ny / ln, nz / ln, nw / ln, true}
		}
	}
}

// tileSpans marks, along one screen axis, the tiles the light's volume
// overlaps: tile i lies between planes[i] and planes[i+1]. It reports
// whether there is any.
func (l clusterLight) tileSpans(planes []clusterPlane, ok []bool) (any bool) {
	// phi is the light's far end against the boundary before j.
	var phi float32
	for j, p := range planes {
		lo, hi := float32(-1), float32(1)
		if p.ok {
			lo, hi = l.span(p.nx*l.Pos.X+p.ny*l.Pos.Y+p.nz*l.Pos.Z+p.d, p.nx, p.ny, p.nz)
		}
		if j > 0 {
			// Tile j-1: some of the light is on the greater side of its
			// lower boundary and some on the lesser side of this one.
			ok[j-1] = phi >= 0 && lo <= 0
			any = any || ok[j-1]
		}
		phi = hi
	}
	return any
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
	g.planes = grow(g.planes, cfg.TilesX+cfg.TilesY+2)
	px, py := g.planes[:cfg.TilesX+1], g.planes[cfg.TilesX+1:]
	tilePlanes(px, vp, 0, cfg.TilesX)
	tilePlanes(py, vp, 1, cfg.TilesY)
	// The tile planes also bound the mirror image of the view behind the
	// eye, so a light wholly behind the plane clip.w = 0 (where nothing is
	// drawn) is left out first. An orthographic w is 1 everywhere: no such
	// plane.
	var front [1]clusterPlane
	tilePlanes(front[:], vp, 3, 1) // row 3 against itself at t = -1: the plane clip.w = 0

	for i, l := range lights {
		if !(l.Range > 0) {
			g.Stats.Culled++
			continue
		}
		if l.Angle > 0 && l.Angle < 1.4 { // a wider beam is tested as its sphere
			l.baseR = l.Range * math32.Tan(l.Angle)
		}
		dx, dy, dz := l.Pos.X-eye.X, l.Pos.Y-eye.Y, l.Pos.Z-eye.Z
		d := math32.Sqrt(dx*dx + dy*dy + dz*dz)
		pad := l.Range * (1 + clusterSlack)
		s0 := clusterSlice(cfg, (d-pad)*(1-clusterSlack))
		s1 := clusterSlice(cfg, (d+pad)*(1+clusterSlack))
		if f := front[0]; f.ok {
			if _, hi := l.span(f.nx*l.Pos.X+f.ny*l.Pos.Y+f.nz*l.Pos.Z+f.d, f.nx, f.ny, f.nz); hi < 0 {
				g.Stats.Culled++
				continue
			}
		}
		if !l.tileSpans(px, g.okX) || !l.tileSpans(py, g.okY) {
			g.Stats.Culled++
			continue
		}
		for ty := 0; ty < cfg.TilesY; ty++ {
			if !g.okY[ty] {
				continue
			}
			for tx := 0; tx < cfg.TilesX; tx++ {
				if !g.okX[tx] {
					continue
				}
				for s := s0; s <= s1; s++ {
					c := (s*cfg.TilesY+ty)*cfg.TilesX + tx
					if n := g.counts[c]; int(n) < cfg.MaxPerCluster {
						g.slots[c*cfg.MaxPerCluster+int(n)] = uint32(i)
					}
					g.counts[c]++
				}
			}
		}
	}

	g.Cells = grow(g.Cells, nc)
	g.Indices = g.Indices[:0]
	for c := 0; c < nc; c++ {
		want := int(g.counts[c])
		if want == 0 {
			g.Cells[c] = 0
			continue
		}
		n := min(want, cfg.MaxPerCluster)
		g.Cells[c] = uint32(len(g.Indices)) | uint32(n)<<clusterCountShift
		g.Indices = append(g.Indices, g.slots[c*cfg.MaxPerCluster:c*cfg.MaxPerCluster+n]...)
		g.Stats.Used++
		g.Stats.MaxInCluster = max(g.Stats.MaxInCluster, n)
		if want > n {
			g.Cells[c] |= clusterOverflowBit
			g.Stats.Overflowed++
			g.Stats.OverflowDropped += want - n
		}
	}
	g.Stats.Assignments = len(g.Indices)
}

// assignAll is the assignment without the tests (LightClusterConfig.Plain,
// whose grid is one cluster): the first n lights, all on its list.
func (g *lightClusters) assignAll(cfg LightClusterConfig, n int) {
	cfg = cfg.normalized()
	g.Cfg = cfg
	n = min(n, cfg.MaxPerCluster)
	g.Cells = grow(g.Cells, cfg.Clusters())
	clear(g.Cells)
	g.Indices = g.Indices[:0]
	for i := 0; i < n; i++ {
		g.Indices = append(g.Indices, uint32(i))
	}
	g.Cells[0] = uint32(n) << clusterCountShift
	g.Stats = LightStats{Clusters: cfg.Clusters(), Used: min(n, 1), Assignments: n, MaxInCluster: n}
}

// pack writes the assignment as the shader reads it, into dst (reused):
// the head, a cell per cluster and the lists.
func (g *lightClusters) pack(dst []uint32) []uint32 {
	cfg := g.Cfg
	headWords := int(unsafe.Sizeof(clusterHead{})) / 4
	listsAt := cfg.Clusters()
	dst = grow(dst, headWords+listsAt+len(g.Indices))
	head := (*clusterHead)(unsafe.Pointer(&dst[0]))
	*head = clusterHead{
		Grid:  [4]uint32{uint32(cfg.TilesX), uint32(cfg.TilesY), uint32(cfg.Slices), uint32(cfg.MaxPerCluster)},
		Place: [4]uint32{uint32(listsAt)},
		Depth: [4]float32{cfg.Near, float32(cfg.Slices) / math32.Log(cfg.Far/cfg.Near)},
	}
	d := dst[headWords:]
	copy(d[:listsAt], g.Cells)
	copy(d[listsAt:], g.Indices)
	return dst
}

// grow returns s with length n, reusing its memory when it is enough.
func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}
