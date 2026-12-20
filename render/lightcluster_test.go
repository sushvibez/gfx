package render

import (
	"math/rand"
	"slices"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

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
}
