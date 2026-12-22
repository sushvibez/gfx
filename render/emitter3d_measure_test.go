//go:build !js

package render

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/particles"
)

// What a GPU emitter costs (roadmap G3-29), at 4,096, 16,384, 65,536 and
// 262,144 slots, every slot live: the compute pass that steps it one tick
// and the pass that draws it, each by the GPU's own pass timer, and what
// the frame spends on the CPU; then the CPU path there was before, twice:
// the very same particles (the CPU oracle stepped, its sprites sorted and
// uploaded by SetParticles, drawn by the same pass, so the draw is the
// same work but for the order), and a particles.Pool of as many particles
// of the same look (its own motion and growth, so its draw is not the
// same pixels). The picture is 1280×720: a floor, a wall, and a fountain
// 8 m across of glowing dots 3 to 6 cm in radius, or of lit puffs of
// smoke 10 to 30 cm. A bounded run: 20 frames to settle and 40 timed (16
// at 262,144), all of it twice. The first line of a table is the frame
// with no particles at all: its CPU time is in every other line's; the
// last is an emitter of 65,536 slots with 4,096 live (what empty slots
// cost).
//
//	GFX_EMITTER_COST=1 go test ./render -run TestEmitter3DCost -v
func TestEmitter3DCost(t *testing.T) {
	if os.Getenv("GFX_EMITTER_COST") == "" {
		t.Skip("set GFX_EMITTER_COST=1")
	}
	dev, q := headlessDevice(t)
	if inst, err := gpu.NewInstance(wgpuLib(t)); err == nil {
		if a, err := inst.RequestAdapter(nil); err == nil {
			t.Logf("adapter: %s; timestamp queries: %v", a.Name(), dev.HasTimestamps())
			a.Release()
		}
	}
	const W, H = 1280, 720
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Ambient = RGBA{R: 0.4, G: 0.4, B: 0.45, A: 1}
	r3.SetFrameSettings(fs)
	r3.SetRenderSize(W, H)
	r3.SetShadowArea(core.V3(0, 0, 0), 14)
	target := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateTexture2D(W, H, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	floorM := &Material{Color: RGBA{R: 0.4, G: 0.4, B: 0.4, A: 1}, Roughness: 0.9}
	wallM := &Material{Color: RGBA{R: 0.6, G: 0.55, B: 0.5, A: 1}, Roughness: 0.9}
	defer floorM.Release()
	defer wallM.Release()
	eye := core.V3(0, 3, 14)
	vp := core.Mat4Perspective(0.9, float32(W)/float32(H), 0.1, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 2.5, 0), core.V3(0, 1, 0)))
	timer := NewPassTimer(dev)
	defer timer.Release()
	const drawLabel = "particles.draw"
	frameNo := 0

	type cost struct{ sim, draw, cpu float64 } // ms, medians
	med := func(v []float64) float64 {
		if len(v) == 0 {
			return -1
		}
		slices.Sort(v)
		return v[len(v)/2]
	}
	// run draws settle+frames frames, calling step before each, and
	// returns the medians of the timed ones: the GPU's time in the compute
	// pass and in the particles' own pass, and the CPU's in step and
	// Render together. Without timestamp queries the GPU columns are -1.
	run := func(settle, frames int, step func()) cost {
		var sims, draws, cpus []float64
		first := frameNo + settle
		take := func(frame int, label string, ns int64) {
			if frame < first {
				return
			}
			switch label {
			case PassParticleSim:
				sims = append(sims, float64(ns)/1e6)
			case drawLabel:
				draws = append(draws, float64(ns)/1e6)
			}
		}
		for i := 0; i < settle+frames; i++ {
			t0 := instNow()
			step()
			r3.Begin(vp, core.V3(-0.4, -1, -0.5), eye)
			r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(60, 1, 60))), floorM)
			r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, 4, -8)).Mul(core.Mat4Scale(core.V3(30, 8, 0.5))), wallM)
			r3.DeferRain, r3.KeepDepth = true, true
			enc := dev.CreateCommandEncoder()
			timer.Begin(enc, frameNo)
			if err := r3.Render(enc, view, dview, gpu.Color{R: 0.2, G: 0.25, B: 0.3, A: 1}); err != nil {
				t.Fatal(err)
			}
			enc.PassLabel(drawLabel)
			r3.RenderRain(enc, view, dview)
			enc.PassLabel("")
			timer.End(enc)
			q.Submit(enc.Finish())
			if i >= settle {
				cpus = append(cpus, float64((instNow()-t0).Nanoseconds())/1e6)
			}
			// A headless loop outruns the results: wait for each frame's.
			timer.Flush(5*time.Second, take)
			frameNo++
		}
		// The work is done before the next block starts.
		if _, err := dev.ReadTexture(q, target, 4, 4); err != nil {
			t.Fatal(err)
		}
		return cost{sim: med(sims), draw: med(draws), cpu: med(cpus)}
	}

	type look struct {
		name  string
		kind  particles.Kind
		size  [2]float32
		color [2][4]float32
		emit  [2]float32
	}
	looks := []look{
		{"glow 3-6 cm", particles.Glow, [2]float32{0.03, 0.06}, [2][4]float32{{1, 0.6, 0.2, 0.9}, {1, 0.2, 0.05, 0}}, [2]float32{2, 1}},
		{"puff 10-30 cm", particles.Puff, [2]float32{0.1, 0.3}, [2][4]float32{{0.5, 0.5, 0.5, 0.5}, {0.6, 0.6, 0.6, 0}}, [2]float32{}},
	}
	const life = 2.0 // seconds: capacity/life a second keeps every slot live
	// Two rounds of everything: this machine's GPU times identical work in
	// bands, and something else may be running.
	for round := 1; round <= 2; round++ {
		var lines []string
		bare := run(20, 40, func() {})
		for _, lk := range looks {
			for _, capacity := range []int{4096, 16384, 65536, 262144} {
				frames := 40
				if capacity > 100000 {
					frames = 16
				}
				p := particles.EmitterParams{
					Seed: 7, Capacity: capacity, Rate: float32(capacity) / life,
					Pos: [3]float32{0, 0.5, 0}, Extent: [3]float32{8, 0, 8}, Dir: [3]float32{0, 1, 0}, Cone: 0.4,
					Speed: [2]float32{4, 9}, Life: [2]float32{life, life},
					Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1, 0, 0}, Drag: 0.3,
					HasGround: true, Ground: 0.05, Bounce: 0.3,
					Kind: lk.kind, Size: lk.size, Color: lk.color, Emit: lk.emit,
				}
				e, err := r3.NewEmitter(p)
				if err != nil {
					t.Fatal(err)
				}
				e.Step(int(life*60) + 8)
				e.Flush()
				g := run(20, frames, func() { e.Step(1) })
				live, st := e.Live(), e.Stats()
				e.Release()

				// The very same particles through SetParticles.
				o := particles.NewEmitter(p)
				var sprites []particles.Sprite
				stepOracle := func() {
					o.Step()
					sprites = o.Sprites(sprites[:0], particles.Vec3{})
					r3.SetParticles(sprites)
				}
				for i := 0; i < int(life*60)+8; i++ {
					o.Step()
				}
				same := run(20, frames, stepOracle)
				r3.SetParticles(nil)

				// As many through the pool.
				pool := particles.NewPool(particles.Flat{}, capacity, 7)
				perTick := capacity / int(life*60)
				stepPool := func() {
					pool.Step(1.0 / 60)
					for i := 0; i < perTick; i++ {
						pool.Add(particles.Particle{
							Pos:  particles.Vec3{X: pool.Rnd(-4, 4), Y: 0.5, Z: pool.Rnd(-4, 4)},
							Vel:  pool.Scatter(particles.Vec3{Y: 1}, 2).Scale(pool.Rnd(4, 9)),
							Life: life, R0: float64(lk.size[0]), R1: float64(lk.size[1]),
							Color: [3]float32{lk.color[0][0], lk.color[0][1], lk.color[0][2]}, Alpha: lk.color[0][3], Emit: lk.emit[0],
							Kind: lk.kind, Drag: 0.3, Gravity: true, Grounded: true, Ground: 0.05,
						})
					}
					sprites = pool.Sprites(sprites[:0])
					r3.SetParticles(sprites)
				}
				for i := 0; i < int(life*60)+8; i++ {
					stepPool()
				}
				c := run(20, frames, stepPool)
				cpuLive := len(pool.Parts)
				r3.SetParticles(nil)

				line := fmt.Sprintf("| %s | %d | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f | %.3f |",
					lk.name, capacity, g.sim, g.draw, g.cpu, same.draw, same.cpu, c.draw, c.cpu)
				lines = append(lines, line)
				t.Logf("%s, %d slots: emitter %d live (GPU %v): simulate %.3f ms, draw %.3f ms on the GPU, %.3f ms on the CPU a frame; the same %d particles as sprites: draw %.3f ms, CPU %.3f ms; a pool of %d: draw %.3f ms, CPU %.3f ms",
					lk.name, capacity, live, st.GPU, g.sim, g.draw, g.cpu, o.Live(), same.draw, same.cpu, cpuLive, c.draw, c.cpu)
			}
		}
		// What the empty slots cost: 65,536 slots with 4,096 of them live.
		sparse := particles.EmitterParams{
			Seed: 7, Capacity: 65536, Rate: 4096 / life,
			Pos: [3]float32{0, 0.5, 0}, Extent: [3]float32{8, 0, 8}, Dir: [3]float32{0, 1, 0}, Cone: 0.4,
			Speed: [2]float32{4, 9}, Life: [2]float32{life, life},
			Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1, 0, 0}, Drag: 0.3,
			HasGround: true, Ground: 0.05, Bounce: 0.3,
			Kind: looks[0].kind, Size: looks[0].size, Color: looks[0].color, Emit: looks[0].emit,
		}
		e, err := r3.NewEmitter(sparse)
		if err != nil {
			t.Fatal(err)
		}
		e.Step(int(life*60) + 8)
		e.Flush()
		g := run(20, 40, func() { e.Step(1) })
		lines = append(lines, fmt.Sprintf("| %s, %d live | 65536 | %.3f | %.3f | %.3f | | | | |", looks[0].name, e.Live(), g.sim, g.draw, g.cpu))
		e.Release()
		t.Logf("round %d\n| look | slots (all live unless said) | emitter: simulate GPU ms | draw GPU ms | frame CPU ms | same particles as sprites: draw GPU ms | frame CPU ms | pool: draw GPU ms | frame CPU ms |\n| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n| no particles | 0 | | | %.3f | | | | |\n%s",
			round, bare.cpu, joinLines(lines))
	}
	if s := timer.Stats(); s != (gpu.TimestampStats{}) {
		t.Logf("pass timer: %+v", s)
	}
}

func joinLines(l []string) string {
	out := ""
	for i, s := range l {
		if i > 0 {
			out += "\n"
		}
		out += s
	}
	return out
}
