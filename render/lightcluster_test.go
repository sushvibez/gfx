package render

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// The oracle: the shader's side of the clusters, in Go.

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

// list is the light indices of one cluster.
func (g *lightClusters) list(c int) []uint32 {
	o, n := g.Cells[c]&(1<<clusterCountShift-1), g.Cells[c]>>clusterCountShift&clusterCountMask
	return g.Indices[o : o+n]
}

// overflowed is whether a cluster's list was cut.
func (g *lightClusters) overflowed(c int) bool { return g.Cells[c]&clusterOverflowBit != 0 }

// clusterHeat is the colour the heat view (LightClusterConfig.Heat) gives
// a list of n lights of at most limit, as the shader computes it.
func clusterHeat(n, limit int, over bool) [3]float32 {
	if over {
		return [3]float32{1, 1, 1}
	}
	if n == 0 {
		return [3]float32{}
	}
	t := 3 * float32(n) / float32(max(limit, 1))
	c := func(x float32) float32 { return min(max(x, 0), 1) }
	return [3]float32{c(t - 1), c(t) * c(3-t), c(1 - t)}
}

func clusterTestView() (core.Mat4, core.Vec3) {
	eye := core.V3(0, 2, 6)
	vp := core.Mat4Perspective(1.0, 16.0/9, 0.1, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0)))
	return vp, eye
}

func clusterTestLights(rng *rand.Rand, n int) []clusterLight {
	ls := make([]clusterLight, n)
	for i := range ls {
		l := clusterLight{
			Pos:   core.V3(rng.Float32()*40-20, rng.Float32()*8, rng.Float32()*60-50),
			Range: 0.5 + rng.Float32()*6,
		}
		if i%2 == 1 {
			l.Dir = core.V3(rng.Float32()-0.5, -rng.Float32()-0.1, rng.Float32()-0.5).Normalize()
			l.Angle = 0.15 + rng.Float32()*1.3
		}
		ls[i] = l
	}
	return ls
}

// Every light that reaches a point on screen is on the list of the point's
// cluster: the assignment never leaves a light off a pixel it lights.
func TestLightClustersAreConservative(t *testing.T) {
	vp, eye := clusterTestView()
	for _, tc := range []struct {
		name string
		vp   core.Mat4
	}{
		{"perspective", vp},
		{"orthographic", core.Mat4Ortho(-12, 12, -7, 7, 0.1, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0)))},
	} {
		rng := rand.New(rand.NewSource(7))
		lights := clusterTestLights(rng, 200)
		cfg := LightClusterConfig{MaxPerCluster: 256} // no overflow: the full lists
		var g lightClusters
		g.assign(cfg, tc.vp, eye, lights)
		if g.Stats.Overflowed != 0 || g.Stats.Dropped != 0 {
			t.Fatalf("%s: unexpected overflow: %+v", tc.name, g.Stats)
		}
		checked, lit := 0, 0
		for i, l := range lights {
			// Points inside the light's own volume, and a few anywhere.
			for k := 0; k < 400; k++ {
				p := l.Pos.Add(core.V3(rng.Float32()*2-1, rng.Float32()*2-1, rng.Float32()*2-1).Scale(l.Range))
				c := clusterOf(g.Cfg, tc.vp, eye, p)
				if c < 0 {
					continue
				}
				checked++
				if !l.lightReaches(p) {
					continue
				}
				lit++
				if !slices.Contains(g.list(c), uint32(i)) {
					t.Fatalf("%s: light %d (%+v) reaches %v in cluster %d but is not on its list %v", tc.name, i, l, p, c, g.list(c))
				}
			}
		}
		if lit < 1000 {
			t.Fatalf("%s: only %d lit points of %d checked: the test does not test", tc.name, lit, checked)
		}
		t.Logf("%s: %d lit points of %d on screen; stats %+v", tc.name, lit, checked, g.Stats)
	}
}

// The lists are tight enough to be worth having: a small light is on a
// small share of the clusters, and one outside the view on none.
func TestLightClustersCull(t *testing.T) {
	vp, eye := clusterTestView()
	var g lightClusters
	g.assign(LightClusterConfig{}, vp, eye, []clusterLight{
		{Pos: core.V3(0, 1, 0), Range: 1},                                       // in front, small
		{Pos: core.V3(0, 2, 30), Range: 3},                                      // behind the eye
		{Pos: core.V3(300, 0, -20), Range: 5},                                   // far off to the side
		{Pos: core.V3(-3, 4, -2), Range: 6, Dir: core.V3(0, -1, 0), Angle: 0.3}, // a narrow spot
		{Pos: core.V3(-3, 4, -2), Range: 6},                                     // the same as a sphere
	})
	n := make([]int, 5)
	for c := 0; c < g.Cfg.Clusters(); c++ {
		l := g.list(c)
		if !slices.IsSorted(l) {
			t.Fatalf("cluster %d: list %v is not in light order", c, l)
		}
		for _, i := range l {
			n[i]++
		}
	}
	if n[0] == 0 || n[0] > g.Cfg.Clusters()/20 {
		t.Errorf("the small light is on %d of %d clusters", n[0], g.Cfg.Clusters())
	}
	if n[1] != 0 || n[2] != 0 {
		t.Errorf("lights outside the view are on %d and %d clusters", n[1], n[2])
	}
	if n[3] == 0 || n[3] >= n[4] {
		t.Errorf("the spot is on %d clusters, its sphere on %d: the cone does not cull", n[3], n[4])
	}
	if g.Stats.Culled != 2 || g.Stats.Submitted != 5 {
		t.Errorf("stats %+v, want 2 of 5 culled", g.Stats)
	}
	t.Logf("clusters per light %v; stats %+v", n, g.Stats)
}

// The same input gives the same lists, whatever was assigned before.
func TestLightClustersAreDeterministic(t *testing.T) {
	vp, eye := clusterTestView()
	lights := clusterTestLights(rand.New(rand.NewSource(3)), 120)
	var a, b lightClusters
	b.assign(LightClusterConfig{TilesX: 4, TilesY: 4, Slices: 4}, vp, eye, lights[:40]) // a stale grid to reuse
	a.assign(LightClusterConfig{}, vp, eye, lights)
	b.assign(LightClusterConfig{}, vp, eye, lights)
	if !slices.Equal(a.Cells, b.Cells) || !slices.Equal(a.Indices, b.Indices) || a.Stats != b.Stats {
		t.Fatal("two assignments of the same lights differ")
	}
}

// Overflow has a defined fallback and bounded cost: a cluster keeps the
// first MaxPerCluster lights in the caller's order, lights past MaxLights
// are dropped, and both are counted.
func TestLightClustersOverflow(t *testing.T) {
	vp, eye := clusterTestView()
	lights := make([]clusterLight, 300)
	for i := range lights {
		// All on one spot in view, so every cluster there wants them all.
		lights[i] = clusterLight{Pos: core.V3(0, 1, 0), Range: 2}
	}
	cfg := LightClusterConfig{MaxLights: 256, MaxPerCluster: 8}
	var g lightClusters
	g.assign(cfg, vp, eye, lights)
	s := g.Stats
	if s.Submitted != 300 || s.Dropped != 44 {
		t.Errorf("stats %+v, want 300 submitted and 44 dropped", s)
	}
	if s.MaxInCluster != 8 || s.Overflowed == 0 || s.Overflowed != s.Used || s.OverflowDropped != s.Used*(256-8) {
		t.Errorf("stats %+v, want every used cluster cut from 256 to 8", s)
	}
	if s.Assignments > g.Cfg.Clusters()*8 || len(g.Indices) != s.Assignments {
		t.Errorf("%d assignments in %d clusters of 8", s.Assignments, g.Cfg.Clusters())
	}
	c := clusterOf(g.Cfg, vp, eye, core.V3(0, 1, 0))
	if want := []uint32{0, 1, 2, 3, 4, 5, 6, 7}; !slices.Equal(g.list(c), want) {
		t.Errorf("the overflowed cluster kept %v, want %v", g.list(c), want)
	}
}

// A slice boundary is where the shader and this code agree it is.
func TestClusterSlice(t *testing.T) {
	cfg := DefaultLightClusterConfig()
	if clusterSlice(cfg, 0) != 0 || clusterSlice(cfg, cfg.Near) != 0 || clusterSlice(cfg, cfg.Far*10) != cfg.Slices-1 {
		t.Error("the ends are not clamped")
	}
	prev := 0
	for d := float32(0.05); d < 2000; d *= 1.01 {
		s := clusterSlice(cfg, d)
		if s < prev || s > prev+1 {
			t.Fatalf("slice %d after %d at distance %g", s, prev, d)
		}
		prev = s
	}
	// Slice k starts at Near·(Far/Near)^(k/Slices).
	if d := cfg.Near * math32.Pow(cfg.Far/cfg.Near, 12.5/float32(cfg.Slices)); clusterSlice(cfg, d) != 12 {
		t.Errorf("the middle of slice 12 is in slice %d", clusterSlice(cfg, d))
	}
	// A distance whose ratio to Near is past a float32 is the last slice,
	// and one that is no number the first, as the shader's clamp has them.
	tiny := LightClusterConfig{Near: 1e-30, Far: 1}.normalized()
	if got := clusterSlice(tiny, 1e20); got != tiny.Slices-1 {
		t.Errorf("a distance of 1e20 from a Near of 1e-30 is in slice %d", got)
	}
	if got := clusterSlice(cfg, math32.NaN()); got != 0 {
		t.Errorf("a distance that is not a number is in slice %d", got)
	}
}

// BenchmarkLightClustersAssign is the CPU cost of a frame's assignment:
// the lights against the tile planes, the lists, and the words the GPU
// reads. Sparse frames on the default grid (small lights about a scene),
// then the dense ones: a hall of 256 lamps of 30 m over a 40 m floor, and
// every light reaching every cluster, on the default grid, a finer one and
// the finest a config can ask for.
func BenchmarkLightClustersAssign(b *testing.B) {
	vp, eye := clusterTestView()
	run := func(name string, cfg LightClusterConfig, lights []clusterLight) {
		b.Run(name, func(b *testing.B) {
			var g lightClusters
			var words []uint32
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				g.assign(cfg, vp, eye, lights)
				words = g.pack(words)
			}
			b.ReportMetric(float64(4*len(words)), "bytes/frame")
			b.ReportMetric(float64(g.Stats.Assignments), "assignments")
			b.ReportMetric(float64(g.rows), "rows")
		})
	}
	for _, n := range []int{4, 16, 64, 256} {
		run(fmt.Sprintf("lights=%d", n), LightClusterConfig{}, clusterTestLights(rand.New(rand.NewSource(1)), n))
	}
	rng := rand.New(rand.NewSource(8))
	hall := make([]clusterLight, 256)
	for i := range hall {
		hall[i] = clusterLight{Pos: core.V3(rng.Float32()*40-20, 1+rng.Float32()*4, rng.Float32()*40-20), Range: 30}
	}
	run("hall=256", LightClusterConfig{}, hall)
	run("everywhere=256", LightClusterConfig{}, clusterEverywhere(eye, 256))
	run("everywhere=4096", LightClusterConfig{MaxLights: 4096}, clusterEverywhere(eye, 4096))
	run("everywhere=1024/grid=32x18x32", LightClusterConfig{TilesX: 32, TilesY: 18, Slices: 32, MaxLights: 1024}, clusterEverywhere(eye, 1024))
	run("everywhere=4096/grid=64x64x64", clusterFinest, clusterEverywhere(eye, 4096))
}

// clusterFinest is the most a config can ask for: 64·64·64 clusters and
// 4096 lights a frame (its lists are then 15 long).
var clusterFinest = LightClusterConfig{TilesX: 64, TilesY: 64, Slices: 64, MaxLights: 4096, MaxPerCluster: 256}

// clusterEverywhere is n lights that each reach every cluster.
func clusterEverywhere(eye core.Vec3, n int) []clusterLight {
	ls := make([]clusterLight, n)
	for i := range ls {
		ls[i] = clusterLight{Pos: eye, Range: 1e5}
	}
	return ls
}

// clusterNaive is the lists (uncut) of a frame's boxes the plain way: a
// visit to every cluster of every box, in the lights' order.
func clusterNaive(cfg LightClusterConfig, boxes []clusterBox) [][]uint32 {
	lists := make([][]uint32, cfg.Clusters())
	for _, b := range boxes {
		for s := int(b.s0); s <= int(b.s1); s++ {
			for _, ry := range b.y[:b.ny] {
				for ty := int(ry[0]); ty <= int(ry[1]); ty++ {
					for _, rx := range b.x[:b.nx] {
						for tx := int(rx[0]); tx <= int(rx[1]); tx++ {
							c := (s*cfg.TilesY+ty)*cfg.TilesX + tx
							lists[c] = append(lists[c], b.light)
						}
					}
				}
			}
		}
	}
	return lists
}

// The tiles marked along an axis become one or two runs, and one run from
// the first to the last when the marks make more.
func TestClusterMaskRuns(t *testing.T) {
	for _, tc := range []struct {
		mask string
		want [][2]uint16
	}{
		{"", nil},
		{"......", nil},
		{"x", [][2]uint16{{0, 0}}},
		{"..xxx.", [][2]uint16{{2, 4}}},
		{"xxxxxx", [][2]uint16{{0, 5}}},
		{"xx...x", [][2]uint16{{0, 1}, {5, 5}}},
		{".x.xx.", [][2]uint16{{1, 1}, {3, 4}}},
		{"x.x.x.", [][2]uint16{{0, 4}}},
		{".xx.x..xxx.x", [][2]uint16{{1, 11}}},
	} {
		ok := make([]bool, len(tc.mask))
		for i, ch := range tc.mask {
			ok[i] = ch == 'x'
		}
		runs, n := maskRuns(ok)
		if !slices.Equal(runs[:n], tc.want) {
			t.Errorf("%q: runs %v, want %v", tc.mask, runs[:n], tc.want)
		}
	}
}

// The lists, the cut marks and the stats that build makes from the boxes
// (by counting with a difference array and stepping over full clusters) are
// those of a visit to every cluster of every box: with lists that fit and
// lists cut to 1, 3 and 15, on coarse and fine grids, with lights all about
// and beside the eye (whose tiles are two runs).
func TestLightClustersBuildIsExact(t *testing.T) {
	vp, eye := clusterTestView()
	rng := rand.New(rand.NewSource(12))
	lights := clusterTestLights(rng, 260)
	for i := 0; i < 80; i++ { // about the eye, the eye often inside, and vast ones
		l := clusterLight{Pos: eye.Add(core.V3(rng.Float32()*2-1, rng.Float32()*2-1, rng.Float32()*2-1).Scale(6)), Range: 0.3 + rng.Float32()*8}
		if i%8 == 0 {
			l.Range = 40 + rng.Float32()*200
		}
		lights = append(lights, l)
	}
	rng.Shuffle(len(lights), func(i, j int) { lights[i], lights[j] = lights[j], lights[i] })
	two, cut := 0, 0
	for _, cfg := range []LightClusterConfig{
		{MaxLights: 4096, MaxPerCluster: 256},
		{MaxLights: 4096, MaxPerCluster: 15},
		{MaxLights: 4096, MaxPerCluster: 3},
		{MaxLights: 4096, MaxPerCluster: 1},
		{MaxLights: 100, MaxPerCluster: 4},
		{TilesX: 40, TilesY: 30, Slices: 50, MaxLights: 4096, MaxPerCluster: 6},
		{TilesX: 3, TilesY: 64, Slices: 2, MaxLights: 4096, MaxPerCluster: 20},
		{TilesX: 1, TilesY: 1, Slices: 1, MaxLights: 4096, MaxPerCluster: 7},
	} {
		var g lightClusters
		g.assign(cfg, vp, eye, lights)
		cfg = g.Cfg
		k := cfg.MaxPerCluster
		want := LightStats{Submitted: len(lights), Dropped: max(len(lights)-cfg.MaxLights, 0), Clusters: cfg.Clusters()}
		want.Culled = min(len(lights), cfg.MaxLights) - len(g.boxes)
		for _, b := range g.boxes {
			if b.nx == 2 || b.ny == 2 {
				two++
			}
		}
		for c, all := range clusterNaive(cfg, g.boxes) {
			n := min(len(all), k)
			if !slices.Equal(g.list(c), all[:n]) || g.overflowed(c) != (len(all) > k) {
				t.Fatalf("%+v: cluster %d lists %v (cut: %v); its boxes' lights are %v", cfg, c, g.list(c), g.overflowed(c), all)
			}
			if n > 0 {
				want.Used++
			}
			want.Assignments += n
			want.MaxInCluster = max(want.MaxInCluster, n)
			if len(all) > k {
				want.Overflowed++
				want.OverflowDropped += len(all) - k
			}
		}
		if g.Stats != want {
			t.Errorf("%+v: stats %+v, the boxes say %+v", cfg, g.Stats, want)
		}
		if g.rows > len(g.boxes)*cfg.TilesY*cfg.Slices {
			t.Errorf("%+v: %d rows looked at for %d lights", cfg, g.rows, len(g.boxes))
		}
		cut += want.Overflowed
	}
	if two == 0 || cut == 0 {
		t.Errorf("%d boxes of two runs and %d cut lists: the test does not test", two, cut)
	}
}

// What a dense frame costs is bounded by what it keeps and by the grid,
// not by the lights times the clusters (lightcluster.go's header and
// docs/3d.md state the bound): counted here in rows of tiles looked at
// and list entries written, on the finest grid a config can ask for with
// all the lights it can hold.
//
// Every light everywhere: the lists are full after MaxPerCluster lights and
// the frame stops. The worst case for the rows: all the lights but the last
// reach every tile but one in the middle across, as two runs (what a light
// beside the eye does), and the last light only that one, so no slice is
// ever done and every light looks at every row, twice: a search for room
// in each run. That one is timed too, and held to a second.
func TestLightClustersCostIsBounded(t *testing.T) {
	vp, eye := clusterTestView()
	var g lightClusters
	var words []uint32
	g.assign(clusterFinest, vp, eye, clusterEverywhere(eye, 4096))
	cfg := g.Cfg
	nc, k := cfg.Clusters(), cfg.MaxPerCluster
	if g.Stats.Assignments != nc*k || g.Stats.Overflowed != nc || g.Stats.OverflowDropped != nc*(4096-k) {
		t.Errorf("every light everywhere: stats %+v", g.Stats)
	}
	if g.rows > k*cfg.TilesY*cfg.Slices {
		t.Errorf("every light everywhere: %d rows looked at, want at most the %d of the %d lights that fill the lists", g.rows, k*cfg.TilesY*cfg.Slices, k)
	}
	t.Logf("%dx%dx%d, 4096 lights everywhere: %d rows looked at, %d list entries, %d bytes of words", cfg.TilesX, cfg.TilesY, cfg.Slices, g.rows, g.Stats.Assignments, 4*len(g.pack(words)))

	worst := func() {
		g.Cfg = cfg
		g.Stats = LightStats{Submitted: cfg.MaxLights, Clusters: nc}
		g.boxes = g.boxes[:0]
		last := uint16(cfg.TilesX - 1)
		for i := 0; i < cfg.MaxLights; i++ {
			b := clusterBox{light: uint32(i), s1: uint16(cfg.Slices - 1), nx: 2, ny: 1}
			b.x = [2][2]uint16{{0, 30}, {32, last}}
			b.y[0] = [2]uint16{0, uint16(cfg.TilesY - 1)}
			if i == cfg.MaxLights-1 {
				b.x, b.nx = [2][2]uint16{{31, 31}}, 1
			}
			g.boxes = append(g.boxes, b)
		}
		g.build()
		words = g.pack(words)
	}
	worst()
	if g.rows > cfg.MaxLights*cfg.TilesY*cfg.Slices || g.Stats.Assignments > nc*k || 4*len(words) > cfg.bufferSize() {
		t.Errorf("the worst frame looked at %d rows (bound %d), wrote %d list entries (bound %d) and %d bytes of words (bound %d)",
			g.rows, cfg.MaxLights*cfg.TilesY*cfg.Slices, g.Stats.Assignments, nc*k, 4*len(words), cfg.bufferSize())
	}
	first := []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}
	if !slices.Equal(g.list(0), first) || !slices.Equal(g.list(nc-1), first) || !slices.Equal(g.list(31), []uint32{4095}) || !slices.Equal(g.list(nc-33), []uint32{4095}) {
		t.Errorf("the worst frame's lists: %v, %v, %v, %v", g.list(0), g.list(nc-1), g.list(31), g.list(nc-33))
	}
	if testing.Short() {
		return
	}
	best := time.Duration(1 << 62)
	for i := 0; i < 3; i++ {
		t0 := time.Now()
		worst()
		best = min(best, time.Since(t0))
	}
	t.Logf("%dx%dx%d, the worst frame for the rows (two runs a light): %d rows looked at of at most %d, %d list entries, %d bytes of words, %v", cfg.TilesX, cfg.TilesY, cfg.Slices,
		g.rows, cfg.MaxLights*cfg.TilesY*cfg.Slices, g.Stats.Assignments, 4*len(words), best)
	if best > time.Second {
		t.Errorf("the worst frame the limits allow takes %v on the CPU", best)
	}
}

// A grid asked for more than it can be is cut to what the buffer and the
// shader's loop hold, and a zero config is the default.
func TestLightClusterConfigIsBounded(t *testing.T) {
	if got := (LightClusterConfig{}).normalized(); got != DefaultLightClusterConfig() {
		t.Errorf("the zero config is %+v, not the default", got)
	}
	huge := LightClusterConfig{TilesX: 1000, TilesY: 1000, Slices: 1000, MaxLights: 1 << 20, MaxPerCluster: 1 << 20}.normalized()
	if huge.TilesX != clusterTilesMax || huge.MaxLights != clusterLightsMax || huge.MaxPerCluster < 1 ||
		huge.Clusters()*huge.MaxPerCluster > clusterWordsMax || huge.bufferSize() > 20<<20 {
		t.Errorf("a huge grid is %+v, %d bytes", huge, huge.bufferSize())
	}
	if c := (LightClusterConfig{MaxLights: 8}).normalized(); c.MaxPerCluster != 8 {
		t.Errorf("lists of %d for 8 lights", c.MaxPerCluster)
	}
	// Near and Far are distances whose ratio a float32 holds, whatever was
	// asked for.
	inf := math32.Inf(1)
	for _, c := range []LightClusterConfig{{Near: inf}, {Far: inf}, {Near: math32.NaN(), Far: math32.NaN()}, {Near: 3e38}, {Near: 1e-44, Far: 3e38}, {Near: -1, Far: -1}} {
		n := c.normalized()
		if r := n.Far / n.Near; !(n.Near > 0) || !(r > 1) || math32.IsInf(r, 0) || n.normalized() != n {
			t.Errorf("Near %g, Far %g become %g and %g", c.Near, c.Far, n.Near, n.Far)
		}
	}
	if c := (LightClusterConfig{MaxPerCluster: 5000}).normalized(); c.MaxPerCluster != clusterListMax {
		t.Errorf("lists of %d, past the shader's bound of %d", c.MaxPerCluster, clusterListMax)
	}
	plain := LightClusterConfig{Plain: true, TilesX: 8, MaxLights: 100}.normalized()
	if plain.Clusters() != 1 || plain.MaxLights != maxLights || plain.MaxPerCluster != maxLights {
		t.Errorf("the plain grid is %+v, want one cluster of %d", plain, maxLights)
	}
}

// What the GPU is sent is the assignment: a head that says the grid, a
// word per cluster that names its list, and the lists; the plain grid's is
// one list of every light in order.
func TestLightClustersPack(t *testing.T) {
	vp, eye := clusterTestView()
	lights := clusterTestLights(rand.New(rand.NewSource(9)), 90)
	var g lightClusters
	g.assign(LightClusterConfig{MaxPerCluster: 5}, vp, eye, lights)
	w := g.pack(nil)
	nc := g.Cfg.Clusters()
	if len(w) != 12+nc+g.Stats.Assignments || 4*len(w) > g.Cfg.bufferSize() {
		t.Fatalf("%d words for %d clusters and %d assignments, in a buffer of %d bytes", len(w), nc, g.Stats.Assignments, g.Cfg.bufferSize())
	}
	if w[0] != 16 || w[1] != 9 || w[2] != 24 || w[3] != 5 || w[4] != uint32(nc) {
		t.Errorf("the head is %v", w[:12])
	}
	lists := w[12+nc:]
	total, over := 0, 0
	for c := 0; c < nc; c++ {
		cell := w[12+c]
		o, n := int(cell&(1<<clusterCountShift-1)), int(cell>>clusterCountShift&clusterCountMask)
		if n > 5 || o+n > len(lists) || !slices.Equal(lists[o:o+n], g.list(c)) {
			t.Fatalf("cluster %d: cell %#x names %d words at %d of %d, want %v", c, cell, n, o, len(lists), g.list(c))
		}
		total += n
		if cell&clusterOverflowBit != 0 {
			over++
		}
	}
	if total != g.Stats.Assignments || over != g.Stats.Overflowed || over == 0 {
		t.Errorf("%d list entries and %d overflowed clusters in the words; stats %+v", total, over, g.Stats)
	}

	g.assignAll(LightClusterConfig{Plain: true}, 40)
	if got := g.list(0); !slices.Equal(got, []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}) || g.Stats.Clusters != 1 {
		t.Errorf("the plain grid lists %v; stats %+v", got, g.Stats)
	}
}
