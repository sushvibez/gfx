//go:build !js

package render

import (
	"bytes"
	"math/rand"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// An instanced draw is left out of a depth pass whose light its union box
// lies wholly outside of (issue 148, stage A). The tests here hold that to
// two things: the pictures are the ones the renderer drew before (the
// noInstCull switch), and the passes a set cannot reach draw none of it.

// TestUnionBoxHolds: the box holds every instance's corners, and whenever
// it lies outside a light, every instance does by the single draw's test.
func TestUnionBoxHolds(t *testing.T) {
	rng := rand.New(rand.NewSource(148))
	f := func(s float32) float32 { return (rng.Float32()*2 - 1) * s }
	culledSets := 0
	for trial := 0; trial < 4000; trial++ {
		mesh := &Mesh{bmin: core.V3(-0.5+f(0.3), -0.2+f(0.1), -1+f(0.5)), bmax: core.V3(0.5+f(0.3), 0.9+f(0.5), 1+f(0.5))}
		spread := []float32{0.5, 5, 60}[trial%3]
		at := core.V3(f(80), f(20), f(80))
		models := make([]core.Mat4, 2+rng.Intn(12))
		for i := range models {
			models[i] = core.Mat4Translate(at.Add(core.V3(f(spread), f(spread), f(spread)))).
				Mul(core.Mat4RotateY(f(3))).Mul(core.Mat4RotateX(f(3))).Mul(core.Mat4RotateZ(f(3))).
				Mul(core.Mat4Scale(core.V3(0.1+rng.Float32()*4, 0.1+rng.Float32()*4, 0.1+rng.Float32()*4)))
		}
		var ub unionBox
		if !ub.start(mesh) {
			t.Fatal("a mesh with bounds was refused")
		}
		for i := range models {
			ub.add(&models[i])
		}
		lo, hi, ok := ub.box()
		if !ok {
			t.Fatal("finite matrices made no box")
		}
		for i := range models {
			for c := 0; c < 8; c++ {
				p := mesh.bmin
				if c&1 != 0 {
					p.X = mesh.bmax.X
				}
				if c&2 != 0 {
					p.Y = mesh.bmax.Y
				}
				if c&4 != 0 {
					p.Z = mesh.bmax.Z
				}
				m := &models[i]
				w := core.V3(m[0]*p.X+m[4]*p.Y+m[8]*p.Z+m[12], m[1]*p.X+m[5]*p.Y+m[9]*p.Z+m[13], m[2]*p.X+m[6]*p.Y+m[10]*p.Z+m[14])
				if w.X < lo.X || w.Y < lo.Y || w.Z < lo.Z || w.X > hi.X || w.Y > hi.Y || w.Z > hi.Z {
					t.Fatalf("trial %d: corner %v of instance %d is outside the box %v..%v", trial, w, i, lo, hi)
				}
			}
		}
		// A spot's frustum and a sun's box, as Begin and packLights make them.
		pos := core.V3(f(80), 4+rng.Float32()*10, f(80))
		dir := core.V3(f(1), -1, f(1)).Normalize()
		lights := []core.Mat4{
			core.Mat4Perspective(1.08, 1, 0.2, 20).Mul(core.Mat4LookAt(pos, pos.Add(dir), core.V3(0, 1, 0))),
			core.Mat4Ortho(-24, 24, -24, 24, 0.1, 108).Mul(core.Mat4LookAt(pos.Sub(dir.Scale(48)), pos, core.V3(0, 1, 0))),
		}
		for l := range lights {
			if !outsideLight(&lights[l], lo, hi, &identity4) {
				continue
			}
			culledSets++
			for i := range models {
				if !outsideLight(&lights[l], mesh.bmin, mesh.bmax, &models[i]) {
					t.Fatalf("trial %d light %d: the box is outside, instance %d is not", trial, l, i)
				}
			}
		}
	}
	if culledSets < 500 {
		t.Fatalf("only %d of the sets were outside a light: the trials test little", culledSets)
	}

	// No bounds, or a matrix that is not finite: no box, so no cull.
	var ub unionBox
	if ub.start(&Mesh{bmin: core.V3(1, 1, 1), bmax: core.V3(-1, -1, -1)}) {
		t.Error("a mesh without bounds was given a box")
	}
	ub.start(&Mesh{bmin: core.V3(-1, -1, -1), bmax: core.V3(1, 1, 1)})
	bad := core.Mat4Identity()
	bad[12] = float32(nan32())
	id := core.Mat4Identity()
	ub.add(&id)
	ub.add(&bad)
	ub.add(&id)
	if _, _, ok := ub.box(); ok {
		t.Error("a NaN matrix made a box")
	}
}

func nan32() float32 {
	var z float32
	return z / z
}

// instCullView is one renderer of the pair a scenario is drawn by.
type instCullView struct {
	r           *Renderer3D
	target      *gpu.Texture
	view, dview *gpu.TextureView
	ground, mat *Material
}

const instCullSize = 192

func newInstCullView(t *testing.T, dev *gpu.Device, q *gpu.Queue, noCull bool) *instCullView {
	t.Helper()
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	v := &instCullView{r: r}
	var release func()
	v.target, v.view, v.dview, release = drawTargets(dev, instCullSize, instCullSize)
	v.ground = &Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.65, A: 1}, Roughness: 0.9}
	v.mat = &Material{Color: RGBA{R: 0.9, G: 0.4, B: 0.2, A: 1}, Roughness: 0.6}
	t.Cleanup(func() {
		v.ground.Release()
		v.mat.Release()
		release()
		r.Release()
	})
	r.noInstCull = noCull
	fs := DefaultFrameSettings()
	fs.Wetness = 0.6 // the sky map is drawn
	r.SetFrameSettings(fs)
	return v
}

var (
	instCullSun   = core.V3(-0.4, -1, -0.3)
	instCullEye   = core.V3(0, 6, 14)
	instCullSpots = []SpotLight{
		{Pos: core.V3(0, 8, 0), Dir: core.V3(0, -1, 0), Color: RGBA{R: 1, G: 1, B: 1, A: 1}, Energy: 80, Range: 20, Angle: 0.5, Shadow: true},
		{Pos: core.V3(-9, 8, 0), Dir: core.V3(0, -1, 0), Color: RGBA{R: 1, G: 0.9, B: 0.7, A: 1}, Energy: 80, Range: 20, Angle: 0.5, Shadow: true},
	}
)

// frame draws the ground and the set, and returns the picture.
func (v *instCullView) frame(t *testing.T, dev *gpu.Device, q *gpu.Queue, mesh *Mesh, set []core.Mat4) []byte {
	t.Helper()
	r := v.r
	r.SetShadowArea(core.V3(0, 0, 0), 24)
	r.SetSpotLights(instCullSpots)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 300).Mul(core.Mat4LookAt(instCullEye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	r.Begin(vp, instCullSun, instCullEye)
	r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(400, 1, 400))), v.ground)
	if len(set) > 0 {
		r.DrawInstanced(mesh, set, v.mat)
	}
	enc := dev.CreateCommandEncoder()
	if err := r.Render(enc, v.view, v.dview, gpu.Color{R: 0.1, G: 0.2, B: 0.3, A: 1}); err != nil {
		t.Fatal(err)
	}
	q.Submit(enc.Finish())
	px, err := dev.ReadTexture(q, v.target, instCullSize, instCullSize)
	if err != nil {
		t.Fatal(err)
	}
	return px
}

// instCullGrid is 25 placements, five by five and step apart about at, each
// place(i) there.
func instCullGrid(at core.Vec3, step float32, place func(i int) core.Mat4) []core.Mat4 {
	var out []core.Mat4
	for i := 0; i < 25; i++ {
		p := at.Add(core.V3(float32(i%5-2)*step, 0, float32(i/5-2)*step))
		out = append(out, core.Mat4Translate(p).Mul(place(i)))
	}
	return out
}

func TestInstanceLightCull(t *testing.T) {
	dev, q := headlessDevice(t)
	box := func(int) core.Mat4 { return core.Mat4Scale(core.V3(0.5, 0.8, 0.5)) }
	turned := func(i int) core.Mat4 {
		a := float32(i)
		return core.Mat4RotateY(0.9 * a).Mul(core.Mat4RotateZ(0.37 * a)).Mul(core.Mat4RotateX(0.21 * a)).
			Mul(core.Mat4Scale(core.V3(0.2+0.05*a, 2.5-0.07*a, 0.4)))
	}
	sunward := instCullSun.Normalize().Scale(-14) // towards the sun from the middle of the view
	const n = 25
	type scenario struct {
		name string
		// The set at each frame; the last is the one counted.
		frames [][]core.Mat4
		// The set's instances in the sun's, the two spots' and the sky's pass.
		want [4]int
		// The set is out of the camera's view (with Cull, the main pass
		// leaves it out) and its shadow is in it.
		offscreen bool
	}
	still := func(set []core.Mat4) [][]core.Mat4 { return [][]core.Mat4{set, set, set} }
	scenarios := []scenario{
		{name: "inside spot 0", frames: still(instCullGrid(core.V3(0, 0.4, 0), 0.7, box)), want: [4]int{n, n, 0, n}},
		{name: "outside both spots", frames: still(instCullGrid(core.V3(6.5, 0.4, -8), 0.7, box)), want: [4]int{n, 0, 0, n}},
		{name: "straddling both spots", frames: still(instCullGrid(core.V3(-4, 0.4, 0), 2.6, box)), want: [4]int{n, n, n, n}},
		{name: "across the edge of spot 0", frames: still(instCullGrid(core.V3(5.2, 0.4, 0), 0.5, box)), want: [4]int{n, n, 0, n}},
		{name: "off screen, sunward", frames: still(instCullGrid(sunward, 0.9, box)), want: [4]int{n, 0, 0, n}, offscreen: true},
		{name: "turned and stretched, inside spot 0", frames: still(instCullGrid(core.V3(0.5, 1.5, 0), 0.8, turned)), want: [4]int{n, n, 0, n}},
		{name: "turned and stretched, at the edge of spot 1", frames: still(instCullGrid(core.V3(-14.5, 1.5, 0), 0.6, turned)), want: [4]int{n, 0, n, n}},
		{name: "turned and stretched, outside the spots", frames: still(instCullGrid(core.V3(7, 1.5, -9), 0.8, turned)), want: [4]int{n, 0, 0, n}},
		{name: "outside the sun's area", frames: still(instCullGrid(core.V3(48, 0.4, 0), 0.7, box)), want: [4]int{0, 0, 0, n}},
		{name: "outside every light", frames: still(instCullGrid(core.V3(130, 0.4, 0), 0.7, box)), want: [4]int{0, 0, 0, 0}},
		{name: "moving out of spot 0 and back", frames: [][]core.Mat4{
			instCullGrid(core.V3(0, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(3, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(7, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(14, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(14, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(60, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(-9, 0.4, 0), 0.7, box),
			instCullGrid(core.V3(0, 0.4, 0), 0.7, box),
		}, want: [4]int{n, n, 0, n}},
	}
	for _, sc := range scenarios {
		for _, cull := range []bool{true, false} {
			name := sc.name + ", Cull off"
			if cull {
				name = sc.name + ", Cull on"
			}
			t.Run(name, func(t *testing.T) {
				on := newInstCullView(t, dev, q, false)
				off := newInstCullView(t, dev, q, true)
				on.r.Cull, off.r.Cull = cull, cull
				mesh, meshOff := on.r.CubeMesh(), off.r.CubeMesh()
				// The frames as a program draws them: a depth map that holds
				// is not drawn again.
				for f, set := range sc.frames {
					a, b := on.frame(t, dev, q, mesh, set), off.frame(t, dev, q, meshOff, set)
					if !bytes.Equal(a, b) {
						t.Fatalf("frame %d: the picture with the cull differs from the one without (%d bytes)", f, diffBytes(a, b))
					}
				}
				skipped := on.r.sc.skipped
				// And with every pass drawn, which is where the counts are.
				on.r.noShadowCache, off.r.noShadowCache = true, true
				last := sc.frames[len(sc.frames)-1]
				a, b := on.frame(t, dev, q, mesh, last), off.frame(t, dev, q, meshOff, last)
				if !bytes.Equal(a, b) {
					t.Fatalf("every pass drawn: the picture with the cull differs from the one without (%d bytes)", diffBytes(a, b))
				}
				_, got := (&instScene{r: on.r}).passCounts()
				_, was := (&instScene{r: off.r}).passCounts()
				passes := [4]int{1 + maskSun, 1 + maskSpot, 1 + maskSpot + 1, 1 + maskSky}
				var g, w [4]int
				for i, p := range passes {
					g[i], w[i] = got[p]-1, was[p]-1 // less the ground, which every pass draws
				}
				if w != [4]int{n, n, n, n} {
					t.Errorf("without the cull the passes drew %v of the set, want all %d in each", w, n)
				}
				if g != sc.want {
					t.Errorf("the passes (sun, spot 0, spot 1, sky) drew %v of the set, want %v", g, sc.want)
				}
				if got[0] != was[0] {
					t.Errorf("the main pass drew %d instances with the cull, %d without", got[0], was[0])
				}
				if sc.offscreen {
					if hidden := got[0] == 1; hidden != cull {
						t.Errorf("the main pass drew %d instances with Cull %v", got[0], cull)
					}
					// The shadow of what is off screen is in the picture.
					if none := on.frame(t, dev, q, mesh, nil); bytes.Equal(a, none) {
						t.Error("the set off screen casts nothing into the view: the scenario tests nothing")
					}
				}
				t.Logf("set instances per pass (sun, spot 0, spot 1, sky): %v before, %v after; main %d; passes left out by the cache over %d frames: %v",
					w, g, got[0]-1, len(sc.frames), [4]int{skipped[maskSun], skipped[maskSpot], skipped[maskSpot+1], skipped[maskSky]})
			})
		}
	}
}

func diffBytes(a, b []byte) int {
	n := 0
	for i := range a {
		if i >= len(b) || a[i] != b[i] {
			n++
		}
	}
	return n
}

// TestInstanceMeasureUnionBox times what the union box adds to queueing
// 10,000 instances, and the box alone.
func TestInstanceMeasureUnionBox(t *testing.T) {
	instMeasureOn(t)
	for _, n := range []int{1000, 10000} {
		s := newInstScene(t, instCase{path: pathMatInstanced, n: n, mats: 1, sphere: true})
		for i := 0; i < 4; i++ {
			s.frame()
		}
		s.sync()
		r := s.r
		models := s.groups[0]
		const reps = 600
		var with, without, alone []time.Duration
		pack := func() time.Duration {
			r.mitems, r.minst, r.mmats = r.mitems[:0], r.minst[:0], r.mmats[:0]
			t0 := instNow()
			r.DrawInstanced(s.mesh, models, s.mats[0])
			return instNow() - t0
		}
		for i := 0; i < reps; i++ { // turn about, so that drift falls on both
			r.noInstCull = false
			with = append(with, pack())
			r.noInstCull = true
			without = append(without, pack())
			t0 := instNow()
			var ub unionBox
			ub.start(s.mesh)
			for j := range models {
				ub.add(&models[j])
			}
			lo, hi, _ := ub.box()
			alone = append(alone, instNow()-t0)
			_, _ = lo, hi
		}
		r.noInstCull = false
		s.frame()
		r.orderDraws()
		var sig []time.Duration
		for i := 0; i < 200; i++ {
			t0 := instNow()
			r.shadowSignatures()
			sig = append(sig, instNow()-t0)
		}
		t.Logf("\nn=%d: DrawInstanced with the union box %s µs, without %s µs (median of %d each, turn about); the box alone %s µs; shadowSignatures %s µs",
			n, usec(median(with)), usec(median(without)), reps, usec(median(alone)), usec(median(sig)))
	}
}
