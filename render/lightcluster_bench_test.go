//go:build !js

package render

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// benchLights is n point lights spread evenly over the bench scene's
// floor, each reaching about 5 m.
func benchLights(n int) []PointLight {
	side := int(math32.Ceil(math32.Sqrt(float32(n))))
	ls := make([]PointLight, n)
	for i := range ls {
		x := (float32(i%side)+0.5)/float32(side)*36 - 18
		z := (float32(i/side)+0.5)/float32(side)*36 - 18
		ls[i] = PointLight{Pos: core.V3(x, 1.5, z), Color: RGBA{R: 0.5 + 0.5*float32(i%3)/2, G: 0.6, B: 1 - 0.5*float32(i%5)/4, A: 1}, Energy: 4, Range: 5}
	}
	return ls
}

// BenchmarkLitFrame draws frames at 1024×640 of a 40 m floor with 64
// blocks on it under n point lights: Begin (which assigns the lights), 65
// material draws, Render, Submit, WaitIdle. For each n it draws these ways
// turn by turn, a frame each, so that what else the machine is doing (and
// the clock of a laptop's GPU) falls on all of them alike:
//
//	clusters  the default grid
//	plain16   LightClusterConfig.Plain: one cluster listing the first 16
//	all       one cluster listing every light: the plain loop over them all
//	oldloop   a second renderer whose shader has the light loop as it was
//	          before the clusters (plainLoopShader), over the first 16
//
// and reports each one's medians: Begin on the CPU, the main pass on the
// GPU's own clock (where the device has timestamp queries) and the whole
// frame. ns/op is one turn of all of them.
func BenchmarkLitFrame(b *testing.B) {
	const w, h = 1024, 640
	dev, q := headlessDevice(b)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		b.Fatal(err)
	}
	defer r3.Release()
	keep := shaderMaterial
	shaderMaterial = plainLoopShader(b)
	rOld, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	shaderMaterial = keep
	if err != nil {
		b.Fatal(err)
	}
	defer rOld.Release()
	modes := []string{"clusters", "plain16", "all", "oldloop"}
	// setMode makes ready the renderer a mode draws with, and returns it.
	setMode := func(mode string) *Renderer3D {
		switch mode {
		case "oldloop":
			return rOld
		case "plain16":
			r3.SetLightClusters(LightClusterConfig{Plain: true})
		case "all":
			r3.SetLightClusters(LightClusterConfig{TilesX: 1, TilesY: 1, Slices: 1, MaxPerCluster: 256})
		default:
			r3.SetLightClusters(LightClusterConfig{})
		}
		return r3
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	r3.SetFrameSettings(fs)
	rOld.SetFrameSettings(fs)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateDepthTexture(w, h)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	eye := core.V3(0, 14, 24)
	vp := core.Mat4Perspective(0.9, float32(w)/h, 0.2, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	grey := &Material{Color: RGBA{R: 0.8, G: 0.8, B: 0.8, A: 1}, Roughness: 0.8}
	gloss := &Material{Color: RGBA{R: 0.7, G: 0.5, B: 0.3, A: 1}, Roughness: 0.35, Metallic: 0.6}
	floor := core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(40, 1, 40)))
	var blocks [64]core.Mat4
	for i := range blocks {
		blocks[i] = core.Mat4Translate(core.V3(float32(i%8)*4.5-15.75, 0.5+0.25*float32(i%3), float32(i/8)*4.5-15.75)).
			Mul(core.Mat4Scale(core.V3(1.2, 1+0.5*float32(i%3), 1.2)))
	}
	timer := NewPassTimer(dev)
	defer timer.Release()
	type times struct{ begin, main, frame []int64 }
	var got map[string]*times
	var modeOf []string // by frame index
	onPass := func(frame int, label string, ns int64) {
		if label == PassMain && got[modeOf[frame]] != nil {
			got[modeOf[frame]].main = append(got[modeOf[frame]].main, ns)
		}
	}
	frame := func(mode string) {
		r3 := setMode(mode)
		tm := got[mode]
		t0 := instNow()
		r3.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
		t1 := instNow()
		r3.DrawMaterial(r3.CubeMesh(), floor, grey)
		for i, m := range blocks {
			mat := grey
			if i%2 == 1 {
				mat = gloss
			}
			r3.DrawMaterial(r3.CubeMesh(), m, mat)
		}
		enc := dev.CreateCommandEncoder()
		timer.Begin(enc, len(modeOf))
		modeOf = append(modeOf, mode)
		if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			b.Fatal(err)
		}
		timer.End(enc)
		q.Submit(enc.Finish())
		dev.WaitIdle()
		t2 := instNow()
		timer.Collect(onPass)
		if tm != nil {
			tm.begin = append(tm.begin, (t1 - t0).Nanoseconds())
			tm.frame = append(tm.frame, (t2 - t0).Nanoseconds())
		}
	}
	median := func(v []int64) float64 {
		if len(v) == 0 {
			return 0
		}
		slices.Sort(v)
		return float64(v[len(v)/2]) / 1e3
	}
	// A pipeline's first frames run slow (the driver is still optimising
	// its shader, and a laptop GPU's clock has to come up): draw through
	// that before measuring.
	r3.SetPointLights(benchLights(16))
	rOld.SetPointLights(benchLights(16))
	for i := 0; i < 500; i++ {
		for _, mode := range modes {
			frame(mode)
		}
	}
	timer.Flush(time.Second, onPass)
	for _, n := range []int{0, 4, 16, 64, 256} {
		var modes []string
		for _, mode := range []string{"clusters", "plain16", "all", "oldloop"} {
			if (n > 16 && (mode == "plain16" || mode == "oldloop")) || (mode == "all" && n < 16) {
				continue
			}
			modes = append(modes, mode)
		}
		b.Run(fmt.Sprintf("lights=%d", n), func(b *testing.B) {
			r3.SetPointLights(benchLights(n))
			rOld.SetPointLights(benchLights(n))
			got = map[string]*times{}
			for i := 0; i < 10; i++ {
				for _, mode := range modes {
					frame(mode) // pipelines, buffers and the shadow map settle
				}
			}
			timer.Flush(time.Second, onPass)
			for _, mode := range modes {
				got[mode] = &times{}
			}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for _, mode := range modes {
					frame(mode)
				}
			}
			b.StopTimer()
			timer.Flush(time.Second, onPass)
			for _, mode := range modes {
				tm := got[mode]
				b.ReportMetric(median(tm.begin), mode+"-begin-µs")
				b.ReportMetric(median(tm.frame), mode+"-frame-µs")
				if len(tm.main) > 0 {
					b.ReportMetric(median(tm.main), mode+"-gpu-main-µs")
				}
			}
		})
	}
}
