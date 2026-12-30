//go:build linux || windows

package workbench

import (
	"image"
	"image/png"
	"os"
	"slices"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"
)

// Capture draws a workbench without a window, at a display scale, and sends
// it input: for tests and pictures. (shell.Screenshot draws at 1:1 only.)
type Capture struct {
	W, H  int     // pixels of the picture
	Scale float32 // pixels to a logical pixel; 0 is 1

	// Longest is the longest time that one frame took, with the input before
	// it: how long the window would have stood still. A test sets it back to 0.
	Longest time.Duration

	device  *gpu.Device
	queue   *gpu.Queue
	r       *render.Renderer2D
	release []func()
	target  *gpu.Texture
	view    *gpu.TextureView
	app     *uishell.App
	s       surface
	ahead   []*gpu.Mark // behind the last frames
}

// CaptureRenderer is what a Capture draws with: a GPU device, a renderer
// with its pipelines, and the fonts. Making one takes most of the time of a
// short test, and several captures can use one, also at the same time.
type CaptureRenderer struct {
	inst   *gpu.Instance
	device *gpu.Device
	queue  *gpu.Queue
	name   string
	r      *render.Renderer2D
	font   *render.Font
	free   []func()
}

// NewCaptureRenderer makes one. The error is about the GPU: there is none,
// or its library is missing.
func NewCaptureRenderer() (_ *CaptureRenderer, err error) {
	c := &CaptureRenderer{}
	defer func() {
		if err != nil {
			c.Release()
		}
	}()
	if c.inst, err = gpu.NewInstance(plat.LibPaths()...); err != nil {
		return nil, err
	}
	c.free = append(c.free, c.inst.Release)
	adapter, err := c.inst.RequestAdapter(nil)
	if err != nil {
		return nil, err
	}
	c.name = adapter.Name()
	c.free = append(c.free, adapter.Release)
	if c.device, err = adapter.RequestDevice(); err != nil {
		return nil, err
	}
	c.free = append(c.free, c.device.Release)
	c.queue = c.device.Queue()
	c.free = append(c.free, c.queue.Release)
	if c.r, err = render.New2D(c.device, c.queue, gpu.FormatRGBA8Unorm); err != nil { // as a window with OneSample
		return nil, err
	}
	c.r.SetSmoothPaths(true)
	c.free = append(c.free, c.r.Release)
	ttf, err := app.MapFile(findFont("Inter-Regular.ttf"))
	if err != nil {
		ttf = goregular.TTF // the letters differ, the layout works
	}
	if c.font, err = c.r.NewFont(ttf, fontPx); err != nil {
		return nil, err
	}
	c.free = append(c.free, c.font.Release)
	return c, nil
}

// Release frees it. Close its captures first.
func (r *CaptureRenderer) Release() {
	for _, f := range slices.Backward(r.free) {
		f()
	}
	r.free = nil
}

// Capture draws a workbench with it.
func (r *CaptureRenderer) Capture(s *Workbench, w, h int, scale float32) (*Capture, error) {
	return r.capture(s, w, h, scale)
}

// CaptureWindow draws a window with several projects with it.
func (r *CaptureRenderer) CaptureWindow(s *Window, w, h int, scale float32) (*Capture, error) {
	return r.capture(s, w, h, scale)
}

// captures has the renderer of every NewCapture after ShareCaptures.
var captures struct {
	on  bool
	r   *CaptureRenderer
	err error
}

// ShareCaptures lets every NewCapture and NewWindowCapture from here on use
// one renderer, made when the first asks for it. It is for a program of
// tests: call it before they run, and what it returns after them. A test
// about the renderer itself makes a NewCaptureRenderer of its own.
func ShareCaptures() (release func()) {
	captures.on = true
	return func() {
		if captures.r != nil {
			captures.r.device.WaitIdle()
			captures.r.Release()
		}
		captures.on, captures.r, captures.err = false, nil, nil
	}
}

// NewCapture sets up a renderer of its own, unless they are shared, and
// attaches s to it. The error is about the GPU, as NewCaptureRenderer's.
func NewCapture(s *Workbench, w, h int, scale float32) (*Capture, error) {
	return newCapture(s, w, h, scale)
}

// NewWindowCapture is NewCapture for a window with several projects.
func NewWindowCapture(s *Window, w, h int, scale float32) (*Capture, error) {
	return newCapture(s, w, h, scale)
}

func newCapture(s surface, w, h int, scale float32) (*Capture, error) {
	if captures.on {
		if captures.r == nil && captures.err == nil {
			captures.r, captures.err = NewCaptureRenderer()
		}
		if captures.err != nil {
			return nil, captures.err
		}
		return captures.r.capture(s, w, h, scale)
	}
	r, err := NewCaptureRenderer()
	if err != nil {
		return nil, err
	}
	c, err := r.capture(s, w, h, scale)
	if err != nil {
		r.Release()
		return nil, err
	}
	c.release = slices.Insert(c.release, 0, r.Release)
	return c, nil
}

func (r *CaptureRenderer) capture(s surface, w, h int, scale float32) (*Capture, error) {
	if scale <= 0 {
		scale = 1
	}
	c := &Capture{W: w, H: h, Scale: scale, device: r.device, queue: r.queue, r: r.r, s: s}
	c.target = c.device.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	c.view = c.target.CreateView()
	c.release = append(c.release, func() { c.view.Release(); c.target.Release() })
	c.r.SetScale(scale)
	c.app = &uishell.App{Device: c.device, Queue: c.queue, Format: gpu.FormatRGBA8Unorm, GPU: r.name,
		R2: c.r, Font: r.font, W: int(float32(w) / scale), H: int(float32(h) / scale)}
	c.app.UI = ui.New(c.r, r.font, s.View)
	s.attach(c.app)
	core.SetVirtualClock(true)
	c.release = append(c.release, func() { core.SetVirtualClock(false) })
	if err := c.Frame(); err != nil {
		c.done()
		return nil, err
	}
	return c, nil
}

// Device is what it draws on: Device().Allocations() tells what the window
// keeps in graphics memory.
func (c *Capture) Device() *gpu.Device { return c.device }

// UI is the toolkit's side of the window, to send it clicks.
func (c *Capture) UI() *ui.UI { return c.app.UI }

// Send delivers input the way the window's frame loop does, then draws.
func (c *Capture) Send(mouse []app.MouseEvent, ks []app.KeyEvent) error {
	began := time.Now()
	c.s.frame(1.0/60, mouse, ks)
	c.app.UI.Mouse(mouse)
	for _, k := range ks {
		c.app.UI.Key(k)
	}
	c.Longest = max(c.Longest, time.Since(began))
	return c.Frame()
}

// Frame draws until nothing moves, for at most two seconds of animation.
func (c *Capture) Frame() error {
	last := ^uint64(0)
	for range 120 {
		began := time.Now()
		core.TickAnimations(time.Second / 60)
		c.s.frame(1.0/60, nil, nil)
		if err := c.draw(); err != nil {
			return err
		}
		c.Longest = max(c.Longest, time.Since(began))
		if core.Revision() == last && !core.AnimationsRunning() && !core.ExternalAnimating() {
			break
		}
		last = core.Revision()
	}
	return nil
}

func (c *Capture) draw() error {
	w, h := float32(c.W)/c.Scale, float32(c.H)/c.Scale
	u := c.app.UI
	c.r.SetScale(c.Scale)
	u.Layout(w, h)
	u.RenderLayers()
	enc := c.device.CreateCommandEncoder()
	if err := c.s.encode3D(enc); err != nil {
		return err
	}
	c.r.Begin(c.W, c.H)
	c.r.SetScale(c.Scale)
	u.Frame(w, h)
	pass := enc.BeginRenderPass(c.view, gpu.Color{A: 1})
	if err := c.r.Flush(pass); err != nil {
		return err
	}
	pass.End()
	c.queue.Submit(enc.Finish())
	// As in a window, whose surface has no picture free before that. Frames that
	// pile up hold up whatever waits for the graphics card, and the driver keeps
	// the memory that it took for them.
	c.ahead = append(c.ahead, c.queue.Mark())
	if len(c.ahead) > framesAhead {
		c.device.WaitFor(c.ahead[0])
		c.ahead = slices.Delete(c.ahead, 0, 1)
	}
	return nil
}

// framesAhead is how many frames may be on their way to the graphics card.
const framesAhead = 2

// Image reads the picture back.
func (c *Capture) Image() (*image.RGBA, error) {
	pix, err := c.device.ReadTexture(c.queue, c.target, c.W, c.H)
	if err != nil {
		return nil, err
	}
	return &image.RGBA{Pix: pix, Stride: c.W * 4, Rect: image.Rect(0, 0, c.W, c.H)}, nil
}

// Save writes the picture as a PNG.
func (c *Capture) Save(path string) error {
	img, err := c.Image()
	if err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	err = png.Encode(f, img)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// Close closes the panes and frees the renderer.
func (c *Capture) Close() error {
	c.device.WaitIdle()
	err := c.s.Close()
	c.done()
	c.s.detach()
	return err
}

func (c *Capture) done() {
	for _, f := range slices.Backward(c.release) {
		f()
	}
	c.release = nil
}
