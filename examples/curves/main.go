//go:build linux || windows || js

// Curves shows the meshes render makes along a core.Curve: a road and a
// pipe swept along one, a railway of one piece of track repeated and bent
// round it, and a cable hung between posts.
//
//	go run ./curves
//	go run ./curves -screenshot out.png
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/examples/internal/orbit"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
)

// part is one mesh of the scene and how it looks.
type part struct {
	mesh             *render.Mesh
	color            render.RGBA
	metal, roughness float32
}

func disc(r float32, n int) []core.Vec2 {
	out := make([]core.Vec2, n)
	for i := range out {
		s, c := math32.Sincos(float32(i) / float32(n) * 2 * math32.Pi)
		out[i] = core.V2(r*c, r*s)
	}
	return out
}

func box(w, y0, y1 float32) []core.Vec2 {
	return []core.Vec2{{X: -w / 2, Y: y0}, {X: w / 2, Y: y0}, {X: w / 2, Y: y1}, {X: -w / 2, Y: y1}}
}

func buildScene(r *render.Renderer3D) []part {
	up := core.V3(0, 1, 0)
	var out []part
	add := func(verts []render.Vertex3D, idx []uint32, c render.RGBA, metal, rough float32) {
		out = append(out, part{r.NewMesh(verts, idx), c, metal, rough})
	}
	line := func(pts ...core.Vec3) *core.Curve { return core.CurveThrough(pts, false) }

	verts, idx := render.Sweep(line(core.V3(-40, -0.05, 0), core.V3(40, -0.05, 0)), []core.Vec2{{X: -40}, {X: 40}}, render.SweepOptions{Open: true, Up: up})
	add(verts, idx, render.RGBA{R: 0.33, G: 0.42, B: 0.27, A: 1}, 0, 0.95)

	// A road over a rise, with its kerbs.
	road := line(core.V3(-14, 0, 6), core.V3(-5, 0.4, 5), core.V3(1, 1.5, 1), core.V3(8, 0.5, 3), core.V3(15, 0, -3))
	verts, idx = render.Sweep(road, []core.Vec2{{X: -1.2}, {X: 1.2}}, render.SweepOptions{Open: true, Up: up})
	add(verts, idx, render.RGBA{R: 0.16, G: 0.16, B: 0.18, A: 1}, 0, 0.9)
	for _, side := range []float32{-1.3, 1.3} {
		kerb := box(0.2, -0.3, 0.12)
		for i := range kerb {
			kerb[i].X += side
		}
		verts, idx = render.Sweep(road, kerb, render.SweepOptions{Up: up})
		add(verts, idx, render.RGBA{R: 0.7, G: 0.7, B: 0.68, A: 1}, 0, 0.8)
	}

	// A loop of railway: one piece of track, two rails and two sleepers long,
	// made straight and then laid round the loop.
	var tv []render.Vertex3D
	var ti []uint32
	join := func(v []render.Vertex3D, i []uint32, at core.Vec3) {
		base := uint32(len(tv))
		for _, x := range v {
			x.Pos = x.Pos.Add(at)
			tv = append(tv, x)
		}
		for _, k := range i {
			ti = append(ti, base+k)
		}
	}
	run := func(z float32) *core.Curve { return line(core.V3(0, 0, 0), core.V3(0, 0, z)) }
	for _, x := range []float32{-0.35, 0.35} {
		v, i := render.Sweep(run(1), box(0.07, 0.1, 0.24), render.SweepOptions{Up: up, MaxStep: 0.1, NoCaps: true})
		join(v, i, core.V3(x, 0, 0))
	}
	for _, z := range []float32{0.15, 0.65} {
		v, i := render.Sweep(run(0.2), box(1.1, 0, 0.1), render.SweepOptions{Up: up})
		join(v, i, core.V3(0, 0, z))
	}
	loop := core.CurveThrough([]core.Vec3{{X: -9, Z: -2}, {X: -5, Z: -7}, {X: 2, Z: -6}, {X: 6, Z: -9}, {X: 1, Z: -13}, {X: -8, Z: -10}}, true)
	verts, idx = render.BendMesh(loop, tv, ti, render.BendOptions{Up: up})
	add(verts, idx, render.RGBA{R: 0.5, G: 0.4, B: 0.33, A: 1}, 0.3, 0.5)

	// A pipe that turns every way, without twisting.
	pipe := line(core.V3(7, 0, 8), core.V3(7, 3, 8), core.V3(4, 4, 8), core.V3(3, 2, 6), core.V3(0, 3, 7), core.V3(-2, 5, 9), core.V3(-5, 3, 8), core.V3(-5, 0, 8))
	verts, idx = render.Sweep(pipe, disc(0.3, 20), render.SweepOptions{})
	add(verts, idx, render.RGBA{R: 0.9, G: 0.45, B: 0.12, A: 1}, 0.1, 0.35)

	// A cable slung between posts.
	var cable []core.Vec3
	for i := range 4 {
		x := float32(i)*8 - 12
		verts, idx = render.Sweep(line(core.V3(x, 0, -4), core.V3(x, 4.5, -4)), disc(0.12, 12), render.SweepOptions{})
		add(verts, idx, render.RGBA{R: 0.45, G: 0.3, B: 0.2, A: 1}, 0, 0.9)
		cable = append(cable, core.V3(x, 4.4, -4))
		if i < 3 {
			cable = append(cable, core.V3(x+4, 3.4, -4))
		}
	}
	verts, idx = render.Sweep(line(cable...), disc(0.05, 8), render.SweepOptions{})
	add(verts, idx, render.RGBA{R: 0.08, G: 0.08, B: 0.09, A: 1}, 0, 0.6)
	return out
}

func draw(r *render.Renderer3D, parts []part) {
	for _, p := range parts {
		r.DrawPBR(p.mesh, core.Mat4Identity(), p.color, p.metal, p.roughness, nil)
	}
}

func main() {
	frames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	shot := flag.String("screenshot", "", "render one frame headlessly and write a PNG")
	flag.Parse()
	var err error
	if *shot != "" {
		err = screenshot(*shot)
	} else {
		err = run(*frames)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "curves:", err)
		os.Exit(1)
	}
}

func newCamera() *orbit.Camera {
	return &orbit.Camera{Target: core.V3(0, 1, -1), Distance: 24, Yaw: 0.35, Pitch: 0.55}
}

func frameCamera(w, h int) (core.Mat4, core.Vec3) {
	return newCamera().ViewProj(w, h)
}

var lightDir = core.V3(-0.5, -1, -0.4)

func run(maxFrames int) error {
	win, err := app.NewWindow(app.Options{Title: "graphics: curves", Width: 900, Height: 640})
	if err != nil {
		return err
	}
	defer win.Destroy()
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		return err
	}
	surface, err := plat.NewSurface(inst, win)
	if err != nil {
		return err
	}
	adapter, err := inst.RequestAdapter(surface)
	if err != nil {
		return err
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		return err
	}
	queue := device.Queue()
	format := surface.PreferredFormat(adapter)
	w, h := win.Size()
	surface.Configure(device, w, h, format)

	r, err := render.New3D(device, queue, format)
	if err != nil {
		return err
	}
	parts := buildScene(r)
	r.SetShadowArea(core.V3(0, 0, 0), 18)
	cam := newCamera()

	depth := device.CreateDepthTexture(w, h)
	depthView := depth.CreateView()

	rendered := 0
	win.EachFrame(func() bool {
		cam.Handle(win.MouseEvents())
		if nw, nh := win.Size(); nw != w || nh != h {
			w, h = nw, nh
			surface.Configure(device, w, h, format)
			depthView.Release()
			depth.Release()
			depth = device.CreateDepthTexture(w, h)
			depthView = depth.CreateView()
		}
		tex, ok := surface.CurrentTexture()
		if !ok {
			surface.Configure(device, w, h, format)
			return true
		}
		view := tex.CreateView()

		vp, eye := cam.ViewProj(w, h)
		r.Begin(vp, lightDir, eye)
		draw(r, parts)

		enc := device.CreateCommandEncoder()
		if err := r.Render(enc, view, depthView, gpu.Color{R: 0.55, G: 0.65, B: 0.75, A: 1}); err != nil {
			return false
		}
		queue.Submit(enc.Finish())
		surface.Present()
		view.Release()
		tex.Release()
		rendered++
		return maxFrames == 0 || rendered < maxFrames
	})
	fmt.Printf("rendered %d frames\n", rendered)
	return nil
}
