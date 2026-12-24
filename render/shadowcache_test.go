//go:build !js

package render

import (
	"bytes"
	"testing"
	"time"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// cacheScene is a floor under the sun, two shadow-casting spot lights side
// by side and the sky map, with a field of cubes: some under the left
// lamp, some under the right one, the rest under neither.
type cacheScene struct {
	t           *testing.T
	dev         *gpu.Device
	q           *gpu.Queue
	r           *Renderer3D
	target      *gpu.Texture
	view, dview *gpu.TextureView
	grey, red   *Material
	spots       []SpotLight
	eye, look   core.Vec3
	sun         core.Vec3
	area        core.Vec3
	radius      float32

	// What shoot gathered: each shot's picture and the depth passes its
	// Render drew ("S01K": the sun, spot slots 0 and 1, the sky).
	pix  [][]byte
	drew []string
}

const cacheW = 192

func newCacheScene(t *testing.T) *cacheScene {
	t.Helper()
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Ambient = RGBA{R: 0.03, G: 0.03, B: 0.03, A: 1}
	fs.Sun = RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}
	fs.Wetness = 0.6 // the sky map is drawn
	r.SetFrameSettings(fs)
	target, view, dview, release := drawTargets(dev, cacheW, cacheW)
	t.Cleanup(release)
	s := &cacheScene{t: t, dev: dev, q: q, r: r, target: target, view: view, dview: dview,
		grey:   &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 1},
		red:    &Material{Color: RGBA{R: 0.8, G: 0.2, B: 0.1, A: 1}, Roughness: 0.7},
		eye:    core.V3(0, 16, 18),
		sun:    core.V3(-0.4, -1, -0.3),
		radius: 16,
	}
	t.Cleanup(s.grey.Release)
	t.Cleanup(s.red.Release)
	white := RGBA{R: 1, G: 1, B: 1, A: 1}
	s.spots = []SpotLight{
		{Pos: core.V3(-5, 8, 0), Dir: core.V3(0, -1, 0), Color: white, Energy: 60, Range: 20, Angle: 0.5, Shadow: true},
		{Pos: core.V3(5, 8, 0), Dir: core.V3(0, -1, 0), Color: white, Energy: 60, Range: 20, Angle: 0.5, Shadow: true},
	}
	return s
}

// begin starts a frame from the scene's camera, sun and lamps.
func (s *cacheScene) begin() {
	s.beginFrom(s.eye, s.look)
}

func (s *cacheScene) beginFrom(eye, look core.Vec3) {
	vp := core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(eye, look, core.V3(0, 1, 0)))
	s.r.SetShadowArea(s.area, s.radius)
	s.r.SetSpotLights(s.spots)
	s.r.Begin(vp, s.sun, eye)
}

// static queues the floor and n cubes on a grid over it.
func (s *cacheScene) static(n int) {
	cube := s.r.CubeMesh()
	s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(60, 1, 60))), s.grey)
	side := 1
	for side*side < n {
		side++
	}
	for i := 0; i < n; i++ {
		x := (float32(i%side)/float32(side) - 0.5) * 24
		z := (float32(i/side)/float32(side) - 0.5) * 24
		m := s.grey
		if i%3 == 0 {
			m = s.red
		}
		s.r.DrawMaterial(cube, core.Mat4Translate(core.V3(x, 0.4, z)).Mul(core.Mat4Scale(core.V3(0.5, 0.8, 0.5))), m)
	}
}

// mover queues a slab that hangs under the left lamp only, at a place that
// depends on the frame.
func (s *cacheScene) mover(frame int) {
	x := -5 + 1.5*math32.Sin(float32(frame)*0.9)
	s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(x, 3, 0)).Mul(core.Mat4Scale(core.V3(1, 0.2, 1))), s.red)
}

// render records and submits the frame, and returns what it cost in
// encoding calls: draws and render passes.
func (s *cacheScene) render() (draws, passes int64) {
	return s.renderTo(s.view, s.dview)
}

func (s *cacheScene) renderTo(view, dview *gpu.TextureView) (draws, passes int64) {
	d0, _, _, _, _, _, p0 := gpu.CallStats()
	enc := s.dev.CreateCommandEncoder()
	if err := s.r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
		s.t.Fatal(err)
	}
	s.q.Submit(enc.Finish())
	d1, _, _, _, _, _, p1 := gpu.CallStats()
	return d1 - d0, p1 - p0
}

func (s *cacheScene) pixels() []byte {
	return s.pixelsOf(s.target)
}

func (s *cacheScene) pixelsOf(target *gpu.Texture) []byte {
	pix, err := s.dev.ReadTexture(s.q, target, cacheW, cacheW)
	if err != nil {
		s.t.Fatal(err)
	}
	return pix
}

// shoot renders the frame, reads it back and notes which depth passes were
// drawn for it.
func (s *cacheScene) shoot() {
	s.shootTo(s.target, s.view, s.dview)
}

func (s *cacheScene) shootTo(target *gpu.Texture, view, dview *gpu.TextureView) {
	before := s.r.sc.drawn
	s.renderTo(view, dview)
	s.pix = append(s.pix, s.pixelsOf(target))
	d := ""
	for p, name := range [shadowPasses]string{"S", "0", "1", "2", "3", "K"} {
		if s.r.sc.drawn[p] != before[p] {
			d += name
		}
	}
	s.drew = append(s.drew, d)
}

// What the depth passes cost per frame in a scene of the sun, two spot
// lamps and the sky map: with nothing moving, and with one slab moving
// under one lamp. The main pass draws every item once (nothing is culled
// from it here), so the rest of a frame's draws are the depth passes'.
func TestShadowPassCounts(t *testing.T) {
	const cubes = 400
	for _, c := range []struct {
		name  string
		mover bool
	}{{"static", false}, {"one caster moving under one lamp", true}} {
		var per [2]float64
		for mode, off := range []bool{true, false} {
			s := newCacheScene(t)
			s.r.noShadowCache = off
			var draws int64
			const frames = 6
			for f := 0; f < frames; f++ {
				s.begin()
				s.static(cubes)
				if c.mover {
					s.mover(f)
				}
				items := int64(s.r.Draws())
				d, _ := s.render()
				if f == 0 {
					continue // the first frame draws everything
				}
				draws += d - items
			}
			per[mode] = float64(draws) / (frames - 1)
			sc := &s.r.sc
			t.Logf("%s, cache off=%v: %.1f depth-pass draws a frame (%d items); passes drawn/skipped over %d frames: sun %d/%d, left lamp %d/%d, right lamp %d/%d, sky %d/%d",
				c.name, off, per[mode], s.r.Draws(), frames,
				sc.drawn[maskSun], sc.skipped[maskSun], sc.drawn[maskSpot], sc.skipped[maskSpot],
				sc.drawn[maskSpot+1], sc.skipped[maskSpot+1], sc.drawn[maskSky], sc.skipped[maskSky])
		}
		if !c.mover && per[1] != 0 {
			t.Errorf("%s: %.1f depth-pass draws a frame with the cache, want none", c.name, per[1])
		}
		if c.mover && !(per[1] < per[0]) {
			t.Errorf("%s: %.1f depth-pass draws a frame with the cache, %.1f without", c.name, per[1], per[0])
		}
	}
}

// What the signatures cost: 2,000 material draws, the sun, two lamps and
// the sky map, nothing allocated.
func TestShadowSignatureCost(t *testing.T) {
	s := newCacheScene(t)
	for f := 0; f < 3; f++ {
		s.begin()
		s.static(1999)
		s.render()
	}
	s.begin()
	s.static(1999)
	s.r.orderDraws()
	const runs = 200
	start := time.Now()
	for i := 0; i < runs; i++ {
		s.r.shadowSignatures()
	}
	per := time.Since(start) / runs
	allocs := testing.AllocsPerRun(20, s.r.shadowSignatures)
	// The culling in it is not new: the passes' loops did it before.
	start = time.Now()
	out := 0
	for i := 0; i < runs; i++ {
		for _, vp := range []*core.Mat4{&s.r.lastLightVP, &s.r.lights.SpotVP[0], &s.r.lights.SpotVP[1], &s.r.lastRainVP} {
			for k := range s.r.mitems {
				it := &s.r.mitems[k]
				if outsideLight(vp, it.mesh.bmin, it.mesh.bmax, &it.model) {
					out++
				}
			}
		}
	}
	cull := time.Since(start) / runs
	// The hashing alone: each item's record, then a word per item and pass.
	start = time.Now()
	var sink uint64
	for i := 0; i < runs; i++ {
		for k := range s.r.mitems {
			it := &s.r.mitems[k]
			h := sigMesh(1, it.mesh)
			h = sigMix(h, uint64(it.count))
			h = sigFloats(h, s.r.minst[it.base].rows[:])
			h = sigMix(h, 0)
			for p := 0; p < 4; p++ {
				sink += sigSpread(h)
			}
		}
	}
	t.Logf("the hashing alone: %v a frame (%x)", time.Since(start)/runs, sink&0xff)
	t.Logf("signatures of 4 passes over %d draws: %v a frame (of which the culling the passes did before: %v), %.0f allocs; %d of %d item-passes culled",
		s.r.Draws(), per, cull, allocs, out/runs, 4*len(s.r.mitems))
	if allocs != 0 {
		t.Errorf("the signatures allocate: %.0f a frame", allocs)
	}
	s.render()
	// What a frame's Render and Submit take with every pass drawn, and
	// with none.
	for _, off := range []bool{true, false} {
		s.r.noShadowCache = off
		var total time.Duration
		const frames = 30
		for f := 0; f < frames+3; f++ {
			s.begin()
			s.static(1999)
			start := time.Now()
			s.render()
			if f >= 3 {
				total += time.Since(start)
			}
		}
		t.Logf("Render and Submit, cache off=%v: %v a frame", off, total/frames)
	}
}

// What the signatures cost with casters skinned on the GPU, which they do
// at the default (no budget set): 600 draws of a figure of 64 joints
// against 600 unskinned draws, six passes. A skinned draw's posed bounds
// (meshPick.posedBounds: a box for every joint, each carried by its
// matrix) are worked out for every draw in every frame, also where the
// palette's hash comes from the memo; the test times that part by itself.
// Nothing is allocated. The times are the fastest of five batches, so
// that a burst of other work on the machine does not decide them, and the
// one bound is generous: 60 µs a skinned draw, seventeen times the 3.3 to
// 3.5 µs measured on the laptop (Core Ultra 7 356H, 2026-12-24, an editor
// open beside the test: CPU at 10 to 32 %, the GPU's 3D engines at 4 to
// 10 %). It is there for a gross regression only: with the posed bounds
// worked out sixty times a draw the test fails (104 µs a draw), with
// thirty times it still passes (51 µs). It passed on CI's Linux runner
// (run 51532876289; the log has no figure for it).
func TestShadowSignatureCostSkinned(t *testing.T) {
	t.Cleanup(swapGPUSkinning(true))
	const draws, batches, runs = 600, 5, 20
	fastest := func(f func()) time.Duration {
		best := time.Duration(1 << 62)
		for b := 0; b < batches; b++ {
			start := time.Now()
			for i := 0; i < runs; i++ {
				f()
			}
			best = min(best, time.Since(start)/runs)
		}
		return best
	}
	per := func(skinned bool) (sigs, bounds time.Duration, allocs float64) {
		s := newBudgetScene(t)
		s.r.ModelMaterials = true
		m, err := s.r.BuildModel(reviewChainDoc(64))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		queue := func() {
			s.begin()
			s.field()
			for i := 0; i < draws; i++ {
				at := core.Mat4Translate(core.V3(float32(i%30)-15, 0, float32(i/30)-10))
				if skinned {
					m.Draw(s.r, at)
				} else {
					s.r.DrawMaterial(s.r.CubeMesh(), at, s.grey)
				}
			}
		}
		for f := 0; f < 3; f++ {
			queue()
			s.render()
		}
		queue()
		s.r.orderDraws()
		sigs = fastest(s.r.shadowSignatures)
		allocs = testing.AllocsPerRun(20, s.r.shadowSignatures)
		// The posed bounds and the tests against the lights' volumes alone,
		// as sigSkinned makes them.
		skinnedItems, out := 0, 0
		bounds = fastest(func() {
			skinnedItems = 0
			for k := range s.r.mitems {
				it := &s.r.mitems[k]
				if it.spal == nil {
					continue
				}
				skinnedItems++
				inst := &s.r.minst[it.base]
				mesh := shadowMesh(it.mesh, it.caster)
				lo, hi := mesh.pickState().posedBounds(mesh, s.r.pickPalette(it.spal, int(inst.palette)))
				model := inst.model()
				if outsideLight(&s.r.lastLightVP, lo, hi, &model) {
					out++
				}
				for k := 0; k < s.r.spotShadows; k++ {
					if outsideLight(&s.r.lights.SpotVP[k], lo, hi, &model) {
						out++
					}
				}
			}
		})
		if skinned && skinnedItems != draws {
			t.Fatalf("%d of the %d figures are skinned material draws: the measure is not of skinned casters", skinnedItems, draws)
		}
		s.render()
		return sigs, bounds, allocs
	}
	plain, _, pa := per(false)
	skin, bounds, sa := per(true)
	t.Logf("shadowSignatures, six passes, %d draws: unskinned %v (%.0f allocs); a 64-joint figure %v (%.0f allocs), %.1f×, of which the posed bounds and the volume tests %v; %.1f µs a skinned draw",
		draws, plain, pa, skin, sa, float64(skin)/float64(plain), bounds, float64(skin.Microseconds())/draws)
	if pa != 0 || sa != 0 {
		t.Errorf("the signatures allocate: %.0f a frame unskinned, %.0f skinned", pa, sa)
	}
	if limit := draws * 60 * time.Microsecond; skin > limit {
		t.Errorf("the signatures of %d skinned draws took %v, over the generous bound of %v", draws, skin, limit)
	}
}

// looseSlabDoc is an unskinned slab hanging 3 m up whose triangles share
// no vertices, so a CPU dissolve can punch any of them out.
func looseSlabDoc() *gltf.Document {
	var p gltf.Primitive
	p.Material = -1
	const n = 8
	for i := 0; i < n*n; i++ {
		x, z := float32(i%n)*0.5-2, float32(i/n)*0.5-2
		c := [4]core.Vec3{core.V3(x, 3, z), core.V3(x+0.5, 3, z), core.V3(x+0.5, 3, z+0.5), core.V3(x, 3, z+0.5)}
		// Both windings, so the slab casts whichever way the light looks.
		for _, tri := range [][3]int{{0, 2, 1}, {0, 3, 2}, {0, 1, 2}, {0, 2, 3}} {
			for _, k := range tri {
				p.Indices = append(p.Indices, uint32(len(p.Positions)))
				p.Positions = append(p.Positions, c[k])
				p.Normals = append(p.Normals, core.V3(0, 1, 0))
				p.UVs = append(p.UVs, core.Vec2{})
			}
		}
	}
	return &gltf.Document{
		Meshes: []gltf.Mesh{{Name: "slab", Primitives: []gltf.Primitive{p}}},
		Nodes:  []gltf.Node{{Name: "slab", Mesh: 0, Skin: -1, Local: core.Mat4Identity()}},
		Roots:  []int{0},
	}
}

// cacheCase is one run of frames: setup builds what the frames need and
// returns the frame, which begins, queues and shoots (once, or once per
// view). want is the depth passes each shot must draw with the cache on.
type cacheCase struct {
	name   string
	frames int
	setup  func(t *testing.T, s *cacheScene) func(f int)
	want   []string
	// moved: a shot that redraws a map shows a picture different from the
	// shot before, so the frames compared are not all one picture.
	moved bool
}

// Every frame of every run is the same picture, byte for byte, with the
// cache as without it, and the cache draws a depth pass exactly where
// something its map is made from changed.
func TestShadowCacheIdentity(t *testing.T) {
	holes := func(s *cacheScene, a byte) *Image3D {
		img := s.r.NewImage3D(2, 1, []byte{200, 200, 200, a, 200, 200, 200, 255})
		s.t.Cleanup(img.Release)
		return img
	}
	barModel := func(t *testing.T, s *cacheScene, doc *gltf.Document) *Model {
		m, err := s.r.BuildModel(doc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Release)
		return m
	}
	skinned := func(gpuPath, material bool) func(t *testing.T, s *cacheScene) func(f int) {
		return func(t *testing.T, s *cacheScene) func(f int) {
			t.Cleanup(swapGPUSkinning(gpuPath))
			if material {
				// An HDR camera sends every model item down the material path.
				fs := s.r.FrameSettingsOf()
				fs.Tonemap = TonemapHDR
				s.r.SetFrameSettings(fs)
			}
			m := barModel(t, s, skinnedBarDoc())
			at := core.Mat4Translate(core.V3(0, 0, 4)).Mul(core.Mat4Scale(core.V3(2, 2, 2)))
			return func(f int) {
				if f != 3 { // frame 3 holds the pose
					bend(m, 0.3*float32(f))
				}
				s.begin()
				s.static(30)
				m.Draw(s.r, at)
				s.shoot()
			}
		}
	}
	all := "S01K"
	cases := []cacheCase{
		{name: "static", frames: 5, want: []string{all, "", "", "", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					s.begin()
					s.static(60)
					s.shoot()
				}
			}},
		{name: "a caster moving under one lamp", frames: 5, moved: true, want: []string{all, "S0K", "S0K", "S0K", "S0K"},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					s.begin()
					s.static(60)
					s.mover(f)
					s.shoot()
				}
			}},
		{name: "a caster moving outside the sun's volume", frames: 4, want: []string{all, "0K", "0K", "0K"},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				// The sun's volume stands to the right of the left lamp.
				s.area, s.radius = core.V3(8, 0, 0), 6
				return func(f int) {
					s.begin()
					s.static(60)
					s.mover(f)
					s.shoot()
				}
			}},
		{name: "the camera turning", frames: 4, want: []string{all, "", "", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					s.look = core.V3(float32(f), 0, 0)
					s.begin()
					s.static(60)
					s.shoot()
				}
			}},
		{name: "the camera moving, the sun's volume with it", frames: 5, moved: true, want: []string{all, "SK", "SK", "SK", "SK"},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					d := core.V3(0.37*float32(f), 0, 0.21*float32(f))
					s.area, s.look = d, d
					s.beginFrom(s.eye.Add(d), s.look)
					s.static(60)
					s.shoot()
				}
			}},
		{name: "a lamp moving, then the sun", frames: 5, moved: true, want: []string{all, "1", "", "S", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					if f == 1 {
						s.spots[1].Pos.X = 6
					}
					if f == 3 {
						s.sun = core.V3(0.3, -1, -0.5)
					}
					s.begin()
					s.static(60)
					s.shoot()
				}
			}},
		// (Back at alpha 1 an unskinned model's vertices are not written
		// again, with the cache or without: the map stays as it was.)
		{name: "a mesh dissolving", frames: 7, moved: true, want: []string{all, "", "S", "", "S", "", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				t.Cleanup(swapGPUSkinning(false)) // the fade is the CPU dissolve
				m := barModel(t, s, looseSlabDoc())
				alpha := []float32{1, 1, 0.7, 0.7, 0.4, 1, 1}
				return func(f int) {
					s.begin()
					s.static(30)
					m.DrawFaded(s.r, core.Mat4Translate(core.V3(0, 0, 3)), alpha[f])
					s.shoot()
				}
			}},
		// A skinned caster on the GPU: its palette is in the signature, so
		// the frame that holds the pose draws nothing. On the plain path it
		// is in the sun's pass alone; on the material path the bar also
		// stands in a corner of both lamps' (square) volumes.
		{name: "a skinned caster, GPU, plain path", frames: 5, want: []string{all, "S", "S", "", "S"}, setup: skinned(true, false)},
		{name: "a skinned caster, GPU, material path", frames: 5, want: []string{all, "S01", "S01", "", "S01"}, setup: skinned(true, true)},
		// On the CPU its vertices are rewritten when the pose moves.
		{name: "a skinned caster, CPU", frames: 5, want: []string{all, "S", "S", "", "S"}, setup: skinned(false, false)},
		{name: "a masked caster whose material changes", frames: 7, want: []string{all, "", "S0K", "", "S0K", "", "S0K"},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				a, b := holes(s, 100), holes(s, 100)
				leaf := &Material{Albedo: a, Triplanar: true, UVScale: 1.0 / 2, Roughness: 1, AlphaCutoff: 0.3}
				t.Cleanup(leaf.Release)
				return func(f int) {
					switch f {
					case 2:
						leaf.AlphaCutoff = 0.6 // the half-clear texels open
					case 4:
						leaf.Albedo = holes(s, 255) // no holes: a plain caster now
					case 5:
						s.red.Color.G = 0.6 // a plain caster's colour is not in its shadow
					case 6:
						leaf.Albedo = b
					}
					s.begin()
					s.static(60)
					s.r.DrawMaterial(s.r.CubeMesh(), core.Mat4Translate(core.V3(-5, 3, 0)).Mul(core.Mat4Scale(core.V3(2, 0.2, 2))), leaf)
					s.shoot()
				}
			}},
		{name: "the sun's map resized", frames: 5, want: []string{all, "", "S", "", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					if f == 2 {
						s.r.SetShadowMapSize(1024)
					}
					s.begin()
					s.static(60)
					s.shoot()
				}
			}},
		{name: "two views with a volume each", frames: 3, want: []string{all, "SK", "SK", "SK", "SK", "SK"},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				target, view, dview, release := drawTargets(s.dev, cacheW, cacheW)
				t.Cleanup(release)
				return func(f int) {
					s.area = core.V3(0, 0, 0)
					s.begin()
					s.static(60)
					s.shoot()
					s.area = core.V3(3, 0, 2)
					s.beginFrom(core.V3(6, 12, 14), s.area)
					s.static(60)
					s.shootTo(target, view, dview)
				}
			}},
		{name: "two views of one volume", frames: 3, want: []string{all, "", "", "", "", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				target, view, dview, release := drawTargets(s.dev, cacheW, cacheW)
				t.Cleanup(release)
				return func(f int) {
					s.beginFrom(s.eye, core.V3(0, 0, 0))
					s.static(60)
					s.shoot()
					s.beginFrom(s.eye, core.V3(4, 0, -2))
					s.static(60)
					s.shootTo(target, view, dview)
				}
			}},
		// With the left lamp's shadow off the right lamp takes slot 0; back
		// on, slot 1 still holds the right lamp's map.
		{name: "spot slots changing hands", frames: 5, moved: true, want: []string{all, "", "0", "", "0"},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					s.spots[0].Shadow = f != 2 && f != 3
					s.begin()
					s.static(60)
					s.mover(0)
					s.shoot()
				}
			}},
		// The instanced pair stands under spot 1, wholly outside spot 0's
		// cone: when one of the pair moves, spot 0's map is left as it is.
		{name: "a plain draw, an instance and a mesh changing", frames: 7, moved: true, want: []string{all, "S", "", "S1K", "", "S0K", ""},
			setup: func(t *testing.T, s *cacheScene) func(f int) {
				return func(f int) {
					s.begin()
					s.static(60)
					x := float32(0)
					if f >= 1 {
						x = 1
					}
					s.r.Draw(s.r.CubeMesh(), core.Mat4Translate(core.V3(x, 2, 6)), RGBA{R: 0.2, G: 0.6, B: 0.3, A: 1})
					inst := []core.Mat4{core.Mat4Translate(core.V3(4, 3, 0)), core.Mat4Translate(core.V3(6, 3, 1))}
					if f >= 3 {
						inst[1] = core.Mat4Translate(core.V3(6, 3, -1))
					}
					s.r.DrawInstanced(s.r.CubeMesh(), inst, s.grey)
					mesh := s.r.CubeMesh()
					if f >= 5 {
						mesh = s.r.SphereMesh()
					}
					s.r.DrawMaterial(mesh, core.Mat4Translate(core.V3(-5, 3, 1)), s.red)
					s.shoot()
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run := func(off bool) *cacheScene {
				s := newCacheScene(t)
				s.r.noShadowCache = off
				frame := c.setup(t, s)
				for f := 0; f < c.frames; f++ {
					frame(f)
				}
				return s
			}
			plain, cached := run(true), run(false)
			if len(cached.pix) != len(c.want) || len(plain.pix) != len(c.want) {
				t.Fatalf("%d shots, want %d", len(cached.pix), len(c.want))
			}
			views := len(c.want) / c.frames
			for i := range c.want {
				if !bytes.Equal(plain.pix[i], cached.pix[i]) {
					n, worst := pixelDiff(plain.pix[i], cached.pix[i], 0)
					t.Errorf("shot %d: the cached picture differs in %d channels (by up to %d)", i, n, worst)
				}
				if cached.drew[i] != c.want[i] {
					t.Errorf("shot %d: drew %q, want %q", i, cached.drew[i], c.want[i])
				}
				if i >= views && c.moved && c.want[i] != "" && bytes.Equal(plain.pix[i], plain.pix[i-views]) {
					t.Errorf("shot %d: nothing moved in the picture", i)
				}
			}
			for i, d := range plain.drew {
				if len(d) < len(c.want[i]) {
					t.Errorf("shot %d without the cache drew only %q", i, d)
				}
			}
			t.Logf("drew %q", cached.drew)
		})
	}
}

// An encoder thrown away after Render leaves the maps undrawn; told so,
// the renderer draws them all again.
func TestInvalidateShadows(t *testing.T) {
	s := newCacheScene(t)
	frame := func() {
		s.begin()
		s.static(20)
		s.shoot()
	}
	frame()
	frame()
	s.r.InvalidateShadows()
	frame()
	if s.drew[1] != "" || s.drew[2] != "S01K" {
		t.Errorf("drew %q, want the second frame to draw nothing and the third everything", s.drew)
	}
}
