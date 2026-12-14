package ui

import (
	"image"
	"time"
	"unsafe"

	"github.com/sushvibez/gfx/render"
)

// ImageEl draws a GPU image (load it once with Renderer2D.LoadImage or
// NewImage, outside the per-frame view) at a fixed box, scaled to fit with
// preserved aspect ratio.
type ImageEl struct {
	dmgSlot
	img      *render.Image
	w, h     float32
	tint     RGBA
	colorize bool // recolour by luminance instead of multiplying (see Colorize)
	rect     Rect
}

// Img builds an image element of the given box size. A zero w or h takes
// the source's own size for that axis, which is what an unsized QML Image
// does (implicitWidth/Height are the source's).
func Img(img *render.Image, w, h float32) *ImageEl {
	if img != nil {
		if w == 0 {
			w = float32(img.W)
		}
		if h == 0 {
			h = float32(img.H)
		}
	}
	return &ImageEl{img: img, w: w, h: h, tint: render.White}
}

// Tint multiplies the image by a color (e.g. to fade or recolor).
func (e *ImageEl) Tint(c RGBA) *ImageEl { e.tint = c; return e }

// Colorize recolours the image to c at its own LUMINANCE instead of
// multiplying by it — a monochrome icon takes the colour whatever its own
// hue was. QML's `icon.color` on a control, which the corpus' ToolButton
// style spells as a MultiEffect colorization over the icon.
func (e *ImageEl) Colorize(c RGBA) *ImageEl { e.tint, e.colorize = c, true; return e }

func (e *ImageEl) measure(*Context) (float32, float32) { return e.w, e.h }
func (e *ImageEl) layout(_ *Context, r Rect)           { e.rect = r }

// paintSig: the image, its box and its tint (see damage.go).
func (e *ImageEl) paintSig() uint64 {
	h := newSig(0x1a1)
	h.ptr(unsafe.Pointer(e.img))
	h.f32(e.w)
	h.f32(e.h)
	h.col(e.tint)
	h.b(e.colorize)
	return uint64(h)
}

func (e *ImageEl) paint(ctx *Context) {
	if ctx.culled(e) {
		return
	}
	switch {
	case e.img == nil:
	case e.colorize:
		ctx.R.DrawImageFitColorized(e.img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
	default:
		ctx.R.DrawImageFit(e.img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
	}
}
func (e *ImageEl) hit(float32, float32) Element { return nil }
func (e *ImageEl) onClick() func()              { return nil }
func (e *ImageEl) bounds() Rect                 { return e.rect }
func (e *ImageEl) fixedWH() (float32, float32)  { return e.w, e.h }

// ImageCell is a retained, lazily-decoded image: source bytes are set once
// (off the per-frame path), and the GPU image is decoded+uploaded on first
// paint when a Renderer2D is available. Hold one across frames (e.g. in a
// document's state) so an image loads only once.
type ImageCell struct {
	Data []byte // source PNG/JPEG/GIF bytes (nil/empty = no image)
	// Open, when Data is empty, returns the bytes each time the image is
	// decoded, so they need not be kept. It may be called on another
	// goroutine (UI.AsyncImages).
	Open func() ([]byte, error)
	img  *render.Image
	done bool
	// Decoding away from the UI goroutine, and the window that shows the
	// cell (imageload.go): the decode under way, one that is finished and
	// not uploaded, and a count of those, so that a repaint is due.
	load, ready *imageLoad
	rev         uint64
	home        *Context
	seen        uint64 // home's frame that last laid it out
	sized       bool   // small is known:
	small       bool   // the source has few enough pixels to decode at once
	pinned      bool   // used outside the tree: its texture is not swept
	// decodedAt is the box size the bytes were decoded for, and atSource
	// says the decode was already the source's own resolution. A cell that
	// first paints small (a layout still settling, a thumbnail that grows
	// into a full-size view) would otherwise keep that first small decode
	// for ever, upscaled — the corpus' lens photo stayed visibly soft
	// against Qt's.
	decodedAt int
	atSource  bool

	// Animated GIF state: one image per frame plus its delay (centiseconds).
	frames  []*render.Image
	delays  []int
	totalCs int // sum of delays, centiseconds (0 = not animated)
}

// needsRedecode reports whether a bigger box wants a bigger decode: only
// while the source has more pixels to give, and only in real steps, so a
// box that grows a little every frame does not re-decode every frame.
func (c *ImageCell) needsRedecode(maxDim int) bool {
	return c.done && !c.atSource && maxDim > c.decodedAt*5/4
}

func (c *ImageCell) ensure(r *render.Renderer2D) *render.Image {
	return c.ensureAt(r, 0, time.Now())
}

// ensureSized decodes on first use, box-downscaling sources much larger than
// maxDim (the display box, with headroom) so minification doesn't alias.
func (c *ImageCell) ensureSized(r *render.Renderer2D, maxDim int) *render.Image {
	return c.ensureAt(r, maxDim, time.Now())
}

// EnsureSized is ensureSized for a caller outside the widget set — a
// ShaderEffect whose source is an Image samples the image's OWN texture, as
// Qt does (an Image is a texture provider there).
func (c *ImageCell) EnsureSized(r *render.Renderer2D, maxDim int) *render.Image {
	c.pinned, c.home = true, nil
	return c.ensureSized(r, maxDim)
}

// ensureAt is ensureSized rendering animated frames at an explicit time —
// the shell freezes it to pause GIFs in unfocused windows.
func (c *ImageCell) ensureAt(r *render.Renderer2D, maxDim int, now time.Time) *render.Image {
	c.load, c.ready = nil, nil // not waited for
	if c.needsRedecode(maxDim) {
		c.Release()
	}
	if !c.done {
		c.decode(r, maxDim)
	}
	if c.totalCs > 0 {
		return c.frameAt(now)
	}
	return c.img
}

// decode decodes the source and uploads it, here and now.
func (c *ImageCell) decode(r *render.Renderer2D, maxDim int) {
	c.done, c.decodedAt = true, maxDim
	data := c.source()
	if len(data) == 0 {
		return
	}
	if isGIF(data) {
		if frames, delays, err := r.LoadGIFFramesScaled(data, maxDim); err == nil && len(frames) > 1 {
			c.frames, c.delays = frames, delays
			for _, d := range delays {
				if d <= 0 {
					d = 10 // GIFs with 0 delay default to ~100ms
				}
				c.totalCs += d
			}
			c.img = frames[0]
			return
		}
	}
	pix, atSource := decodeImage(data, maxDim)
	c.upload(r, pix, atSource)
}

// upload makes the texture of a decoded still image (nil: not an image).
func (c *ImageCell) upload(r *render.Renderer2D, pix *image.NRGBA, atSource bool) {
	if pix == nil {
		return
	}
	c.img = r.NewImage(pix.Rect.Dx(), pix.Rect.Dy(), pix.Pix)
	// A decode that is the source's own resolution has nothing to gain
	// from being done again for a bigger box.
	c.atSource = atSource
}

// SetData replaces the cell's encoded bytes and re-decodes on next paint —
// for images that arrive asynchronously (network fetches) after the cell
// already painted its placeholder. Call from the UI goroutine.
func (c *ImageCell) SetData(b []byte) {
	c.Release()
	c.Data, c.sized = b, false
	c.rev++
}

// Release frees the cell's GPU textures and resets it to undecoded. Call it
// (UI goroutine) when discarding a cell — e.g. swapping a gallery to a new
// batch — or its texture memory lives until process exit; wgpu keeps the
// textures alive under any still in-flight frame, so releasing between
// frames is safe.
func (c *ImageCell) Release() {
	c.load, c.ready = nil, nil
	c.free()
}

// free is Release but for a decode under way.
func (c *ImageCell) free() {
	for _, f := range c.frames {
		f.Release()
	}
	if c.img != nil && len(c.frames) == 0 {
		c.img.Release()
	}
	c.done, c.atSource = false, false
	c.img = nil
	c.frames = nil
	c.delays = nil
	c.totalCs = 0
}

// Animated reports whether this cell is a multi-frame GIF (so the host can
// keep the render loop ticking).
func (c *ImageCell) Animated() bool { return c.totalCs > 0 }

// frameAt selects the frame to show at wall-clock time now, looping over the
// total GIF duration.
func (c *ImageCell) frameAt(now time.Time) *render.Image {
	if c.totalCs <= 0 {
		return c.img
	}
	ms := now.UnixMilli() % int64(c.totalCs*10) // centiseconds -> ms
	var acc int64
	for i, d := range c.delays {
		if d <= 0 {
			d = 10
		}
		acc += int64(d) * 10
		if ms < acc {
			return c.frames[i]
		}
	}
	return c.frames[len(c.frames)-1]
}

// LazyImageEl draws an ImageCell fit to its box, decoding on first paint.
// When the cell has no usable image it paints a muted placeholder box.
type LazyImageEl struct {
	cell     *ImageCell
	w, h     float32
	tint     RGBA
	colorize bool // tint recolours by luminance instead of multiplying
	stretch  bool // fillMode: Stretch (default fits with preserved aspect)
	natW     float32
	natH     float32   // the SOURCE's own pixel size (see Natural)
	crop     bool      // fillMode: PreserveAspectCrop — cover the box and clip
	grow     bool      // expand to fill the parent flex box (both axes)
	growWt   float32   // Grow WEIGHT (0 = the plain 1); see DivEl.GrowBy
	fill     ImageFill // a tiling or Pad fill mode (zero: the fit/stretch/crop above)
	patch    *ninePatch
	frameFn  func() (int, bool) // FrameClock: which GIF frame, and whether it is playing
	rect     Rect
}

// LazyImage builds an image element backed by a retained cell.
func LazyImage(cell *ImageCell, w, h float32) *LazyImageEl {
	return &LazyImageEl{cell: cell, w: w, h: h, tint: render.White}
}

func (e *LazyImageEl) Tint(c RGBA) *LazyImageEl { e.tint = c; return e }

// Colorize recolours the image to c at the source's own luminance, keeping
// its alpha — QML's `MultiEffect { colorization: 1; colorizationColor: c }`,
// which is how a Controls style tints an icon. Unlike Tint (a multiply) it
// works on a coloured source.
func (e *LazyImageEl) Colorize(c RGBA) *LazyImageEl { e.tint, e.colorize = c, true; return e }

// Stretch fills the box ignoring aspect ratio (QML Image.Stretch); the default
// preserves aspect (PreserveAspectFit).
func (e *LazyImageEl) Stretch() *LazyImageEl { e.stretch = true; return e }

// Crop covers the box, keeping the aspect ratio and clipping the overflow
// — QML's Image.PreserveAspectCrop. A photo behind a card fills its frame
// that way instead of sitting letterboxed in it.
func (e *LazyImageEl) Crop() *LazyImageEl { e.crop = true; return e }

// Natural records the source image's own pixel size. QML reports that as an
// Image's implicitWidth/implicitHeight — independent of the box the item
// ends up in, which matters when the LAYOUT depends on it: the corpus'
// blueprint viewer sizes its pan area from `blueprintImage.implicitWidth`
// and would otherwise divide by the zero it read back from a box that was
// waiting on the same number.
func (e *LazyImageEl) Natural(w, h float32) *LazyImageEl {
	e.natW, e.natH = w, h
	return e
}

// natural is ui.Implicit's hook: an Image's implicit size is its source's.
func (e *LazyImageEl) natural() (float32, float32) { return e.natW, e.natH }

// Grow expands the image to fill its parent flex box on both axes (the box
// then fits/stretches the frame within it). Use it to fill a window.
func (e *LazyImageEl) Grow() *LazyImageEl { e.grow = true; return e }

// GrowBy is Grow with a weight; see DivEl.GrowBy.
func (e *LazyImageEl) GrowBy(f float32) *LazyImageEl {
	e.grow, e.growWt = true, f
	return e
}

func (e *LazyImageEl) growFactor() float32 {
	if e.grow {
		if e.growWt > 0 {
			return e.growWt
		}
		return 1
	}
	return 0
}

func (e *LazyImageEl) measure(*Context) (float32, float32) {
	if e.grow {
		return 0, 0
	}
	// With no size of its own an image measures as its SOURCE — QML's
	// implicit size, and the floor a layout may not squeeze it below. The
	// images page's 9-patch tiles are 90x90 sources in a two-column grid
	// whose columns are narrower than that: Qt hands them their 90 and
	// lets the grid overflow, where measuring 0 let ours shrink them to
	// the 79 the cell had.
	w, h := e.w, e.h
	if w == 0 {
		w = e.natW
	}
	if h == 0 {
		h = e.natH
	}
	return w, h
}
func (e *LazyImageEl) layout(ctx *Context, r Rect) {
	e.rect = r
	if e.cell != nil {
		e.cell.use(ctx)
	}
}

// paintSig: the cell (its decode is retained state, so the pointer is the
// identity), the box and the tint; a playing GIF is dirty every frame.
func (e *LazyImageEl) paintSig() uint64 {
	h := newSig(0x1a2)
	h.ptr(unsafe.Pointer(e.cell))
	if e.cell != nil {
		h.u64(e.cell.rev)
	}
	h.f32(e.w)
	h.f32(e.h)
	h.col(e.tint)
	h.b(e.colorize)
	h.u64(uint64(e.fill))
	if p := e.patch; p != nil {
		h.f32(p.l)
		h.f32(p.t)
		h.f32(p.r)
		h.f32(p.b)
		h.u64(uint64(p.hMode)<<8 | uint64(p.vMode))
	}
	if e.frameFn != nil {
		f, _ := e.frameFn()
		h.i(f) // a held frame that moves (currentFrame written while paused)
	}
	return uint64(h)
}

func (e *LazyImageEl) dirty(*Context) bool { return e.playing() }

// playing reports whether the image shows a running animation.
func (e *LazyImageEl) playing() bool {
	if e.cell == nil || !e.cell.Animated() {
		return false
	}
	if e.frameFn != nil {
		_, running := e.frameFn()
		return running
	}
	return true
}

func (e *LazyImageEl) paint(ctx *Context) {
	if ctx.culled(e) {
		return
	}
	// Decode sized to the display box (2x headroom keeps rescaling crisp);
	// huge sources are box-downscaled instead of aliasing in the sampler.
	maxDim := int(2 * max(e.rect.W, e.rect.H))
	if e.fill != FillFit || e.patch != nil {
		maxDim = 0 // tiles and 9-patch pieces draw at the source's own scale
	}
	now := ctx.animT
	if now.IsZero() {
		now = time.Now()
	}
	var img *render.Image
	if ctx.asyncImages && !e.cell.pinned && !e.cell.isSmall(e.natW*e.natH) {
		if img = e.cell.ensureSoon(ctx.R, maxDim); e.cell.totalCs > 0 {
			img = e.cell.frameAt(now)
		}
	} else {
		img = e.cell.ensureAt(ctx.R, maxDim, now)
	}
	if img != nil {
		if e.frameFn != nil && len(e.cell.frames) > 0 {
			f, _ := e.frameFn()
			img = e.cell.frames[((f%len(e.cell.frames))+len(e.cell.frames))%len(e.cell.frames)]
		}
		if e.playing() {
			// A playing GIF needs the frame loop running even when nothing
			// else changes — surface that to the shell's damage check.
			ctx.wantsFrame = true
		}
		if e.paintFill(ctx, img) {
			return
		}
		switch {
		case e.crop:
			ctx.R.DrawImageCropped(img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
		case e.colorize && e.stretch:
			ctx.R.DrawImageColorized(img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
		case e.colorize:
			ctx.R.DrawImageFitColorized(img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
		case e.stretch:
			ctx.R.DrawImage(img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
		default:
			ctx.R.DrawImageFit(img, e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(e.tint))
		}
		return
	}
	// No source bytes yet (an async fetch still in flight), or not decoded
	// yet: reserve the box but paint nothing, like gpui's img() while
	// loading.
	if !e.cell.hasSource() || e.cell.load != nil {
		return
	}
	// Decode failed: a muted, bordered box so a broken source stays visible.
	ctx.R.Quad(e.rect.X, e.rect.Y, e.rect.W, e.rect.H, ctx.color(RGB(0x24242f)), 6, 1, ctx.color(RGB(0x44445a)))
}
func (e *LazyImageEl) hit(float32, float32) Element { return nil }
func (e *LazyImageEl) onClick() func()              { return nil }
func (e *LazyImageEl) bounds() Rect                 { return e.rect }
func (e *LazyImageEl) fixedWH() (float32, float32) {
	if e.grow {
		return 0, 0 // let the flex box stretch us on the cross axis too
	}
	return e.w, e.h
}

// ImageFill is a LazyImageEl fill mode beyond fit, stretch and crop: QML
// Image's tiling modes and Pad.
type ImageFill int

const (
	FillFit              ImageFill = iota // the default: fit (or Stretch/Crop)
	FillTile                              // tile both ways at the source's size
	FillTileVertically                    // stretch to the width, tile down
	FillTileHorizontally                  // stretch to the height, tile across
	FillPad                               // the source as it is, centred, clipped
)

// Fill sets a tiling or Pad fill mode (QML Image.Tile, TileVertically,
// TileHorizontally, Pad). Tiles are the source's own pixel size (see
// Natural), centred on the box as QML aligns them by default.
func (e *LazyImageEl) Fill(f ImageFill) *LazyImageEl { e.fill = f; return e }

// ninePatch is a BorderImage's slicing.
type ninePatch struct {
	l, t, r, b   float32
	hMode, vMode render.PatchMode
}

// NinePatch draws the image as a 9-patch (QML BorderImage): the borders,
// in source pixels, keep their size and the edges and middle fill by the
// tile modes. The source size comes from Natural (the decode's otherwise).
func (e *LazyImageEl) NinePatch(left, top, right, bottom float32, hMode, vMode render.PatchMode) *LazyImageEl {
	e.patch = &ninePatch{left, top, right, bottom, hMode, vMode}
	return e
}

// FrameClock hands an animated image's frame choice to fn, asked at paint
// time: the frame to show and whether the animation is running (a held
// frame lets the window go idle). QML AnimatedImage's playing, paused,
// speed and currentFrame drive it; without one a GIF loops on the wall
// clock.
func (e *LazyImageEl) FrameClock(fn func() (frame int, running bool)) *LazyImageEl {
	e.frameFn = fn
	return e
}

// sourceWH is the source's pixel size: Natural when given, else the
// decoded texture's.
func (e *LazyImageEl) sourceWH(img *render.Image) (float32, float32) {
	if e.natW > 0 && e.natH > 0 {
		return e.natW, e.natH
	}
	return float32(img.W), float32(img.H)
}

// paintFill draws the 9-patch and the tiling/Pad modes, reporting whether
// it drew (false leaves the plain fit/stretch/crop paths to the caller).
func (e *LazyImageEl) paintFill(ctx *Context, img *render.Image) bool {
	r, c := e.rect, ctx.color(e.tint)
	sw, sh := e.sourceWH(img)
	if p := e.patch; p != nil {
		ctx.R.DrawNinePatch(img, r.X, r.Y, r.W, r.H, sw, sh, p.l, p.t, p.r, p.b, p.hMode, p.vMode, c)
		return true
	}
	switch e.fill {
	case FillTile:
		ctx.R.DrawImageTiled(img, r.X, r.Y, r.W, r.H, sw, sh, c)
	case FillTileVertically:
		ctx.R.DrawImageTiled(img, r.X, r.Y, r.W, r.H, r.W, sh, c)
	case FillTileHorizontally:
		ctx.R.DrawImageTiled(img, r.X, r.Y, r.W, r.H, sw, r.H, c)
	case FillPad:
		ctx.R.PushClip(r.X, r.Y, r.W, r.H)
		ctx.R.DrawImage(img, r.X+(r.W-sw)/2, r.Y+(r.H-sh)/2, sw, sh, c)
		ctx.R.PopClip()
	default:
		return false
	}
	return true
}
