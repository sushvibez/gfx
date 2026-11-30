//go:build linux || windows || js

package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/examples/internal/orbit"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/scenefile"
	"github.com/sushvibez/gfx/ui"
)

var lightDir = core.V3(-0.5, -1, -0.4)

func main() {
	scenePath := flag.String("scene", "", "scene document to open (default: the built-in scene)")
	savePath := flag.String("save", "", "where Ctrl+S saves (default: the -scene file)")
	shot := flag.String("screenshot", "", "render one frame headlessly and write a PNG")
	frames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	flag.Parse()
	if err := mainErr(*scenePath, *savePath, *shot, *frames); err != nil {
		fmt.Fprintln(os.Stderr, "sceneeditor:", err)
		os.Exit(1)
	}
}

func mainErr(scenePath, savePath, shot string, frames int) error {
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
	if shot != "" {
		e.Select(doc.Nodes[2].ID)
		return headless(e, shot)
	}
	return run(e, savePath, frames)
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
		cam: &orbit.Camera{Target: core.V3(0, 0.5, 0), Distance: 7, Yaw: 0.6, Pitch: 0.45}}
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

// frame lays out the UI (sizing the viewport), draws the editor's preview
// into it, then the UI over everything.
func (s *session) frame(dev *gpu.Device, q *gpu.Queue, target *gpu.TextureView, w, h int) error {
	s.u.Layout(float32(w), float32(h))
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

func run(e *Editor, savePath string, maxFrames int) error {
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
	win.EachFrame(func() bool {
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
			if k.Down && k.Ctrl && (k.Rune == 's' || k.Rune == 'S') && savePath != "" {
				if err := save(e, savePath); err != nil {
					e.Status = err.Error()
				} else {
					e.Status = "saved " + savePath
				}
				continue
			}
			s.u.Key(k)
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

func save(e *Editor, path string) error {
	b, err := e.Save()
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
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
