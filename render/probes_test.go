package render

import (
	"bytes"
	"reflect"
	"regexp"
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
// all facing up, half facing sideways, none facing down. Turned between
// two axes it is off by no more than an eighth of the difference.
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
	// ProbeBake.SkyLight is that gathering for the bake's own sky: an even
	// one gives itself.
	if s := (ProbeBake{SkyTop: [3]float32{0.3, 0.4, 0.5}, SkyHorizon: [3]float32{0.3, 0.4, 0.5}}).SkyLight(); s != (RGBA{0.3, 0.4, 0.5, 1}) {
		t.Errorf("SkyLight of an even sky is %v", s)
	}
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
