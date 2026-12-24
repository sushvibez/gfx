package render

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// probeTestRoom is the reference scene indoors: a grey room 8 by 3 by 6
// metres whose north wall is red, lit through a doorway in its east wall
// by a low sun that lands on the floor and the foot of the red wall. The
// volume is the room's inside, probes a metre apart.
func probeTestRoom() ([]TraceInstance, []ProbeVolume, ProbeBake) {
	grey, red := [3]float32{0.6, 0.6, 0.6}, [3]float32{0.8, 0.08, 0.06}
	box := func(lo, hi core.Vec3, c [3]float32) TraceInstance {
		return TraceInstance{Model: core.Mat4Translate(lo.Add(hi).Scale(0.5)).Mul(core.Mat4Scale(hi.Sub(lo))), Color: c}
	}
	scene := []TraceInstance{
		box(core.V3(-12, -0.4, -12), core.V3(16, 0, 12), grey),    // the ground, inside and out
		box(core.V3(-4.3, 3, -3.3), core.V3(4.3, 3.3, 3.3), grey), // the roof
		box(core.V3(-4.3, 0, -3.3), core.V3(-4, 3, 3.3), grey),    // west
		box(core.V3(-4, 0, -3.3), core.V3(4, 3, -3), red),         // north
		box(core.V3(-4, 0, 3), core.V3(4, 3, 3.3), grey),          // south
		box(core.V3(4, 0, -3.3), core.V3(4.3, 3, -1), grey),       // east, north of the door
		box(core.V3(4, 0, 1), core.V3(4.3, 3, 3.3), grey),         // east, south of it
		box(core.V3(4, 2.2, -1), core.V3(4.3, 3, 1), grey),        // the lintel
	}
	vols := []ProbeVolume{{
		Min: core.V3(-4, 0, -3), Max: core.V3(4, 3, 3), Counts: [3]int{8, 3, 6},
		FadeMin: core.V3(0.1, 0.1, 0.1), FadeMax: core.V3(0.1, 0.1, 0.1),
	}}
	bake := ProbeBake{
		SunDir: core.V3(-1, -0.3, -0.6), Sun: [3]float32{3, 3, 3},
		SkyTop: [3]float32{0.25, 0.4, 0.7}, SkyHorizon: [3]float32{0.5, 0.55, 0.6},
		Bounces: 3, Rays: 2048, Seed: 16,
	}
	return scene, vols, bake
}

// A probe gives a matt surface the light the sky does: all of an even sky
// whichever way it faces, and of a sky that is lit above the horizon alone
// all facing up, half facing sideways, none facing down; a face tilted
// under that dome is off by an eighth of the dome's light at worst (the
// dome's figure, not a bound for other light: TestProbeAmbientError). And
// a face takes light by the cosine to its own direction, which an even sky
// and a dome cannot tell from an even weight: a small light 30° off
// overhead gives the face under it cos 30° of itself and the face it leans
// toward half.
func TestProbeAmbient(t *testing.T) {
	const n = 8192
	var even, dome Probe
	for i := 0; i < n; i++ {
		z := 1 - 2*(float32(i)+0.5)/n
		r := math32.Sqrt(1 - z*z)
		a := 2.399963 * float32(i)
		d := core.V3(r*math32.Cos(a), z, r*math32.Sin(a))
		even.Add(d, [3]float32{0.5, 1, 2}, 4*math32.Pi/n)
		if d.Y > 0 {
			dome.Add(d, [3]float32{1, 1, 1}, 4*math32.Pi/n)
		}
	}
	near := func(what string, got, want, tol float32) {
		t.Helper()
		if math32.Abs(got-want) > tol {
			t.Errorf("%s: %.4f, want %.4f", what, got, want)
		}
	}
	for _, d := range []core.Vec3{{X: 1}, {Y: 1}, {Y: -1}, core.V3(1, 2, -3).Normalize()} {
		a := even.Ambient(d)
		near("an even sky, red", a[0], 0.5, 0.005)
		near("an even sky, green", a[1], 1, 0.01)
		near("an even sky, blue", a[2], 2, 0.02)
	}
	near("a dome, facing up", dome.Ambient(core.V3(0, 1, 0))[1], 1, 0.01)
	near("a dome, facing sideways", dome.Ambient(core.V3(1, 0, 0))[1], 0.5, 0.01)
	near("a dome, facing down", dome.Ambient(core.V3(0, -1, 0))[1], 0, 0.01)
	var worst float32
	for deg := float32(0); deg <= 180; deg += 5 {
		c, s := math32.Cos(deg*math32.Pi/180), math32.Sin(deg*math32.Pi/180)
		worst = max(worst, math32.Abs(dome.Ambient(core.V3(s, c, 0))[1]-(1+c)/2))
	}
	t.Logf("a dome on a tilted face: off by at most %.3f of the sky's light", worst)
	if worst > 0.13 {
		t.Errorf("a tilted face under a dome is off by %.3f, more than an eighth", worst)
	}
	// The cosine. A small light of radiance 1, 2, 4 over a solid angle of
	// π/50 is 0.02, 0.04, 0.08 on a face turned squarely to it.
	var small Probe
	small.Add(core.V3(0.5, 0.8660254, 0), [3]float32{1, 2, 4}, math32.Pi/50)
	for f, want := range []float32{0.5, 0, 0.8660254, 0, 0, 0} {
		for c, l := range []float32{0.02, 0.04, 0.08} {
			if got := small[f][c]; math32.Abs(got-want*l) > 1e-6 {
				t.Errorf("a small light 30° off overhead, leaning to +x: face %d channel %d holds %.5f, want %.5f (the cosine to the face's direction, %.3f, of %.2f)", f, c, got, want*l, want, l)
			}
		}
	}
	// ProbeBake.SkyLight is that gathering for the bake's own sky: an even
	// one gives itself.
	if s := (ProbeBake{SkyTop: [3]float32{0.3, 0.4, 0.5}, SkyHorizon: [3]float32{0.3, 0.4, 0.5}}).SkyLight(); s != (RGBA{0.3, 0.4, 0.5, 1}) {
		t.Errorf("SkyLight of an even sky is %v", s)
	}
}

// How far the ambient cube can be from the light a surface is due when the
// surface is turned between the axes (docs/3d.md, "What a probe is"; the
// first round's review found the bound written there, an eighth of the
// difference between two faces, untrue). For one small light the error is
// the light's strength times a number that depends on where the light is
// and how the surface is turned only: found here over every pair of
// directions, it runs from -0.423 (a face turned squarely to a light that
// stands evenly between three axes is given 1/√3 of what is due: 58%;
// between two axes 71%) to +0.385 (a face a light just fails to reach is
// given up to 2/(3√3) of the light's strength). Any light is a sum of
// small ones, so for any probe the error is no more than 42.3% of all the
// light arriving at the point, which the probe's six faces added together
// are never less than: held on probes of several lights at random.
func TestProbeAmbientError(t *testing.T) {
	// The error for a small light from d on a surface facing n, over the
	// light's strength (what a face turned squarely to it takes).
	kernel := func(n, d core.Vec3) float64 {
		var p Probe
		p.Add(d, [3]float32{1, 1, 1}, math32.Pi) // strength 1
		return float64(p.Ambient(n)[0]) - float64(max(n.Dot(d), 0))
	}
	rng := probeRNG(11)
	dir := func() core.Vec3 {
		for {
			v := core.V3(rng.float()*2-1, rng.float()*2-1, rng.float()*2-1)
			if l := v.Length(); l > 0.1 && l <= 1 {
				return v.Scale(1 / l)
			}
		}
	}
	lo, hi := 0.0, 0.0
	var loN, loD, hiN, hiD core.Vec3
	try := func(n, d core.Vec3) {
		if k := kernel(n, d); k < lo {
			lo, loN, loD = k, n, d
		} else if k > hi {
			hi, hiN, hiD = k, n, d
		}
	}
	for i := 0; i < 400000; i++ {
		try(dir(), dir())
	}
	// From the best found, nearer and nearer: the search is not left to
	// luck at the corners.
	for _, sign := range []float64{-1, 1} {
		for step := float32(0.05); step > 1e-5; step *= 0.9 {
			for i := 0; i < 400; i++ {
				n, d := loN, loD
				if sign > 0 {
					n, d = hiN, hiD
				}
				try(n.Add(dir().Scale(step)).Normalize(), d.Add(dir().Scale(step)).Normalize())
			}
		}
	}
	t.Logf("one small light: the cube's error runs from %.4f of the light's strength (the surface facing %v, the light at %v) to %+.4f (facing %v, the light at %v)", lo, loN, loD, hi, hiN, hiD)
	if math.Abs(lo+(1-1/math.Sqrt(3))) > 0.002 {
		t.Errorf("the worst shortfall is %.4f of the light's strength; the docs say 42.3%% (1 - 1/√3)", -lo)
	}
	if math.Abs(hi-2/(3*math.Sqrt(3))) > 0.002 {
		t.Errorf("the worst excess is %.4f of the light's strength; the docs say 38.5%% (2/(3√3))", hi)
	}
	// The cases the docs name.
	for _, c := range []struct {
		what    string
		n, d    core.Vec3
		given   float64 // the cube's light over the light's strength
		of, tol float64
	}{
		{"square to a light between two axes", core.V3(1, 1, 0).Normalize(), core.V3(1, 1, 0).Normalize(), 1 / math.Sqrt2, 1, 1e-4},
		{"square to a light between three axes", core.V3(1, 1, 1).Normalize(), core.V3(1, 1, 1).Normalize(), 1 / math.Sqrt(3), 1, 1e-4},
		{"square to a light on an axis", core.V3(0, 0, -1), core.V3(0, 0, -1), 1, 1, 1e-6},
		{"edge on to a light, which it just fails to reach", core.V3(math32.Sqrt(2.0/3), math32.Sqrt(1.0/3), 0), core.V3(math32.Sqrt(1.0/3), -math32.Sqrt(2.0/3), 0), 2 / (3 * math.Sqrt(3)), 0, 1e-4},
	} {
		if got := kernel(c.n, c.d) + float64(max(c.n.Dot(c.d), 0)); math.Abs(got-c.given) > c.tol || math.Abs(float64(max(c.n.Dot(c.d), 0))-c.of) > 1e-4 {
			t.Errorf("%s: the cube gives %.4f of the light's strength where %.4f is due; want %.4f of %.0f", c.what, got, max(c.n.Dot(c.d), 0), c.given, c.of)
		}
	}
	// Any light: probes of one to six lights of any size and colour.
	var worst float64
	for i := 0; i < 20000; i++ {
		var p Probe
		type light struct {
			d core.Vec3
			e float32
		}
		var lights []light
		var arriving float32
		for k := 1 + int(rng.next()%6); k > 0; k-- {
			l := light{dir(), 0.01 + rng.float()}
			p.Add(l.d, [3]float32{l.e, l.e, l.e}, math32.Pi)
			lights = append(lights, l)
			arriving += l.e
		}
		n := dir()
		var due float32
		for _, l := range lights {
			due += l.e * max(n.Dot(l.d), 0)
		}
		six := p[0][0] + p[1][0] + p[2][0] + p[3][0] + p[4][0] + p[5][0]
		e := math.Abs(float64(p.Ambient(n)[0] - due))
		worst = max(worst, e/float64(arriving))
		if e > 0.4227*float64(arriving)+1e-5 {
			t.Fatalf("a probe of %d lights, a surface facing %v: the cube is off by %.4f, more than 42.3%% of the %.4f arriving", len(lights), n, e, arriving)
		}
		if six < arriving*(1-1e-4) {
			t.Fatalf("a probe's six faces add to %.4f, less than the %.4f arriving at it", six, arriving)
		}
	}
	t.Logf("20000 probes of one to six lights: the cube is off by at most %.1f%% of the light arriving", 100*worst)
}

// The tracer in Go meets what the shapes are: a box's face, its normal and
// its colour; nothing from inside a box (trace_nearest's rule), which
// still stops a shadow ray; a cylinder's side; a wedge's slope; a mesh's
// triangle, turned to face the ray.
func TestProbeTraceCPU(t *testing.T) {
	quad := &Mesh{
		verts: []Vertex3D{{Pos: core.V3(-1, 0, -1)}, {Pos: core.V3(1, 0, -1)}, {Pos: core.V3(1, 0, 1)}, {Pos: core.V3(-1, 0, 1)}},
		idx:   []uint32{0, 1, 2, 0, 2, 3}, bmin: core.V3(-1, 0, -1), bmax: core.V3(1, 0, 1),
	}
	c := newTraceCPU([]TraceInstance{
		{Model: core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(4, 1, 4))), Color: [3]float32{0.1, 0.2, 0.3}},
		{Model: core.Mat4Translate(core.V3(10, 1, 0)).Mul(core.Mat4Scale(core.V3(0.5, 2, 0.5))), Shape: TraceCylinder, Color: [3]float32{1, 0, 0}},
		{Model: core.Mat4Translate(core.V3(20, 0.5, 0)), Shape: TraceWedge, Color: [3]float32{0, 1, 0}},
		{Model: core.Mat4Translate(core.V3(30, 2, 0)), Shape: TraceMesh, Mesh: quad, Color: [3]float32{0, 0, 1}},
	})
	type want struct {
		ro, rd core.Vec3
		t      float32
		n      core.Vec3
		color  [3]float32
	}
	for i, w := range []want{
		{core.V3(0.5, 5, 0.5), core.V3(0, -1, 0), 5, core.V3(0, 1, 0), [3]float32{0.1, 0.2, 0.3}},
		{core.V3(-9, -0.5, 0), core.V3(1, 0, 0), 7, core.V3(-1, 0, 0), [3]float32{0.1, 0.2, 0.3}},
		{core.V3(10, 1, 5), core.V3(0, 0, -1), 4.5, core.V3(0, 0, 1), [3]float32{1, 0, 0}},
		{core.V3(10, 5, 0.2), core.V3(0, -1, 0), 3, core.V3(0, 1, 0), [3]float32{1, 0, 0}},
		{core.V3(20, 0.5, 5), core.V3(0, 0, -1), 4.75, core.V3(0.4472136, 0, 0.8944272), [3]float32{0, 1, 0}},
		{core.V3(30.2, 5, 0.3), core.V3(0, -1, 0), 3, core.V3(0, 1, 0), [3]float32{0, 0, 1}},
		{core.V3(30.2, -5, 0.3), core.V3(0, 1, 0), 7, core.V3(0, -1, 0), [3]float32{0, 0, 1}},
	} {
		h, ok := c.nearest(w.ro, w.rd, 0.01, 100)
		if !ok || math32.Abs(h.t-w.t) > 1e-3 || h.n.Sub(w.n).Length() > 1e-3 || h.color != w.color {
			t.Errorf("ray %d: hit %v at %.4f facing %v in %v; want %.4f facing %v in %v", i, ok, h.t, h.n, h.color, w.t, w.n, w.color)
		}
		if !c.any(w.ro, w.rd, 0.01, 100) {
			t.Errorf("ray %d: a shadow ray passes what the nearest hit meets", i)
		}
		if c.any(w.ro, w.rd, 0.01, w.t-0.01) {
			t.Errorf("ray %d: a shadow ray is stopped before the surface", i)
		}
	}
	if _, ok := c.nearest(core.V3(0, 5, 0), core.V3(0, 1, 0), 0.01, 100); ok {
		t.Error("a ray into the sky met something")
	}
	if _, ok := c.nearest(core.V3(0, -0.5, 0), core.V3(1, 0, 0), 0.01, 100); ok {
		t.Error("a ray from inside a box met the box")
	}
	if !c.any(core.V3(0, -0.5, 0), core.V3(1, 0, 0), 0.01, 100) {
		t.Error("a shadow ray from inside a box left it")
	}
	// Along an axis and level with a box's face: no division by zero decides it.
	if h, ok := c.nearest(core.V3(-9, -0.25, 0), core.V3(1, 0, 0), 0.01, 100); !ok || math32.Abs(h.t-7) > 1e-3 {
		t.Errorf("an axis ray: %v at %.3f", ok, h.t)
	}
	var none traceCPU
	if _, ok := none.nearest(core.V3(0, 1, 0), core.V3(0, -1, 0), 0.01, 100); ok || none.any(core.V3(0, 1, 0), core.V3(0, -1, 0), 0.01, 100) {
		t.Error("an empty scene stopped a ray")
	}
}

// The bake is deterministic for a seed: the same scene, volumes and
// settings give the same probes to the bit, whatever order the volumes are
// given in; another seed gives other noise round the same light.
func TestProbeBakeDeterministic(t *testing.T) {
	scene, vols, bake := probeTestRoom()
	bake.Rays = 512
	vols = append(vols, ProbeVolume{Min: core.V3(6, 0, -3), Max: core.V3(10, 3, 3), Counts: [3]int{2, 1, 2}})
	a, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Encode(), b.Encode()) {
		t.Fatal("two bakes of the same scene with the same seed differ")
	}
	if st.Probes != 148 || st.Volumes != 2 || st.Bytes != probeHeadBytes+148*96 || st.Rays < 148*512 {
		t.Errorf("stats: %+v", st)
	}
	swapped, _, err := BakeProbes(scene, []ProbeVolume{vols[1], vols[0]}, bake)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(swapped.Volumes[1].Probes, a.Volumes[0].Probes) || !reflect.DeepEqual(swapped.Volumes[0].Probes, a.Volumes[1].Probes) {
		t.Error("a volume's probes depend on its place among the volumes")
	}
	other := bake
	other.Seed++
	c, _, err := BakeProbes(scene, vols, other)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a.Encode(), c.Encode()) {
		t.Error("another seed gave the same probes")
	}
	// The noise between seeds, at the floor in the middle of the room.
	var worst float32
	for x := float32(-3.5); x <= 3.5; x++ {
		p := core.V3(x, 0, 0.5)
		la, lc := a.Light(p, core.V3(0, 1, 0), [3]float32{}), c.Light(p, core.V3(0, 1, 0), [3]float32{})
		worst = max(worst, math32.Abs(la[1]-lc[1])/max(la[1], 1e-6))
	}
	t.Logf("%d probes, %d rays, %v; between two seeds at %d rays a probe the floor's light differs by at most %.1f%%", st.Probes, st.Rays, st.Time, bake.Rays, worst*100)
	if worst > 0.25 {
		t.Errorf("two seeds differ by %.0f%% on the floor", worst*100)
	}
}

// What the bake holds, checked against what must be so: in a shut
// box under no sun there is next to no light; under an open sky with nothing
// round, the sky's (ProbeBake.SkyLight on level ground); and indoors the
// floor in shadow beside the sunlit red wall takes more red than green.
func TestProbeBakeLight(t *testing.T) {
	sky := ProbeBake{SkyTop: [3]float32{0.2, 0.4, 0.8}, SkyHorizon: [3]float32{0.6, 0.6, 0.6}, Rays: 4096, Seed: 3}
	vol := []ProbeVolume{{Min: core.V3(-1, 0, -1), Max: core.V3(1, 2, 1), Counts: [3]int{1, 1, 1}}}
	open, _, err := BakeProbes(nil, vol, sky)
	if err != nil {
		t.Fatal(err)
	}
	up := open.Light(core.V3(0, 1, 0), core.V3(0, 1, 0), [3]float32{})
	want := sky.SkyLight()
	for c, w := range []float32{want.R, want.G, want.B} {
		if math32.Abs(up[c]-w) > 0.02*w {
			t.Errorf("open ground, channel %d: %.4f, SkyLight says %.4f", c, up[c], w)
		}
	}
	shut := []TraceInstance{{Model: core.Mat4Scale(core.V3(6, 6, 6)), Shape: TraceMesh, Mesh: probeBoxMesh(), Color: [3]float32{0.9, 0.9, 0.9}}}
	dark, _, err := BakeProbes(shut, vol, sky)
	if err != nil {
		t.Fatal(err)
	}
	// (Not quite none: a path that lands within a centimetre of an edge
	// starts its next ray nearer the next face than the tracer's shortest
	// hit, 0.01, and leaves through it. The reference tracer has the same
	// rule and the same leak: about a thousandth of the sky.)
	if l := dark.Light(core.V3(0, 1, 0), core.V3(0, 1, 0), [3]float32{}); l[1] > 0.005*up[1] {
		t.Errorf("a shut box holds light: %v (the open sky gives %v)", l, up)
	}

	scene, vols, bake := probeTestRoom()
	room, st, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	floor := room.Light(core.V3(-3.2, 0, -2.3), core.V3(0, 1, 0), [3]float32{})
	far := room.Light(core.V3(-3.2, 0, 2.3), core.V3(0, 1, 0), [3]float32{})
	t.Logf("%d probes in %v (%d rays): the floor by the red wall takes %.4f %.4f %.4f, across the room %.4f %.4f %.4f",
		st.Probes, st.Time, st.Rays, floor[0], floor[1], floor[2], far[0], far[1], far[2])
	if floor[0] < 1.3*floor[1] || floor[1] <= 0.005 {
		t.Errorf("the shaded floor by the sunlit red wall takes %v: want light, and more red than green", floor)
	}
	if far[0]/far[1] > 0.85*floor[0]/floor[1] {
		t.Errorf("the floor across the room is as red (%v) as the floor by the red wall (%v)", far, floor)
	}
}

// probeBoxMesh is the unit cube as triangles, for a shape a ray inside
// cannot leave (a box shape lets a ray that starts inside it out).
func probeBoxMesh() *Mesh {
	m := &Mesh{bmin: core.V3(-0.5, -0.5, -0.5), bmax: core.V3(0.5, 0.5, 0.5)}
	for c := 0; c < 8; c++ {
		m.verts = append(m.verts, Vertex3D{Pos: core.V3(float32(c&1)-0.5, float32(c>>1&1)-0.5, float32(c>>2&1)-0.5)})
	}
	m.idx = []uint32{0, 1, 3, 0, 3, 2, 4, 6, 7, 4, 7, 5, 0, 4, 5, 0, 5, 1, 2, 3, 7, 2, 7, 6, 0, 2, 6, 0, 6, 4, 1, 5, 7, 1, 7, 3}
	return m
}

// A probe file reads back as the set it was written from, and a file that
// is not one, or not whole, is refused.
func TestProbeFileRoundTrip(t *testing.T) {
	scene, vols, bake := probeTestRoom()
	bake.Rays = 64
	set, _, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	data := set.Encode()
	if want := 16 + 60 + 144*72; len(data) != want {
		t.Errorf("the file is %d bytes, want %d", len(data), want)
	}
	back, err := DecodeProbeSet(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, set) {
		t.Fatal("the set read back is not the set written")
	}
	if !bytes.Equal(back.Encode(), data) {
		t.Error("the set read back writes other bytes")
	}
	bad := func(what string, b []byte) {
		t.Helper()
		if _, err := DecodeProbeSet(b); err == nil {
			t.Errorf("%s was read as a probe file", what)
		}
	}
	bad("nothing", nil)
	bad("a cut file", data[:len(data)-4])
	bad("a file cut in a volume's head", data[:40])
	bad("a file with a tail", append(append([]byte(nil), data...), 0))
	bad("another magic", append([]byte("GFXPROBX"), data[8:]...))
	ver := append([]byte(nil), data...)
	ver[8] = 2
	bad("another version", ver)
	huge := append([]byte(nil), data...)
	huge[16+48] = 0xff // Counts[0]
	huge[16+49] = 0xff
	bad("a volume of 65535 probes along x", huge)
	many := append([]byte(nil), data...)
	many[12] = MaxProbeVolumes + 1
	bad("nine volumes", many)
	// What only the count of volumes in the head can refuse: a head that
	// claims volumes by the hundred thousand must be turned away before
	// room is made for them (9.6 MB here; a head can claim four thousand
	// million), and as what it is, not as a file cut short.
	claims := append([]byte(nil), data[:16]...)
	binary.LittleEndian.PutUint32(claims[12:], 100000)
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err = DecodeProbeSet(claims)
	runtime.ReadMemStats(&m1)
	if err == nil || !strings.Contains(err.Error(), "100000 volumes") {
		t.Errorf("a head that claims 100000 volumes: %v; want it refused for the count", err)
	}
	if grew := m1.TotalAlloc - m0.TotalAlloc; grew > 1<<16 {
		t.Errorf("refusing a head that claims 100000 volumes allocated %d bytes", grew)
	}
	// What only the check of the whole set can refuse (each volume passes
	// by itself and the file is whole): two volumes of 4096 probes, which
	// is twice a set's budget; and a probe that is not a light.
	full := ProbeVolume{Min: core.V3(0, 0, 0), Max: core.V3(1, 1, 1), Counts: [3]int{16, 16, 16}, Probes: make([]Probe, 4096)}
	if _, err := DecodeProbeSet((&ProbeSet{Volumes: []ProbeVolume{full}}).Encode()); err != nil {
		t.Errorf("one volume of 4096 probes: %v", err)
	}
	bad("two volumes of 4096 probes", (&ProbeSet{Volumes: []ProbeVolume{full, full}}).Encode())
	// Three counts whose product is 2^36, nothing in an int of 32 bits:
	// refused for what it is (on this machine's 64 bits either way; the
	// product is worked out in 64).
	cube := append([]byte(nil), data...)
	for a := 0; a < 3; a++ {
		binary.LittleEndian.PutUint32(cube[16+48+4*a:], 4096)
	}
	if _, err := DecodeProbeSet(cube); err == nil || !strings.Contains(err.Error(), "68719476736 probes") {
		t.Errorf("a volume of 4096×4096×4096: %v; want it refused for its 68719476736 probes", err)
	}
	notLight := append([]byte(nil), data...)
	binary.LittleEndian.PutUint32(notLight[16+60+100*72+8:], math32.Float32bits(math32.NaN()))
	bad("a probe of NaN", notLight)
	if _, err := DecodeProbeSet(data); err != nil {
		t.Errorf("the file the damaged ones were made from no longer reads: %v", err)
	}
}

// The budgets: nine volumes, too many probes, a volume without its probes
// or without a box are refused by Check (and so by SetProbes and the bake).
func TestProbeSetCheck(t *testing.T) {
	ok := ProbeVolume{Min: core.V3(0, 0, 0), Max: core.V3(1, 1, 1), Counts: [3]int{1, 1, 1}, Probes: make([]Probe, 1)}
	if err := (&ProbeSet{Volumes: []ProbeVolume{ok, ok}}).Check(); err != nil {
		t.Error(err)
	}
	var nilSet *ProbeSet
	if err := nilSet.Check(); err != nil || nilSet.Count() != 0 || nilSet.Weight(core.V3(0, 0, 0)) != 0 {
		t.Error("a nil set is not the empty set")
	}
	if l := nilSet.Light(core.V3(0, 0, 0), core.V3(0, 1, 0), [3]float32{1, 2, 3}); l != [3]float32{1, 2, 3} {
		t.Errorf("a nil set lights with %v", l)
	}
	nine := &ProbeSet{}
	for i := 0; i < MaxProbeVolumes+1; i++ {
		nine.Volumes = append(nine.Volumes, ok)
	}
	big := ok
	big.Counts, big.Probes = [3]int{17, 16, 16}, make([]Probe, 17*16*16)
	two := ok
	two.Counts, two.Probes = [3]int{16, 16, 8}, make([]Probe, 2048)
	short, flat, neg, nan := ok, ok, ok, ok
	short.Counts = [3]int{2, 1, 1}
	flat.Max.Y = 0
	neg.FadeMax.X = -1
	nan.Min.X = math32.NaN()
	for what, s := range map[string]*ProbeSet{
		"nine volumes":             nine,
		"4352 probes in a volume":  {Volumes: []ProbeVolume{big}},
		"4097 probes in three":     {Volumes: []ProbeVolume{two, two, ok}},
		"a volume short of probes": {Volumes: []ProbeVolume{short}},
		"a flat box":               {Volumes: []ProbeVolume{flat}},
		"a negative fade":          {Volumes: []ProbeVolume{neg}},
		"a box at NaN":             {Volumes: []ProbeVolume{nan}},
	} {
		if s.Check() == nil {
			t.Errorf("%s passes Check", what)
		}
	}
	if _, _, err := BakeProbes(nil, nine.Volumes, ProbeBake{Rays: 1}); err == nil {
		t.Error("the bake took nine volumes")
	}
	if _, _, err := BakeProbes(nil, []ProbeVolume{big}, ProbeBake{Rays: 1}); err == nil {
		t.Error("the bake took 4352 probes")
	}
	if _, _, err := BakeProbes(nil, []ProbeVolume{flat}, ProbeBake{Rays: 1}); err == nil {
		t.Error("the bake took a flat box")
	}
}

// A probe's values are light: a set holding one that is not a number, not
// finite or negative is refused by Check wherever in the set it is, and so
// by DecodeProbeSet; zero and the largest float are light. And the bake
// makes no such set: a sun, a sky or a shape that is not finite is an
// error, and so is a result that came out negative.
func TestProbeValuesChecked(t *testing.T) {
	fresh := func() *ProbeSet {
		s := probeWalkSet(3, [3]float32{0.1, 0.2, 0.3})
		s.Volumes = append(s.Volumes, probeWalkSet(1, [3]float32{0.3, 0.2, 0.1}).Volumes[0])
		return s
	}
	ok := fresh()
	ok.Volumes[0].Probes[3][1][2], ok.Volumes[1].Probes[47][5][0] = 0, math32.MaxFloat32
	if err := ok.Check(); err != nil {
		t.Errorf("zero and the largest float are light: %v", err)
	}
	if _, err := DecodeProbeSet(ok.Encode()); err != nil {
		t.Errorf("zero and the largest float are light: %v", err)
	}
	for what, val := range map[string]float32{"NaN": math32.NaN(), "+Inf": math32.Inf(1), "-Inf": math32.Inf(-1), "a small negative light": -1e-6} {
		// The first value of the set, its last, and one in the middle of each volume.
		for _, at := range [][4]int{{0, 0, 0, 0}, {1, 47, 5, 2}, {0, 20, 3, 1}, {1, 7, 2, 1}} {
			set := fresh()
			set.Volumes[at[0]].Probes[at[1]][at[2]][at[3]] = val
			err := set.Check()
			if err == nil {
				t.Errorf("Check passes %s at volume %d, probe %d, face %d, channel %d", what, at[0], at[1], at[2], at[3])
			} else if want := "probe " + strconv.Itoa(at[1]) + " "; !strings.Contains(err.Error(), want) {
				t.Errorf("%s at probe %d: the error does not say which probe: %v", what, at[1], err)
			}
			if _, err := DecodeProbeSet(set.Encode()); err == nil {
				t.Errorf("DecodeProbeSet reads a file with %s at volume %d, probe %d", what, at[0], at[1])
			}
		}
	}
	// The bake.
	vol := []ProbeVolume{{Min: core.V3(-1, 0, -1), Max: core.V3(1, 2, 1), Counts: [3]int{1, 1, 1}}}
	floor := []TraceInstance{{Model: core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(40, 1, 40))), Color: [3]float32{0.5, 0.5, 0.5}}}
	good := ProbeBake{SunDir: core.V3(-0.3, -1, 0.2), Sun: [3]float32{2, 2, 2}, SkyTop: [3]float32{0.2, 0.3, 0.5}, SkyHorizon: [3]float32{0.4, 0.4, 0.4}, Rays: 64}
	if set, _, err := BakeProbes(floor, vol, good); err != nil || set.Check() != nil {
		t.Fatalf("the plain bake: %v", err)
	}
	nan, inf := math32.NaN(), math32.Inf(1)
	for what, edit := range map[string]func(b *ProbeBake, s []TraceInstance){
		"a sky of NaN overhead":          func(b *ProbeBake, s []TraceInstance) { b.SkyTop[0] = nan },
		"an infinite sky at the horizon": func(b *ProbeBake, s []TraceInstance) { b.SkyHorizon[2] = inf },
		"a negative sky":                 func(b *ProbeBake, s []TraceInstance) { b.SkyTop[1] = -0.1 },
		"a sun of NaN":                   func(b *ProbeBake, s []TraceInstance) { b.Sun[1] = nan },
		"an infinite sun":                func(b *ProbeBake, s []TraceInstance) { b.Sun[2] = inf },
		"a negative sun":                 func(b *ProbeBake, s []TraceInstance) { b.Sun[0] = -1 },
		"a sun shining along NaN":        func(b *ProbeBake, s []TraceInstance) { b.SunDir.Y = nan },
		"a shape placed at NaN":          func(b *ProbeBake, s []TraceInstance) { s[0].Model[13] = nan },
		"a shape of infinite size":       func(b *ProbeBake, s []TraceInstance) { s[0].Model[0] = inf },
		"a shape whose colour is NaN":    func(b *ProbeBake, s []TraceInstance) { s[0].Color[1] = nan },
		// Finite going in, not a light coming out: the floor sends back the
		// sun's light with its sign turned. Only the check of the result
		// can refuse this one.
		"a shape of negative colour (a negative result)": func(b *ProbeBake, s []TraceInstance) { s[0].Color = [3]float32{-0.5, -0.5, -0.5} },
	} {
		b, s := good, append([]TraceInstance(nil), floor...)
		edit(&b, s)
		set, _, err := BakeProbes(s, vol, b)
		if err == nil {
			t.Errorf("%s: the bake returns a set and no error (Check on it: %v)", what, set.Check())
		} else if set != nil {
			t.Errorf("%s: the bake returns an error and a set", what)
		}
	}
}

// probeWalkSet is a room's volume open to the east (its east face fades
// over fade metres, the others over a wall's 0.1), every probe holding the
// same even light: what the walk across its edge is measured on.
func probeWalkSet(fade float32, light [3]float32) *ProbeSet {
	v := ProbeVolume{
		Min: core.V3(-6, 0, -4), Max: core.V3(6, 3.2, 4), Counts: [3]int{6, 2, 4},
		FadeMin: core.V3(0.1, 0.1, 0.1), FadeMax: core.V3(fade, 0.1, 0.1),
	}
	v.Probes = make([]Probe, v.Count())
	for i := range v.Probes {
		v.Probes[i] = Probe{light, light, light, light, light, light}
	}
	return &ProbeSet{Volumes: []ProbeVolume{v}}
}

// The walk from indoors to outdoors, on the CPU reading the shader is held
// to: the indirect light on the floor is the room's inside, the frame's
// outside, and between them it moves by no more than 1.5/fade of their
// difference a metre (the documented step), with no jump at the volume's
// face or at the end of the fade.
func TestProbeWalkStep(t *testing.T) {
	indoor, outdoor := [3]float32{0.08, 0.05, 0.04}, [3]float32{0.30, 0.36, 0.45}
	for _, fade := range []float32{3, 1, 0.25} {
		set := probeWalkSet(fade, indoor)
		const dx = 0.01
		var worst float32
		same := func(a, b [3]float32) bool {
			return math32.Abs(a[0]-b[0]) < 1e-6 && math32.Abs(a[1]-b[1]) < 1e-6 && math32.Abs(a[2]-b[2]) < 1e-6
		}
		prev := set.Light(core.V3(-5, 0, 0), core.V3(0, 1, 0), outdoor)
		if !same(prev, indoor) {
			t.Fatalf("deep in the room the light is %v, want the probes' %v", prev, indoor)
		}
		for i := 1; i <= 1700; i++ {
			x := -5 + float32(i)*dx
			l := set.Light(core.V3(x, 0, 0), core.V3(0, 1, 0), outdoor)
			for c := 0; c < 3; c++ {
				step := math32.Abs(l[c]-prev[c]) / dx / math32.Abs(outdoor[c]-indoor[c])
				worst = max(worst, step)
				lo, hi := min(indoor[c], outdoor[c]), max(indoor[c], outdoor[c])
				if l[c] < lo-1e-6 || l[c] > hi+1e-6 {
					t.Fatalf("fade %v: at x %.2f channel %d is %.4f, outside %.4f…%.4f", fade, x, c, l[c], lo, hi)
				}
			}
			if x <= 6-1e-4 && !same(l, indoor) {
				t.Fatalf("fade %v: at x %.2f, inside the room, the light is %v", fade, x, l)
			}
			prev = l
		}
		if !same(prev, outdoor) {
			t.Errorf("fade %v: at 12 m the light is %v, want the frame's %v", fade, prev, outdoor)
		}
		t.Logf("fade %.2f m: the steepest metre moves %.3f of the difference (bound %.3f)", fade, worst, 1.5/fade)
		if worst > 1.5/fade*1.02 {
			t.Errorf("fade %v: the light moves %.3f of the difference a metre, bound %.3f", fade, worst, 1.5/fade)
		}
	}
	// A fade of zero is a millimetre: still no weight but 0…1.
	set := probeWalkSet(0, indoor)
	if w := set.Weight(core.V3(6.0005, 1, 0)); w <= 0 || w >= 1 {
		t.Errorf("half a millimetre past a face with no fade the weight is %v", w)
	}
	if set.Weight(core.V3(6.002, 1, 0)) != 0 || set.Weight(core.V3(6, 1, 0)) != 1 {
		t.Error("a face with no fade is not a step at the face")
	}
	// Two volumes that overlap share a point by their weights, and add to no
	// more than the whole.
	a, b := probeWalkSet(2, [3]float32{1, 0, 0}).Volumes[0], probeWalkSet(2, [3]float32{0, 1, 0}).Volumes[0]
	b.Min.X, b.Max.X = 6, 18
	b.FadeMin.X = 2
	both := &ProbeSet{Volumes: []ProbeVolume{a, b}}
	for x := float32(3); x < 9; x += 0.05 {
		l := both.Light(core.V3(x, 1, 0), core.V3(0, 1, 0), [3]float32{0, 0, 1})
		if s := l[0] + l[1] + l[2]; math32.Abs(s-1) > 1e-4 {
			t.Fatalf("at x %.2f two volumes and the frame add to %.4f (%v)", x, s, l)
		}
	}
}

// The box the shader tests before it reads a volume (ProbeVolume.reach) is
// exact: a point outside it has a weight of exactly nothing, so turning
// the point away there changes no pixel. Volumes far from the origin with
// short fades are where rounding would show: a float at 20 km is 2 mm,
// twice the shortest fade. Walked a float at a time across each of the
// box's six faces, from four floats inside it to four outside.
func TestProbeReachExact(t *testing.T) {
	rng := probeRNG(2)
	outside, kept := 0, 0
	for trial := 0; trial < 4000; trial++ {
		far := []float32{0, 3, 1000, 20000, 250000}[trial%5]
		c := core.V3(far*(rng.float()*2-1), far*(rng.float()*2-1), far*(rng.float()*2-1))
		fade := func() float32 { return []float32{0, 0.001, 0.0037, 0.1, 3}[rng.next()%5] }
		v := ProbeVolume{Min: c, Max: c.Add(core.V3(1+10*rng.float(), 1+10*rng.float(), 1+10*rng.float())), Counts: [3]int{1, 1, 1},
			FadeMin: core.V3(fade(), fade(), fade()), FadeMax: core.V3(fade(), fade(), fade())}
		if err := v.check(false); err != nil {
			t.Fatal(err)
		}
		lo, hi := v.reach()
		mid := v.Min.Add(v.Max).Scale(0.5)
		for axis := 0; axis < 3; axis++ {
			for side := 0; side < 2; side++ {
				edge := [3]float32{lo.X, lo.Y, lo.Z}[axis]
				out := math32.Inf(-1)
				if side == 1 {
					edge, out = [3]float32{hi.X, hi.Y, hi.Z}[axis], math32.Inf(1)
				}
				// From four floats inside the box's face to four outside it.
				x := edge
				for i := 0; i < 4; i++ {
					x = math32.Nextafter(x, -out)
				}
				for i := 0; i < 9; i++ {
					p := mid
					switch axis {
					case 0:
						p.X = x
					case 1:
						p.Y = x
					default:
						p.Z = x
					}
					isOut := p.X < lo.X || p.Y < lo.Y || p.Z < lo.Z || p.X > hi.X || p.Y > hi.Y || p.Z > hi.Z
					if w := v.Weight(p); isOut && w != 0 {
						t.Fatalf("volume %v…%v fading %v, %v: the point %v is outside its reach %v…%v and has the weight %g", v.Min, v.Max, v.FadeMin, v.FadeMax, p, lo, hi, w)
					} else if isOut {
						outside++
					} else if w > 0 {
						kept++
					}
					x = math32.Nextafter(x, out)
				}
			}
		}
	}
	t.Logf("%d points a float or more outside a volume's reach, each with a weight of exactly 0; %d points inside it with a weight", outside, kept)
	if outside < 90000 {
		t.Errorf("only %d points were outside: the walk does not cross the faces", outside)
	}
}

// Between probes the light is theirs blended along each axis, and past the
// outermost it is the nearest one's.
func TestProbeLattice(t *testing.T) {
	v := ProbeVolume{Min: core.V3(0, 0, 0), Max: core.V3(4, 2, 2), Counts: [3]int{2, 1, 1}, Probes: make([]Probe, 2)}
	v.Probes[0][2] = [3]float32{1, 0, 0} // facing up
	v.Probes[1][2] = [3]float32{0, 1, 0}
	if p := v.Position(1, 0, 0); p != core.V3(3, 1, 1) {
		t.Errorf("probe 1 stands at %v", p)
	}
	up := core.V3(0, 1, 0)
	for _, c := range []struct {
		x    float32
		want [3]float32
	}{{-5, [3]float32{1, 0, 0}}, {1, [3]float32{1, 0, 0}}, {1.5, [3]float32{0.75, 0.25, 0}}, {2, [3]float32{0.5, 0.5, 0}}, {3, [3]float32{0, 1, 0}}, {9, [3]float32{0, 1, 0}}} {
		got := v.Ambient(core.V3(c.x, 1, 1), up)
		for k := range got {
			if math32.Abs(got[k]-c.want[k]) > 1e-5 {
				t.Errorf("at x %v the light is %v, want %v", c.x, got, c.want)
				break
			}
		}
	}
}

// probeRampSet is a set for reading the shader's arithmetic at the far end
// of what a volume's record can say: the probes' light runs evenly from
// one end of each lattice to the other, in a colour of the volume's own,
// so a count or a first probe read wrongly from the record shows as
// another light everywhere in the volume.
func probeRampSet(vols ...ProbeVolume) *ProbeSet {
	set := &ProbeSet{}
	for vi, v := range vols {
		v.Probes = make([]Probe, v.Count())
		for i := range v.Probes {
			r := float32(i) / float32(max(len(v.Probes)-1, 1))
			l := [3]float32{0.1 + 0.8*r, 0.9 - 0.8*r, 0.2 + 0.3*float32(vi)}
			v.Probes[i] = Probe{l, l, l, l, l, l}
		}
		set.Volumes = append(set.Volumes, v)
	}
	return set
}

// Inside a volume the light moves no faster along an axis than
// neighbouring probes along that axis differ over their spacing, and in a
// direction between the axes no faster than those three slopes together,
// as the sides of a box add to its diagonal (docs/3d.md, "No step at the
// edge"; the first round's review found the bound written there, the
// axis's for every direction, untrue). Held on lattices made at random
// with cells of three sizes, and at its worst: a lattice whose light rises
// evenly along all three axes moves √3 times as fast through a cell as
// along an axis.
func TestProbeLatticeSlope(t *testing.T) {
	rng := probeRNG(5)
	up := core.V3(0, 1, 0)
	const d = 0.002
	var worstAxis, worstAll float64
	for trial := 0; trial < 200; trial++ {
		v := ProbeVolume{Min: core.V3(-3, 0, 1), Max: core.V3(3, 2, 10), Counts: [3]int{2 + int(rng.next()%4), 2 + int(rng.next()%3), 2 + int(rng.next()%4)}}
		v.Probes = make([]Probe, v.Count())
		for i := range v.Probes {
			v.Probes[i][2] = [3]float32{rng.float(), 0, 0}
		}
		size := v.Max.Sub(v.Min)
		spacing := [3]float64{float64(size.X) / float64(v.Counts[0]), float64(size.Y) / float64(v.Counts[1]), float64(size.Z) / float64(v.Counts[2])}
		// The largest difference between neighbours along each axis, a metre.
		var axis [3]float64
		for k := 0; k < v.Counts[2]; k++ {
			for j := 0; j < v.Counts[1]; j++ {
				for i := 0; i < v.Counts[0]; i++ {
					here := v.Probes[v.Index(i, j, k)][2][0]
					if i+1 < v.Counts[0] {
						axis[0] = max(axis[0], math.Abs(float64(v.Probes[v.Index(i+1, j, k)][2][0]-here))/spacing[0])
					}
					if j+1 < v.Counts[1] {
						axis[1] = max(axis[1], math.Abs(float64(v.Probes[v.Index(i, j+1, k)][2][0]-here))/spacing[1])
					}
					if k+1 < v.Counts[2] {
						axis[2] = max(axis[2], math.Abs(float64(v.Probes[v.Index(i, j, k+1)][2][0]-here))/spacing[2])
					}
				}
			}
		}
		all := math.Sqrt(axis[0]*axis[0] + axis[1]*axis[1] + axis[2]*axis[2])
		for i := 0; i < 300; i++ {
			p := core.V3(v.Min.X+size.X*rng.float(), v.Min.Y+size.Y*rng.float(), v.Min.Z+size.Z*rng.float())
			var g [3]float64
			for a, e := range []core.Vec3{{X: d}, {Y: d}, {Z: d}} {
				g[a] = float64(v.Ambient(p.Add(e), up)[0]-v.Ambient(p.Sub(e), up)[0]) / (2 * d)
				worstAxis = max(worstAxis, math.Abs(g[a])/axis[a])
				if math.Abs(g[a]) > axis[a]*1.01+1e-3 {
					t.Fatalf("lattice %v: at %v the light moves %.4f a metre along axis %d; neighbouring probes along it differ by %.4f a metre at most", v.Counts, p, g[a], a, axis[a])
				}
			}
			slope := math.Sqrt(g[0]*g[0] + g[1]*g[1] + g[2]*g[2])
			worstAll = max(worstAll, slope/all)
			if slope > all*1.01+1e-3 {
				t.Fatalf("lattice %v: at %v the light moves %.4f a metre; the three axes' slopes together are %.4f", v.Counts, p, slope, all)
			}
		}
	}
	t.Logf("60000 points in 200 lattices: along an axis the light moves at most %.3f of that axis's bound, in all at most %.3f of the three together", worstAxis, worstAll)
	if worstAxis < 0.95 {
		t.Errorf("no point came within 5%% of an axis's bound (%.3f): the bound, or the walk, is slack", worstAxis)
	}
	// The worst case: light rising evenly along x, y and z, a probe a metre.
	v := ProbeVolume{Min: core.V3(0, 0, 0), Max: core.V3(3, 3, 3), Counts: [3]int{3, 3, 3}, Probes: make([]Probe, 27)}
	for k := 0; k < 3; k++ {
		for j := 0; j < 3; j++ {
			for i := 0; i < 3; i++ {
				v.Probes[v.Index(i, j, k)][2] = [3]float32{float32(i + j + k), 0, 0}
			}
		}
	}
	a, b := v.Ambient(core.V3(1, 1, 1), up), v.Ambient(core.V3(2, 2, 2), up)
	through := float64(b[0]-a[0]) / math.Sqrt(3)
	along := float64(v.Ambient(core.V3(2, 1, 1), up)[0] - a[0])
	t.Logf("light rising 1 a metre along each axis: %.3f a metre along x, %.3f a metre through a cell from corner to corner", along, through)
	if math.Abs(along-1) > 1e-4 || math.Abs(through-math.Sqrt(3)) > 1e-3 {
		t.Errorf("light rising 1 a metre along each axis moves %.4f a metre along x and %.4f through a cell; want 1 and √3", along, through)
	}
}

// Where the fades of several volumes overlap (docs/3d.md, "No step at the
// edge"; the first round's review found the bound written there, one
// fade's, untrue of two at once): the light moves by no more than the sum,
// over the volumes fading at the point, of 1.5 over each one's fade, times
// the largest difference between the lights that meet there, the volumes'
// and the frame's. Held on sets of two and three volumes of one probe each
// made at random, boxes that overlap, touch and stand apart, at every kind
// of point; and where one volume fades alone, on the bound of one.
func TestProbeOverlapBound(t *testing.T) {
	rng := probeRNG(9)
	up := core.V3(0, 1, 0)
	const d = 0.002
	fades := []float32{0.25, 0.5, 1, 2, 3}
	var worstOne, worstMany float64
	one, many := 0, 0
	for trial := 0; trial < 300; trial++ {
		set := &ProbeSet{}
		outdoor := [3]float32{rng.float(), 0, 0}
		for k := 2 + int(rng.next()%2); k > 0; k-- {
			c := core.V3(4*rng.float()-2, 0, 4*rng.float()-2)
			l := [3]float32{rng.float(), 0, 0}
			f := func() float32 { return fades[rng.next()%uint64(len(fades))] }
			set.Volumes = append(set.Volumes, ProbeVolume{Min: c.Sub(core.V3(1, 1, 1)), Max: c.Add(core.V3(1+rng.float(), 1, 1+rng.float())), Counts: [3]int{1, 1, 1},
				FadeMin: core.V3(f(), f(), f()), FadeMax: core.V3(f(), f(), f()), Probes: []Probe{{l, l, l, l, l, l}}})
		}
	points:
		for i := 0; i < 400; i++ {
			p := core.V3(12*rng.float()-6, 3*rng.float()-1.5, 12*rng.float()-6)
			// The lights meeting at p, the volumes fading there and how fast
			// each one's weight may move: 1.5 over the shortest of the fades
			// of the faces p is past (TestReviewG316FadeCorners).
			lo, hi := outdoor[0], outdoor[0]
			var rate float64
			fading := 0
			for vi := range set.Volumes {
				v := &set.Volumes[vi]
				w := v.Weight(p)
				if w <= 0 {
					continue
				}
				lo, hi = min(lo, v.Probes[0][0][0]), max(hi, v.Probes[0][0][0])
				if w >= 1 {
					continue
				}
				shortest := float32(1e9)
				pc, mn, mx := [3]float32{p.X, p.Y, p.Z}, [3]float32{v.Min.X, v.Min.Y, v.Min.Z}, [3]float32{v.Max.X, v.Max.Y, v.Max.Z}
				fmn, fmx := [3]float32{v.FadeMin.X, v.FadeMin.Y, v.FadeMin.Z}, [3]float32{v.FadeMax.X, v.FadeMax.Y, v.FadeMax.Z}
				for a := 0; a < 3; a++ {
					// A point within the difference's reach of a face is on
					// both sides of it: left out.
					if math32.Abs(pc[a]-mn[a]) < 2*d || math32.Abs(pc[a]-mx[a]) < 2*d {
						continue points
					}
					if pc[a] < mn[a] {
						shortest = min(shortest, fmn[a])
					}
					if pc[a] > mx[a] {
						shortest = min(shortest, fmx[a])
					}
				}
				rate += 1.5 / float64(shortest)
				fading++
			}
			if fading == 0 {
				continue
			}
			var g [3]float64
			for a, e := range []core.Vec3{{X: d}, {Y: d}, {Z: d}} {
				g[a] = float64(set.Light(p.Add(e), up, outdoor)[0]-set.Light(p.Sub(e), up, outdoor)[0]) / (2 * d)
			}
			slope := math.Sqrt(g[0]*g[0] + g[1]*g[1] + g[2]*g[2])
			bound := rate * float64(hi-lo)
			if slope > bound*1.03+1e-4 {
				t.Fatalf("trial %d: at %v, where %d volumes fade, the light moves %.4f a metre; the bound is %.4f (the sum of 1.5/F, %.3f, times the lights' largest difference, %.4f)", trial, p, fading, slope, bound, rate, hi-lo)
			}
			if bound > 1e-3 {
				if fading == 1 {
					one, worstOne = one+1, max(worstOne, slope/bound)
				} else {
					many, worstMany = many+1, max(worstMany, slope/bound)
				}
			}
		}
	}
	t.Logf("%d points where one volume fades: the light moves at most %.3f of the bound; %d where two or three do: at most %.3f", one, worstOne, many, worstMany)
	if one < 5000 || many < 5000 {
		t.Errorf("%d points in one fade and %d in several: the sets do not cover the cases", one, many)
	}
	if worstOne < 0.9 {
		t.Errorf("no point in one fade came within a tenth of the bound (%.3f): the bound, or the walk, is slack", worstOne)
	}
}

// A bake tells its caller how far it is and stops when told to
// (ProbeBake.Progress): called once a probe, in order, with the bake's
// count; a bake that is watched is the bake that is not, to the byte; and
// one stopped returns ErrProbeBakeStopped and no set, having baked no
// probe more.
func TestProbeBakeStops(t *testing.T) {
	scene, vols, bake := probeTestRoom()
	bake.Rays = 16
	plain, _, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	total := plain.Count()
	var calls []int
	bake.Progress = func(done, of int) bool {
		if of != total {
			t.Errorf("Progress was told the bake has %d probes; it has %d", of, total)
		}
		calls = append(calls, done)
		return true
	}
	watched, _, err := BakeProbes(scene, vols, bake)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(watched.Encode(), plain.Encode()) {
		t.Error("a bake with Progress set is not the bake without it")
	}
	if len(calls) != total {
		t.Fatalf("Progress was called %d times for %d probes", len(calls), total)
	}
	for i, d := range calls {
		if d != i+1 {
			t.Fatalf("call %d of Progress said %d probes were done", i+1, d)
		}
	}
	calls = calls[:0]
	bake.Progress = func(done, of int) bool {
		calls = append(calls, done)
		return done < 5
	}
	set, stats, err := BakeProbes(scene, vols, bake)
	if !errors.Is(err, ErrProbeBakeStopped) || set != nil || stats != (ProbeBakeStats{}) {
		t.Errorf("a bake stopped at its fifth probe returned a set (%v), stats %+v and the error %v; want none, none and ErrProbeBakeStopped", set != nil, stats, err)
	}
	if len(calls) != 5 {
		t.Errorf("a bake told to stop at its fifth probe went on to call Progress %d times", len(calls))
	}
}

// Reading the probes on the CPU allocates nothing.
func TestProbeLightAllocs(t *testing.T) {
	set := probeWalkSet(3, [3]float32{0.1, 0.1, 0.1})
	var sink [3]float32
	if n := testing.AllocsPerRun(100, func() {
		sink = set.Light(core.V3(5.5, 1, 0.3), core.V3(0, 1, 0), [3]float32{0.3, 0.3, 0.3})
	}); n != 0 {
		t.Errorf("ProbeSet.Light allocates %.0f times", n)
	}
	_ = sink
}

// The binding budget of the material shader's fragment stage under
// WebGPU's default limits (8 storage buffers, 16 sampled textures and 16
// samplers a stage; 1000 bindings a group): counted from the source, by
// what the fragment entry point reaches. With the probes it is at 8 of 8
// storage buffers and 16 of 16 textures.
func TestProbeBindingBudget(t *testing.T) {
	for name, src := range map[string]string{"material": shaderMaterial, "material with motion vectors": shaderMaterialVelocity()} {
		storage, textures, samplers, all := wgslStageBindings(t, src, "fs")
		t.Logf("%s: the fragment stage reads %d storage buffers %v, %d textures, %d samplers; the module declares %d bindings",
			name, len(storage), storage, len(textures), len(samplers), all)
		if len(storage) != 8 || !strings.Contains(strings.Join(storage, " "), "probes") {
			t.Errorf("%s: %d storage buffers in the fragment stage %v; the count this ticket left is 8 of WebGPU's 8, the probes among them", name, len(storage), storage)
		}
		if len(textures) > 16 {
			t.Errorf("%s: %d sampled textures in the fragment stage %v, WebGPU allows 16", name, len(textures), textures)
		}
		if len(samplers) > 16 {
			t.Errorf("%s: %d samplers in the fragment stage, WebGPU allows 16", name, len(samplers))
		}
		vs, _, _, _ := wgslStageBindings(t, src, "vs_skin")
		if len(vs) > 8 {
			t.Errorf("%s: %d storage buffers in the skinned vertex stage %v, WebGPU allows 8", name, len(vs), vs)
		}
	}
}

// wgslStageBindings lists the storage buffers, textures and samplers an
// entry point of a WGSL module reaches (through the functions it calls),
// and counts the module's bindings.
func wgslStageBindings(t *testing.T, src, entry string) (storage, textures, samplers []string, all int) {
	t.Helper()
	decl := regexp.MustCompile(`@group\(\d+\)\s*@binding\(\d+\)\s*var(<[^>]*>)?\s+(\w+)\s*:\s*([\w<>]+)`)
	kind := map[string]string{}
	for _, m := range decl.FindAllStringSubmatch(src, -1) {
		all++
		switch {
		case strings.HasPrefix(m[1], "<storage"):
			kind[m[2]] = "storage"
		case strings.HasPrefix(m[3], "texture"):
			kind[m[2]] = "texture"
		case strings.HasPrefix(m[3], "sampler"):
			kind[m[2]] = "sampler"
		}
	}
	// Each function's body, by brace matching from its header.
	bodies := map[string]string{}
	head := regexp.MustCompile(`\bfn\s+(\w+)\s*\(`)
	for _, m := range head.FindAllStringSubmatchIndex(src, -1) {
		open := strings.Index(src[m[1]:], "{")
		if open < 0 {
			continue
		}
		depth, i := 0, m[1]+open
		for ; i < len(src); i++ {
			if src[i] == '{' {
				depth++
			} else if src[i] == '}' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		bodies[src[m[2]:m[3]]] = src[m[1]:min(i+1, len(src))]
	}
	if _, ok := bodies[entry]; !ok {
		t.Fatalf("the shader has no function %s", entry)
	}
	word := regexp.MustCompile(`\w+`)
	seen, used := map[string]bool{entry: true}, map[string]bool{}
	for todo := []string{entry}; len(todo) > 0; {
		f := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		for _, w := range word.FindAllString(bodies[f], -1) {
			if _, ok := kind[w]; ok {
				used[w] = true
			}
			if _, ok := bodies[w]; ok && !seen[w] {
				seen[w] = true
				todo = append(todo, w)
			}
		}
	}
	for _, m := range decl.FindAllStringSubmatch(src, -1) {
		if !used[m[2]] {
			continue
		}
		switch kind[m[2]] {
		case "storage":
			storage = append(storage, m[2])
		case "texture":
			textures = append(textures, m[2])
		case "sampler":
			samplers = append(samplers, m[2])
		}
	}
	return storage, textures, samplers, all
}
