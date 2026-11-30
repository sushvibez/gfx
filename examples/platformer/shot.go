//go:build linux || windows

package main

import (
	"fmt"
	"image"
	"image/png"
	"os"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/frametrace"
)

// offscreen is the renderer at the baseline profile.
type offscreen struct {
	device  *gpu.Device
	queue   *gpu.Queue
	target  *gpu.Texture
	tv      *gpu.TextureView
	r       *render.Renderer2D
	font    *render.Font
	regions *atlasRegions
}

func newOffscreen() (*offscreen, error) {
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		return nil, err
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		return nil, err
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		return nil, err
	}
	queue := device.Queue()
	target := device.CreateRenderTexture(shotW, shotH, gpu.FormatRGBA8Unorm)
	tv := target.CreateView()
	r, err := render.New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		return nil, err
	}
	font, err := r.NewFont(goregular.TTF, 16)
	if err != nil {
		return nil, err
	}
	regions, err := makeAtlas(r)
	if err != nil {
		return nil, err
	}
	return &offscreen{device: device, queue: queue, target: target, tv: tv, r: r, font: font, regions: regions}, nil
}

// frame renders a view of the game.
func (o *offscreen) frame(v *view) error {
	o.r.Begin(shotW, shotH)
	v.draw(o.r, shotW, shotH)
	enc := o.device.CreateCommandEncoder()
	pass := enc.BeginRenderPass(o.tv, gpu.Color{A: 1})
	if err := o.r.Flush(pass); err != nil {
		return err
	}
	pass.End()
	o.queue.Submit(enc.Finish())
	return nil
}

// screenshot plays the route to tick at (0: the end) and renders that
// frame offscreen.
func screenshot(r *route, at uint64, out string) error {
	o, err := newOffscreen()
	if err != nil {
		return err
	}
	g, err := r.play(at, o.regions, nil)
	if err != nil {
		return err
	}
	if err := o.frame(newView(g, o.regions, o.r, o.font)); err != nil {
		return err
	}
	pix, err := o.device.ReadTexture(o.queue, o.target, shotW, shotH)
	if err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, &image.RGBA{Pix: pix, Stride: shotW * 4, Rect: image.Rect(0, 0, shotW, shotH)}); err != nil {
		return err
	}
	fmt.Println("wrote", out)
	return nil
}

// traceRoute plays the route at one tick per frame, each tick simulated
// and rendered offscreen at the baseline profile, and writes the frame
// trace (phases "sim" and "render", GC, draws, uploads, submits).
func traceRoute(r *route, path string) error {
	o, err := newOffscreen()
	if err != nil {
		return err
	}
	rec := frametrace.New(frametrace.Options{Profile: fmt.Sprintf("offscreen-%dx%d", shotW, shotH), Fixture: fixture + " " + r.name})
	var ferr error
	var v *view
	_, err = r.play(0, o.regions, func(g *game, _ tickWork) {
		if ferr != nil {
			return
		}
		if v == nil {
			v = newView(g, o.regions, o.r, o.font)
		}
		rec.BeginFrame()
		end := rec.Phase("render")
		ferr = o.frame(v)
		end()
		rec.Submitted() // offscreen: no swapchain, nothing presents
		rec.EndFrame()
	})
	if err == nil {
		err = ferr
	}
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := rec.WriteJSONL(f); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	var cpu []int64
	for _, fr := range rec.Frames() {
		cpu = append(cpu, fr.CPUNs)
	}
	c := frametrace.Summarize(cpu)
	ms := func(ns int64) float64 { return float64(ns) / 1e6 }
	fmt.Printf("trace %s: %d frames; cpu p50 %.2f p95 %.2f p99 %.2f max %.2f ms; gpu timing %s\n",
		path, len(rec.Frames()), ms(c.P50), ms(c.P95), ms(c.P99), ms(c.Max), rec.Header().GPUTiming)
	return nil
}
