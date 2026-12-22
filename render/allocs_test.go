//go:build !js

package render

import (
	"os"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
	"github.com/sushvibez/gfx/render/particles"
)

// The frames below are warm: every buffer has its size, every pipeline and
// bind group exists. What they still allocate is garbage made per frame,
// which the framework's rule is to have none of on a hot path. Each budget
// is the measured figure, with what the remainder is; a change that goes
// over one has put an allocation back on the frame.

// frameAllocs warms a frame and returns what one more of it allocates.
func frameAllocs(frame func()) float64 {
	for i := 0; i < 5; i++ {
		frame()
	}
	return testing.AllocsPerRun(20, frame)
}

// allocScene is a renderer with a target, two meshes, two materials and a
// camera over a 20 by 10 field of draws.
type allocScene struct {
	dev         *gpu.Device
	q           *gpu.Queue
	r           *Renderer3D
	view, dview *gpu.TextureView
	meshes      [2]*Mesh
	mats        [2]*Material
	vp          core.Mat4
	eye         core.Vec3
}

func newAllocScene(t *testing.T) *allocScene {
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	r.SetShadowArea(core.V3(0, 0, 0), 40)
	_, view, dview, release := drawTargets(dev, 128, 128)
	t.Cleanup(release)
	s := &allocScene{dev: dev, q: q, r: r, view: view, dview: dview}
	s.meshes = [2]*Mesh{r.CubeMesh(), r.SphereMesh()}
	s.mats = [2]*Material{
		{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.8},
		{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 0.5}, Roughness: 0.4}, // blended
	}
	t.Cleanup(s.mats[0].Release)
	t.Cleanup(s.mats[1].Release)
	s.eye = core.V3(0, 30, 40)
	s.vp = core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(s.eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	return s
}

// draws queues 200 material draws: a third with no material, a third
// opaque, a third blended.
func (s *allocScene) draws() {
	for i := 0; i < 200; i++ {
		model := core.Mat4Translate(core.V3(float32(i%20)*2-19, 0, float32(i/20)*2-9))
		var m *Material
		if k := i % 3; k > 0 {
			m = s.mats[k-1]
		}
		s.r.DrawMaterial(s.meshes[i%2], model, m)
	}
}

func (s *allocScene) begin() { s.r.Begin(s.vp, core.V3(-0.3, -1, -0.4), s.eye) }

func (s *allocScene) render(t *testing.T) {
	enc := s.dev.CreateCommandEncoder()
	if err := s.r.Render(enc, s.view, s.dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	s.q.Submit(enc.Finish())
}

// A warm 3D frame of 200 material draws, with and without a material.
func TestAllocsFrame3D(t *testing.T) {
	s := newAllocScene(t)
	got := frameAllocs(func() {
		s.begin()
		s.draws()
		s.render(t)
	})
	t.Logf("3D frame, 200 draws: %.0f allocs", got)
	if got > budget3D {
		t.Errorf("3D frame: %.0f allocs, budget %d", got, budget3D)
	}
}

// The same frame with particles to sort.
func TestAllocsFrame3DParticles(t *testing.T) {
	s := newAllocScene(t)
	ps := make([]particles.Sprite, 300)
	for i := range ps {
		ps[i] = particles.Sprite{
			Pos:    particles.Vec3{X: float64(i%20) - 10, Y: 1 + float64(i%7), Z: float64(i/20) - 7},
			Radius: 0.5, Color: [3]float32{0.6, 0.6, 0.6}, Alpha: 0.6, Seed: float32(i%10) / 10,
		}
	}
	got := frameAllocs(func() {
		s.begin()
		s.draws()
		s.r.SetParticles(ps)
		s.render(t)
	})
	t.Logf("3D frame, 200 draws and 300 particles: %.0f allocs", got)
	if got > budget3DParticles {
		t.Errorf("3D frame with particles: %.0f allocs, budget %d", got, budget3DParticles)
	}
}

// The same frame with a GPU emitter stepped a tick and drawn: the compute
// pass is the encoder's own wrapper, the blocks are written from the stack.
func TestAllocsFrame3DEmitter(t *testing.T) {
	s := newAllocScene(t)
	e, err := s.r.NewEmitter(particles.EmitterParams{
		Seed: 5, Capacity: 4096, Rate: 1500, Burst: 20,
		Pos: [3]float32{0, 1, 0}, Extent: [3]float32{0.5, 0, 0.5}, Cone: 0.4, Speed: [2]float32{2, 5}, Life: [2]float32{1, 2},
		Gravity: [3]float32{0, -9.8, 0}, Drag: 0.3, HasGround: true,
		Kind: particles.Glow, Size: [2]float32{0.05, 0.1}, Emit: [2]float32{1, 1},
		Color:    [2][4]float32{{1, 0.6, 0.2, 1}, {1, 0.1, 0, 0}},
		BoundsLo: [3]float32{-6, 0, -6}, BoundsHi: [3]float32{6, 8, 6},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Step(120)
	e.Flush()
	got := frameAllocs(func() {
		e.Step(1)
		s.begin()
		s.draws()
		s.render(t)
	})
	t.Logf("3D frame, 200 draws and an emitter of 4096 slots stepped a tick (GPU %v): %.0f allocs", e.Stats().GPU, got)
	if got > budget3DEmitter {
		t.Errorf("3D frame with an emitter: %.0f allocs, budget %d", got, budget3DEmitter)
	}
}

// The same frame with one skinned model that an animation player moves
// every frame (the G3-02 chain fixture).
func TestAllocsFrame3DAnimated(t *testing.T) {
	s := newAllocScene(t)
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	p := NewAnimationPlayer(m, doc.Animations)
	if !p.Play(doc.Animations[0].Name, PlayOpts{Loop: true}) {
		t.Fatal("the fixture's clip did not start")
	}
	var head core.Mat4
	moved := 0
	got := frameAllocs(func() {
		p.Advance(1.0 / 60)
		s.begin()
		s.draws()
		m.Draw(s.r, core.Mat4Identity())
		s.render(t)
		if w, _ := m.JointWorld("Head"); w != head {
			head, moved = w, moved+1
		}
	})
	if moved < 20 {
		t.Errorf("the pose changed in %d frames: the measure is not of an animated model", moved)
	}
	t.Logf("3D frame, 200 draws and an animated model: %.0f allocs", got)
	if got > budget3DAnimated {
		t.Errorf("3D frame with an animated model: %.0f allocs, budget %d", got, budget3DAnimated)
	}
}

// The 3D frame through a View3D (no Post), as an application draws it.
func TestAllocsFrameView3D(t *testing.T) {
	s := newAllocScene(t)
	r2, err := New2D(s.dev, s.q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r2.Release)
	v := NewView3D(s.dev, r2, gpu.FormatRGBA8Unorm)
	t.Cleanup(v.Release)
	v.Resize(128, 128)
	got := frameAllocs(func() {
		s.begin()
		s.draws()
		enc := s.dev.CreateCommandEncoder()
		if err := v.Render(enc, s.r); err != nil {
			t.Fatal(err)
		}
		s.q.Submit(enc.Finish())
	})
	t.Logf("View3D frame, 200 draws: %.0f allocs", got)
	if got > budgetView3D {
		t.Errorf("View3D frame: %.0f allocs, budget %d", got, budgetView3D)
	}
}

// The same through Post, which is how a game draws it: the renderer made
// for the HDR target, the view handing Post the rain pass each frame.
func TestAllocsFrameView3DPost(t *testing.T) {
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
	s.vp = core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(s.eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	got := frameAllocs(func() {
		s.begin()
		s.draws()
		enc := dev.CreateCommandEncoder()
		if err := v.Render(enc, r); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
	})
	t.Logf("View3D frame through Post, 200 draws: %.0f allocs", got)
	if got > budgetView3DPost {
		t.Errorf("View3D frame through Post: %.0f allocs, budget %d", got, budgetView3DPost)
	}
}

// Draws with no material share the renderer's default one: ordered, a
// frame of them binds one material group a pass, where a material made
// per draw bound (and made, and never released) one for every draw.
func TestNilMaterialDrawsShareOne(t *testing.T) {
	s := newAllocScene(t)
	s.r.noShadowCache = true // the same frame twice: the shadow pass is counted too
	frame := func() drawCalls {
		s.begin()
		for i := 0; i < 200; i++ {
			s.r.DrawMaterial(s.meshes[0], core.Mat4Translate(core.V3(float32(i%20)*2-19, 0, float32(i/20)*2-9)), nil)
		}
		return countRender(t, s.r, s.dev, s.q, s.view, s.dview)
	}
	frame()
	c := frame()
	t.Logf("200 draws with no material: %+v", c)
	if c.draws != 400 {
		t.Errorf("draws: %d, want 400 (shadow and main pass)", c.draws)
	}
	if c.binds > 6 {
		t.Errorf("bind group sets: %d, want at most 6 (the frame's and one material's, a pass)", c.binds)
	}
}

// A warm 2D frame: quads, rounded quads, text, and a rounded clip (the
// kind that takes a clip slot, not only a scissor).
func TestAllocsFrame2D(t *testing.T) {
	dev, q := headlessDevice(t)
	const W, H = 320, 240
	target := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	r, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	f, err := r.NewFont(goregular.TTF, 16)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Release()
	got := frameAllocs(func() {
		r.Begin(W, H)
		for i := 0; i < 40; i++ {
			r.FillRect(float32(i%10)*30, float32(i/10)*20, 24, 16, RGBA{R: 1, A: 1})
		}
		r.DrawText(f, 10, 100, "The quick brown fox", RGBA{R: 1, G: 1, B: 1, A: 1})
		r.PushClipRound(20, 120, 200, 100, 12)
		for i := 0; i < 20; i++ {
			r.FillRoundRect(20+float32(i%5)*40, 120+float32(i/5)*24, 36, 20, 4, RGBA{G: 1, A: 0.8})
		}
		r.DrawText(f, 30, 200, "jumps over the lazy dog", RGBA{R: 1, G: 1, B: 1, A: 1})
		r.PopClip()
		r.PushClip(0, 0, 100, 100)
		r.FillRect(10, 10, 200, 200, RGBA{B: 1, A: 1})
		r.PopClip()
		enc := dev.CreateCommandEncoder()
		pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
		if err := r.Flush(pass); err != nil {
			t.Fatal(err)
		}
		pass.End()
		q.Submit(enc.Finish())
	})
	t.Logf("2D frame: %.0f allocs", got)
	if got > budget2D {
		t.Errorf("2D frame: %.0f allocs, budget %d", got, budget2D)
	}
}

// Budgets, in allocations per frame: what was measured after issue #144
// (before it: 204, 207, 204, 205, 219 and 3).
const (
	// Nothing: the command encoder, which carries its pass and command
	// buffer wrappers, stays on the stack when the caller does not let it
	// escape, as these frames do not.
	budget3D          = 0
	budget3DParticles = 0
	budget3DEmitter   = 0
	budget3DAnimated  = 0
	budget2D          = 0
	// The command encoder, which escapes through View3D.Render.
	budgetView3D = 1
	// The encoder, and the []float32 Post.uniforms returns each frame.
	budgetView3DPost = 2
)
