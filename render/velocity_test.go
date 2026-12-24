//go:build !js

package render

import (
	"math"
	"os"
	"testing"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

const velW, velH = 320, 200

// velRig draws material scenes into targets of its own with a motion target
// that can be read back: the renderer as a Post drives it (an HDR target,
// so a model's draws are material draws), with no Post.
type velRig struct {
	t      *testing.T
	dev    *gpu.Device
	q      *gpu.Queue
	r      *Renderer3D
	color  *gpu.Texture
	cview  *gpu.TextureView
	depth  *gpu.Texture
	dview  *gpu.TextureView
	motion *gpu.Texture
	mview  *gpu.TextureView
	proj   core.Mat4
	vp     core.Mat4 // the frame's
	pix    []byte    // the frame's motion target
}

func newVelRig(t *testing.T) *velRig {
	t.Helper()
	g := &velRig{t: t}
	g.dev, g.q = headlessDevice(t)
	var err error
	if g.r, err = New3D(g.dev, g.q, gpu.FormatRGBA16Float); err != nil {
		t.Fatal(err)
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	g.r.SetFrameSettings(fs)
	g.r.SetRenderSize(velW, velH)
	g.r.SetShadowArea(core.V3(0, 0, 0), 12)
	usage := gpu.TextureRenderAttachment | gpu.TextureBinding | gpu.TextureCopySrc
	g.color = g.dev.CreateTexture2D(velW, velH, gpu.FormatRGBA16Float, usage)
	g.cview = g.color.CreateView()
	g.depth = g.dev.CreateDepthTexture(velW, velH)
	g.dview = g.depth.CreateView()
	g.motion = g.dev.CreateTexture2D(velW, velH, velFormat, usage)
	g.mview = g.motion.CreateView()
	g.proj = core.Mat4Perspective(0.9, float32(velW)/velH, 0.1, 100)
	t.Cleanup(func() {
		g.mview.Release()
		g.motion.Release()
		g.dview.Release()
		g.depth.Release()
		g.cview.Release()
		g.color.Release()
		g.r.Release()
	})
	return g
}

// frame draws one frame from eye toward at, with motion vectors unless
// plain, and reads the motion target back.
func (g *velRig) frame(eye, at core.Vec3, plain bool, draws func(r *Renderer3D)) {
	g.t.Helper()
	g.vp = g.proj.Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0)))
	g.r.Begin(g.vp, core.V3(-0.3, -1, -0.4), eye)
	draws(g.r)
	if !plain {
		g.r.setVelocity(g.mview, nil)
	}
	enc := g.dev.CreateCommandEncoder()
	if err := g.r.Render(enc, g.cview, g.dview, gpu.Color{A: 1}); err != nil {
		g.t.Fatal(err)
	}
	g.q.Submit(enc.Finish())
	if plain {
		return
	}
	var err error
	if g.pix, err = g.dev.ReadTexture(g.q, g.motion, velW, velH); err != nil {
		g.t.Fatal(err)
	}
	if len(g.pix) != velW*velH*4 {
		g.t.Fatalf("the motion target read back %d bytes, want %d", len(g.pix), velW*velH*4)
	}
}

// uv is where a world point lands under a view-projection, in uv.
func velUV(vp core.Mat4, p core.Vec3) (float32, float32) {
	c := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
	return c.X/c.W*0.5 + 0.5, 0.5 - c.Y/c.W*0.5
}

// at is the motion written at the pixel a world point lands on this frame.
func (g *velRig) at(p core.Vec3) (float32, float32) {
	u, v := velUV(g.vp, p)
	x, y := int(u*velW), int(v*velH)
	if x < 0 || y < 0 || x >= velW || y >= velH {
		g.t.Fatalf("the point %v is off the picture (%d, %d)", p, x, y)
	}
	i := (y*velW + x) * 4
	h := unsafe.Slice((*uint16)(unsafe.Pointer(&g.pix[i])), 2)
	return halfFloat(h[0]), halfFloat(h[1])
}

// want holds the motion at p to (du, dv) within tol.
func (g *velRig) want(name string, p core.Vec3, du, dv, tol float32) {
	g.t.Helper()
	x, y := g.at(p)
	if d := math.Hypot(float64(x-du), float64(y-dv)); !(d <= float64(tol)) {
		g.t.Errorf("%s: motion (%.6f, %.6f) uv, want (%.6f, %.6f) within %.6f (%.2f, %.2f px for %.2f, %.2f)",
			name, x, y, du, dv, tol, x*velW, y*velH, du*velW, dv*velH)
	}
}

// The motion target of the main pass: a box moved by a known offset between
// two frames shows that offset's screen motion at its pixels, a still floor
// under a still camera exactly none, everything the camera's motion when
// the camera moves; the first frame, which has no frame before, says its
// motion is not known, and the sky that none was written.
func TestVelocityTarget(t *testing.T) {
	g := newVelRig(t)
	floorM := &Material{Color: RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, Roughness: 0.9}
	boxM := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
	defer floorM.Release()
	defer boxM.Release()
	floor := core.Mat4Translate(core.V3(0, -0.1, 0)).Mul(core.Mat4Scale(core.V3(30, 0.2, 30)))
	scene := func(x float32) func(r *Renderer3D) {
		return func(r *Renderer3D) {
			r.DrawMaterial(r.CubeMesh(), floor, floorM)
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(x, 1, 0)), boxM)
		}
	}
	errs := gpu.ErrorCount()
	eye, at := core.V3(0, 1, 6), core.V3(0, 1, 0)
	face := func(x float32) core.Vec3 { return core.V3(x, 1, 0.5) } // the middle of the box's near face
	ground := core.V3(-1.5, 0, 2.5)
	sky := core.V3(0, 12, -40)

	// The first frame: nothing is known of the frame before.
	g.frame(eye, at, false, scene(0))
	g.want("first frame, box", face(0), velUnknown, 0, 0)
	g.want("first frame, floor", ground, velUnknown, 0, 0)
	g.want("first frame, sky", sky, velNone, 0, 0)
	if s := g.r.VelocityStats(); s.Instances != 2 || s.Unknown != 2 {
		t.Errorf("first frame: %+v, want 2 instances, 2 unknown", s)
	}

	// Nothing moved: exactly none, where anything was drawn.
	g.frame(eye, at, false, scene(0))
	g.want("still, box", face(0), 0, 0, 0)
	g.want("still, floor", ground, 0, 0, 0)
	g.want("still, sky", sky, velNone, 0, 0)
	if s := g.r.VelocityStats(); s.Unknown != 0 || s.Searched {
		t.Errorf("still frame: %+v, want none unknown and no search", s)
	}

	// The box moved 0.4 to the right: its near face, 5.5 from the eye and
	// square to it, moved the same everywhere.
	prev := g.vp
	g.frame(eye, at, false, scene(0.4))
	u1, v1 := velUV(g.vp, face(0.4))
	u0, v0 := velUV(prev, face(0))
	if du := (u1 - u0) * velW; du < 10 || du > 40 {
		t.Fatalf("the test's box moves %.1f px: not a motion to measure", du)
	}
	g.want("moved box", face(0.4), u1-u0, v1-v0, 2e-4)
	g.want("moved box, its corner", core.V3(0.4+0.4, 1.4, 0.5), u1-u0, v1-v0, 2e-4)
	g.want("floor beside the moved box", ground, 0, 0, 0)
	t.Logf("a box moved 0.4 m at 5.5 m: %.3f px expected, %.3f px written", (u1-u0)*velW, func() float32 { x, _ := g.at(face(0.4)); return x * velW }())

	// The camera moved and turned, the box stood: every point's motion is
	// the camera's. (A pixel's centre is not the point itself, and the
	// motion changes across the floor: a few percent.)
	prev = g.vp
	eye2, at2 := core.V3(0.3, 1.1, 6), core.V3(0.5, 1, 0)
	g.frame(eye2, at2, false, scene(0.4))
	for _, p := range []struct {
		name string
		at   core.Vec3
	}{{"box", face(0.4)}, {"floor", ground}, {"floor, far", core.V3(2, 0, -4)}} {
		u1, v1 := velUV(g.vp, p.at)
		u0, v0 := velUV(prev, p.at)
		mag := float32(math.Hypot(float64(u1-u0), float64(v1-v0)))
		if mag*velW < 3 {
			t.Fatalf("%s: the camera moves it %.2f px: not a motion to measure", p.name, mag*velW)
		}
		g.want("camera moved, "+p.name, p.at, u1-u0, v1-v0, 0.03*mag+1e-4)
	}
	g.want("camera moved, sky", sky, velNone, 0, 0)

	// A frame drawn without motion ends the history: the next one that
	// asks knows nothing of the frame before.
	g.frame(eye2, at2, true, scene(0.4))
	g.frame(eye2, at2, false, scene(0.4))
	g.want("after a frame without motion", face(0.4), velUnknown, 0, 0)
	g.frame(eye2, at2, false, scene(0.4))
	g.want("and the frame after", face(0.4), 0, 0, 0)

	// A plain draw (the Draw* path) writes none, and hides the motion of
	// what is behind it.
	g.frame(eye2, at2, false, func(r *Renderer3D) {
		scene(0.4)(r)
		r.Draw(r.CubeMesh(), core.Mat4Translate(core.V3(-2, 1, 1)), RGBA{R: 0.2, G: 0.6, B: 0.9, A: 1})
	})
	g.want("a plain draw", core.V3(-2, 1, 1.5), velNone, 0, 0)
	g.want("the box beside a plain draw", face(0.4), 0, 0, 0)
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
}

// Instanced draws match instance by instance; draws are found by name when
// a frame queues them in another order; and what cannot be told apart for
// certain (a name drawn a different number of times, an instanced draw
// with a different count) says its motion is not known.
func TestVelocityMatching(t *testing.T) {
	g := newVelRig(t)
	ma := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
	mb := &Material{Color: RGBA{R: 0.2, G: 0.3, B: 0.8, A: 1}, Roughness: 0.6}
	defer ma.Release()
	defer mb.Release()
	eye, at := core.V3(0, 1, 8), core.V3(0, 1, 0)
	small := core.Mat4Scale(core.V3(0.6, 0.6, 0.6))
	place := func(x, y float32) core.Mat4 { return core.Mat4Translate(core.V3(x, y, 0)).Mul(small) }
	face := func(x, y float32) core.Vec3 { return core.V3(x, y, 0.3) }
	shift := func(dx float32) (float32, float32) {
		vp := g.proj.Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0)))
		u1, v1 := velUV(vp, face(dx, 1))
		u0, v0 := velUV(vp, face(0, 1))
		return u1 - u0, v1 - v0
	}
	du, dv := shift(0.3)
	errs := gpu.ErrorCount()

	// Three instances; the middle one moves.
	inst := func(mid float32, n int) func(r *Renderer3D) {
		return func(r *Renderer3D) {
			ms := []core.Mat4{place(-2, 1), place(mid, 1), place(2, 1), place(3, 2.5)}
			r.DrawInstanced(r.CubeMesh(), ms[:n], ma)
		}
	}
	g.frame(eye, at, false, inst(0, 3))
	g.frame(eye, at, false, inst(0.3, 3))
	g.want("instance 0", face(-2, 1), 0, 0, 0)
	g.want("instance 1, moved", face(0.3, 1), du, dv, 2e-4)
	g.want("instance 2", face(2, 1), 0, 0, 0)
	// A different count: which is which is not known.
	g.frame(eye, at, false, inst(0.3, 4))
	g.want("instance 0 of a draw that grew", face(-2, 1), velUnknown, 0, 0)
	if s := g.r.VelocityStats(); s.Unknown != 4 {
		t.Errorf("a draw that grew: %+v, want its 4 instances unknown", s)
	}

	// Two names, each drawn twice; then the same in another order: found
	// by name, the moved one with its motion.
	two := func(swap bool, bx float32) func(r *Renderer3D) {
		return func(r *Renderer3D) {
			a := func() {
				r.DrawMaterial(r.CubeMesh(), place(-2, 1), ma)
				r.DrawMaterial(r.CubeMesh(), place(-1, 2.5), ma)
			}
			b := func() {
				r.DrawMaterial(r.CubeMesh(), place(bx, 1), mb)
				r.DrawMaterial(r.CubeMesh(), place(2, 2.5), mb)
			}
			if swap {
				b()
				a()
			} else {
				a()
				b()
			}
		}
	}
	g.frame(eye, at, false, two(false, 1))
	g.frame(eye, at, false, two(false, 1))
	if s := g.r.VelocityStats(); s.Searched || s.Unknown != 0 {
		t.Errorf("the same draws in the same order: %+v", s)
	}
	g.frame(eye, at, false, two(true, 1.3))
	if s := g.r.VelocityStats(); !s.Searched || s.Unknown != 0 {
		t.Errorf("the same draws in another order: %+v, want a search and none unknown", s)
	}
	g.want("reordered, still", face(-2, 1), 0, 0, 0)
	g.want("reordered, moved", face(1.3, 1), du, dv, 2e-4)
	// One name drawn once more: its draws are not known, the other's are.
	g.frame(eye, at, false, func(r *Renderer3D) {
		two(true, 1.3)(r)
		r.DrawMaterial(r.CubeMesh(), place(0, 2.5), ma)
	})
	g.want("a name drawn once more", face(-2, 1), velUnknown, 0, 0)
	g.want("the other name", face(1.3, 1), 0, 0, 0)
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
}

// A model's draws are named by the model, not by its mesh: the frame its
// level of detail changes, its motion is still its own (the place a frame
// ago is the model matrix's of then, whatever mesh is drawn now); and an
// Instance is a model of its own.
func TestVelocityModel(t *testing.T) {
	g := newVelRig(t)
	m, err := g.r.BuildModel(sphereDoc(48))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	if err := m.SetLODs(g.r, 0, []ModelLOD{docLOD(sphereDoc(24)), docLOD(sphereDoc(12))}); err != nil {
		t.Fatal(err)
	}
	twin := m.Instance(g.r)
	defer twin.Release()
	lo, hi := m.Bounds()
	c := lo.Add(hi).Scale(0.5)
	rad := (hi.Z - lo.Z) / 2
	eye, at := core.V3(0, 1, 8), core.V3(0, 1, 0)
	// The fixture's triangles wind inward, so with back faces culled it is
	// the sphere's far side that shows: its farthest point.
	near := func(x float32) core.Vec3 { return core.V3(x, 1, -rad) }
	scene := func(x float32) func(r *Renderer3D) {
		return func(r *Renderer3D) {
			m.Draw(r, core.Mat4Translate(core.V3(x-c.X, 1-c.Y, -c.Z)))
			twin.Draw(r, core.Mat4Translate(core.V3(2.5-c.X, 1-c.Y, -c.Z)))
		}
	}
	errs := gpu.ErrorCount()
	m.ForceLOD(0)
	twin.ForceLOD(0)
	g.frame(eye, at, false, scene(-1))
	g.frame(eye, at, false, scene(-1))
	g.want("model, still", near(-1), 0, 0, 0)
	g.want("its instance, still", near(2.5), 0, 0, 0)
	// It moves, and draws its coarsest level this frame.
	prev := g.vp
	m.ForceLOD(2)
	g.frame(eye, at, false, scene(-0.7))
	if m.LODLevel() != 2 {
		t.Fatalf("the model drew level %d, want 2", m.LODLevel())
	}
	u1, v1 := velUV(g.vp, near(-0.7))
	u0, v0 := velUV(prev, near(-1))
	g.want("model, moved in the frame its level changed", near(-0.7), u1-u0, v1-v0, 0.03*(u1-u0)+1e-4)
	g.want("its instance", near(2.5), 0, 0, 0)
	if s := g.r.VelocityStats(); s.Unknown != 0 {
		t.Errorf("the frame a level changed: %+v, want none unknown", s)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
}

// A skinned bar whose upper joint turns: its tip, carried by that joint,
// shows the turn's motion (from the palette of the frame before), its root
// none. With CPU skinning the bar is a plain draw, and writes no motion.
func TestVelocitySkinned(t *testing.T) {
	g := newVelRig(t)
	m, err := g.r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	eye, at := core.V3(0, 1.2, 5), core.V3(0, 1, 0)
	draw := func(r *Renderer3D) { m.Draw(r, core.Mat4Identity()) }
	// A point of the bar bound to the upper joint alone, and one bound to
	// the lower: where the pose puts them. (The fixture's triangles wind
	// inward, so with back faces culled it is the bar's far face that
	// shows.)
	tip := func(angle float32) core.Vec3 {
		return core.Mat4Translate(core.V3(0, 1, 0)).Mul(core.Mat4RotateZ(angle)).MulPoint(core.V3(0, 0.8, -0.25))
	}
	root := core.V3(0, 0.4, -0.25)
	errs := gpu.ErrorCount()
	bend(m, 0.2)
	g.frame(eye, at, false, draw)
	bend(m, 0.2)
	g.frame(eye, at, false, draw)
	if !m.gpuSkin {
		g.want("CPU-skinned bar", tip(0.2), velNone, 0, 0)
		g.want("CPU-skinned bar, root", root, velNone, 0, 0)
		return
	}
	g.want("held pose, tip", tip(0.2), 0, 0, 0)
	g.want("held pose, root", root, 0, 0, 0)
	prev := g.vp
	bend(m, 0.5)
	g.frame(eye, at, false, draw)
	u1, v1 := velUV(g.vp, tip(0.5))
	u0, v0 := velUV(prev, tip(0.2))
	mag := float32(math.Hypot(float64(u1-u0), float64(v1-v0)))
	if mag*velW < 5 {
		t.Fatalf("the tip moves %.2f px: not a motion to measure", mag*velW)
	}
	g.want("turned joint, tip", tip(0.5), u1-u0, v1-v0, 0.03*mag+1e-4)
	g.want("turned joint, root", root, 0, 0, 1e-6)
	x, y := g.at(tip(0.5))
	t.Logf("the tip: (%.2f, %.2f) px expected, (%.2f, %.2f) px written", (u1-u0)*velW, (v1-v0)*velH, x*velW, y*velH)
	if s := g.r.VelocityStats(); s.Unknown != 0 {
		t.Errorf("turned joint: %+v, want none unknown", s)
	}
	// The pose of the frame before is written when it is not the one the
	// buffer holds: here the pose before the turn was the one before that.
	bend(m, 0.7)
	g.frame(eye, at, false, draw)
	if s := g.r.VelocityStats(); s.Bytes != 2*64 {
		t.Errorf("a second turn: %+v, want the two matrices of the pose before written", s)
	}
	bend(m, 0.5)
	g.frame(eye, at, false, draw)
	// The pose and the model matrix together.
	prev = g.vp
	g.frame(eye, at, false, func(r *Renderer3D) { m.Draw(r, core.Mat4Translate(core.V3(0.3, 0, 0))) })
	shifted := tip(0.5).Add(core.V3(0.3, 0, 0))
	u1, v1 = velUV(g.vp, shifted)
	u0, v0 = velUV(prev, tip(0.5))
	g.want("moved model, tip", shifted, u1-u0, v1-v0, 0.03*(u1-u0)+1e-4)
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
}

// What the motion vectors cost. A frame that does not ask compiles no
// pipeline, makes no buffer and uploads what it did; one that asks draws
// the same draws, uploads 48 bytes more for each instance that moved (none
// for a still one) and the two cameras, and its target is 4 bytes a pixel.
func TestVelocityCost(t *testing.T) {
	g := newVelRig(t)
	mat := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
	defer mat.Release()
	const n = 1000
	models := make([]core.Mat4, n)
	place := func(shift float32) {
		for i := range models {
			models[i] = core.Mat4Translate(core.V3(float32(i%40)*0.5-10+shift, float32(i/40)*0.5-5, 0)).Mul(core.Mat4Scale(core.V3(0.3, 0.3, 0.3)))
		}
	}
	eye, at := core.V3(0, 1, 16), core.V3(0, 1, 0)
	draws := func(r *Renderer3D) { r.DrawInstanced(r.CubeMesh(), models, mat) }
	type cost struct{ draws, passes, bytes, pipes int64 }
	measure := func(plain bool, shift float32) cost {
		place(shift)
		pipes := pipeBuilds.pipelines.Load()
		gpu.ResetUploadStats()
		g.r.Begin(g.proj.Mul(core.Mat4LookAt(eye, at, core.V3(0, 1, 0))), core.V3(-0.3, -1, -0.4), eye)
		draws(g.r)
		if !plain {
			g.r.setVelocity(g.mview, nil)
		}
		enc := g.dev.CreateCommandEncoder()
		if err := g.r.Render(enc, g.cview, g.dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		g.q.Submit(enc.Finish())
		d, _, _, _, _, _, p := gpu.CallStats()
		_, bytes, _, _ := gpu.UploadStats()
		return cost{d, p, bytes, pipeBuilds.pipelines.Load() - pipes}
	}
	errs := gpu.ErrorCount()
	measure(true, 0)
	off := measure(true, 0.01)
	if g.r.vel.uni != nil || g.r.vel.prevBuf != nil || g.r.pal.prevBuf != nil {
		t.Error("a renderer no frame asked for motion made the motion's buffers")
	}
	for v := matVelBit; v < matVariants; v++ {
		if g.r.matPL[v] != nil {
			t.Errorf("a renderer no frame asked for motion built the material pipeline %v", variantOf(v))
		}
	}
	if off.pipes != 0 {
		t.Errorf("a warm frame without motion built %d pipelines", off.pipes)
	}
	first := measure(false, 0.02)
	measure(false, 0.03)
	moved := measure(false, 0.04) // where they were a frame ago is not what the buffer holds
	measure(false, 0.04)
	still := measure(false, 0.04)
	offStill := measure(true, 0.04)
	t.Logf("%d instances, a frame: %d draw calls and %d bytes uploaded without motion vectors; with them %d draw calls and %d bytes when all moved (%+d), %d bytes when none did (%+d); the first frame built %d pipeline(s)",
		n, off.draws, off.bytes, moved.draws, moved.bytes, moved.bytes-off.bytes, still.bytes, still.bytes-offStill.bytes, first.pipes)
	// (A frame in which nothing moved draws no shadow pass: shadowcache.go.)
	if moved.draws != off.draws || still.draws != offStill.draws {
		t.Errorf("draw calls: %d and %d (still) without motion vectors, %d and %d with", off.draws, offStill.draws, moved.draws, still.draws)
	}
	if extra := moved.bytes - off.bytes; extra != n*48 {
		t.Errorf("%d instances that moved cost %d bytes more, want %d", n, extra, n*48)
	}
	if extra := still.bytes - offStill.bytes; extra != 0 {
		t.Errorf("%d instances that stood cost %d bytes more, want none", n, extra)
	}
	if first.pipes != 1 || still.pipes != 0 || moved.pipes != 0 {
		t.Errorf("pipelines built: %d by the first frame with motion vectors (want 1), %d and %d after", first.pipes, still.pipes, moved.pipes)
	}
	measure(false, 0.05)
	measure(false, 0.06)
	measure(false, 0.07)
	if s := g.r.VelocityStats(); s.Bytes != n*48 || s.Instances != n || s.Unknown != 0 {
		t.Errorf("the frame's own account: %+v", s)
	}

	// The target, at 1080p, by the device's own count.
	before := g.dev.AllocatedBytes()
	post, err := NewPost(g.dev, g.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	post.Resize(1920, 1080)
	post.Projection = g.proj
	sized := g.dev.AllocatedBytes()
	post.UseVelocity(g.r) // TAA is off: nothing
	if got := g.dev.AllocatedBytes(); got != sized || post.taa.vel.tex != nil {
		t.Errorf("UseVelocity with TAA off allocated %d bytes", got-sized)
	}
	post.Settings.TAA = true
	g.r.Begin(g.vp, core.V3(-0.3, -1, -0.4), eye)
	post.UseVelocity(g.r)
	vram := g.dev.AllocatedBytes() - sized
	t.Logf("the motion target at 1920×1080: %.2f MB (a Post's scene and depth targets and its display picture: %.2f MB)", float64(vram)/(1<<20), float64(sized-before)/(1<<20))
	if vram != 1920*1080*4 {
		t.Errorf("the motion target takes %d bytes at 1080p, want %d", vram, 1920*1080*4)
	}
	g.r.Begin(g.vp, core.V3(-0.3, -1, -0.4), eye) // forget the Post's target before it is released
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
}

// velStray runs the mover scene with temporal anti-aliasing as cfg says and
// counts its stray pixels against the same frames without it.
func velStray(t *testing.T, cfg moverCfg, ref [][]byte, from int) float64 {
	t.Helper()
	hot, cold, _ := moverStray(moverFrames(t, cfg), ref, from)
	return hot + cold
}

// Temporal anti-aliasing with motion vectors, on the scene the mover
// rectangles were made for: with every rectangle left out, the walking
// figure leaves no more stray pixels than the rectangles leave without
// motion vectors (and the hundreds of the resolve with neither are gone);
// a box moving by itself, which no rectangle ever covered, leaves no trail.
func TestPostTAAVelocity(t *testing.T) {
	long(t)
	const frames, from = 48, 16
	off := func(s *PostSettings) { s.TAA = false }
	defer func() { taaNoMovers, taaNoVelocity, taaKeepMovers, taaNoGone = false, false, false, false }()
	for _, c := range []struct {
		name   string
		bright bool
		scale  float32
		box    bool
	}{{"dark figure", false, 1, false}, {"bright figure", true, 1, false}, {"dark figure at 0.7", false, 0.7, false},
		{"dark box", false, 1, true}, {"bright box", true, 1, true}} {
		base := moverCfg{scale: c.scale, bright: c.bright, frames: frames, box: c.box}
		with := func(set func(*PostSettings), velocity bool) moverCfg {
			b := base
			b.set, b.velocity = set, velocity
			return b
		}
		ref := moverFrames(t, with(off, false))
		// "Neither" is the resolve as it was before it had either: what a
		// thing uncovers left to the clip too (taaNoGone).
		taaNoMovers, taaNoGone = true, true
		neither := velStray(t, with(nil, false), ref, from)
		taaNoGone = false
		vel := velStray(t, with(nil, true), ref, from)
		taaNoMovers = false
		rects := velStray(t, with(nil, false), ref, from)
		both := velStray(t, with(nil, true), ref, from) // as View3D draws it: the limbs' rectangle stays, the model's goes
		t.Logf("%s: stray pixels a frame: %.1f with neither, %.1f with the rectangles, %.1f with motion vectors and no rectangle, %.1f with motion vectors and the application's rectangle",
			c.name, neither, rects, vel, both)
		if c.box {
			// No rectangle was ever the renderer's for a rigid thing: the
			// application's own (Mover) is what "rects" has.
			if vel > 3 {
				t.Errorf("%s: %.1f stray pixels a frame with motion vectors: the box leaves a trail", c.name, vel)
			}
			continue
		}
		if neither < 60 {
			t.Errorf("%s: %.1f stray pixels a frame with neither: the scene no longer shows the trail", c.name, neither)
		}
		// A CPU-skinned figure is a plain draw and writes no motion: it
		// needs its rectangle, which the frame keeps for it ("both").
		if vel > rects+0.5 && GPUSkinning {
			t.Errorf("%s: %.1f stray pixels a frame with motion vectors and no rectangles, %.1f with the rectangles", c.name, vel, rects)
		}
		if both > rects+0.5 {
			t.Errorf("%s: %.1f stray pixels a frame with motion vectors and the application's rectangle, %.1f with the rectangles alone", c.name, both, rects)
		}
	}
}

// sharpness is the mean absolute difference between horizontal and
// vertical neighbours' luma: what a blur lowers.
func sharpness(pix []byte, w, h int) float64 {
	s, n := 0.0, 0
	for y := 1; y < h; y++ {
		for x := 1; x < w; x++ {
			l := lumAt(pix, w, x, y)
			s += math.Abs(l-lumAt(pix, w, x-1, y)) + math.Abs(l-lumAt(pix, w, x, y-1))
			n += 2
		}
	}
	return s / float64(n)
}

// A still scene under a moving camera is resolved from its motion vectors
// as it was from the depth buffer: the two say the same of a thing that
// does not move by itself, so the picture is as sharp, and nearly the same
// picture; under a still camera it is the same picture.
func TestPostTAAVelocityStaticScene(t *testing.T) {
	defer func() { taaNoVelocity = false }()
	for _, c := range []struct {
		name string
		pan  float32
	}{{"still camera", 0}, {"slow pan", 0.0004}, {"pan", 0.004}, {"fast pan", 0.02}} {
		cfg := moverCfg{frames: 24, still: true, pan: c.pan, velocity: true}
		taaNoVelocity = true
		a := moverFrames(t, cfg)
		taaNoVelocity = false
		b := moverFrames(t, cfg)
		worstDiff, worstMax := 0.0, 0
		sa, sb := 0.0, 0.0
		for f := 8; f < cfg.frames; f++ {
			_, mx := pixelDiff(a[f], b[f], 255)
			worstDiff = math.Max(worstDiff, meanAbsDiff(a[f], b[f]))
			worstMax = max(worstMax, mx)
			sa += sharpness(a[f], moverW, moverH)
			sb += sharpness(b[f], moverW, moverH)
		}
		n := float64(cfg.frames - 8)
		sa, sb = sa/n, sb/n
		t.Logf("%s: sharpness %.3f from the camera alone, %.3f from motion vectors (%+.2f%%); the pictures differ by %.3f of 255 on average, %d at most",
			c.name, sa, sb, (sb/sa-1)*100, worstDiff, worstMax)
		if sb < sa*0.99 {
			t.Errorf("%s: the picture is less sharp from motion vectors: %.3f, %.3f from the camera alone", c.name, sb, sa)
		}
		if worstDiff > 0.25 {
			t.Errorf("%s: the pictures differ by %.3f of 255 on average", c.name, worstDiff)
		}
		if c.pan == 0 && worstMax != 0 {
			t.Errorf("%s: the pictures differ (by %d at most): a still thing's motion is not exactly none", c.name, worstMax)
		}
	}
}

// The frame through a View3D with temporal anti-aliasing and its motion
// vectors allocates no more than the budget of the frame through Post.
func TestAllocsFrameView3DVelocity(t *testing.T) {
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r.SetFrameSettings(fs)
	r.SetShadowArea(core.V3(0, 0, 0), 40)
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	post.Settings.TAA = true
	r2, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	v := NewView3D(dev, r2, gpu.FormatRGBA8Unorm)
	defer v.Release()
	v.Post = post
	v.Resize(128, 128)
	s := &allocScene{dev: dev, q: q, r: r}
	s.meshes = [2]*Mesh{r.CubeMesh(), r.SphereMesh()}
	s.mats = [2]*Material{
		{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.8},
		{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 0.5}, Roughness: 0.4},
	}
	defer s.mats[0].Release()
	defer s.mats[1].Release()
	s.eye = core.V3(0, 30, 40)
	proj := core.Mat4Perspective(0.9, 1, 0.5, 200)
	view := core.Mat4LookAt(s.eye, core.V3(0, 0, 0), core.V3(0, 1, 0))
	s.vp = proj.Mul(view)
	post.Projection, post.View = proj, view
	got := frameAllocs(func() {
		s.begin()
		s.draws()
		enc := dev.CreateCommandEncoder()
		if err := v.Render(enc, r); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
	})
	if !post.taa.velUsed {
		t.Fatal("the frames were not resolved from motion vectors")
	}
	t.Logf("View3D frame through Post with TAA and motion vectors, 200 draws: %.0f allocs", got)
	if got > budgetView3DPost {
		t.Errorf("View3D frame with motion vectors: %.0f allocs, budget %d", got, budgetView3DPost)
	}
	r.Begin(s.vp, core.V3(0, -1, 0), s.eye) // forget the Post's target before it is released
}

// The rewriting of the material shader into the one that writes motion
// vectors finds every line it changes.
func TestVelocityShaderSource(t *testing.T) {
	if _, err := velocityWGSL(shaderMaterial); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("GFX_VELOCITY_WGSL") != "" {
		os.WriteFile(os.Getenv("GFX_VELOCITY_WGSL"), []byte(shaderMaterialVelocity()), 0o644)
	}
}

var _ = gltf.Document{}

// A game that runs temporal anti-aliasing warms the material variants'
// twins that write motion vectors with the variants themselves: its first
// frame with them then compiles nothing.
func TestVelocityWarm(t *testing.T) {
	g := newVelRig(t)
	m, err := g.r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	mat := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
	defer mat.Release()
	vs := WithVelocity(MaterialVariant{}, MaterialVariant{Skinned: true})
	if len(vs) != 4 || !vs[2].Velocity || !vs[3].Velocity || !vs[3].Skinned || vs[0].Velocity {
		t.Fatalf("WithVelocity: %v", vs)
	}
	errs := gpu.ErrorCount()
	if err := g.r.WarmMaterials(vs...); err != nil {
		t.Fatal(err)
	}
	before := pipeBuilds.pipelines.Load()
	eye, at := core.V3(0, 1.2, 5), core.V3(0, 1, 0)
	for i := 0; i < 2; i++ {
		g.frame(eye, at, false, func(r *Renderer3D) {
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(2, 1, 0)), mat)
			m.Draw(r, core.Mat4Identity())
		})
	}
	if n := pipeBuilds.pipelines.Load() - before; n != 0 {
		t.Errorf("the first frames with motion vectors built %d pipelines after the warm-up", n)
	}
	if n := gpu.ErrorCount() - errs; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
}
