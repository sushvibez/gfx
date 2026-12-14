//go:build !js

package render

import (
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// What the motion vectors cost on the GPU, by the pass timer (issue 298):
// the mover scene's walking figure with 500 boxes, a quarter of them
// moving, at 1920×1080 and at a render scale of 0.7, with temporal
// anti-aliasing resolved from the camera alone (and the movers'
// rectangles), from motion vectors, and off. The three are run in turn,
// several rounds, and each round's medians printed: one machine's GPU has
// been seen to time identical work in two bands.
//
//	GFX_VELOCITY_MEASURE=1 go test ./render -run TestVelocityMeasure -v
func TestVelocityMeasure(t *testing.T) {
	if os.Getenv("GFX_VELOCITY_MEASURE") == "" {
		t.Skip("set GFX_VELOCITY_MEASURE=1")
	}
	dev, q := headlessDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the device has no timestamp queries: nothing to time the passes with")
	}
	const W, H = 1920, 1080
	const warm, frames, rounds = 60, 300, 4
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Sun = RGBA{R: 2.5, G: 2.4, B: 2.2, A: 1}
	fs.Ambient = RGBA{R: 0.35, G: 0.38, B: 0.42, A: 1}
	r3.SetFrameSettings(fs)
	r3.SetShadowArea(core.V3(0, 0, -7), 14)
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r3.setPostViews(nil, nil)
		r3.Begin(core.Mat4Identity(), core.V3(0, -1, 0), core.Vec3{})
		post.Release()
	}()
	sun := core.V3(-0.4, -1, -0.5)
	post.Atmosphere = Atmosphere{Sky: true, SunDir: sun, Sun: [3]float32{2.5, 2.4, 2.2}, Ambient: [3]float32{0.35, 0.38, 0.42},
		Zenith: [3]float32{0.12, 0.17, 0.26}, Horizon: [3]float32{0.37, 0.39, 0.41}}
	target := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	tview := target.CreateView()
	defer func() { tview.Release(); target.Release() }()
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := r3.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()
	player := NewAnimationPlayer(m, doc.Animations)
	player.Play(doc.Animations[0].Name, PlayOpts{Loop: true})
	lo, hi := m.Bounds()
	size := 1.8 / max(hi.Y-lo.Y, 1e-3)
	figC := RGBA{R: 0.06, G: 0.07, B: 0.05, A: 1}
	floorM := &Material{Color: RGBA{R: 0.45, G: 0.45, B: 0.45, A: 1}, Roughness: 0.9}
	wallM := &Material{Color: RGBA{R: 0.85, G: 0.84, B: 0.8, A: 1}, Roughness: 0.9}
	limbM := &Material{Color: figC, Roughness: 0.8}
	boxM := &Material{Color: RGBA{R: 0.7, G: 0.35, B: 0.2, A: 1}, Roughness: 0.7}
	for _, mm := range []*Material{floorM, wallM, limbM, boxM} {
		defer mm.Release()
	}
	eye := core.V3(0, 1.6, 0)
	proj := core.Mat4Perspective(0.9, float32(W)/float32(H), 0.1, 200)
	view := core.Mat4LookAt(eye, core.V3(0, 1.3, -7), core.V3(0, 1, 0))
	floor := core.Mat4Translate(core.V3(0, -0.5, -8)).Mul(core.Mat4Scale(core.V3(60, 1, 40)))
	wall := core.Mat4Translate(core.V3(0, 1.5, -12)).Mul(core.Mat4Scale(core.V3(16, 3, 0.4)))
	timer := NewPassTimer(dev)
	defer timer.Release()

	type result struct {
		main, taa, sum, cpu float64 // ms: medians over the block's frames
	}
	frameNo := 0
	// block draws warm+frames frames of one configuration and returns the
	// medians of the frames after the warm-up.
	block := func(scale float32, taa, velocity bool) result {
		rw, rh := max(int(W*scale+0.5), 1), max(int(H*scale+0.5), 1)
		post.Settings = moverLook()
		post.Settings.TAA = taa
		first := frameNo + warm
		type acc struct{ main, taa, sum int64 }
		got := map[int]*acc{}
		take := func(frame int, label string, ns int64) {
			if frame < first {
				return
			}
			a := got[frame]
			if a == nil {
				a = &acc{}
				got[frame] = a
			}
			a.sum += ns
			switch label {
			case PassMain:
				a.main += ns
			case PassPostTAA:
				a.taa += ns
			}
		}
		var cpu []float64
		for i := 0; i < warm+frames; i++ {
			player.Advance(1.0 / 60)
			post.Resize(rw, rh)
			r3.SetRenderSize(rw, rh)
			r3.setPostViews(nil, post.SheenView())
			post.Projection, post.View, post.DeltaTime = proj, view, 1.0/60
			r3.Begin(proj.Mul(view), sun, eye)
			r3.DrawMaterial(r3.CubeMesh(), floor, floorM)
			r3.DrawMaterial(r3.CubeMesh(), wall, wallM)
			f := float32(frameNo)
			for k := 0; k < 500; k++ {
				fk := float32(k)
				x, y, z := -7.4+0.6*float32(k%25), 0.2+0.45*float32((k/25)%5), -5-1.5*float32(k/125)
				if k%4 == 0 {
					x += 0.25 * float32(math.Sin(float64(0.11*f+fk)))
					y += 0.1 * float32(math.Cos(float64(0.07*f+fk)))
				}
				r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(x, y, z)).Mul(core.Mat4Scale(core.V3(0.3, 0.3, 0.3))), boxM)
			}
			span := float32(5)
			d := float32(math.Mod(float64(f*moverSpeed), float64(2*span)))
			x := -span/2 + d
			if d > span {
				x = span/2 - (d - span)
			}
			body := core.Mat4Translate(core.V3(x, 0, -4))
			m.DrawTinted(r3, body.Mul(core.Mat4Scale(core.V3(size, size, size))).Mul(core.Mat4Translate(core.V3(0, -lo.Y, 0))), figC)
			sw := float32(math.Sin(float64(f) * 0.22))
			for _, l := range []struct{ x, y, len, sign float32 }{{-0.22, 1.45, 0.7, 1}, {0.22, 1.45, 0.7, -1}, {-0.1, 0.9, 0.9, -1}, {0.1, 0.9, 0.9, 1}} {
				limb := body.Mul(core.Mat4Translate(core.V3(l.x, l.y, 0))).Mul(core.Mat4RotateZ(0.6 * sw * l.sign)).
					Mul(core.Mat4Translate(core.V3(0, -l.len/2, 0))).Mul(core.Mat4Scale(core.V3(0.09, l.len, 0.09)))
				r3.DrawMaterial(r3.CubeMesh(), limb, limbM)
			}
			r3.Mover(core.V3(x-0.85, 0, -4.6), core.V3(x+0.85, 1.55, -3.4))
			post.UseShadow(r3)
			if velocity {
				post.UseVelocity(r3)
			}
			if dx, dy := post.Jitter(); dx != 0 || dy != 0 {
				r3.Jitter(dx, dy)
			}
			r3.KeepDepth = true
			enc := dev.CreateCommandEncoder()
			timer.Begin(enc, frameNo)
			t0 := time.Now()
			if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{R: 0.2, G: 0.22, B: 0.25, A: 1}); err != nil {
				t.Fatal(err)
			}
			if i >= warm {
				cpu = append(cpu, float64(time.Since(t0).Nanoseconds())/1e6)
			}
			post.Render(enc, tview)
			timer.End(enc)
			q.Submit(enc.Finish())
			// A headless loop outruns the results (the ring would drop
			// frames): wait for each frame's before the next.
			timer.Flush(2*time.Second, take)
			frameNo++
		}
		if taa && velocity != post.taa.velUsed {
			t.Fatalf("velocity %v, but the resolve read motion vectors: %v", velocity, post.taa.velUsed)
		}
		var mains, taas, sums []float64
		for _, a := range got {
			mains = append(mains, float64(a.main)/1e6)
			taas = append(taas, float64(a.taa)/1e6)
			sums = append(sums, float64(a.sum)/1e6)
		}
		if len(sums) < frames/2 {
			t.Fatalf("%d of %d frames were timed (%+v)", len(sums), frames, timer.Stats())
		}
		med := func(v []float64) float64 {
			slices.Sort(v)
			return v[len(v)/2]
		}
		return result{med(mains), med(taas), med(sums), med(cpu)}
	}
	for _, scale := range []float32{1, 0.7} {
		var all [3][]result
		names := [3]string{"(a) TAA, camera only", "(b) TAA, motion vectors", "(c) TAA off"}
		for round := 0; round < rounds; round++ {
			for c := range all {
				r := block(scale, c != 2, c == 1)
				all[c] = append(all[c], r)
				t.Logf("scale %.1f round %d %-24s main %.3f ms, resolve %.3f ms, every pass %.3f ms; Render on the CPU %.3f ms",
					scale, round, names[c], r.main, r.taa, r.sum, r.cpu)
			}
		}
		rng := func(rs []result, f func(result) float64) (lo, mid, hi float64) {
			var v []float64
			for _, r := range rs {
				v = append(v, f(r))
			}
			slices.Sort(v)
			return v[0], (v[(len(v)-1)/2] + v[len(v)/2]) / 2, v[len(v)-1]
		}
		for _, f := range []struct {
			name string
			of   func(result) float64
		}{{"main pass", func(r result) float64 { return r.main }}, {"TAA resolve", func(r result) float64 { return r.taa }},
			{"every pass", func(r result) float64 { return r.sum }}, {"CPU Render", func(r result) float64 { return r.cpu }}} {
			al, am, ah := rng(all[0], f.of)
			bl, bm, bh := rng(all[1], f.of)
			cl, cm, ch := rng(all[2], f.of)
			pct := 0.0
			if am > 0 {
				pct = (bm - am) / am * 100
			}
			t.Logf("scale %.1f %-11s (a) %.3f ms [%.3f…%.3f], (b) %.3f ms [%.3f…%.3f], (c) %.3f ms [%.3f…%.3f]; (b)-(a) %+.3f ms (%+.1f%%)",
				scale, f.name, am, al, ah, bm, bl, bh, cm, cl, ch, bm-am, pct)
		}
	}
}
