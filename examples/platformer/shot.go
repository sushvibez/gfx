//go:build linux || windows

package main

import (
	"fmt"
	"image"
	"image/png"
	"os"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
)

const shotW, shotH = 960, 540

// screenshot replays to tick at (0: the end) and renders that frame
// offscreen.
func screenshot(path string, at uint64, out string) error {
	rp, err := replay.Load(path)
	if err != nil {
		return err
	}
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		return err
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		return err
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		return err
	}
	queue := device.Queue()
	target := device.CreateRenderTexture(shotW, shotH, gpu.FormatRGBA8Unorm)
	tv := target.CreateView()
	r, err := render.New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		return err
	}
	font, err := r.NewFont(goregular.TTF, 16)
	if err != nil {
		return err
	}
	regions, err := makeAtlas(r)
	if err != nil {
		return err
	}
	g, err := runSim(rp, at, regions, nil)
	if err != nil {
		return err
	}
	v := newView(g, regions, r, font)
	r.Begin(shotW, shotH)
	v.draw(r, shotW, shotH)
	enc := device.CreateCommandEncoder()
	pass := enc.BeginRenderPass(tv, gpu.Color{A: 1})
	if err := r.Flush(pass); err != nil {
		return err
	}
	pass.End()
	queue.Submit(enc.Finish())
	pix, err := device.ReadTexture(queue, target, shotW, shotH)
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
