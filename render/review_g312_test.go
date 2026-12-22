//go:build !js

package render

// Reviewer tests for roadmap G3-12 (clustered punctual lights), round 1.
// They hold the implementation to the ticket's acceptance ("a deterministic
// CPU assignment oracle agrees with GPU output on small scenes; dense-scene
// overflow has a defined fallback and bounded cost") and to what docs/3d.md
// says of it, not to the implementer's tests. The shader's side is written
// here a second time, from matshader.go's WGSL (reviewCell, reviewWords).

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// reviewCell is the cluster the material shader's cluster_cell names for a
// world point, operation for operation in float32: the tile from
// view_proj · p, the slice from the distance to the eye.
func reviewCell(cfg LightClusterConfig, vp core.Mat4, eye, p core.Vec3) int {
	cx := vp[0]*p.X + vp[4]*p.Y + vp[8]*p.Z + vp[12]
	cy := vp[1]*p.X + vp[5]*p.Y + vp[9]*p.Z + vp[13]
	cw := vp[3]*p.X + vp[7]*p.Y + vp[11]*p.Z + vp[15]
	gx, gy, gz := float32(cfg.TilesX), float32(cfg.TilesY), float32(cfg.Slices)
	w := max(cw, 1e-9)
	clamp := func(x, lo, hi float32) float32 { return min(max(x, lo), hi) }
	tx := clamp(math32.Floor((cx/w*0.5+0.5)*gx), 0, gx-1)
	ty := clamp(math32.Floor((cy/w*0.5+0.5)*gy), 0, gy-1)
	depthY := gz / math32.Log(cfg.Far/cfg.Near)
	dx, dy, dz := p.X-eye.X, p.Y-eye.Y, p.Z-eye.Z
	dist := max(math32.Sqrt(dx*dx+dy*dy+dz*dz), cfg.Near)
	s := clamp(math32.Floor(math32.Log(dist/cfg.Near)*depthY), 0, gz-1)
	return (int(s)*cfg.TilesY+int(ty))*cfg.TilesX + int(tx)
}

// reviewOnScreen is whether a world point can be a pixel: in front of the
// eye and inside the view's four sides (in float64, from the matrix as it
// is).
func reviewOnScreen(vp core.Mat4, p core.Vec3) bool {
	x, y, z := float64(p.X), float64(p.Y), float64(p.Z)
	cx := float64(vp[0])*x + float64(vp[4])*y + float64(vp[8])*z + float64(vp[12])
	cy := float64(vp[1])*x + float64(vp[5])*y + float64(vp[9])*z + float64(vp[13])
	cw := float64(vp[3])*x + float64(vp[7])*y + float64(vp[11])*z + float64(vp[15])
	return cw > 0 && math.Abs(cx) <= cw && math.Abs(cy) <= cw
}

// reviewWords reads the words the GPU is sent the way the shader does: the
// head, then a cell per cluster (22 bits of offset, 9 of length, the top
// bit for a list that was cut), then the lists.
type reviewWords []uint32

func (w reviewWords) clusters() int { return int(w[0] * w[1] * w[2]) }
func (w reviewWords) cell(c int) (list []uint32, over bool) {
	cell := w[12+c]
	first := int(w[4]) + int(cell&0x3fffff)
	n := int(min(cell>>22&0x1ff, min(w[3], 256)))
	return w[12+first : 12+first+n], cell&0x80000000 != 0
}

// reviewReach is whether the light lights the point (the shader's loop:
// nearer than its range and, for a spot, inside the cone of its outer
// angle), with the point held off the volume's edge by a share of the range
// and an angle. In float64.
func reviewReach(l clusterLight, p core.Vec3, rangeMargin, angleMargin float64) bool {
	dx, dy, dz := float64(p.X)-float64(l.Pos.X), float64(p.Y)-float64(l.Pos.Y), float64(p.Z)-float64(l.Pos.Z)
	d := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if d >= float64(l.Range)*(1-rangeMargin) {
		return false
	}
	if l.Angle > 0 && d > 1e-9 {
		c := (dx*float64(l.Dir.X) + dy*float64(l.Dir.Y) + dz*float64(l.Dir.Z)) / d
		return math.Acos(min(max(c, -1), 1)) < float64(l.Angle)-angleMargin
	}
	return true
}

type reviewView struct {
	name string
	vp   core.Mat4
	eye  core.Vec3
}

// reviewViews is cameras in awkward places round the point at: rolled,
// narrow, nearly a half-space wide, off its axis, mirrored, looking
// straight down, orthographic with its eye anywhere.
func reviewViews(at core.Vec3) []reviewView {
	look := func(eye, to core.Vec3) core.Mat4 { return core.Mat4LookAt(eye.Add(at), to.Add(at), core.V3(0, 1, 0)) }
	v := func(name string, proj core.Mat4, eye, to core.Vec3) reviewView {
		return reviewView{name, proj.Mul(look(eye, to)), eye.Add(at)}
	}
	e := core.V3(0, 2, 6)
	out := []reviewView{
		v("plain", core.Mat4Perspective(1, 16.0/9, 0.1, 200), e, core.V3(0, 1, 0)),
		v("rolled 37°", core.Mat4Perspective(1, 16.0/9, 0.1, 200).Mul(core.Mat4RotateZ(0.65)), e, core.V3(0, 1, 0)),
		v("upside down, portrait", core.Mat4Perspective(1.3, 9.0/16, 0.05, 500).Mul(core.Mat4RotateZ(math32.Pi)), e, core.V3(1, 0, 0)),
		v("telephoto from afar", core.Mat4Perspective(0.04, 2, 1, 5000), core.V3(40, 30, 300), core.V3(0, 1, 0)),
		v("166° wide", core.Mat4Perspective(2.9, 1.5, 0.02, 300), e, core.V3(0, 1, 0)),
		v("off its axis", JitterProjection(core.Mat4Perspective(0.8, 1.6, 0.1, 400), 0.45, -0.3), e, core.V3(0, 1, 0)),
		v("mirrored", core.Mat4Scale(core.V3(-1, 1, 1)).Mul(core.Mat4Perspective(1, 1.2, 0.1, 200)), e, core.V3(0, 1, 0)),
		v("flipped y", core.Mat4Scale(core.V3(1, -1, 1)).Mul(core.Mat4Perspective(1, 1.2, 0.1, 200)), e, core.V3(0, 1, 0)),
		v("orthographic, rolled", core.Mat4Ortho(-12, 12, -7, 7, 0.1, 200).Mul(core.Mat4RotateZ(-0.4)), e, core.V3(0, 1, 0)),
	}
	// Straight down, and an orthographic view whose "eye" is nowhere near
	// (a caller with no camera position to give).
	down := core.Mat4LookAt(core.V3(0.3, 25, 0.2).Add(at), core.V3(0.3, 0, 0.2).Add(at), core.V3(0, 0, -1))
	out = append(out,
		reviewView{"straight down", core.Mat4Perspective(1.1, 1.3, 0.1, 100).Mul(down), core.V3(0.3, 25, 0.2).Add(at)},
		reviewView{"orthographic, eye at the origin", core.Mat4Ortho(-20, 20, -15, 15, 0.1, 100).Mul(down), core.Vec3{}},
	)
	return out
}

// reviewLights is n lights in awkward places for a view: on the eye, all
// round it (behind too), tiny and vast, spots of every width turned every
// way, about the point at.
func reviewLights(rng *rand.Rand, n int, eye, at core.Vec3) []clusterLight {
	ls := make([]clusterLight, n)
	for i := range ls {
		var l clusterLight
		switch i % 5 {
		case 0: // round the eye, the eye often inside
			l.Pos = eye.Add(core.V3(rng.Float32()*2-1, rng.Float32()*2-1, rng.Float32()*2-1).Scale(4))
			l.Range = 0.2 + rng.Float32()*8
		case 1: // tiny
			l.Pos = at.Add(core.V3(rng.Float32()*20-10, rng.Float32()*4, rng.Float32()*20-10))
			l.Range = 0.02 + rng.Float32()*0.3
		case 2: // vast
			l.Pos = at.Add(core.V3(rng.Float32()*200-100, rng.Float32()*50, rng.Float32()*200-100))
			l.Range = 30 + rng.Float32()*300
		default:
			l.Pos = at.Add(core.V3(rng.Float32()*40-20, rng.Float32()*8, rng.Float32()*40-20))
			l.Range = 0.5 + rng.Float32()*9
		}
		if i == 0 {
			l.Pos = eye // exactly on the eye
		}
		if i%2 == 1 {
			l.Dir = core.V3(rng.Float32()-0.5, rng.Float32()-0.5, rng.Float32()-0.5).Normalize()
			l.Angle = 0.02 + rng.Float32()*1.7 // through the 1.4 where the cone test stops, past a right angle
			if i%7 == 0 {
				l.Angle = 3.0
			}
		}
		ls[i] = l
	}
	return ls
}

// reviewMisses counts the points a light reaches whose cluster (as the
// shader names it) does not list the light. Points are drawn inside every
// light's volume and kept when they are on screen.
func reviewMisses(t *testing.T, cfg LightClusterConfig, v reviewView, lights []clusterLight, rng *rand.Rand, perLight int, rangeMargin, angleMargin float64) (lit, missed int, first string) {
	t.Helper()
	var g lightClusters
	g.assign(cfg, v.vp, v.eye, lights)
	if g.Stats.Overflowed != 0 || g.Stats.Dropped != 0 {
		t.Fatalf("%s: the lists overflowed (%+v): the test needs them whole", v.name, g.Stats)
	}
	w := reviewWords(g.pack(nil))
	for i, l := range lights {
		for k := 0; k < perLight; k++ {
			// In the ball of the range, denser toward its centre and its rim.
			dir := core.V3(float32(rng.NormFloat64()), float32(rng.NormFloat64()), float32(rng.NormFloat64())).Normalize()
			if l.Angle > 0 && k%2 == 0 {
				// A spot: half the points round its axis.
				dir = l.Dir.Add(dir.Scale(math32.Tan(min(l.Angle, 1.5)) * rng.Float32())).Normalize()
			}
			r := rng.Float32()
			if k%3 == 0 {
				r = 1 - r*r*0.05
			}
			p := l.Pos.Add(dir.Scale(l.Range * r))
			if !reviewOnScreen(v.vp, p) || !reviewReach(l, p, rangeMargin, angleMargin) {
				continue
			}
			lit++
			list, _ := w.cell(reviewCell(g.Cfg, v.vp, v.eye, p))
			if !slices.Contains(list, uint32(i)) {
				missed++
				if first == "" {
					first = fmt.Sprintf("light %d %+v reaches %v, whose cluster %d lists %v", i, l, p, reviewCell(g.Cfg, v.vp, v.eye, p), list)
				}
			}
		}
	}
	return lit, missed, first
}

// The assignment is conservative for cameras and lights in awkward places:
// whatever light reaches a point on screen is on the list of the cluster
// the shader puts that point in. The points are held a thousandth of the
// range and of a radian inside the light's volume, where its light is
// still next to nothing, so a miss here is a light missing from a pixel it
// lights.
func TestReviewG312ConservativeAwkward(t *testing.T) {
	grids := []LightClusterConfig{
		{MaxPerCluster: 256},
		{TilesX: 5, TilesY: 3, Slices: 7, MaxPerCluster: 256, Near: 2, Far: 30},
		{TilesX: 64, TilesY: 64, Slices: 64, MaxLights: 15},    // lists of 15 at most: 15 lights
		{TilesX: 1, TilesY: 64, Slices: 1, MaxPerCluster: 256}, // strips
		{TilesX: 33, TilesY: 1, Slices: 64, MaxPerCluster: 256, Near: 0.001, Far: 1e6},
	}
	total, totalStrict := 0, 0
	for _, v := range reviewViews(core.Vec3{}) {
		for gi, cfg := range grids {
			rng := rand.New(rand.NewSource(int64(31 + gi)))
			n := 200
			if cfg.MaxLights > 0 {
				n = cfg.MaxLights
			}
			lights := reviewLights(rng, n, v.eye, core.Vec3{})
			lit, missed, first := reviewMisses(t, cfg, v, lights, rng, 300, 1e-3, 1e-3)
			total += lit
			if missed > 0 {
				t.Errorf("%s, grid %d: %d of %d lit points are in a cluster without their light; first: %s", v.name, gi, missed, lit, first)
			}
			// With no margin at all: how often rounding alone drops a light at
			// the very edge of its volume (where it gives no light).
			_, strict, _ := reviewMisses(t, cfg, v, lights, rng, 300, 0, 0)
			totalStrict += strict
		}
	}
	if total < 200000 {
		t.Errorf("only %d lit points on screen: the test does not test", total)
	}
	t.Logf("%d lit points on screen over %d views and %d grids, none missed; with no margin %d missed", total, len(reviewViews(core.Vec3{})), len(grids), totalStrict)
}

// The same far from the world's origin, where float32 leaves millimetres
// (10 km) or centimetres (100 km) of a position: how much of a light's
// range a point must be inside for its cluster to hold the light.
func TestReviewG312ConservativeFarFromOrigin(t *testing.T) {
	for _, tc := range []struct {
		off    float32
		margin float64 // of the range
	}{
		{1e3, 1e-3},
		{1e4, 5e-3},
		{1e5, 5e-2},
	} {
		at := core.V3(tc.off, 0, -tc.off)
		lit, missed, worst := 0, 0, ""
		for _, v := range reviewViews(at)[:10] { // not the one whose eye is the origin
			rng := rand.New(rand.NewSource(5))
			lights := reviewLights(rng, 200, v.eye, at)
			l, m, first := reviewMisses(t, LightClusterConfig{MaxPerCluster: 256}, v, lights, rng, 300, tc.margin, tc.margin)
			lit, missed = lit+l, missed+m
			if worst == "" && first != "" {
				worst = v.name + ": " + first
			}
		}
		t.Logf("%g units from the origin, points %g of the range inside: %d of %d lit points missed", tc.off, tc.margin, missed, lit)
		if missed > 0 {
			t.Errorf("%g units from the origin: %d of %d points at least %g of the range inside a light are in a cluster without it; first: %s", tc.off, missed, lit, tc.margin, worst)
		}
	}
}

// LightStats tells the truth about the lists, and overflow is by order: a
// cluster's list is the first MaxPerCluster of the lights that reach it,
// ascending; Used, Assignments, MaxInCluster, Overflowed, OverflowDropped
// and Culled are what the lists and the uncut lists say.
func TestReviewG312StatsAndOverflowOrder(t *testing.T) {
	for _, v := range reviewViews(core.Vec3{})[:6] {
		rng := rand.New(rand.NewSource(77))
		lights := reviewLights(rng, 180, v.eye, core.Vec3{})
		var full, cut lightClusters
		full.assign(LightClusterConfig{MaxPerCluster: 256}, v.vp, v.eye, lights)
		if full.Stats.Overflowed != 0 {
			t.Fatalf("%s: the reference lists overflowed", v.name)
		}
		fw := reviewWords(full.pack(nil))
		for _, k := range []int{1, 3, 8} {
			cut.assign(LightClusterConfig{MaxPerCluster: k}, v.vp, v.eye, lights)
			cw := reviewWords(cut.pack(nil))
			var want LightStats
			want.Submitted, want.Clusters = len(lights), cw.clusters()
			seen := make([]bool, len(lights))
			for c := 0; c < cw.clusters(); c++ {
				all, _ := fw.cell(c)
				got, over := cw.cell(c)
				if !slices.IsSorted(all) {
					t.Fatalf("%s: cluster %d's list %v is not in the caller's order", v.name, c, all)
				}
				n := min(len(all), k)
				if !slices.Equal(got, all[:n]) || over != (len(all) > k) {
					t.Fatalf("%s, lists of %d: cluster %d holds %v (cut: %v); the lights that reach it are %v", v.name, k, c, got, over, all)
				}
				for _, i := range all {
					seen[i] = true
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
			for _, s := range seen {
				if !s {
					want.Culled++
				}
			}
			if cut.Stats != want {
				t.Errorf("%s, lists of %d: stats %+v, the lists say %+v", v.name, k, cut.Stats, want)
			}
			if want.Overflowed == 0 && k == 1 {
				t.Errorf("%s: no cluster overflowed with lists of 1: the test does not test", v.name)
			}
		}
	}
}

// Each capacity at its limit and past it, in the words the GPU reads: the
// finest grid with every list full, a list of 256 (the 9 bits of a cell's
// length), 4096 lights a frame, and what a config past the limits becomes.
func TestReviewG312LimitsInTheWords(t *testing.T) {
	v := reviewViews(core.Vec3{})[0]
	everywhere := func(n int) []clusterLight {
		ls := make([]clusterLight, n)
		for i := range ls {
			ls[i] = clusterLight{Pos: v.eye, Range: 1e5}
		}
		return ls
	}
	// The finest grid: 64·64·64 clusters, lists of 15 (16 MB of words).
	var g lightClusters
	g.assign(LightClusterConfig{TilesX: 99, TilesY: 64, Slices: 64, MaxLights: 4096, MaxPerCluster: 4096}, v.vp, v.eye, everywhere(40))
	cfg := g.Cfg
	if cfg.TilesX != 64 || cfg.Clusters() != 64*64*64 || cfg.MaxPerCluster != 15 {
		t.Fatalf("the finest grid is %+v", cfg)
	}
	w := reviewWords(g.pack(nil))
	if 4*len(w) > cfg.bufferSize() || cfg.bufferSize() > 17<<20 {
		t.Errorf("%d bytes of words for a buffer of %d", 4*len(w), cfg.bufferSize())
	}
	want := []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}
	for _, c := range []int{0, 1, cfg.Clusters() / 2, cfg.Clusters() - 2, cfg.Clusters() - 1} {
		if list, over := w.cell(c); !slices.Equal(list, want) || !over {
			t.Errorf("finest grid, cluster %d: list %v (cut: %v), want the first 15 of 40, cut", c, list, over)
		}
	}
	if s := g.Stats; s.Used != cfg.Clusters() || s.Overflowed != cfg.Clusters() || s.Assignments != 15*cfg.Clusters() || s.OverflowDropped != 25*cfg.Clusters() {
		t.Errorf("finest grid: stats %+v", s)
	}

	// A list of 256, and one light too many for it.
	for _, n := range []int{255, 256, 257} {
		g.assign(LightClusterConfig{TilesX: 2, TilesY: 2, Slices: 2, MaxLights: 4096, MaxPerCluster: 256}, v.vp, v.eye, everywhere(n))
		w = reviewWords(g.pack(nil))
		list, over := w.cell(7)
		if len(list) != min(n, 256) || list[len(list)-1] != uint32(min(n, 256)-1) || over != (n > 256) {
			t.Errorf("%d lights in lists of 256: the last cluster's list has %d, ends in %d, cut: %v", n, len(list), list[len(list)-1], over)
		}
		if g.Stats.MaxInCluster != min(n, 256) || g.Stats.OverflowDropped != 8*max(n-256, 0) {
			t.Errorf("%d lights in lists of 256: stats %+v", n, g.Stats)
		}
	}

	// 4096 lights a frame and no more; the last kept one is listed.
	many := make([]clusterLight, 5000)
	for i := range many {
		many[i] = clusterLight{Pos: core.V3(float32(i%70)-35, 0.5, float32(i/70)-60), Range: 0.4}
	}
	many[4095] = clusterLight{Pos: core.V3(0, 1, 0), Range: 2}
	many[4096] = clusterLight{Pos: core.V3(0, 1, 0), Range: 2}
	g.assign(LightClusterConfig{MaxLights: 1 << 30, MaxPerCluster: 64}, v.vp, v.eye, many)
	w = reviewWords(g.pack(nil))
	list, _ := w.cell(reviewCell(g.Cfg, v.vp, v.eye, core.V3(0, 1, 0)))
	if g.Cfg.MaxLights != 4096 || g.Stats.Dropped != 5000-4096 || !slices.Contains(list, 4095) || slices.Contains(list, 4096) {
		t.Errorf("5000 lights: MaxLights %d, stats %+v, the cluster at light 4095 lists %v", g.Cfg.MaxLights, g.Stats, list)
	}

	// What a config becomes is what it stays: normalizing twice changes
	// nothing, and nothing a config can hold makes a grid that cannot be
	// filled (no panic, lists inside the buffer).
	for _, c := range []LightClusterConfig{
		{TilesX: -3, TilesY: -1, Slices: -9, MaxLights: -1, MaxPerCluster: -1, Near: -1, Far: -1},
		{Near: 50, Far: 10},
		{Near: 5, Far: 5},
		{TilesX: 64, TilesY: 64, Slices: 64, MaxLights: 1, MaxPerCluster: 1},
		{MaxLights: 3, MaxPerCluster: 200},
		{Plain: true, Heat: true, MaxLights: 3},
		{Near: 1e-30, Far: 1e30},
	} {
		n := c.normalized()
		if n.normalized() != n {
			t.Errorf("%+v normalizes to %+v and then to %+v", c, n, n.normalized())
		}
		if n.TilesX < 1 || n.TilesY < 1 || n.Slices < 1 || n.MaxLights < 1 || n.MaxPerCluster < 1 || n.MaxPerCluster > n.MaxLights {
			t.Errorf("%+v normalizes to %+v", c, n)
		}
		if !(n.Near > 0) || !(n.Far > n.Near) {
			t.Errorf("%+v normalizes to slices from %g to %g: not a span of distances", c, n.Near, n.Far)
		}
		g.assign(c, v.vp, v.eye, everywhere(20))
		if w := g.pack(nil); 4*len(w) > g.Cfg.bufferSize() {
			t.Errorf("%+v: %d bytes of words for a buffer of %d", c, 4*len(w), g.Cfg.bufferSize())
		}
	}
}

// A Near or Far that is no distance (infinite, not a number) takes the
// default like a zero or a negative one does: the slices must span
// distances, or the shader's log names no slice.
func TestReviewG312NonFiniteSlices(t *testing.T) {
	inf, nan := float32(math.Inf(1)), float32(math.NaN())
	for _, c := range []LightClusterConfig{{Near: inf}, {Far: inf}, {Near: nan}, {Far: nan}, {Near: nan, Far: nan}} {
		n := c.normalized()
		if !(n.Near > 0) || !(n.Far > n.Near) || math.IsInf(float64(n.Far), 0) {
			t.Errorf("Near %g, Far %g normalizes to slices from %g to %g: not a span of distances", c.Near, c.Far, n.Near, n.Far)
		}
	}
}

// The assignment does not depend on what was assigned before (another
// grid, an overflow, the plain grid), and a frame allocates nothing once
// its slices have grown: with lists that fit, lists that overflow, lights
// past MaxLights, and the grid changing every frame.
func TestReviewG312DeterministicAndNoAllocs(t *testing.T) {
	v := reviewViews(core.Vec3{})[1]
	rng := rand.New(rand.NewSource(4))
	lights := reviewLights(rng, 600, v.eye, core.Vec3{})
	cfgs := []LightClusterConfig{
		{},
		{MaxPerCluster: 2},
		{TilesX: 40, TilesY: 30, Slices: 50, MaxLights: 500},
		{MaxLights: 7},
		{TilesX: 1, TilesY: 1, Slices: 1},
	}
	fresh := make([][]uint32, len(cfgs))
	stats := make([]LightStats, len(cfgs))
	for i, c := range cfgs {
		var g lightClusters
		g.assign(c, v.vp, v.eye, lights)
		fresh[i], stats[i] = g.pack(nil), g.Stats
	}
	var g lightClusters
	var words []uint32
	for round := 0; round < 3; round++ {
		for _, i := range rng.Perm(len(cfgs)) {
			g.assignAll(LightClusterConfig{Plain: true}, 16) // the plain grid's leftovers
			words = g.pack(words)
			g.assign(cfgs[i], v.vp, v.eye, lights)
			words = g.pack(words)
			if !slices.Equal(words, fresh[i]) || g.Stats != stats[i] {
				t.Fatalf("grid %d after other grids: the words or the stats (%+v) are not a fresh assignment's (%+v)", i, g.Stats, stats[i])
			}
		}
	}
	allocs := testing.AllocsPerRun(20, func() {
		for _, c := range cfgs {
			g.assign(c, v.vp, v.eye, lights)
			words = g.pack(words)
		}
	})
	if allocs != 0 {
		t.Errorf("%v allocations a round of %d assignments, want none", allocs, len(cfgs))
	}
}

// What the densest frame costs on the CPU: every light reaching every
// cluster, so every list overflows. The ticket asks that overflow's cost be
// bounded; the bound the code gives is MaxLights · clusters cluster visits a
// frame, whatever MaxPerCluster is. This measures it (the least of several
// samples) for the default grid, holds that to half a 60 Hz frame, and
// holds the largest grid a config can ask for to one second a frame.
func TestReviewG312DenseCostOnCPU(t *testing.T) {
	v := reviewViews(core.Vec3{})[0]
	dense := func(n int) []clusterLight {
		ls := make([]clusterLight, n)
		for i := range ls {
			ls[i] = clusterLight{Pos: v.eye, Range: 1e5}
		}
		return ls
	}
	// least is the time of one assignment: the least of samples, each the
	// mean of reps (the clock here ticks in half milliseconds).
	least := func(cfg LightClusterConfig, lights []clusterLight, samples, reps int) (time.Duration, LightStats) {
		var g lightClusters
		var words []uint32
		best := time.Duration(math.MaxInt64)
		for i := 0; i < samples; i++ {
			t0 := time.Now()
			for k := 0; k < reps; k++ {
				g.assign(cfg, v.vp, v.eye, lights)
				words = g.pack(words)
			}
			best = min(best, time.Since(t0)/time.Duration(reps))
		}
		return best, g.Stats
	}
	full, _ := least(LightClusterConfig{}, dense(32), 5, 40)
	def, st := least(LightClusterConfig{}, dense(256), 5, 20)
	t.Logf("default grid, 32 lights everywhere (every list just full): %v a frame", full)
	t.Logf("default grid, 256 lights everywhere (224 of them shaded nowhere): %v a frame; %+v", def, st)
	if st.Overflowed != st.Clusters || st.Assignments != 32*st.Clusters {
		t.Errorf("the default grid's dense frame did not overflow everywhere: %+v", st)
	}
	if def > 8*time.Millisecond {
		t.Errorf("the default grid's densest frame takes %v on the CPU: half a 60 Hz frame", def)
	}
	// A dense scene of the ordinary kind: 256 lamps of 30 m over a 40 m
	// floor, seen from among them.
	rng := rand.New(rand.NewSource(8))
	lamps := make([]clusterLight, 256)
	for i := range lamps {
		lamps[i] = clusterLight{Pos: core.V3(rng.Float32()*40-20, 1+rng.Float32()*4, rng.Float32()*40-20), Range: 30}
	}
	hall, st := least(LightClusterConfig{}, lamps, 5, 20)
	t.Logf("default grid, 256 lamps of 30 m over a 40 m floor: %v a frame; %+v", hall, st)
	many, st := least(LightClusterConfig{MaxLights: 4096}, dense(4096), 3, 2)
	t.Logf("default grid, MaxLights 4096, 4096 lights everywhere: %v a frame; %+v", many, st)
	mid, st := least(LightClusterConfig{TilesX: 32, TilesY: 18, Slices: 32, MaxLights: 1024}, dense(1024), 2, 1)
	t.Logf("32·18·32 grid, MaxLights 1024, 1024 lights everywhere: %v a frame, %d bytes of words to upload; %+v", mid, 4*(12+st.Clusters+st.Assignments), st)
	if testing.Short() {
		t.Skip("the largest grid's dense frame is not measured in short mode")
	}
	big := LightClusterConfig{TilesX: 64, TilesY: 64, Slices: 64, MaxLights: 4096, MaxPerCluster: 256}
	worst, st := least(big, dense(4096), 1, 1)
	t.Logf("largest grid (64·64·64, 4096 lights, lists of %d), every light everywhere: %v a frame, %d bytes of words to upload; %+v", big.normalized().MaxPerCluster, worst, 4*(12+st.Clusters+st.Assignments), st)
	if worst > time.Second {
		t.Errorf("a config inside the documented limits (%+v) makes a dense frame's assignment take %v: the cost of overflow is not bounded to anything a frame can pay", big.normalized(), worst)
	}
}

// ---- on a real device ----

// reviewGPU is a renderer on the headless device, drawn to a target made
// for each frame (so the same renderer draws targets of every shape).
type reviewGPU struct {
	t   *testing.T
	dev *gpu.Device
	q   *gpu.Queue
	r3  *Renderer3D
}

// newReviewGPU makes a renderer whose material shader is src ("" for the
// renderer's own), lit by next to nothing but its lamps.
func newReviewGPU(t *testing.T, src string) *reviewGPU {
	t.Helper()
	dev, q := headlessDevice(t)
	keep := shaderMaterial
	if src != "" {
		shaderMaterial = src
	}
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	shaderMaterial = keep
	if err != nil {
		t.Fatal(err)
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Sun = RGBA{R: 1e-4, G: 1e-4, B: 1e-4, A: 1}
	fs.Ambient = RGBA{R: 0.01, G: 0.01, B: 0.01, A: 1}
	r3.SetFrameSettings(fs)
	g := &reviewGPU{t: t, dev: dev, q: q, r3: r3}
	t.Cleanup(func() { g.r3.Release() })
	return g
}

// reviewFrame is one frame to draw.
type reviewFrame struct {
	w, h   int
	cfg    LightClusterConfig
	points []PointLight
	spots  []SpotLight
	vp     core.Mat4
	eye    core.Vec3
	at     core.Vec3         // where the scene stands
	bare   bool              // the floor alone
	after  func(*Renderer3D) // after Begin and the draws, before Render
	motion bool              // write motion vectors too (the material shader's other module)
}

// shot draws the frame: a 40 m floor with its top at y = 0, and unless
// bare three blocks on it and a slab hanging 4 m up, all about f.at.
func (g *reviewGPU) shot(f reviewFrame) ([]byte, LightStats) {
	g.t.Helper()
	r3 := g.r3
	target := g.dev.CreateRenderTexture(f.w, f.h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := g.dev.CreateDepthTexture(f.w, f.h)
	dview := depth.CreateView()
	defer func() {
		dview.Release()
		depth.Release()
		view.Release()
		target.Release()
	}()
	r3.SetRenderSize(f.w, f.h)
	r3.SetLightClusters(f.cfg)
	r3.SetPointLights(f.points)
	r3.SetSpotLights(f.spots)
	r3.Begin(f.vp, core.V3(0, -1, 0), f.eye)
	st := r3.LightStats()
	grey := &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1}
	gloss := &Material{Color: RGBA{R: 0.7, G: 0.5, B: 0.3, A: 1}, Roughness: 0.35, Metallic: 0.6}
	box := func(at, size core.Vec3, m *Material) {
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(at.Add(f.at)).Mul(core.Mat4Scale(size)), m)
	}
	box(core.V3(0, -0.5, 0), core.V3(40, 1, 40), grey)
	if !f.bare {
		box(core.V3(-5, 1, -3), core.V3(2, 2, 2), grey)
		box(core.V3(4, 1.5, -6), core.V3(2, 3, 2), gloss)
		box(core.V3(7, 0.5, 3), core.V3(3, 1, 1), gloss)
		box(core.V3(0, 4, 0), core.V3(4, 0.2, 4), grey)
	}
	if f.motion {
		mt := g.dev.CreateTexture2D(f.w, f.h, velFormat, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
		mv := mt.CreateView()
		defer mt.Release()
		defer mv.Release()
		r3.setVelocity(mv, nil)
	}
	if f.after != nil {
		f.after(r3)
	}
	enc := g.dev.CreateCommandEncoder()
	if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
		g.t.Fatal(err)
	}
	g.q.Submit(enc.Finish())
	pix, err := g.dev.ReadTexture(g.q, target, f.w, f.h)
	if err != nil {
		g.t.Fatal(err)
	}
	return pix, st
}

// reviewDiff compares two pictures: the largest difference of a channel,
// how many pixels differ by more than tol, and the first one's mean.
func reviewDiff(a, b []byte, tol int) (worst, over int, mean float64) {
	sum := 0
	for i := 0; i+3 < len(a); i += 4 {
		d := 0
		for c := 0; c < 3; c++ {
			x := int(a[i+c]) - int(b[i+c])
			d = max(d, max(x, -x))
			sum += int(a[i+c])
		}
		worst = max(worst, d)
		if d > tol {
			over++
		}
	}
	return worst, over, float64(sum) / float64(len(a)/4*3)
}

// reviewPixel is where a world point is drawn, in pixels.
func reviewPixel(vp core.Mat4, p core.Vec3, w, h int) (int, int) {
	c := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
	return int((c.X/c.W*0.5 + 0.5) * float32(w)), int((0.5 - c.Y/c.W*0.5) * float32(h))
}

// reviewHeat is the heat view's colour as docs/3d.md gives it: black for
// no light, then from blue through green and yellow to red at limit.
func reviewHeat(n, limit int) [3]float64 {
	if n == 0 {
		return [3]float64{}
	}
	c := func(x float64) float64 { return min(max(x, 0), 1) }
	x := 3 * float64(n) / float64(limit)
	return [3]float64{c(x - 1), c(x) * c(3-x), c(1 - x)}
}

type reviewShotView struct {
	name string
	w, h int
	vp   core.Mat4
	eye  core.Vec3
}

// reviewShotViews is cameras on the stage (about at), through projections
// and target shapes of every kind.
func reviewShotViews(at core.Vec3) []reviewShotView {
	persp := func(name string, w, h int, fov, near, far, roll float32, eye, to core.Vec3) reviewShotView {
		eye, to = eye.Add(at), to.Add(at)
		vp := core.Mat4Perspective(fov, float32(w)/float32(h), near, far).Mul(core.Mat4RotateZ(roll)).Mul(core.Mat4LookAt(eye, to, core.V3(0, 1, 0)))
		return reviewShotView{name, w, h, vp, eye}
	}
	out := []reviewShotView{
		persp("overview", 320, 200, 0.9, 0.2, 200, 0, core.V3(0, 9, 16), core.V3(0, 0, 0)),
		persp("rolled, portrait", 200, 320, 1.0, 0.1, 300, 0.65, core.V3(3, 6, 10), core.V3(0, 0, 0)),
		persp("inside the lights, on the lamp", 256, 256, 1.2, 0.05, 100, -0.2, core.V3(-6, 2, 2), core.V3(-5, 1, -3)),
		persp("150° wide strip", 400, 100, 2.6, 0.05, 200, 0, core.V3(0, 1.5, 4), core.V3(0, 0.5, 0)),
		persp("telephoto from 150 m", 320, 200, 0.12, 5, 1000, 0, core.V3(60, 50, 130), core.V3(0, 0, 0)),
		persp("low along the floor", 320, 200, 0.9, 0.05, 200, 0, core.V3(-18, 0.3, 0), core.V3(0, 0.25, 0)),
		persp("a strip 8 pixels high", 300, 8, 0.2, 0.2, 200, 0, core.V3(0, 9, 16), core.V3(0, 0, 0)),
	}
	off := out[0]
	off.name, off.vp = "off its axis", JitterProjection(off.vp, 0.5, -0.35)
	out = append(out, off)
	downEye := core.V3(0.3, 30, 0.2).Add(at)
	down := core.Mat4LookAt(downEye, core.V3(0.3, 0, 0.2).Add(at), core.V3(0, 0, -1))
	out = append(out,
		reviewShotView{"straight down", 256, 256, core.Mat4Perspective(1.1, 1, 0.1, 100).Mul(down), downEye},
		reviewShotView{"orthographic, rolled", 256, 256, core.Mat4Ortho(-16, 16, -16, 16, 0.5, 100).Mul(core.Mat4RotateZ(0.5)).Mul(down), downEye},
		reviewShotView{"orthographic, eye 5 km off", 320, 200, core.Mat4Ortho(-16, 16, -10, 10, 0.5, 100).Mul(down), at.Add(core.V3(3000, 0, 4000))},
	)
	return out
}

// reviewStageLights is fourteen lights in awkward places on the stage: on
// the camera of the "inside" view, behind the overview's, tiny, vast, with
// the defaults of a zero Range and Energy; spots a sliver wide, either side
// of the width where the cone test stops, past a right angle, with a
// direction that is not a unit and none at all, shining up, and two that
// cast shadows.
func reviewStageLights(at core.Vec3) ([]PointLight, []SpotLight) {
	p := func(x, y, z float32) core.Vec3 { return core.V3(x, y, z).Add(at) }
	points := []PointLight{
		{Pos: p(-6, 2, 2), Color: RGBA{R: 1, G: 0.5, B: 0.3, A: 1}, Energy: 14, Range: 7},
		{Pos: p(0, 9, 22), Color: RGBA{R: 0.3, G: 0.6, B: 1, A: 1}, Energy: 60, Range: 24},
		{Pos: p(2, 0.1, 6), Color: lampWhite(1), Energy: 3, Range: 0.3},
		{Pos: p(0, 40, 0), Color: RGBA{R: 0.2, G: 0.3, B: 0.2, A: 1}, Energy: 600, Range: 500},
		{Pos: p(9, 2, -8), Color: lampWhite(1), Energy: 3, Range: 8, Decay: 2},
		{Pos: p(-10, 1, 8), Color: RGBA{R: 1, G: 1, B: 0.4, A: 1}},
	}
	spots := []SpotLight{
		{Pos: p(0, 10, 0), Dir: core.V3(0, -1, 0), Color: lampWhite(1), Energy: 90, Range: 30, Angle: 0.9, Shadow: true},
		{Pos: p(8, 12, 6), Dir: core.V3(-0.1, -1, -0.1), Color: RGBA{R: 0.5, G: 0.8, B: 1, A: 1}, Energy: 900, Range: 20, Angle: 0.05},
		{Pos: p(-8, 3, -4), Dir: core.V3(0.4, -1, 0.2), Color: RGBA{R: 1, G: 0.8, B: 0.5, A: 1}, Energy: 20, Range: 12, Angle: 1.39},
		{Pos: p(12, 3, -2), Dir: core.V3(-1, -0.5, 0), Color: RGBA{R: 1, G: 0.4, B: 0.4, A: 1}, Energy: 20, Range: 9, Angle: 1.41},
		{Pos: p(-2, 2, 9), Dir: core.V3(0, -0.3, -1), Color: lampWhite(1), Energy: 10, Range: 10, Angle: 3.0},
		{Pos: p(5, 6, 5), Dir: core.V3(0, -7, 0), Color: RGBA{R: 0.6, G: 1, B: 0.6, A: 1}, Energy: 40, Range: 9, Angle: 0.5, AngleAttenuation: 0.01},
		{Pos: p(-12, 5, -10), Color: lampWhite(1), Energy: 30, Range: 8},
		{Pos: p(1, 0.3, 1), Dir: core.V3(-0.2, 1, -0.2), Color: RGBA{R: 1, G: 0.2, B: 1, A: 1}, Energy: 30, Range: 6, Angle: 0.6, Shadow: true},
	}
	return points, spots
}

// The cluster a pixel computes on the GPU is the cluster the CPU names for
// the world point the pixel shows, pixel by pixel, across projections,
// target shapes and grids. The frame's cluster buffer is written over, after
// Begin, with lists whose length says which cluster they are (its number
// modulo 251, plus one), and the heat view draws that length: each floor
// pixel's colour then names the cluster the shader read, and reviewCell
// says which it should be.
func TestReviewG312GPUClusterIdentity(t *testing.T) {
	g := newReviewGPU(t, "")
	errs := gpu.ErrorCount()
	const mod = 251
	grids := []LightClusterConfig{
		{},
		{TilesX: 64, TilesY: 64, Slices: 64},
		{TilesX: 7, TilesY: 5, Slices: 3, Near: 2, Far: 30},
		{TilesX: 1, TilesY: 1, Slices: 64, Near: 0.5, Far: 40},
		{TilesX: 31, TilesY: 2, Slices: 1},
	}
	lamp := []PointLight{{Pos: core.V3(0, 1, 0), Color: lampWhite(1), Energy: 1, Range: 1}}
	for _, v := range reviewShotViews(core.Vec3{}) {
		if v.h < 16 {
			continue
		}
		for gi, grid := range grids {
			grid.Heat = true
			var cfg LightClusterConfig
			pix, _ := g.shot(reviewFrame{w: v.w, h: v.h, cfg: grid, points: lamp, vp: v.vp, eye: v.eye, bare: true, after: func(r3 *Renderer3D) {
				cfg = r3.LightClusters()
				nc := cfg.Clusters()
				words := make([]uint32, 12+nc+256)
				copy(words, r3.clusterWords[:12]) // the frame's own head
				words[3] = 256                    // the heat view's scale
				for c := 0; c < nc; c++ {
					words[12+c] = uint32(c%mod+1) << 22
				}
				if 4*len(words) > r3.clusterBuf.Size() {
					t.Fatalf("grid %d: the test's %d bytes do not fit the buffer of %d", gi, 4*len(words), r3.clusterBuf.Size())
				}
				g.q.WriteBuffer(r3.clusterBuf, 0, unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), 4*len(words)))
			}})
			inv, ok := v.vp.Inverse()
			if !ok {
				t.Fatalf("%s: the camera does not invert", v.name)
			}
			ground := func(px, py float32) (core.Vec3, bool) {
				nx, ny := px/float32(v.w)*2-1, 1-py/float32(v.h)*2
				a, b := inv.MulVec4(core.V4(nx, ny, 0, 1)), inv.MulVec4(core.V4(nx, ny, 1, 1))
				p0, p1 := core.V3(a.X/a.W, a.Y/a.W, a.Z/a.W), core.V3(b.X/b.W, b.Y/b.W, b.Z/b.W)
				if p0.Y <= 0 || p1.Y >= 0 {
					return core.Vec3{}, false
				}
				p := p0.Add(p1.Sub(p0).Scale(p0.Y / (p0.Y - p1.Y)))
				return p, p.X > -19.5 && p.X < 19.5 && p.Z > -19.5 && p.Z < 19.5
			}
			checked, skipped, bad := 0, 0, 0
			seen := map[int]bool{}
			for y := 1; y < v.h-1; y += 2 {
				for x := 1; x < v.w-1; x += 2 {
					p, ok := ground(float32(x)+0.5, float32(y)+0.5)
					if !ok {
						continue
					}
					c := reviewCell(cfg, v.vp, v.eye, p)
					same := true // a pixel a cluster boundary crosses may fall either side
					for _, d := range [][2]float32{{0.03, 0.03}, {0.97, 0.03}, {0.03, 0.97}, {0.97, 0.97}} {
						q, ok := ground(float32(x)+d[0], float32(y)+d[1])
						same = same && ok && reviewCell(cfg, v.vp, v.eye, q) == c
					}
					if !same {
						skipped++
						continue
					}
					checked++
					seen[c] = true
					want := reviewHeat(c%mod+1, 256)
					i := (y*v.w + x) * 4
					for k := 0; k < 3; k++ {
						if d := int(pix[i+k]) - int(want[k]*255+0.5); d < -1 || d > 1 {
							bad++
							if bad <= 3 {
								t.Errorf("%s, grid %d: pixel %d,%d shows %v, cluster %d of %d: the shader read a cluster whose colour is %v, the oracle's is %v",
									v.name, gi, x, y, p, c, cfg.Clusters(), pix[i:i+3], want)
							}
							break
						}
					}
				}
			}
			if bad > 0 {
				t.Errorf("%s, grid %d (%dx%dx%d): %d of %d pixels read another cluster than the oracle's", v.name, gi, cfg.TilesX, cfg.TilesY, cfg.Slices, bad, checked)
			}
			if checked < 500 || (len(seen) < 3 && cfg.TilesX*cfg.TilesY > 1) {
				t.Errorf("%s, grid %d: %d pixels checked in %d clusters (%d on a boundary skipped): the test does not test", v.name, gi, checked, len(seen), skipped)
			}
			t.Logf("%-32s %dx%d, grid %2dx%2dx%2d: %5d pixels in %4d clusters agree, %d disagree, %d on a boundary skipped", v.name, v.w, v.h, cfg.TilesX, cfg.TilesY, cfg.Slices, checked-bad, len(seen), bad, skipped)
		}
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// On small scenes the clustered picture is the picture of a loop over all
// the lights, for lights and cameras in awkward places, through every
// projection and target shape, on coarse and fine grids and with every
// pixel nearer than Near or beyond Far. One renderer draws them all in
// turn (targets of other sizes, other grids, the buffer growing), the loop
// as it was before the clusters (plainLoopShader) on a second one; the
// same frame with motion vectors on (the shader's second module) is held
// to it too.
func TestReviewG312GPUMatchesLoopAwkward(t *testing.T) {
	g := newReviewGPU(t, "")
	ref := newReviewGPU(t, plainLoopShader(t))
	errs := gpu.ErrorCount()
	points, spots := reviewStageLights(core.Vec3{})
	grids := []LightClusterConfig{
		{},
		{TilesX: 64, TilesY: 64, Slices: 64},
		{TilesX: 3, TilesY: 2, Slices: 4},
		{Near: 500, Far: 1000},  // every pixel nearer than Near
		{Near: 0.01, Far: 0.02}, // every pixel beyond Far
		{TilesX: 1, TilesY: 1, Slices: 1, Plain: true},
	}
	for _, v := range reviewShotViews(core.Vec3{}) {
		f := reviewFrame{w: v.w, h: v.h, points: points, spots: spots, vp: v.vp, eye: v.eye}
		want, _ := ref.shot(f)
		line := fmt.Sprintf("%-32s %dx%d:", v.name, v.w, v.h)
		for gi, grid := range grids {
			f.cfg = grid
			f.motion = gi == 0 && v.w == 320
			got, st := g.shot(f)
			f.motion = false
			worst, over, mean := reviewDiff(want, got, 1)
			line += fmt.Sprintf(" %d/%d", worst, over)
			if mean < 2 {
				t.Errorf("%s: the picture is dark (mean %.1f): the test does not test", v.name, mean)
			}
			if worst > 2 || over > 0 {
				t.Errorf("%s, grid %d: the clustered picture is not the loop's: worst channel difference %d, %d pixels past 1; %+v", v.name, gi, worst, over, st)
			}
			if st.Submitted != 14 || st.Dropped != 0 || st.Overflowed != 0 {
				t.Errorf("%s, grid %d: stats %+v", v.name, gi, st)
			}
		}
		t.Log(line + "  (worst difference / pixels past 1, grid by grid)")
	}
	if g.r3.matPL[matVelBit] == nil {
		t.Error("no frame was drawn through the pipeline that writes motion vectors: the test does not test it")
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// The temporal anti-aliasing's jitter (Renderer3D.Jitter, after Begin)
// moves the frame's projection by up to half a pixel after the lights were
// assigned with the one given to Begin. On a small target, where half a
// pixel is a lot of floor, the clustered picture must still be the loop's
// under the same jitter.
func TestReviewG312GPUJitter(t *testing.T) {
	g := newReviewGPU(t, "")
	ref := newReviewGPU(t, plainLoopShader(t))
	points, spots := reviewStageLights(core.Vec3{})
	const w, h = 96, 60
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	worstAll := 0
	for _, j := range [][2]float32{{0.98, 0.98}, {-0.98, 0.98}, {0.98, -0.98}, {-0.98, -0.98}} {
		f := reviewFrame{w: w, h: h, points: points, spots: spots, vp: vp, eye: eye,
			after: func(r3 *Renderer3D) { r3.Jitter(j[0]/w, j[1]/h) }}
		want, _ := ref.shot(f)
		for _, grid := range []LightClusterConfig{{}, {TilesX: 64, TilesY: 64, Slices: 64}, {TilesX: 48, TilesY: 30, Slices: 8}} {
			f.cfg = grid
			got, _ := g.shot(f)
			worst, over, _ := reviewDiff(want, got, 2)
			worstAll = max(worstAll, worst)
			if worst > 4 {
				t.Errorf("jitter %v of half a pixel, grid %dx%d: worst channel difference %d from the loop's picture, %d pixels past 2", j, g.r3.LightClusters().TilesX, g.r3.LightClusters().TilesY, worst, over)
			}
		}
	}
	t.Logf("under half a pixel of jitter at %dx%d: worst channel difference %d", w, h, worstAll)
}

// Far from the world's origin (10 km and 100 km out) the clustered picture
// is still the loop's.
func TestReviewG312GPUFarFromOrigin(t *testing.T) {
	g := newReviewGPU(t, "")
	ref := newReviewGPU(t, plainLoopShader(t))
	for _, off := range []float32{1e4, 1e5} {
		at := core.V3(off, 0, -off)
		points, spots := reviewStageLights(at)
		for _, v := range reviewShotViews(at)[:3] {
			f := reviewFrame{w: v.w, h: v.h, points: points, spots: spots, vp: v.vp, eye: v.eye, at: at}
			want, _ := ref.shot(f)
			for _, grid := range []LightClusterConfig{{}, {TilesX: 64, TilesY: 64, Slices: 64}} {
				f.cfg = grid
				got, _ := g.shot(f)
				worst, over, mean := reviewDiff(want, got, 2)
				t.Logf("%g from the origin, %s, grid %d: worst channel difference %d, %d pixels past 2, mean %.1f", off, v.name, g.r3.LightClusters().TilesX, worst, over, mean)
				if worst > 6 || over > v.w*v.h/2000 {
					t.Errorf("%g from the origin, %s: the clustered picture is not the loop's: worst %d, %d pixels past 2", off, v.name, worst, over)
				}
			}
		}
	}
}

// The capacities at their limits, on the GPU: of 5000 lights a frame keeps
// 4096, and the last kept one (number 4095) lights its ground while the
// first dropped one does not; a list of 256 shades its 256th light, and
// the 257th is cut and counted.
func TestReviewG312GPULimits(t *testing.T) {
	g := newReviewGPU(t, "")
	errs := gpu.ErrorCount()
	const w, h = 320, 200
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	lum := func(pix []byte, p core.Vec3) float64 {
		x, y := reviewPixel(vp, p, w, h)
		return lumAt(pix, w, x, y)
	}

	// 5000 lights: small lamps over the back of the floor, then two real ones.
	many := make([]PointLight, 5000)
	for i := range many {
		many[i] = PointLight{Pos: core.V3(float32(i%100)*0.38-19, 0.3, -19+float32(i/100)*0.2), Color: lampWhite(1), Energy: 0.05, Range: 0.5}
	}
	kept, cut := core.V3(-7, 0, 6), core.V3(7, 0, 6)
	many[4095] = PointLight{Pos: kept.Add(core.V3(0, 2, 0)), Color: lampWhite(1), Energy: 12, Range: 6}
	many[4096] = PointLight{Pos: cut.Add(core.V3(0, 2, 0)), Color: lampWhite(1), Energy: 12, Range: 6}
	f := reviewFrame{w: w, h: h, cfg: LightClusterConfig{MaxLights: 1 << 20, MaxPerCluster: 64}, points: many, vp: vp, eye: eye, bare: true}
	pix, st := g.shot(f)
	keptOf := g.r3.LightClusters().MaxLights
	dark, _ := g.shot(reviewFrame{w: w, h: h, vp: vp, eye: eye, bare: true})
	t.Logf("5000 lights: under light 4095 %.0f, under light 4096 %.0f, unlit floor %.0f; %+v", lum(pix, kept), lum(pix, cut), lum(dark, kept), st)
	if keptOf != 4096 || st.Submitted != 5000 || st.Dropped != 904 {
		t.Errorf("5000 lights: MaxLights %d, stats %+v, want 4096 kept and 904 dropped", keptOf, st)
	}
	if lum(pix, kept) < lum(dark, kept)+80 {
		t.Errorf("light 4095, the last a frame keeps, does not light its ground: %.0f, unlit %.0f", lum(pix, kept), lum(dark, kept))
	}
	if lum(pix, cut) > lum(dark, cut)+3 {
		t.Errorf("light 4096, the first dropped, lights its ground: %.0f, unlit %.0f", lum(pix, cut), lum(dark, cut))
	}

	// Lists of 256: 255 dim red lights in one place, then a blue one, then a
	// green one. The blue one is the 256th and is shaded; the green one is
	// cut.
	here := core.V3(2, 0, 5)
	var stack []PointLight
	for i := 0; i < 255; i++ {
		stack = append(stack, PointLight{Pos: here.Add(core.V3(0, 2, 0)), Color: RGBA{R: 1, A: 1}, Energy: 0.02, Range: 6})
	}
	stack = append(stack,
		PointLight{Pos: here.Add(core.V3(0, 2, 0)), Color: RGBA{B: 1, A: 1}, Energy: 8, Range: 6},
		PointLight{Pos: here.Add(core.V3(0, 2, 0)), Color: RGBA{G: 1, A: 1}, Energy: 8, Range: 6})
	f = reviewFrame{w: w, h: h, cfg: LightClusterConfig{TilesX: 8, TilesY: 6, Slices: 8, MaxLights: 4096, MaxPerCluster: 1 << 20}, points: stack, vp: vp, eye: eye, bare: true}
	pix, st = g.shot(f)
	x, y := reviewPixel(vp, here, w, h)
	c := pix[(y*w+x)*4:]
	t.Logf("257 lights in lists of %d: the floor under them is %v; %+v", g.r3.LightClusters().MaxPerCluster, c[:3], st)
	if g.r3.LightClusters().MaxPerCluster != 256 || st.MaxInCluster != 256 || st.Overflowed == 0 || st.OverflowDropped != st.Overflowed {
		t.Errorf("257 lights: lists of %d, stats %+v, want lists of 256 with one light cut from each", g.r3.LightClusters().MaxPerCluster, st)
	}
	unlit := dark[(y*w+x)*4:]
	if int(c[0]) < int(unlit[0])+40 || int(c[2]) < int(unlit[2])+80 || int(c[1]) > int(unlit[1])+2 {
		t.Errorf("257 lights in lists of 256: the floor is %v (unlit %v), want the 255 red lights and the blue 256th, and no green", c[:3], unlit[:3])
	}
	f.points = stack[:256]
	pix2, st := g.shot(f)
	if worst, _, _ := reviewDiff(pix, pix2, 0); worst != 0 || st.Overflowed != 0 || st.MaxInCluster != 256 {
		t.Errorf("256 lights in lists of 256: worst difference %d from the cut picture of 257, stats %+v", worst, st)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// What shares the frame with the clusters. A spot light past the old cap of
// 16 that casts a shadow and then moves: its shadow follows (the cached map
// is drawn again). Of six such spots four get a map. The frame's plain block
// still holds the first 16 lights for the particles, the rain and the haze.
// A frame without lights after one with them is dark and says so; the same
// frame drawn twice with others between is the same picture, byte for byte.
func TestReviewG312GPUSharedFrame(t *testing.T) {
	g := newReviewGPU(t, "")
	errs := gpu.ErrorCount()
	const w, h = 320, 320
	eye := core.V3(0, 9, 14)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	var points []PointLight
	for i := 0; i < 20; i++ {
		points = append(points, PointLight{Pos: core.V3(-15+float32(i)*1.5, 1, -14), Color: lampWhite(1), Energy: 2, Range: 2})
	}
	spot := func(x float32, shadow bool) []SpotLight {
		return []SpotLight{{Pos: core.V3(x, 10, 0), Dir: core.V3(-x/10, -1, 0), Color: lampWhite(1), Energy: 120, Range: 30, Angle: 0.9, Shadow: shadow}}
	}
	lum := func(pix []byte, p core.Vec3) float64 {
		x, y := reviewPixel(vp, p, w, h)
		return lumAt(pix, w, x, y)
	}
	f := reviewFrame{w: w, h: h, points: points, vp: vp, eye: eye}
	f.spots = spot(0, true)
	first, _ := g.shot(f)
	f.spots = spot(6, true)
	moved, _ := g.shot(f)
	f.spots = spot(0, true)
	g.shot(f)
	f.spots = spot(6, true)
	again, _ := g.shot(f)
	fresh := newReviewGPU(t, "")
	want, _ := fresh.shot(f)
	f.spots = spot(6, false)
	open, _ := g.shot(f)
	// Under the slab's middle with the lamp overhead; with the lamp at x = 6
	// the slab's shadow falls round x = -2.4.
	under, aside := core.V3(0, 0, 2.8), core.V3(-3.4, 0, 2.8)
	t.Logf("spot 21 of 21 overhead: floor under the slab %.0f, aside %.0f; moved to x = 6: %.0f and %.0f (without its shadow %.0f and %.0f)",
		lum(first, under), lum(first, aside), lum(moved, under), lum(moved, aside), lum(open, under), lum(open, aside))
	if worst, over, _ := reviewDiff(want, moved, 1); worst > 2 || over > 0 {
		t.Errorf("after the shadow-casting spot (light 21) moved, the picture is not a fresh renderer's: worst %d, %d pixels past 1", worst, over)
	}
	if worst, _, _ := reviewDiff(moved, again, 0); worst != 0 {
		t.Errorf("the same frame drawn again after another differs by %d", worst)
	}
	if lum(moved, aside) > lum(open, aside)*0.5 || lum(first, aside) < lum(first, under)+20 {
		t.Errorf("the slab's shadow did not move with the lamp: aside %.0f with the shadow, %.0f without; with the lamp overhead under %.0f, aside %.0f",
			lum(moved, aside), lum(open, aside), lum(first, under), lum(first, aside))
	}

	// Six shadow spots past the cap: four maps, and no more.
	var six []SpotLight
	for i := 0; i < 6; i++ {
		six = append(six, SpotLight{Pos: core.V3(-10+4*float32(i), 8, 2), Dir: core.V3(0, -1, 0), Color: lampWhite(1), Energy: 40, Range: 14, Angle: 0.5, Shadow: true})
	}
	f.spots = six
	g.shot(f)
	if g.r3.spotShadows != MaxSpotShadows {
		t.Errorf("%d spot shadow maps for six shadow-casting spots, want %d", g.r3.spotShadows, MaxSpotShadows)
	}
	// The plain block: the first 16 of the 26, and their count.
	if g.r3.lastLightCount != maxLights || len(g.r3.lightAll) != 26 {
		t.Errorf("the plain block holds %d lights of %d kept, want %d of 26", g.r3.lastLightCount, len(g.r3.lightAll), maxLights)
	}
	for i := 0; i < maxLights; i++ {
		if g.r3.lights.Items[i] != g.r3.lightAll[i] || g.r3.lights.Items[i].PosRange.X != points[i].Pos.X {
			t.Fatalf("the plain block's light %d is not the frame's light %d", i, i)
		}
	}
	// With MaxLights 8 the block holds 8, and a shadow spot past them no map.
	f.cfg = LightClusterConfig{MaxLights: 8}
	_, st := g.shot(f)
	if g.r3.lastLightCount != 8 || g.r3.spotShadows != 0 || st.Dropped != 18 {
		t.Errorf("MaxLights 8: the plain block holds %d, %d shadow maps, stats %+v", g.r3.lastLightCount, g.r3.spotShadows, st)
	}
	f.cfg = LightClusterConfig{}

	// No lights after a frame with lights.
	f.points, f.spots = nil, nil
	none, st := g.shot(f)
	blank, _ := fresh.shot(f)
	if worst, _, mean := reviewDiff(none, blank, 0); worst != 0 || st != (LightStats{}) {
		t.Errorf("a frame without lights after one with them: differs by %d from a renderer that never had any (mean %.1f); stats %+v", worst, mean, st)
	}
	// And the heat view of no lights is black where anything is drawn, with
	// the grid's clusters counted.
	f.cfg = LightClusterConfig{Heat: true}
	heat, st := g.shot(f)
	if _, _, mean := reviewDiff(heat, heat, 0); mean != 0 || st.Clusters != 3456 || st.Used != 0 {
		t.Errorf("the heat view of no lights: mean %.2f (want black), stats %+v", mean, st)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// The heat view tells the truth: a full list is red, a cut one white, a
// place no light reaches black, and the scale is the grid's MaxPerCluster
// (16 on the plain grid).
func TestReviewG312GPUHeatTruth(t *testing.T) {
	g := newReviewGPU(t, "")
	const w, h = 320, 200
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	here, away := core.V3(4, 0, 4), core.V3(-12, 0, -6)
	lamp := PointLight{Pos: here.Add(core.V3(0, 1, 0)), Color: lampWhite(1), Energy: 5, Range: 3}
	at := func(pix []byte, p core.Vec3) []byte {
		x, y := reviewPixel(vp, p, w, h)
		return pix[(y*w+x)*4 : (y*w+x)*4+3]
	}
	near := func(got []byte, want [3]float64) bool {
		for k := range want {
			if d := int(got[k]) - int(want[k]*255+0.5); d < -2 || d > 2 {
				return false
			}
		}
		return true
	}
	for _, tc := range []struct {
		name   string
		cfg    LightClusterConfig
		lights int
		want   [3]float64
	}{
		{"one light in lists of 1", LightClusterConfig{MaxPerCluster: 1}, 1, reviewHeat(1, 1)},
		{"two lights in lists of 1", LightClusterConfig{MaxPerCluster: 1}, 2, [3]float64{1, 1, 1}},
		{"one light in lists of 32", LightClusterConfig{}, 1, reviewHeat(1, 32)},
		{"16 lights in lists of 32", LightClusterConfig{}, 16, reviewHeat(16, 32)},
		{"32 lights in lists of 32", LightClusterConfig{}, 32, reviewHeat(32, 32)},
		{"33 lights in lists of 32", LightClusterConfig{}, 33, [3]float64{1, 1, 1}},
		{"3 lights on the plain grid", LightClusterConfig{Plain: true}, 3, reviewHeat(3, 16)},
	} {
		tc.cfg.Heat = true
		var ls []PointLight
		for i := 0; i < tc.lights; i++ {
			ls = append(ls, lamp)
		}
		pix, st := g.shot(reviewFrame{w: w, h: h, cfg: tc.cfg, points: ls, vp: vp, eye: eye, bare: true})
		if !near(at(pix, here), tc.want) {
			t.Errorf("%s: the floor under them is %v, want %v; %+v", tc.name, at(pix, here), tc.want, st)
		}
		if !tc.cfg.Plain && !near(at(pix, away), [3]float64{}) {
			t.Errorf("%s: the floor 18 m from them is %v, want black", tc.name, at(pix, away))
		}
		if tc.cfg.Plain && !near(at(pix, away), tc.want) {
			t.Errorf("%s: the floor far from them is %v, want %v as everywhere", tc.name, at(pix, away), tc.want)
		}
		if got := st.Overflowed > 0; got != (tc.want == [3]float64{1, 1, 1}) {
			t.Errorf("%s: stats %+v", tc.name, st)
		}
	}
}

// The buffers' lifetime: a grid that needs more room makes the buffer anew
// once (the old one released), a smaller grid after it keeps the buffer,
// and Release gives all of it back; nothing of it is a GPU error.
func TestReviewG312GPUBufferLifetime(t *testing.T) {
	dev, q := headlessDevice(t)
	errs := gpu.ErrorCount()
	// What a renderer that never changes its grid holds, and leaves behind.
	base := dev.AllocatedBytes()
	plain, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	plainBytes := dev.AllocatedBytes() - base
	plain.Release()
	leak := dev.AllocatedBytes() - base

	base = dev.AllocatedBytes()
	g := newReviewGPU(t, "")
	start := dev.AllocatedBytes()
	const w, h = 160, 100
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	points, spots := reviewStageLights(core.Vec3{})
	f := reviewFrame{w: w, h: h, points: points, spots: spots, vp: vp, eye: eye}
	small, _ := g.shot(f)
	drawn := dev.AllocatedBytes() - start // what the first frame made (materials, meshes)
	defSize := g.r3.clusterBuf.Size()
	f.cfg = LightClusterConfig{TilesX: 64, TilesY: 64, Slices: 64}
	big, _ := g.shot(f)
	bigSize := g.r3.clusterBuf.Size()
	grown := dev.AllocatedBytes() - start - drawn
	for i := 0; i < 5; i++ {
		f.cfg = LightClusterConfig{}
		back, _ := g.shot(f)
		if worst, _, _ := reviewDiff(small, back, 0); worst != 0 {
			t.Fatalf("the default grid's picture after the finest grid differs by %d from before it", worst)
		}
		f.cfg = LightClusterConfig{TilesX: 64, TilesY: 64, Slices: 64}
		g.shot(f)
	}
	if worst, over, _ := reviewDiff(small, big, 1); worst > 2 || over > 0 {
		t.Errorf("the finest grid's picture differs from the default's: worst %d, %d pixels past 1", worst, over)
	}
	after := dev.AllocatedBytes() - start - drawn
	t.Logf("a renderer holds %d KB; the cluster buffer is %d KB for the default grid and %d KB for the finest; growing it added %d KB, five more changes of grid %d KB; a released renderer leaves %d bytes",
		plainBytes>>10, defSize>>10, bigSize>>10, grown>>10, (after-grown)>>10, leak)
	if defSize != DefaultLightClusterConfig().bufferSize() || bigSize > 17<<20 || bigSize < 16<<20 {
		t.Errorf("the cluster buffer is %d bytes for the default grid (want %d) and %d for the finest (want about 16 MB)", defSize, DefaultLightClusterConfig().bufferSize(), bigSize)
	}
	if int(grown) != bigSize-defSize || after != grown {
		t.Errorf("growing the cluster buffer from %d to %d bytes added %d bytes to the device, and five more changes of grid %d more: the old buffer is not released, or one is made each time", defSize, bigSize, grown, after-grown)
	}
	g.r3.Release()
	left := dev.AllocatedBytes() - base
	g.r3, err = New3D(dev, q, gpu.FormatRGBA8Unorm) // for the cleanup's Release
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("released after growing: %d bytes left on the device (%d by a renderer that drew nothing)", left, leak)
	if left > leak+drawn {
		t.Errorf("a released renderer that grew its cluster buffer leaves %d bytes on the device; one that did not leaves %d, and its frames made %d", left, leak, drawn)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// What the lights add to Begin's allocations: docs/3d.md says the
// assignment does not allocate, and the framework's rule is no allocation
// on a frame's path. Begin with 256 lights must allocate no more than
// Begin with none, once its slices have grown.
func TestReviewG312GPUBeginAllocs(t *testing.T) {
	g := newReviewGPU(t, "")
	eye := core.V3(0, 9, 16)
	vp := core.Mat4Perspective(0.9, 1.6, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	rng := rand.New(rand.NewSource(2))
	var points []PointLight
	var spots []SpotLight
	for i := 0; i < 200; i++ {
		points = append(points, PointLight{Pos: core.V3(rng.Float32()*40-20, 1, rng.Float32()*40-20), Color: lampWhite(1), Energy: 2, Range: 1 + rng.Float32()*6})
	}
	for i := 0; i < 56; i++ {
		spots = append(spots, SpotLight{Pos: core.V3(rng.Float32()*40-20, 5, rng.Float32()*40-20), Dir: core.V3(0, -1, 0), Color: lampWhite(1), Energy: 20, Range: 9, Angle: 0.5, Shadow: i < 2})
	}
	begin := func() { g.r3.Begin(vp, core.V3(0, -1, 0), eye) }
	g.r3.SetPointLights(nil)
	g.r3.SetSpotLights(nil)
	begin()
	none := testing.AllocsPerRun(20, begin)
	g.r3.SetPointLights(points)
	g.r3.SetSpotLights(spots)
	begin()
	begin()
	lit := testing.AllocsPerRun(20, begin)
	st := g.r3.LightStats()
	t.Logf("Begin allocates %.1f times with no lights and %.1f with 256; %+v", none, lit, st)
	if st.Submitted != 256 || st.Assignments == 0 {
		t.Fatalf("the lit frame's stats are %+v", st)
	}
	if lit > none {
		t.Errorf("256 lights add %.1f allocations to every Begin (%.1f with none, %.1f with them)", lit-none, none, lit)
	}
	// Send what the frames begun and never rendered wrote.
	enc := g.dev.CreateCommandEncoder()
	g.q.Submit(enc.Finish())
}
