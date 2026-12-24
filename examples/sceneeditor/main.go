//go:build linux || windows || js

package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/examples/internal/orbit"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

var lightDir = core.V3(-0.5, -1, -0.4)

func main() {
	scenePath := flag.String("scene", "", "scene document to open (default: the built-in scene)")
	savePath := flag.String("save", "", "where Ctrl+S saves the scene (default: the -scene file)")
	emitterPath := flag.String("emitter", "", "the emitter source (*.emitter.json) the scene's emitter node edits and Ctrl+S saves (default: <id>.emitter.json beside the -scene file, or the built-in sparks)")
	shot := flag.String("screenshot", "", "render one frame headlessly and write a PNG")
	frames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	flag.Parse()
	if err := mainErr(*scenePath, *savePath, *emitterPath, *shot, *frames); err != nil {
		fmt.Fprintln(os.Stderr, "sceneeditor:", err)
		os.Exit(1)
	}
}

func mainErr(scenePath, savePath, emitterPath, shot string, frames int) error {
	doc, lib := defaultScene()
	sources := map[content.ID]string{}
	if scenePath == "" && shot == "" {
		// The built-in shelf, written out so it can be edited and
		// reimported.
		p := filepath.Join(os.TempDir(), "sceneeditor-shelf.scene.json")
		if b, err := lib[shelfSceneID].Encode(); err == nil && os.WriteFile(p, b, 0o644) == nil {
			sources[shelfSceneID] = p
			fmt.Println("the shelf scene is", p, "(edit it, then Reimport shelf)")
		}
	}
	if scenePath != "" {
		b, err := os.ReadFile(scenePath)
		if err != nil {
			return err
		}
		if doc, err = scenefile.Decode(b); err != nil {
			return err
		}
		if savePath == "" {
			savePath = scenePath
		}
		// The scenes it instances: <id>.scene.json beside it.
		lib = map[content.ID]*scenefile.Doc{}
		for i := range doc.Nodes {
			inst, ok := instanceOf(&doc.Nodes[i])
			if !ok {
				continue
			}
			p := filepath.Join(filepath.Dir(scenePath), inst.Scene.String()+".scene.json")
			b, err := os.ReadFile(p)
			if err != nil {
				return fmt.Errorf("instanced scene %s: %w", inst.Scene, err)
			}
			if lib[inst.Scene], err = scenefile.Decode(b); err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			sources[inst.Scene] = p
		}
	}
	e, err := NewEditor(doc, lib)
	if err != nil {
		return err
	}
	e.Sources = sources
	e.SavePath = savePath
	if err := openEmitters(e, scenePath, emitterPath, shot == ""); err != nil {
		return err
	}
	if shot != "" {
		e.Select(doc.Nodes[2].ID)
		return headless(e, shot)
	}
	return run(e, frames)
}

// openEmitters opens the emitter resource of every document node that
// names one: the file -emitter gives; else, for a -scene document,
// <id>.emitter.json beside it (as the scenes it instances are found);
// else the built-in sparks. With write set the built-in sparks have a
// file, so that Ctrl+S has somewhere to save them:
// sceneeditor-sparks.emitter.json in the temporary directory, which is
// kept from one run to the next. If it is there it is opened (an edit
// saved in an earlier run is what the editor shows; a file that no longer
// reads stops the start with its name, and removing it gives the built-in
// sparks again); if not, the built-in sparks are written to it.
func openEmitters(e *Editor, scenePath, emitterPath string, write bool) error {
	for i := range e.Doc.Nodes {
		id, ok := emitterOf(&e.Doc.Nodes[i])
		if !ok || e.Emitters[id] != nil {
			continue
		}
		switch {
		case emitterPath != "":
			if err := e.OpenEmitterFile(id, emitterPath); err != nil {
				return err
			}
		case scenePath != "":
			p := filepath.Join(filepath.Dir(scenePath), id.String()+render.EmitterSourceSuffix)
			if err := e.OpenEmitterFile(id, p); err != nil {
				return fmt.Errorf("emitter %s: %w", id, err)
			}
		default:
			source := ""
			if write {
				p := filepath.Join(os.TempDir(), "sceneeditor-sparks"+render.EmitterSourceSuffix)
				if _, err := os.Stat(p); err == nil {
					if err := e.OpenEmitterFile(id, p); err != nil {
						return fmt.Errorf("the sparks emitter kept from an earlier run: %w (remove the file to start from the built-in sparks)", err)
					}
					fmt.Println("the sparks emitter is", p, "(as an earlier run saved it; Ctrl+S saves its rate and bounds there; remove the file for the built-in sparks)")
					continue
				}
				if b, err := render.EncodeEmitter(defaultEmitter()); err == nil && writeFile(p, b) == nil {
					source = p
					fmt.Println("the sparks emitter is", p, "(Ctrl+S saves its rate and bounds there, and the next start opens it)")
				}
			}
			if err := e.OpenEmitter(id, defaultEmitter(), source); err != nil {
				return err
			}
		}
	}
	return nil
}

// session is the GPU side of an editor window: the 3D renderer and the
// viewport it draws into.
type session struct {
	e    *Editor
	r3   *render.Renderer3D
	r2   *render.Renderer2D
	v3   *render.View3D
	vp   *ui.Viewport3DEl
	cam  *orbit.Camera
	cube *render.Mesh
	u    *ui.UI
	// The preview's emitters, by the node that carries each.
	emitters map[content.ID]*previewEmitter
}

// previewEmitter is the viewport's emitter for a node and the revision
// of the editor's descriptions it was last given.
type previewEmitter struct {
	em    *render.Emitter3D
	asset content.ID
	rev   int
}

func newSession(e *Editor, dev *gpu.Device, q *gpu.Queue, format gpu.TextureFormat) (*session, error) {
	r3, err := render.New3D(dev, q, format)
	if err != nil {
		return nil, err
	}
	r3.SetShadowArea(core.V3(0, 0, 0), 6)
	r2, err := render.New2D(dev, q, format)
	if err != nil {
		return nil, err
	}
	font, err := r2.NewFont(goregular.TTF, 15)
	if err != nil {
		return nil, err
	}
	s := &session{e: e, r3: r3, r2: r2, v3: render.NewView3D(dev, r2, format), cube: r3.CubeMesh(),
		cam:      &orbit.Camera{Target: core.V3(0, 0.5, 0), Distance: 7, Yaw: 0.6, Pitch: 0.45},
		emitters: map[content.ID]*previewEmitter{}}
	// A tap in the viewport picks by stable ID through the editor.
	s.vp = ui.Viewport3D(s.v3).Grow().OnTap(func(x, y float32) {
		w, h := s.v3.Size()
		vp, _ := s.cam.ViewProj(w, h)
		if id, ok := e.PickScreen(vp, x, y, float32(w), float32(h)); ok {
			e.Select(id)
		}
	})
	s.u = ui.New(r2, font, func() ui.Element { return e.View(s.vp) })
	s.u.SetKeymap(e.Keymap())
	return s, nil
}

// syncEmitters makes the renderer's emitters those the editor lists
// (Editor.EmitterPreviews): one is made for a node that has none, given
// the resource's description again when the editor's changed (an edit, an
// undo: render.Emitter3D.SetParams, which restarts it when the rate
// changed and not for the bounds), stood at the node, and released when
// its node is gone or names another resource.
func (s *session) syncEmitters() error {
	list := s.e.EmitterPreviews()
	for node, pe := range s.emitters {
		keep := false
		for _, p := range list {
			keep = keep || p.Node == node && p.Asset == pe.asset
		}
		if !keep {
			pe.em.Release()
			delete(s.emitters, node)
		}
	}
	for _, p := range list {
		pe := s.emitters[p.Node]
		switch {
		case pe == nil:
			em, err := s.r3.NewEmitter(p.Params)
			if err != nil {
				return err
			}
			pe = &previewEmitter{em: em, asset: p.Asset, rev: p.Rev}
			s.emitters[p.Node] = pe
		case pe.rev != p.Rev:
			pe.em.SetParams(p.Params)
			pe.rev = p.Rev
		}
		pe.em.SetOrigin(particles.Vec3{X: float64(p.Origin.X), Y: float64(p.Origin.Y), Z: float64(p.Origin.Z)})
	}
	return nil
}

// advance runs the preview's emitters for dt of time (whole ticks; the
// rest is kept for the next call).
func (s *session) advance(dt time.Duration) error {
	if err := s.syncEmitters(); err != nil {
		return err
	}
	for _, pe := range s.emitters {
		pe.em.StepTime(dt)
	}
	return nil
}

// stepEmitters runs the preview's emitters n ticks now, whatever n is (a
// frame takes only a few at a time): a headless frame's warm-up.
func (s *session) stepEmitters(n int) error {
	if err := s.syncEmitters(); err != nil {
		return err
	}
	for _, pe := range s.emitters {
		pe.em.Step(n)
		pe.em.Flush()
	}
	return nil
}

// frame lays out the UI (sizing the viewport), draws the editor's preview
// into it, then the UI over everything.
func (s *session) frame(dev *gpu.Device, q *gpu.Queue, target *gpu.TextureView, w, h int) error {
	s.u.Layout(float32(w), float32(h))
	if err := s.syncEmitters(); err != nil {
		return err
	}
	vw, vh := s.v3.Size()
	vp, eye := s.cam.ViewProj(vw, vh)
	s.r3.Begin(vp, lightDir, eye)
	for i, d := range s.e.Preview() {
		col := palette[i%len(palette)]
		if d.Selected {
			col = render.RGBA{R: col.R*0.4 + 0.55, G: col.G*0.4 + 0.5, B: col.B*0.4 + 0.25, A: 1}
		}
		s.r3.DrawPBR(s.cube, d.World, col, 0.1, 0.6, nil)
	}
	enc := dev.CreateCommandEncoder()
	if err := s.v3.Render(enc, s.r3); err != nil {
		return err
	}
	s.r2.Begin(w, h)
	s.u.Frame(float32(w), float32(h))
	pass := enc.BeginRenderPass(target, gpu.Color{R: 0.09, G: 0.1, B: 0.12, A: 1})
	if err := s.r2.Flush(pass); err != nil {
		return err
	}
	pass.End()
	q.Submit(enc.Finish())
	return nil
}

var palette = []render.RGBA{
	{R: 0.3, G: 0.32, B: 0.36, A: 1}, {R: 0.55, G: 0.38, B: 0.22, A: 1},
	{R: 0.85, G: 0.3, B: 0.2, A: 1}, {R: 0.3, G: 0.5, B: 0.85, A: 1},
}

func run(e *Editor, maxFrames int) error {
	win, err := app.NewWindow(app.Options{Title: "graphics: sceneeditor", Width: 1100, Height: 680})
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
	s, err := newSession(e, dev, q, format)
	if err != nil {
		return err
	}
	rendered := 0
	dragging := false
	last := time.Now()
	win.EachFrame(func() bool {
		now := time.Now()
		if err := s.advance(now.Sub(last)); err != nil {
			fmt.Fprintln(os.Stderr, "sceneeditor:", err)
			return false
		}
		last = now
		events := win.MouseEvents()
		s.u.Mouse(events)
		r := s.vp.Rect()
		var cam []app.MouseEvent
		vw, vh := s.v3.Size()
		vp, _ := s.cam.ViewProj(vw, vh)
		for _, m := range events {
			// Shift+drag on an object moves it (one undo step); otherwise
			// a drag in the viewport orbits.
			switch {
			case dragging && m.Kind == app.MouseMove:
				e.DragTo(vp, m.X-r.X, m.Y-r.Y, float32(vw), float32(vh))
				continue
			case dragging && (m.Kind == app.MouseUp || m.Kind == app.MouseCancel):
				e.EndDrag()
				dragging = false
				continue
			case m.Kind == app.MouseDown && m.Shift && m.X >= r.X && m.X < r.X+r.W && m.Y >= r.Y && m.Y < r.Y+r.H:
				if e.BeginDrag(vp, m.X-r.X, m.Y-r.Y, float32(vw), float32(vh)) {
					dragging = true
					continue
				}
			}
			if m.X >= r.X && m.X < r.X+r.W && m.Y >= r.Y && m.Y < r.Y+r.H {
				cam = append(cam, m)
			}
		}
		s.cam.Handle(cam)
		for _, k := range win.KeyEvents() {
			s.u.Key(k) // Ctrl+S is the editor's "save" action (Editor.SaveFiles)
		}
		if nw, nh := win.Size(); nw != w || nh != h {
			w, h = nw, nh
			surface.Configure(dev, w, h, format)
		}
		tex, ok := surface.CurrentTexture()
		if !ok {
			surface.Configure(dev, w, h, format)
			return true
		}
		view := tex.CreateView()
		if err := s.frame(dev, q, view, w, h); err != nil {
			fmt.Fprintln(os.Stderr, "sceneeditor:", err)
			return false
		}
		surface.Present()
		view.Release()
		tex.Release()
		rendered++
		return maxFrames == 0 || rendered < maxFrames
	})
	return nil
}

func headless(e *Editor, path string) error {
	const W, H = 1100, 680
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		return err
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		return err
	}
	dev, err := adapter.RequestDevice()
	if err != nil {
		return err
	}
	q := dev.Queue()
	target := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	s, err := newSession(e, dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		return err
	}
	// Two seconds of the emitters, so that the picture shows them running.
	if err := s.stepEmitters(120); err != nil {
		return err
	}
	if err := s.frame(dev, q, view, W, H); err != nil {
		return err
	}
	pix, err := dev.ReadTexture(q, target, W, H)
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, &image.RGBA{Pix: pix, Stride: W * 4, Rect: image.Rect(0, 0, W, H)}); err != nil {
		return err
	}
	fmt.Println("wrote", path)
	return nil
}
