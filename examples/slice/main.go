//go:build linux || windows

package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/frametrace"
)

const shotW, shotH = 640, 400

// coldFrames is how many of the route's first frames count as cold:
// streaming and first uploads happen there.
const coldFrames = 30

// cullDraws turns on frustum culling (roadmap G3-08) for every renderer
// the program makes.
var cullDraws bool

func main() {
	check := flag.Bool("check", false, "run the fixed route headlessly, checking its checkpoints; prints cold and warm frame times")
	trace := flag.String("trace", "", "with -check: write the route's frame trace (JSON Lines)")
	shot := flag.String("screenshot", "", "render the route at tick -at headlessly and write a PNG")
	at := flag.Int("at", 0, "with -screenshot: the route tick to render")
	fov := flag.Float64("fov", 0, "field of view in radians (0: the settings')")
	frames := flag.Int("frames", 0, "window: exit after N frames (0 = run the route until closed)")
	bake := flag.Bool("bake", false, "bake the level's indirect light into content/ (level.json's light.probes) and exit; needs no GPU")
	flag.BoolVar(&cullDraws, "cull", false, "leave static draws outside the camera's frustum out of the main pass (render.Renderer3D.Cull)")
	flag.BoolVar(&sliceLamps, "lamps", false, "hang four shadow-casting lamps (beside the walker and each prop); -check prints what the depth passes did")
	flag.IntVar(&shadowBudget, "shadow-budget", 0, "redraw at most N dirty shadow maps a frame (render.Renderer3D.SetShadowBudget; 0: all of them)")
	flag.BoolVar(&nodWalker, "nod", false, "the walker's head nods as it starts to walk: an action on an animation layer, which -check holds against the walker without it")
	flag.Parse()
	var err error
	switch {
	case *bake:
		err = runBake()
	case *check:
		err = runCheck(*trace, float32(*fov))
	case *shot != "":
		err = screenshot(*shot, *at, float32(*fov))
	default:
		err = runWindow(*frames, float32(*fov))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "slice:", err)
		os.Exit(1)
	}
}

// offscreen is a headless device and target.
type offscreen struct {
	dev    *gpu.Device
	q      *gpu.Queue
	target *gpu.Texture
	view   *gpu.TextureView
	dview  *gpu.TextureView
	r3     *render.Renderer3D

	queued, tested, culled int         // draws over the frames rendered (culling, G3-08)
	shadows                shadowTally // what the depth passes did over them (G3-13)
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
	dev, err := adapter.RequestDevice()
	if err != nil {
		return nil, err
	}
	o := &offscreen{dev: dev, q: dev.Queue()}
	o.target = dev.CreateRenderTexture(shotW, shotH, gpu.FormatRGBA8Unorm)
	o.view = o.target.CreateView()
	o.dview = dev.CreateDepthTexture(shotW, shotH).CreateView()
	if o.r3, err = render.New3D(dev, o.q, gpu.FormatRGBA8Unorm); err != nil {
		return nil, err
	}
	o.r3.SetShadowArea(core.V3(14, 0, 0), 30)
	o.r3.Cull = cullDraws
	o.r3.SetShadowBudget(shadowBudget)
	return o, nil
}

func (o *offscreen) frame(s *slice) error {
	s.draw(shotW, shotH)
	cs := o.r3.CullStats()
	o.queued, o.tested, o.culled = o.queued+o.r3.Draws(), o.tested+cs.Tested, o.culled+cs.Culled
	enc := o.dev.CreateCommandEncoder()
	if err := o.r3.Render(enc, o.view, o.dview, gpu.Color{R: 0.55, G: 0.68, B: 0.85, A: 1}); err != nil {
		return err
	}
	o.shadows.add(o.r3.ShadowStats())
	o.q.Submit(enc.Finish())
	return nil
}

// start opens the content and the slice on an offscreen renderer.
func start(fov float32) (*offscreen, *slice, string, error) {
	c, from, err := openContent()
	if err != nil {
		return nil, nil, "", err
	}
	o, s, err := startWith(c, fov)
	return o, s, from, err
}

// startWith is start over content already open.
func startWith(c *cooked, fov float32) (*offscreen, *slice, error) {
	o, err := newOffscreen()
	if err != nil {
		return nil, nil, err
	}
	s, err := newSlice(c, o.r3)
	if err != nil {
		return nil, nil, err
	}
	if fov > 0 {
		s.settings.FOV = fov
	}
	return o, s, nil
}

// frameAt runs the route to a tick, settles streaming and returns the
// frame's pixels (the preview).
func frameAt(o *offscreen, s *slice, at int) ([]byte, error) {
	for s.tick < at {
		s.step()
	}
	s.stream.settle()
	if err := o.frame(s); err != nil {
		return nil, err
	}
	return o.dev.ReadTexture(o.q, o.target, shotW, shotH)
}

// runCheck plays the route headlessly, every tick drawn, and checks its
// checkpoints.
func runCheck(tracePath string, fov float32) error {
	loadStart := time.Now()
	o, s, from, err := start(fov)
	if err != nil {
		return err
	}
	defer s.release()
	load := time.Since(loadStart)
	rec := frametrace.New(frametrace.Options{Build: "slice", Profile: fmt.Sprintf("offscreen-%dx%d", shotW, shotH), Fixture: "examples/slice route.json"})
	o.r3.OnPipeline = func(e render.PipelineEvent) { rec.Event(e.String()) }
	if doc, err := s.c.gltfDoc("props/crate.gltf"); err == nil && len(doc.Materials) > 0 {
		c := doc.Materials[0].BaseColor
		fmt.Printf("crate colour %.2f %.2f %.2f\n", c[0], c[1], c[2])
	}
	cps := s.route.Checkpoints
	next := 0
	// A checkpoint at tick T is checked once T ticks have run (and been
	// drawn), streaming settled first.
	for s.tick < s.route.length() {
		rec.BeginFrame()
		end := rec.Phase("sim")
		s.step()
		end()
		end = rec.Phase("render")
		err := o.frame(s)
		end()
		if err != nil {
			return err
		}
		rec.Submitted()
		rec.EndFrame()
		for next < len(cps) && cps[next].Tick == s.tick {
			if err := s.checkpoint(cps[next]); err != nil {
				return err
			}
			fmt.Printf("checkpoint %-14s tick %4d ok: cells %v, walker %s\n", cps[next].Name, s.tick, s.cells.active(), s.anims.State())
			next++
		}
	}
	if next != len(cps) {
		return fmt.Errorf("the route ended with %d of %d checkpoints run", next, len(cps))
	}
	if tracePath != "" {
		f, err := os.Create(tracePath)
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
	}
	var cold, warm []int64
	for i, f := range rec.Frames() {
		if i < coldFrames {
			cold = append(cold, f.CPUNs)
		} else {
			warm = append(warm, f.CPUNs)
		}
	}
	c, w := frametrace.Summarize(cold), frametrace.Summarize(warm)
	ms := func(ns int64) float64 { return float64(ns) / 1e6 }
	// The pipelines are the material ones the manifest declares and the
	// particle pass's and the emitter's, built when the emitter was made:
	// all before the first frame, in the load.
	warmed, onPath := o.r3.PipelineCounts()
	fmt.Printf("load: %.0f ms (the content opened, the device and the renderer made, %d pipelines built)\n", ms(load.Nanoseconds()), warmed)
	fmt.Printf("frames: cold (first %d) p50 %.2f max %.2f ms; warm p50 %.2f p99 %.2f ms; pipelines %d warmed, %d on the render path\n",
		coldFrames, ms(c.P50), ms(c.Max), ms(w.P50), ms(w.P99), warmed, onPath)
	if o.r3.Cull {
		fmt.Printf("culling: %d of %d draws left out of the main pass (%.0f%%; %d tested)\n",
			o.culled, o.queued, 100*float64(o.culled)/float64(max(o.queued, 1)), o.tested)
	}
	if st := o.r3.ProbeStats(); st.Probes > 0 {
		fmt.Printf("baked light: %d probes in %d volumes, %d bytes on the GPU (%s)\n", st.Probes, st.Volumes, st.Bytes, s.level.Light.Probes)
	}
	if sliceLamps || shadowBudget > 0 {
		fmt.Println(o.shadows.String())
	}
	if s.emitter != nil {
		line, err := s.emitterReport()
		if err != nil {
			return err
		}
		fmt.Println(line)
	}
	if n := s.nod; n != nil {
		if n.err != nil {
			return n.err
		}
		fmt.Printf("walker nod: %d actions of %d ticks on the Head layer, the head moved on %d ticks, the spine on none, each action gone on its tick\n", n.count, n.ticks, n.moved)
	}
	fmt.Printf("route ok: %d checkpoints, %d ticks, walker steps %d, from %s\n", len(cps), s.route.length(), s.steps, from)
	return nil
}

func screenshot(path string, at int, fov float32) error {
	o, s, _, err := start(fov)
	if err != nil {
		return err
	}
	defer s.release()
	pix, err := frameAt(o, s, at)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, &image.RGBA{Pix: pix, Stride: shotW * 4, Rect: image.Rect(0, 0, shotW, shotH)}); err != nil {
		return err
	}
	fmt.Println("wrote", path)
	return nil
}

// runWindow plays the route in a window, looping it.
func runWindow(maxFrames int, fov float32) error {
	c, _, err := openContent()
	if err != nil {
		return err
	}
	win, err := app.NewWindow(app.Options{Title: "graphics: slice", Width: 1024, Height: 640})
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
	dev, err := adapter.RequestDevice()
	if err != nil {
		return err
	}
	q := dev.Queue()
	format := surface.PreferredFormat(adapter)
	w, h := win.Size()
	surface.Configure(dev, w, h, format)
	r3, err := render.New3D(dev, q, format)
	if r3 != nil {
		r3.Cull = cullDraws
	}
	if err != nil {
		return err
	}
	r3.SetShadowArea(core.V3(14, 0, 0), 30)
	r3.SetShadowBudget(shadowBudget)
	s, err := newSlice(c, r3)
	if err != nil {
		return err
	}
	defer s.release()
	if fov > 0 {
		s.settings.FOV = fov
	}
	depth := dev.CreateDepthTexture(w, h)
	dview := depth.CreateView()
	tick := time.Second / time.Duration(s.route.TickHz)
	last := time.Now()
	var acc time.Duration
	rendered := 0
	win.EachFrame(func() bool {
		now := time.Now()
		acc += now.Sub(last)
		last = now
		for acc >= tick {
			acc -= tick
			if s.tick >= s.route.length() {
				s.tick = 0
			}
			s.step()
		}
		if nw, nh := win.Size(); nw != w || nh != h {
			w, h = nw, nh
			surface.Configure(dev, w, h, format)
			dview.Release()
			depth.Release()
			depth = dev.CreateDepthTexture(w, h)
			dview = depth.CreateView()
		}
		tex, ok := surface.CurrentTexture()
		if !ok {
			surface.Configure(dev, w, h, format)
			return true
		}
		view := tex.CreateView()
		s.draw(w, h)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, view, dview, gpu.Color{R: 0.55, G: 0.68, B: 0.85, A: 1}); err != nil {
			fmt.Fprintln(os.Stderr, "slice:", err)
			return false
		}
		q.Submit(enc.Finish())
		surface.Present()
		view.Release()
		tex.Release()
		rendered++
		return maxFrames == 0 || rendered < maxFrames
	})
	return nil
}
