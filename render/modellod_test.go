//go:build !js

package render

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// Levels of detail of a Model (modellod.go), on the GPU.

// sphereDoc is a UV sphere of radius 1 with seg×seg/2 quads (seg² triangles).
func sphereDoc(seg int) *gltf.Document {
	var p gltf.Primitive
	p.Material = -1
	rows := seg / 2
	for r := 0; r <= rows; r++ {
		th := math32.Pi * float32(r) / float32(rows)
		for s := 0; s <= seg; s++ {
			ph := 2 * math32.Pi * float32(s) / float32(seg)
			n := core.V3(math32.Sin(th)*math32.Cos(ph), math32.Cos(th), math32.Sin(th)*math32.Sin(ph))
			p.Positions = append(p.Positions, n)
			p.Normals = append(p.Normals, n)
			p.UVs = append(p.UVs, core.Vec2{X: float32(s) / float32(seg), Y: float32(r) / float32(rows)})
		}
	}
	for r := 0; r < rows; r++ {
		for s := 0; s < seg; s++ {
			a := uint32(r*(seg+1) + s)
			b := a + uint32(seg+1)
			p.Indices = append(p.Indices, a, b, a+1, a+1, b, b+1)
		}
	}
	return &gltf.Document{
		Meshes: []gltf.Mesh{{Name: "sphere", Primitives: []gltf.Primitive{p}}},
		Nodes:  []gltf.Node{{Name: "sphere", Mesh: 0, Skin: -1, Local: core.Mat4Identity()}},
		Roots:  []int{0},
	}
}

// docLOD is a document's first primitive as a level.
func docLOD(doc *gltf.Document) ModelLOD {
	p := doc.Meshes[0].Primitives[0]
	l := ModelLOD{Indices: p.Indices, Joints: p.Joints, Weights: p.Weights}
	for i, pos := range p.Positions {
		l.Verts = append(l.Verts, Vertex3D{Pos: pos, Normal: p.Normals[i], U: p.UVs[i].X, V: p.UVs[i].Y})
	}
	return l
}

const (
	lodW, lodH = 320, 240
	lodFov     = 0.9
)

// lodRig draws models over a floor into a small target, under a sun that
// casts their shadows.
type lodRig struct {
	t      *testing.T
	dev    *gpu.Device
	q      *gpu.Queue
	r      *Renderer3D
	target *gpu.Texture
	view   *gpu.TextureView
	dview  *gpu.TextureView
	floor  *Material
	centre core.Vec3 // what the camera looks at
	ortho  float32   // the height of an orthographic view (0: perspective)
	spot   bool
}

func newLODRig(t *testing.T, tonemap int) *lodRig {
	t.Helper()
	g := &lodRig{t: t, centre: core.V3(0, 1, 0)}
	g.dev, g.q = headlessDevice(t)
	var err error
	if g.r, err = New3D(g.dev, g.q, gpu.FormatRGBA8Unorm); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.r.Release)
	fs := DefaultFrameSettings()
	fs.Tonemap = tonemap
	g.r.SetFrameSettings(fs)
	g.r.SetRenderSize(lodW, lodH)
	var release func()
	g.target, g.view, g.dview, release = drawTargets(g.dev, lodW, lodH)
	t.Cleanup(release)
	g.floor = &Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}, Roughness: 1}
	t.Cleanup(g.floor.Release)
	return g
}

// sphere builds the sphere with its two coarser levels attached.
func (g *lodRig) sphere(lods bool) *Model {
	g.t.Helper()
	m, err := g.r.BuildModel(sphereDoc(48))
	if err != nil {
		g.t.Fatal(err)
	}
	g.t.Cleanup(m.Release)
	if lods {
		if err := m.SetLODs(g.r, 0, []ModelLOD{docLOD(sphereDoc(24)), docLOD(sphereDoc(12))}); err != nil {
			g.t.Fatal(err)
		}
	}
	return m
}

// distFor is the distance at which a sphere of the given radius projects
// to px pixels of diameter in the rig's perspective view.
func distFor(radius, px float32) float32 {
	return radius / math32.Tan(lodFov/2) * lodH / px
}

// begin starts a frame whose camera is dist from the rig's centre.
func (g *lodRig) begin(dist float32) {
	eye := g.centre.Add(core.V3(0, 0.45, 0.9).Normalize().Scale(dist))
	proj := core.Mat4Perspective(lodFov, float32(lodW)/lodH, 0.1, 400)
	if g.ortho > 0 {
		hh := g.ortho / 2
		hw := hh * lodW / lodH
		proj = core.Mat4Ortho(-hw, hw, -hh, hh, 0.1, 400)
	}
	vp := proj.Mul(core.Mat4LookAt(eye, g.centre, core.V3(0, 1, 0)))
	g.r.SetShadowArea(g.centre, 6)
	if g.spot {
		g.r.SetSpotLights([]SpotLight{{Pos: core.V3(0.5, 7, 0.5), Dir: core.V3(0, -1, 0),
			Color: RGBA{R: 1, G: 1, B: 1, A: 1}, Energy: 40, Range: 20, Angle: 0.6, Shadow: true}})
	}
	g.r.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
	g.r.DrawMaterial(g.r.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(40, 1, 40))), g.floor)
}

// queuedTris is the triangles the frame's draws hand the main pass, the
// floor's twelve left out.
func (g *lodRig) queuedTris() int {
	n := -12
	for i := range g.r.items {
		n += g.r.items[i].mesh.indices / 3
	}
	for i := range g.r.mitems {
		n += g.r.mitems[i].mesh.indices / 3 * g.r.mitems[i].count
	}
	return n
}

// render records and submits the frame.
func (g *lodRig) render() {
	g.t.Helper()
	enc := g.dev.CreateCommandEncoder()
	if err := g.r.Render(enc, g.view, g.dview, gpu.Color{R: 0.1, G: 0.12, B: 0.16, A: 1}); err != nil {
		g.t.Fatal(err)
	}
	g.q.Submit(enc.Finish())
}

func (g *lodRig) pixels() []byte {
	g.t.Helper()
	pix, err := g.dev.ReadTexture(g.q, g.target, lodW, lodH)
	if err != nil {
		g.t.Fatal(err)
	}
	return pix
}

// meanAbsDiff is the mean absolute difference of two pictures' colour
// channels, in 8-bit steps.
func meanAbsDiff(a, b []byte) float64 {
	sum, n := 0, 0
	for i := 0; i+3 < len(a) && i+3 < len(b); i += 4 {
		for c := range 3 {
			d := int(a[i+c]) - int(b[i+c])
			if d < 0 {
				d = -d
			}
			sum += d
			n++
		}
	}
	return float64(sum) / float64(n)
}

var sphereAt = core.Mat4Translate(core.V3(0, 1, 0))

// The sphere's bounding sphere is the one around its box.
var sphereRadius = math32.Sqrt(3)

// The triangles a model hands the renderer fall in steps as it recedes and
// rise by the same steps as it returns, each step later than a plain
// threshold would make it (the band); what the frame queues is what
// LODStats and LODTris say.
func TestModelLODSteps(t *testing.T) {
	g := newLODRig(t, 0)
	m := g.sphere(true)
	if got := m.LODLevels(); got != 3 {
		t.Fatalf("%d levels, want 3", got)
	}
	if th := m.LODThresholds(); len(th) != 2 || th[0] != 256 || th[1] != 128 {
		t.Fatalf("default thresholds %v, want [256 128]", th)
	}
	wantTris := [3]int{48 * 48, 24 * 24, 12 * 12}
	for l, w := range wantTris {
		if got := m.LODTris(l); got != w {
			t.Fatalf("level %d has %d triangles, want %d", l, got, w)
		}
	}
	before := gpu.ErrorCount()
	sizes := []float32{600, 400, 300, 230, 200, 150, 115, 100, 70, 40}
	// Receding: coarser only below 256 × 0.85 = 217.6 and 128 × 0.85 = 108.8.
	away := []int{0, 0, 0, 0, 1, 1, 1, 2, 2, 2}
	// Returning: finer only above 128 × 1.15 = 147.2 and 256 × 1.15 = 294.4.
	back := []int{0, 0, 0, 1, 1, 1, 2, 2, 2, 2}
	step := func(i int, want []int, dir string) {
		px := sizes[i]
		d := distFor(sphereRadius, px)
		g.begin(d)
		m.Draw(g.r, sphereAt)
		st := g.r.LODStats()
		g.render()
		level := m.LODLevel()
		t.Logf("%s: %3.0f px at %5.1f units: level %d, %4d triangles (level 0: %d)", dir, px, d, level, st.Tris, st.Tris0)
		if level != want[i] {
			t.Errorf("%s, %v px: level %d, want %d", dir, px, level, want[i])
		}
		if q := g.queuedTris(); q != st.Tris || q != wantTris[level] {
			t.Errorf("%s, %v px: %d triangles queued, LODStats says %d, level %d has %d", dir, px, q, st.Tris, level, wantTris[level])
		}
		if st.Draws != 1 || st.Levels[level] != 1 || st.Tris0 != wantTris[0] {
			t.Errorf("%s, %v px: stats %+v", dir, px, st)
		}
	}
	for i := range sizes {
		step(i, away, "receding")
	}
	for i := len(sizes) - 1; i >= 0; i-- {
		step(i, back, "returning")
	}
	if n := gpu.ErrorCount() - before; n != 0 {
		t.Errorf("%d GPU errors", n)
	}
}

// A model that moves back and forth across a threshold by less than the
// band keeps its level; without the band it changes every time.
func TestModelLODHysteresis(t *testing.T) {
	g := newLODRig(t, 0)
	m := g.sphere(true)
	run := func(px float32) (level, switches int) {
		g.begin(distFor(sphereRadius, px))
		m.Draw(g.r, sphereAt)
		return m.LODLevel(), g.r.LODStats().Switches
	}
	if l, _ := run(400); l != 0 {
		t.Fatalf("level %d at 400 px", l)
	}
	for f := 0; f < 20; f++ {
		px := float32(256 * 1.08)
		if f%2 == 1 {
			px = 256 * 0.92
		}
		if l, s := run(px); l != 0 || s != 0 {
			t.Fatalf("frame %d, %v px from level 0: level %d (%d switches), want 0", f, px, l, s)
		}
	}
	if l, s := run(200); l != 1 || s != 1 {
		t.Fatalf("at 200 px: level %d, %d switches; want level 1 by one switch", l, s)
	}
	for f := 0; f < 20; f++ {
		px := float32(256 * 0.92)
		if f%2 == 1 {
			px = 256 * 1.08
		}
		if l, s := run(px); l != 1 || s != 0 {
			t.Fatalf("frame %d, %v px from level 1: level %d (%d switches), want 1", f, px, l, s)
		}
	}
	m.SetLODHysteresis(0)
	changes := 0
	for f := 0; f < 20; f++ {
		px := float32(256 * 0.92)
		if f%2 == 1 {
			px = 256 * 1.08
		}
		_, s := run(px)
		changes += s
	}
	if changes < 19 {
		t.Errorf("without the band: %d changes in 20 frames across the threshold, want one a frame", changes)
	}
	t.Logf("±8%% round 256 px for 20 frames: 0 changes with the 15%% band, %d without", changes)
}

// A model drawn at several places in a frame keeps a level for each.
func TestModelLODPerDraw(t *testing.T) {
	g := newLODRig(t, 0)
	m := g.sphere(true)
	near, far := distFor(sphereRadius, 400), distFor(sphereRadius, 60)
	for f := 0; f < 4; f++ {
		g.begin(near)
		m.Draw(g.r, sphereAt)
		m.Draw(g.r, core.Mat4Translate(core.V3(0, 1, -(far-near))))
		st := g.r.LODStats()
		if st.Draws != 2 || st.Levels[0] != 1 || st.Levels[2] != 1 {
			t.Fatalf("frame %d: %+v, want one draw at level 0 and one at level 2", f, st)
		}
		if f > 0 && st.Switches != 0 {
			t.Errorf("frame %d: %d switches between draws that did not move", f, st.Switches)
		}
		if st.Tris != 48*48+12*12 {
			t.Errorf("frame %d: %d triangles", f, st.Tris)
		}
	}
}

// ForceLOD, the model's and the renderer's bias, the thresholds, and an
// orthographic camera (whose distance plays no part).
func TestModelLODForceBiasOrtho(t *testing.T) {
	g := newLODRig(t, 0)
	m := g.sphere(true)
	level := func(px float32) int {
		g.begin(distFor(sphereRadius, px))
		m.Draw(g.r, sphereAt)
		return m.LODLevel()
	}
	for _, f := range []int{2, 1, 0, 7} {
		m.ForceLOD(f)
		if got, want := level(500), min(f, 2); got != want {
			t.Errorf("forced %d: level %d, want %d", f, got, want)
		}
		if q, want := g.queuedTris(), m.LODTris(min(f, 2)); q != want {
			t.Errorf("forced %d: %d triangles queued, want %d", f, q, want)
		}
	}
	m.ForceLOD(-1)
	if got := level(500); got != 0 {
		t.Errorf("back to selection by size: level %d at 500 px", got)
	}
	// 300 px halved is 150, level 1; a quarter is 75, level 2. (Nearer
	// than the sphere's radius the size is infinite, whatever the bias.)
	g.r.LODBias = 0.5
	if got := level(300); got != 1 {
		t.Errorf("renderer bias 0.5 at 300 px: level %d, want 1", got)
	}
	m.SetLODBias(0.5)
	if got := level(300); got != 2 {
		t.Errorf("renderer bias 0.5 and model bias 0.5 at 300 px: level %d, want 2", got)
	}
	m.SetLODBias(8)
	if got := level(300); got != 0 {
		t.Errorf("renderer bias 0.5 and model bias 8 at 300 px: level %d, want 0", got)
	}
	if got := level(1000); got != 0 {
		t.Errorf("inside the bounding sphere: level %d, want 0", got)
	}
	g.r.LODBias = 0
	m.SetLODBias(1)
	if err := m.SetLODThresholds(100, 200); err == nil {
		t.Error("ascending thresholds were taken")
	}
	if err := m.SetLODThresholds(100); err == nil {
		t.Error("one threshold for three levels was taken")
	}
	if err := m.SetLODThresholds(600, 50); err != nil {
		t.Fatal(err)
	}
	if got := level(400); got != 1 {
		t.Errorf("thresholds 600 and 50 at 400 px: level %d, want 1", got)
	}
	if err := m.SetLODThresholds(256, 128); err != nil {
		t.Fatal(err)
	}
	// Orthographic: the view is H units high over lodH pixels, so the
	// sphere is 2·radius/H·lodH pixels whatever the distance.
	for _, c := range []struct {
		height float32
		want   int
	}{{2, 0}, {5, 1}, {12, 2}} {
		g.ortho = c.height
		m.ForceLOD(0)
		level(100) // from level 0 each time
		m.ForceLOD(-1)
		for _, px := range []float32{600, 60} { // "distances": no effect
			g.begin(distFor(sphereRadius, px))
			m.Draw(g.r, sphereAt)
			size := g.r.lodProjectedSize(core.V3(0, 1, 0), sphereRadius)
			if want := 2 * sphereRadius / c.height * lodH; math32.Abs(size-want) > 0.01*want {
				t.Errorf("orthographic, %v high: %v px, want %v", c.height, size, want)
			}
			if got := m.LODLevel(); got != c.want {
				t.Errorf("orthographic, %v high (%.0f px): level %d, want %d", c.height, size, got, c.want)
			}
		}
	}
	g.ortho = 0
	// The perspective size is the one the test's distances assume.
	g.begin(distFor(sphereRadius, 256))
	if size := g.r.lodProjectedSize(core.V3(0, 1, 0), sphereRadius); math32.Abs(size-256) > 0.5 {
		t.Errorf("perspective: %v px at the distance for 256", size)
	}
}

// At the distances where the level changes, the picture with the coarser
// level is within lodSwitchTolerance of the picture with level 0.
const lodSwitchTolerance = 1.0 // mean absolute difference, 8-bit steps

func TestModelLODSwitchPixels(t *testing.T) {
	for _, path := range []struct {
		name    string
		tonemap int
	}{{"legacy", 0}, {"material", TonemapHDR}} {
		g := newLODRig(t, path.tonemap)
		m := g.sphere(true)
		for want, px := range map[int]float32{1: 256 * (1 - DefaultLODHysteresis), 2: 128 * (1 - DefaultLODHysteresis)} {
			d := distFor(sphereRadius, px*0.999)
			shot := func(force int) []byte {
				m.ForceLOD(force)
				g.begin(d)
				m.Draw(g.r, sphereAt)
				g.render()
				return g.pixels()
			}
			ref := shot(0)
			prev := shot(want - 1)
			// By size, from the level before: the change happens here.
			m.ForceLOD(-1)
			g.begin(d)
			m.Draw(g.r, sphereAt)
			g.render()
			if got := m.LODLevel(); got != want {
				t.Fatalf("%s: level %d at %.1f px from level %d, want %d", path.name, got, px, want-1, want)
			}
			pix := g.pixels()
			lit := 0
			for i := 0; i < len(ref); i += 4 {
				if int(ref[i])+int(ref[i+1])+int(ref[i+2]) > 90 {
					lit++
				}
			}
			if lit < len(ref)/4/4 {
				t.Fatalf("%s: %d of %d pixels lit: the scene is not drawn", path.name, lit, len(ref)/4)
			}
			mad, step := meanAbsDiff(ref, pix), meanAbsDiff(prev, pix)
			n, worst := pixelDiff(ref, pix, 8)
			t.Logf("%s: level %d at %.1f px (%.1f units): mean abs difference %.3f from level 0, %.3f from level %d; %d of %d pixels differ by more than 8 (worst %d)",
				path.name, want, px, d, mad, step, want-1, n, len(ref)/4, worst)
			if mad > lodSwitchTolerance {
				t.Errorf("%s: level %d at its switch distance differs from level 0 by %.3f, tolerance %v", path.name, want, mad, lodSwitchTolerance)
			}
		}
	}
}

// A model with levels, drawn at level 0, is the model without them, byte
// for byte; so is an instance of it. (A model without levels takes none of
// the level paths: TestMaterialIdentity's hashes hold that across this
// change.)
func TestModelLODLevel0Identity(t *testing.T) {
	for _, tonemap := range []int{0, TonemapHDR} {
		g := newLODRig(t, tonemap)
		plain, lod := g.sphere(false), g.sphere(true)
		inst := lod.Instance(g.r)
		t.Cleanup(inst.Release)
		shot := func(m *Model, d float32) []byte {
			g.r.InvalidateShadows()
			g.begin(d)
			m.Draw(g.r, sphereAt)
			g.render()
			return g.pixels()
		}
		d := distFor(sphereRadius, 400)
		want := shot(plain, d)
		if n := diffBytes(want, shot(lod, d)); n != 0 {
			t.Errorf("tonemap %d: with levels, at level 0: %d bytes differ from the model without", tonemap, n)
		}
		if n := diffBytes(want, shot(inst, d)); n != 0 {
			t.Errorf("tonemap %d: an instance at level 0: %d bytes differ", tonemap, n)
		}
		far := distFor(sphereRadius, 60)
		lod.ForceLOD(0)
		if n := diffBytes(shot(plain, far), shot(lod, far)); n != 0 {
			t.Errorf("tonemap %d: forced to level 0 far away: %d bytes differ", tonemap, n)
		}
		lod.ForceLOD(-1)
		// The instance chooses for itself.
		lod.ForceLOD(2)
		g.begin(d)
		lod.Draw(g.r, sphereAt)
		inst.Draw(g.r, sphereAt)
		if lod.LODLevel() != 2 || inst.LODLevel() != 0 {
			t.Errorf("base forced to 2, instance by size: levels %d and %d", lod.LODLevel(), inst.LODLevel())
		}
	}
}

// The depth maps are drawn again exactly when the level they hold changes:
// not while the camera moves within a level or inside the band, once at
// the change (in that frame, so the main pass never reads the old level's
// depths), and with ShadowLODBias 1 not at a change of the drawn level
// that leaves the casting level as it was.
func TestModelLODShadowCache(t *testing.T) {
	for _, path := range []struct {
		name    string
		tonemap int
	}{{"legacy", 0}, {"material", TonemapHDR}} {
		g := newLODRig(t, path.tonemap)
		g.spot = path.tonemap == TonemapHDR // a spot's map is drawn from material draws
		m := g.sphere(true)
		passes := []int{maskSun}
		if g.spot {
			passes = append(passes, maskSpot)
		}
		var last []byte
		frame := func(what string, px float32, level int, redrawn bool) {
			t.Helper()
			before := g.r.sc.drawn
			g.begin(distFor(sphereRadius, px))
			m.Draw(g.r, sphereAt)
			g.render()
			last = g.pixels()
			if got := m.LODLevel(); got != level {
				t.Fatalf("%s, %s: level %d, want %d", path.name, what, got, level)
			}
			for _, p := range passes {
				if got := g.r.sc.drawn[p] != before[p]; got != redrawn {
					t.Errorf("%s, %s (pass %d): depth map drawn again = %v, want %v", path.name, what, p, got, redrawn)
				}
			}
		}
		frame("first frame", 400, 0, true)
		frame("nothing moved", 400, 0, false)
		frame("camera nearer, same level", 430, 0, false)
		frame("into the band", 265, 0, false)
		frame("across the threshold inside the band", 240, 0, false)
		frame("back", 265, 0, false)
		frame("below the band: level 1", 200, 1, true)
		atSwitch := last
		frame("level 1 again", 200, 1, false)
		if n := diffBytes(atSwitch, last); n != 0 {
			t.Errorf("%s: the frame of the change differs from the next in %d bytes: its shadows were not of the new level", path.name, n)
		}
		frame("level 1, camera moved", 180, 1, false)
		frame("back across inside the band", 270, 1, false)
		same := last

		// Shadows one level coarser.
		g.r.ShadowLODBias = 1
		frame("shadows from level 2", 270, 1, true)
		coarse := last
		frame("shadows from level 2 again", 270, 1, false)
		frame("level 2: the shadows are of level 2 already", 100, 2, false)
		frame("level 1 again", 200, 1, false)
		g.r.ShadowLODBias = 0
		frame("shadows from the drawn level", 200, 1, true)
		n, worst := pixelDiff(same, coarse, 8)
		t.Logf("%s: level 1 lit by level 2's shadows: mean abs difference %.3f from its own shadows; %d of %d pixels differ by more than 8 (worst %d)",
			path.name, meanAbsDiff(same, coarse), n, len(same)/4, worst)
		sc := g.r.sc
		t.Logf("%s: sun's map drawn %d times and left %d", path.name, sc.drawn[maskSun], sc.skipped[maskSun])
	}
}

// bendTube turns the tube's upper joint.
func bendTube(m *Model, angle float32) {
	m.nodes[2].Local = core.Mat4Translate(core.V3(0, 1, 0)).Mul(core.Mat4RotateZ(angle))
	m.updateWorlds()
}

// A skinned model's levels are deformed by its skeleton on both skinning
// paths; a level that comes back into use holds the current pose; picking
// tests the level drawn; the mover rectangles are level 0's whatever is
// drawn; instances choose for themselves.
func TestModelLODSkinned(t *testing.T) {
	for _, gpuPath := range []bool{true, false} {
		name := map[bool]string{true: "GPU skinning", false: "CPU skinning"}[gpuPath]
		restore := swapGPUSkinning(gpuPath)
		g := newLODRig(t, 0)
		g.centre = core.V3(0, 1.1, 0)
		tube := func(lods bool) *Model {
			m, err := g.r.BuildModel(skinnedTubeDoc(48, 32))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Release)
			if lods {
				if err := m.SetLODs(g.r, 0, []ModelLOD{docLOD(skinnedTubeDoc(24, 16)), docLOD(skinnedTubeDoc(12, 8))}); err != nil {
					t.Fatal(err)
				}
			}
			return m
		}
		m := tube(true)
		wantTris := [3]int{47 * 32 * 2, 23 * 16 * 2, 11 * 8 * 2}
		const dist = 4.5
		shot := func(x *Model) []byte {
			g.begin(dist)
			x.Draw(g.r, core.Mat4Identity())
			g.render()
			return g.pixels()
		}
		bendTube(m, 0.7)
		var pics [3][]byte
		var movers [3]moverSet
		for l := range pics {
			m.ForceLOD(l)
			pics[l] = shot(m)
			movers[l] = g.r.movers
			if m.gpuSkin != gpuPath {
				t.Fatalf("%s: the model took the other path", name)
			}
			if q := g.queuedTris(); q != wantTris[l] {
				t.Errorf("%s, level %d: %d triangles queued, want %d", name, l, q, wantTris[l])
			}
			if movers[l] != movers[0] || movers[l].n == 0 {
				t.Errorf("%s, level %d: mover rectangles %+v, level 0's %+v", name, l, movers[l], movers[0])
			}
			// Picked where the bent half is: the level drawn answers, in
			// its own triangles.
			o := core.V3(-0.4, 1.7, 5)
			hit, ok := g.r.Pick(o, core.V3(0, 0, -1))
			if !ok {
				t.Errorf("%s, level %d: the bent tube was not picked", name, l)
			} else if hit.Triangle >= wantTris[l] || math32.Abs(hit.T-(5-0.25)) > 0.12 {
				t.Errorf("%s, level %d: picked triangle %d of %d at %.3f", name, l, hit.Triangle, wantTris[l], hit.T)
			}
			if _, ok := g.r.Pick(core.V3(0, 1.8, 5), core.V3(0, 0, -1)); ok {
				t.Errorf("%s, level %d: picked where the tube stood before it was bent", name, l)
			}
		}
		for l := 1; l < 3; l++ {
			mad := meanAbsDiff(pics[0], pics[l])
			t.Logf("%s: level %d (%d triangles) in the bent pose: mean abs difference %.3f from level 0 (%d)", name, l, wantTris[l], mad, wantTris[0])
			if mad > lodSwitchTolerance {
				t.Errorf("%s: level %d differs from level 0 by %.3f in the same pose", name, l, mad)
			}
		}
		// The pose shows: straight is another picture.
		m.ForceLOD(2)
		bendTube(m, 0)
		straight := shot(m)
		if mad := meanAbsDiff(straight, pics[2]); mad < 4*lodSwitchTolerance {
			t.Errorf("%s: level 2 bent and straight differ by %.3f: the level is not skinned", name, mad)
		}
		// A level last drawn in another pose: level 1 was drawn bent 0.7,
		// the model was straightened at level 2, and is now bent the other
		// way and drawn at level 1. A model that only ever drew that pose
		// at level 1 gives the same picture.
		bendTube(m, -0.5)
		m.ForceLOD(1)
		got := shot(m)
		fresh := tube(true)
		fresh.ForceLOD(1)
		bendTube(fresh, -0.5)
		if n := diffBytes(got, shot(fresh)); n != 0 {
			t.Errorf("%s: level 1, back in use after the pose changed, differs in %d bytes from a model first drawn so", name, n)
		}
		// An instance has its own pose and its own level.
		inst := m.Instance(g.r)
		t.Cleanup(inst.Release)
		bendTube(inst, 0.7)
		inst.ForceLOD(2)
		if n := diffBytes(shot(inst), pics[2]); n != 0 {
			t.Errorf("%s: an instance at level 2, bent 0.7, differs in %d bytes from the base drawn so", name, n)
		}
		if n := diffBytes(shot(m), got); n != 0 {
			t.Errorf("%s: the base changed (%d bytes) when its instance was drawn", name, n)
		}
		if !gpuPath {
			// The CPU path's fade is of the level drawn (the tube shares
			// its vertices, so the dissolve punches nothing out of it and
			// the fade shows as the dimmed colour), and the level is as it
			// was afterwards.
			m.ForceLOD(1)
			intact := shot(m)
			g.begin(dist)
			m.DrawFaded(g.r, core.Mat4Identity(), 0.4)
			g.render()
			if q := g.queuedTris(); q != wantTris[1] {
				t.Errorf("%s: dissolved at level 1: %d triangles queued, want %d", name, q, wantTris[1])
			}
			if n := diffBytes(intact, g.pixels()); n == 0 {
				t.Errorf("%s: level 1 faded to 0.4 is the intact picture", name)
			}
			if n := diffBytes(intact, shot(m)); n != 0 {
				t.Errorf("%s: level 1 after a dissolve differs in %d bytes from before it", name, n)
			}
		}
		// Levels made by the simplifier keep the skeleton.
		gen := tube(false)
		if err := gen.GenerateLODs(g.r, nil); err != nil {
			t.Fatal(err)
		}
		if gen.LODLevels() < 3 {
			t.Fatalf("%s: GenerateLODs made %d levels", name, gen.LODLevels())
		}
		bendTube(gen, 0.7)
		for l := 1; l < gen.LODLevels(); l++ {
			gen.ForceLOD(l)
			mad := meanAbsDiff(pics[0], shot(gen))
			t.Logf("%s: generated level %d (%d triangles): mean abs difference %.3f from level 0", name, l, gen.LODTris(l), mad)
			if gen.LODTris(l) >= gen.LODTris(l-1) {
				t.Errorf("%s: generated level %d has %d triangles, level %d %d", name, l, gen.LODTris(l), l-1, gen.LODTris(l-1))
			}
			if mad > 2*lodSwitchTolerance {
				t.Errorf("%s: generated level %d differs from level 0 by %.3f in the same pose", name, l, mad)
			}
		}
		// What cannot share the skeleton is refused.
		bad := docLOD(skinnedTubeDoc(12, 8))
		bad.Joints = nil
		if err := m.SetLODs(g.r, 0, []ModelLOD{bad}); err == nil {
			t.Errorf("%s: a level without joints was taken for a skinned primitive", name)
		}
		bad = docLOD(skinnedTubeDoc(12, 8))
		bad.Joints = append([][4]uint16(nil), bad.Joints...)
		bad.Joints[3] = [4]uint16{9, 0, 0, 0}
		if err := m.SetLODs(g.r, 0, []ModelLOD{bad}); err == nil {
			t.Errorf("%s: a level naming a joint the skin does not have was taken", name)
		}
		if m.LODLevels() != 3 {
			t.Errorf("%s: a refused level changed the model's levels to %d", name, m.LODLevels())
		}
		restore()
	}
}

// The cooked path end to end: a .glb cooked by LODCooker through
// content.Cook, its lods.bin attached to the model built from the same
// file, drawn at distances.
func TestModelLODCooked(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	glb := sphereGLB(64)
	if err := os.WriteFile(filepath.Join(src, "rock.glb"), glb, 0o644); err != nil {
		t.Fatal(err)
	}
	man, err := content.Cook(src, out, content.Options{NoMetaWrite: true, Cookers: []content.Cooker{LODCooker{}}})
	if err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(filepath.Join(out, man.Entries[0].Outputs[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	levels, err := DecodeLODs(bin)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(glb, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := newLODRig(t, 0)
	m, err := g.r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	if err := m.SetCookedLODs(g.r, levels); err != nil {
		t.Fatal(err)
	}
	if m.LODLevels() != len(levels) {
		t.Fatalf("%d levels on the model, %d cooked", m.LODLevels(), len(levels))
	}
	lastTris := 1 << 30
	for l, px := range []float32{400, 190, 95, 40} {
		d := distFor(sphereRadius, px)
		g.begin(d)
		m.Draw(g.r, sphereAt)
		st := g.r.LODStats()
		g.render()
		t.Logf("cooked rock.glb: %3.0f px at %5.1f units: level %d, %d triangles", px, d, m.LODLevel(), st.Tris)
		if m.LODLevel() != l || st.Tris != levels[l].Tris() || st.Tris >= lastTris {
			t.Errorf("%v px: level %d with %d triangles, want level %d with %d", px, m.LODLevel(), st.Tris, l, levels[l].Tris())
		}
		lastTris = st.Tris
	}
	// The picture far away is the level-0 picture within the tolerance.
	shot := func(force int) []byte {
		m.ForceLOD(force)
		g.begin(distFor(sphereRadius, 60))
		m.Draw(g.r, sphereAt)
		g.render()
		return g.pixels()
	}
	if mad := meanAbsDiff(shot(0), shot(-1)); mad > lodSwitchTolerance {
		t.Errorf("cooked level %d at 60 px differs from level 0 by %.3f", m.LODLevel(), mad)
	}
	// Cooked from another file, or for a model it cannot serve: refused.
	other, err := g.r.BuildModel(sphereDoc(48))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Release)
	if err := other.SetCookedLODs(g.r, levels); err == nil {
		t.Error("levels cooked from another mesh were taken")
	}
}

// Choosing a level allocates nothing: a frame's draws of a model with
// levels cost what the same draws of a model without them do.
func TestModelLODAllocs(t *testing.T) {
	g := newLODRig(t, 0)
	plain, lod := g.sphere(false), g.sphere(true)
	measure := func(m *Model) float64 {
		draw := func() {
			g.begin(distFor(sphereRadius, 150))
			for i := 0; i < 8; i++ {
				m.Draw(g.r, core.Mat4Translate(core.V3(float32(i), 1, 0)))
			}
		}
		draw()
		draw()
		return testing.AllocsPerRun(50, draw)
	}
	a, b := measure(plain), measure(lod)
	t.Logf("eight draws of a model: %.0f allocs without levels, %.0f with", a, b)
	if b > a {
		t.Errorf("a model with levels: %.0f allocs for eight draws, %.0f without levels", b, a)
	}
}
