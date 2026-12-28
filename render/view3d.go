package render

// View3D is an offscreen 3D render target a ui.Viewport3D element can embed
// anywhere in a 2D layout (Godot's SubViewport, Qt Quick's scene-in-item):
// the 3D frame renders into a private color+depth texture pair, and the 2D
// renderer samples it as an ordinary image — so it clips, scrolls, overlaps
// and stacks like any other element, and several viewports can coexist.
//
//	v := render.NewView3D(device, r2, format)
//	// per frame, before the UI pass:
//	r3.Begin(cam.ViewProj(v.Size()), light, eye)
//	drawScene(r3)
//	v.Render(enc, r3)
//	// then the ui.Viewport3D element paints v.Image()
//
// One Renderer3D can serve one View3D per queue submission (its draw buffer
// is written per Render); give each simultaneous viewport its own
// Renderer3D, or submit between renders.

import (
	"fmt"
	"image"

	"github.com/sushvibez/gfx/gpu"
)

type View3D struct {
	// Clear is the viewport background (defaults to opaque dark).
	Clear gpu.Color
	// Post, when set, displays the scene through the post-processing
	// stack: the Renderer3D (built for FormatRGBA16Float, FrameSettings
	// Tonemap = TonemapHDR) renders into Post's HDR target at this view's
	// pixel size, and Post writes the displayed image into the view. The
	// view does not own it: release it yourself. Clear is then linear
	// radiance.
	Post *Post
	// RenderScale (0…1; zero means 1) is the fraction of the view's pixels,
	// each way, that the scene is rendered at when Post is set: 0.7 shades
	// half the pixels and Post stretches the picture back over the view. The
	// lever for slow GPUs; change it freely (the targets are rebuilt when it
	// changes).
	RenderScale float32
	// Reconstruct, with Post, its temporal anti-aliasing on and a
	// RenderScale below 1, has the anti-aliasing resolve into the view's
	// full pixel size (Post.SetOutputSize) where the last pass would
	// stretch the smaller picture over it: over frames the view gains the
	// detail of its own size from a scene rendered at fewer pixels, and the
	// passes after anti-aliasing (motion blur, the bloom, the tone curve)
	// run at the full size, which is their share of what the scale saved.
	// A change of RenderScale then keeps the history. The particles and
	// the rain, drawn after the resolve and in no history, move with the
	// scene's jitter (a scene pixel at most, as they do stretched); since
	// the jitter does not stop for a moving camera while reconstructing,
	// they do so then too.
	Reconstruct bool
	// Reference, when set, draws the renderer's trace scene with the
	// reference path tracer in place of everything else (the draws and
	// Post are not used). Set its camera and light each frame. Not owned.
	Reference *PathTracer

	device *gpu.Device
	r2     *Renderer2D
	format gpu.TextureFormat

	color     *gpu.Texture
	colorView *gpu.TextureView
	depth     *gpu.Texture
	depthView *gpu.TextureView
	img       *Image
	w, h      int // logical size (the layout box, the units of Size)
	pw, ph    int // target size in physical pixels (PixelSize)

	// rain is rainOf's RenderRain, the method value Post.AfterLight takes.
	rainOf *Renderer3D
	rain   func(enc *gpu.CommandEncoder, color, depth *gpu.TextureView)
}

// NewView3D creates an (initially empty) offscreen target. format must match
// the format the Renderer3D pipelines were built for (normally the surface
// format). Size is set by Resize — the ui element does it during layout.
func NewView3D(device *gpu.Device, r2 *Renderer2D, format gpu.TextureFormat) *View3D {
	return &View3D{
		Clear:  gpu.Color{R: 0.075, G: 0.08, B: 0.10, A: 1},
		device: device,
		r2:     r2,
		format: format,
	}
}

// Resize sizes the view to w×h pixels, logical and physical alike (a DPI
// scale of 1); see ResizeScaled. Idempotent for an unchanged size.
func (v *View3D) Resize(w, h int) { v.ResizeScaled(w, h, 1) }

// ResizeScaled sizes the view to a w×h box in logical pixels (the units of
// the layout, the mouse and Size) with the textures allocated at
// w·scale × h·scale physical pixels, so a display scaled 1.5x or 2x renders
// the scene at full resolution instead of stretching a logical-sized image.
// The ui.Viewport3D element calls it during layout with the 2D renderer's
// DPI scale (Renderer2D.Scale). The textures are (re)allocated only when
// the pixel size changes; scale <= 0 counts as 1.
func (v *View3D) ResizeScaled(w, h int, scale float32) {
	v.w, v.h = max(w, 1), max(h, 1)
	pw, ph := ScaledPixels(v.w, v.h, scale)
	if pw == v.pw && ph == v.ph && v.color != nil {
		return
	}
	if v.color != nil {
		v.release()
		// Released textures live until the GPU has finished the frame that
		// used them. Without the wait the new ones are made beside the old,
		// which may take the GPU library another block of memory, 256 MB,
		// that it doesn't give back.
		v.device.WaitIdle()
	}
	v.pw, v.ph = pw, ph
	if v.device == nil {
		return // test views without a device keep only the sizes
	}
	v.color = v.device.CreateTexture2D(pw, ph, v.format, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
	v.colorView = v.color.CreateView()
	v.depth = v.device.CreateDepthTexture(pw, ph)
	v.depthView = v.depth.CreateView()
	v.img = v.r2.ImageFromView(v.colorView, pw, ph)
}

// ScaledPixels is the physical-pixel size of a w×h logical box at a DPI
// scale (rounded, at least 1×1; scale <= 0 counts as 1) — the size
// View3D.ResizeScaled allocates.
func ScaledPixels(w, h int, scale float32) (int, int) {
	if scale <= 0 {
		scale = 1
	}
	return max(int(float32(w)*scale+0.5), 1), max(int(float32(h)*scale+0.5), 1)
}

// Size returns the view's size in LOGICAL pixels (0,0 before the first
// Resize): the laid-out box, in the units of mouse coordinates and ui
// rects. Use it for the camera aspect and for mapping viewport-local
// points to pick rays (render.ScreenRay).
func (v *View3D) Size() (int, int) { return v.w, v.h }

// PixelSize returns the render target's size in physical pixels (Size
// times the DPI scale the view was sized with; 0,0 before the first
// Resize). Use it for anything measured in texels: readback, pixel-exact
// line widths, screen-space effects.
func (v *View3D) PixelSize() (int, int) { return v.pw, v.ph }

// Render records r3's queued frame (shadow + main pass) into the target.
// Call between r3.Begin+draws and the UI pass that samples Image.
func (v *View3D) Render(enc *gpu.CommandEncoder, r3 *Renderer3D) error {
	if v.colorView == nil {
		return nil // not yet sized
	}
	if v.Reference != nil {
		v.Reference.Render(enc, r3, v.colorView, v.pw, v.ph)
		return nil
	}
	if v.Post != nil {
		// The scene and every pass over it run at RenderScale of the view's
		// pixels; Post's last pass (FXAA, sharpen) stretches the result over
		// the full target.
		s := v.RenderScale
		if s <= 0 || s > 1 {
			s = 1
		}
		rw, rh := max(int(float32(v.pw)*s+0.5), 1), max(int(float32(v.ph)*s+0.5), 1)
		if v.Reconstruct {
			v.Post.SetOutputSize(v.pw, v.ph)
		} else {
			v.Post.SetOutputSize(0, 0)
		}
		v.Post.Resize(rw, rh)
		r3.SetRenderSize(rw, rh)
		// Last frame's bounce pass (asked for only when it is on: Post
		// makes the target when it is) and its sheen pass, together: after
		// a Resize both are new.
		var bounce *gpu.TextureView
		if r3.settings.TracedBounce {
			bounce = v.Post.BounceView()
		}
		r3.setPostViews(bounce, v.Post.SheenView())
		r3.SetCloudShadow(v.Post.CloudShadow()) // and its clouds' shadow
		// The rain is drawn after the lit picture is finished, not into it.
		r3.DeferRain = true
		if v.rainOf != r3 { // the method value is made once, not every frame
			v.rainOf, v.rain = r3, r3.RenderRain
		}
		v.Post.AfterLight = v.rain
		if v.Post.reconstructs() && !r3.drawsAfterLight() {
			// Nothing for RenderRain to draw this frame: while an output
			// size is reconstructed the hook costs a pass that brings the
			// depth to that size, so it is not set for nothing.
			v.Post.AfterLight = nil
		}
		defer func() { r3.DeferRain, v.Post.AfterLight = false, nil }()
		v.Post.UseShadow(r3)   // the light shafts read the sun's shadow map
		v.Post.UseVelocity(r3) // motion vectors, while temporal anti-aliasing is on
		if dx, dy := v.Post.Jitter(); dx != 0 || dy != 0 {
			r3.Jitter(dx, dy) // temporal anti-aliasing
		}
		keep := r3.KeepDepth
		r3.KeepDepth = true // Post reads the depth buffer
		err := r3.Render(enc, v.Post.SceneView(), v.Post.DepthView(), v.Clear)
		r3.KeepDepth = keep
		if err != nil {
			return err
		}
		v.Post.Render(enc, v.colorView)
		return nil
	}
	r3.SetRenderSize(v.pw, v.ph)
	return r3.Render(enc, v.colorView, v.depthView, v.Clear)
}

// Image returns the sampleable color target (nil before first Resize).
func (v *View3D) Image() *Image { return v.img }

// ReadImage copies the view's last rendered picture back to the CPU at its
// pixel size (a thumbnail or a screenshot of one viewport, where the
// window's own screenshot would catch the chrome around it). It blocks
// until the GPU is done, so it is not for every frame. RGBA8 and BGRA8
// targets are supported; BGRA comes back swizzled to RGBA.
func (v *View3D) ReadImage(q *gpu.Queue) (*image.RGBA, error) {
	if v.color == nil || v.device == nil {
		return nil, fmt.Errorf("render: View3D.ReadImage: the view has no target yet")
	}
	if v.format != gpu.FormatRGBA8Unorm && v.format != gpu.FormatBGRA8Unorm {
		return nil, fmt.Errorf("render: View3D.ReadImage: unsupported target format %v", v.format)
	}
	pix, err := v.device.ReadTexture(q, v.color, v.pw, v.ph)
	if err != nil {
		return nil, err
	}
	if v.format == gpu.FormatBGRA8Unorm {
		for i := 0; i+3 < len(pix); i += 4 {
			pix[i], pix[i+2] = pix[i+2], pix[i]
		}
	}
	return &image.RGBA{Pix: pix, Stride: v.pw * 4, Rect: image.Rect(0, 0, v.pw, v.ph)}, nil
}

// ImageReadback is a View3D picture on its way back to the CPU
// (ReadImageAsync); Poll it on later frames.
type ImageReadback struct {
	rb   *gpu.Readback
	w, h int
	bgra bool
}

// ReadImageAsync starts copying the view's last rendered picture back
// without waiting for the GPU (ReadImage waits for the whole queue, so it
// stalls the frame); call it after the frame that drew the view is
// submitted. RGBA8 and BGRA8 targets are supported.
func (v *View3D) ReadImageAsync(q *gpu.Queue) (*ImageReadback, error) {
	if v.color == nil || v.device == nil {
		return nil, fmt.Errorf("render: View3D.ReadImageAsync: the view has no target yet")
	}
	if v.format != gpu.FormatRGBA8Unorm && v.format != gpu.FormatBGRA8Unorm {
		return nil, fmt.Errorf("render: View3D.ReadImageAsync: unsupported target format %v", v.format)
	}
	return &ImageReadback{rb: v.device.ReadTextureAsync(q, v.color, v.pw, v.ph), w: v.pw, h: v.ph,
		bgra: v.format == gpu.FormatBGRA8Unorm}, nil
}

// Poll returns the picture once the GPU has copied it (ready), without
// blocking; BGRA comes back swizzled to RGBA. Release it afterwards.
func (r *ImageReadback) Poll() (img *image.RGBA, ready bool, err error) {
	pix, ok, err := r.rb.Poll()
	if err != nil || !ok {
		return nil, false, err
	}
	if r.bgra {
		r.bgra = false // swizzled once
		for i := 0; i+3 < len(pix); i += 4 {
			pix[i], pix[i+2] = pix[i+2], pix[i]
		}
	}
	return &image.RGBA{Pix: pix, Stride: r.w * 4, Rect: image.Rect(0, 0, r.w, r.h)}, true, nil
}

// Release frees the copy's staging buffer.
func (r *ImageReadback) Release() {
	if r != nil {
		r.rb.Release()
	}
}

func (v *View3D) release() {
	if v.img != nil {
		v.img.Release()
		v.img = nil
	}
	if v.depthView != nil {
		v.depthView.Release()
		v.depthView = nil
	}
	if v.depth != nil {
		v.depth.Release()
		v.depth = nil
	}
	if v.colorView != nil {
		v.colorView.Release()
		v.colorView = nil
	}
	if v.color != nil {
		v.color.Release()
		v.color = nil
	}
}

// Release frees the target textures.
func (v *View3D) Release() {
	v.release()
	v.w, v.h, v.pw, v.ph = 0, 0, 0, 0
	v.rainOf, v.rain = nil, nil
}
