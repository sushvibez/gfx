package ui

import (
	"bytes"
	"image"
	"image/draw"
	"runtime"
	"slices"
	"sync/atomic"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// Decoding images off the UI goroutine, and letting go of those no longer
// shown.
//
// A photo takes tens of milliseconds to decode, which was spent inside the
// frame that first painted it. With AsyncImages on, a paint that needs a
// decode asks for one and shows what the cell has (nothing, or the smaller
// decode it has outgrown); the end of a later frame's layout collects the
// pixels, and that frame's paint uploads them. Headless renders leave it off:
// their one frame has to have its pictures.

// imageSpare is how much texture memory images that are not in the tree may
// keep, for a page that is shown again or a list scrolled back.
const imageSpare = 64 << 20

// smallImage is the size in pixels up to which an image is decoded at once:
// about a millisecond, and an icon does not blink as its page appears.
const smallImage = 256 * 256

// AsyncImages turns decoding away from the UI goroutine on or off for this
// window. The shell has it on for a window on screen.
func (u *UI) AsyncImages(on bool) { u.ctx.asyncImages = on }

// imageLoad is one decode, for a cell that still wants it when the cell
// points back at it.
type imageLoad struct {
	cell   *ImageCell
	maxDim int
	data   []byte
	open   func() ([]byte, error)

	// Written by the goroutine before done.
	pix       *image.NRGBA // nil: not an image
	atSource  bool         // pix has every pixel the source has
	animation bool         // a GIF: its frames are decoded as they are uploaded
	done      atomic.Bool
}

// imageLoads are the decodes asked for and not collected, of every window.
var imageLoads struct {
	waiting, running []*imageLoad
}

// maxImageLoads is how many decodes run at once. The browser has one thread:
// a decode there holds up the page for as long as it takes, so there is one
// between two frames and no more.
func maxImageLoads() int {
	if runtime.GOOS == "js" {
		return 1
	}
	return min(max(runtime.NumCPU()/2, 1), 4)
}

// source is the cell's encoded bytes, nil when it has none.
func (c *ImageCell) source() []byte {
	if len(c.Data) == 0 && c.Open != nil {
		data, err := c.Open()
		if err != nil {
			return nil
		}
		return data
	}
	return c.Data
}

func (c *ImageCell) hasSource() bool { return len(c.Data) > 0 || c.Open != nil }

// isSmall reports whether the image is decoded at once, given its size in
// pixels if that is known (else 0).
func (c *ImageCell) isSmall(px float32) bool {
	if !c.sized && (px > 0 || len(c.Data) > 0) {
		if px <= 0 {
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(c.Data)); err == nil {
				px = float32(cfg.Width) * float32(cfg.Height)
			}
		}
		c.sized, c.small = true, px > 0 && px <= smallImage
	}
	return c.small
}

func isGIF(data []byte) bool { return bytes.HasPrefix(data, []byte("GIF8")) }

// decodeImage decodes an image, no larger than maxDim either way (0: as it
// is).
func decodeImage(data []byte, maxDim int) (pix *image.NRGBA, atSource bool) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	b := img.Bounds()
	src := image.NewNRGBA(b) // straight alpha, whatever the source's model
	draw.Draw(src, b, img, b.Min, draw.Src)
	pix = shrink(src, maxDim)
	return pix, pix == src
}

// shrink averages src down to maxDim on its longer side, or returns it when
// it is no larger: the sampler has no mipmaps to do it with. (As
// render.LoadImageScaled does, which uploads in the same call.)
func shrink(src *image.NRGBA, maxDim int) *image.NRGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	if maxDim <= 0 || sw <= maxDim && sh <= maxDim || sw == 0 || sh == 0 {
		return src
	}
	scale := float64(maxDim) / float64(max(sw, sh))
	dw, dh := max(int(float64(sw)*scale+0.5), 1), max(int(float64(sh)*scale+0.5), 1)
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		y0 := dy * sh / dh
		y1 := max((dy+1)*sh/dh, y0+1)
		for dx := 0; dx < dw; dx++ {
			x0 := dx * sw / dw
			x1 := max((dx+1)*sw/dw, x0+1)
			var sum [4]uint32
			for y := y0; y < y1; y++ {
				row := src.Pix[y*src.Stride+x0*4 : y*src.Stride+x1*4]
				for x := 0; x < len(row); x += 4 {
					sum[0] += uint32(row[x])
					sum[1] += uint32(row[x+1])
					sum[2] += uint32(row[x+2])
					sum[3] += uint32(row[x+3])
				}
			}
			n := uint32((y1 - y0) * (x1 - x0))
			o := dy*dst.Stride + dx*4
			for k, v := range sum {
				dst.Pix[o+k] = byte(v / n)
			}
		}
	}
	return dst
}

// ask queues a decode of c for a box of maxDim.
func (c *ImageCell) ask(maxDim int) {
	c.load = &imageLoad{cell: c, maxDim: maxDim, data: c.Data, open: c.Open}
	imageLoads.waiting = append(imageLoads.waiting, c.load)
	startImageLoads()
}

// shown reports whether the cell was in the last tree its window laid out.
func (c *ImageCell) shown() bool { return c.home != nil && c.home.frame == c.seen }

// startImageLoads starts what is waiting, as far as there is room, and drops
// what has been scrolled past since it was asked for.
func startImageLoads() {
	l := &imageLoads
	for len(l.waiting) > 0 && len(l.running) < maxImageLoads() {
		ld := l.waiting[0]
		l.waiting = slices.Delete(l.waiting, 0, 1)
		if ld.cell.load != ld {
			continue // released, or given other bytes
		}
		if !ld.cell.shown() {
			ld.cell.load = nil // a paint asks again
			continue
		}
		l.running = append(l.running, ld)
		go ld.run()
	}
	// Frames until the last one is collected.
	core.SetExternalAnimation(&imageLoads, len(l.running) > 0)
}

func (l *imageLoad) run() {
	defer l.done.Store(true) // whatever a broken file does to the decoder
	defer func() { _ = recover() }()
	src := ImageCell{Data: l.data, Open: l.open}
	data := src.source()
	if l.animation = isGIF(data); !l.animation {
		l.pix, l.atSource = decodeImage(data, l.maxDim)
	}
}

// collectImages hands finished decodes to their cells, those of other windows
// too. Nothing here touches the GPU: the cell's next paint uploads.
func (u *UI) collectImages() {
	l := &imageLoads
	if len(l.running) == 0 {
		return
	}
	l.running = slices.DeleteFunc(l.running, func(ld *imageLoad) bool {
		if !ld.done.Load() {
			return false
		}
		if c := ld.cell; c.load == ld {
			c.load, c.ready = nil, ld
			c.rev++
			if c.home != &u.ctx {
				core.BumpRevision() // so that its own window draws a frame
			}
		}
		return true
	})
	startImageLoads()
}

// ensureSoon is ensureAt without the wait: it returns what there is to show
// now, nil if nothing, and asks for what is missing.
func (c *ImageCell) ensureSoon(r *render.Renderer2D, maxDim int) *render.Image {
	if ld := c.ready; ld != nil {
		c.ready = nil
		if ld.animation {
			c.Release()
			c.decode(r, ld.maxDim)
		} else {
			c.free()
			c.done, c.decodedAt = true, ld.maxDim
			c.upload(r, ld.pix, ld.atSource)
		}
	}
	if c.load == nil && c.hasSource() && (!c.done || c.needsRedecode(maxDim)) {
		c.ask(maxDim)
	}
	return c.img
}

// use records that the cell is in the tree ctx is laying out.
func (c *ImageCell) use(ctx *Context) {
	c.seen = ctx.frame
	if c.home != ctx && !c.pinned {
		c.home = ctx
		ctx.images = append(ctx.images, c)
	}
}

// textureBytes is the memory the cell's textures take.
func (c *ImageCell) textureBytes() int {
	if len(c.frames) > 0 {
		return len(c.frames) * 4 * c.frames[0].W * c.frames[0].H
	}
	if c.img != nil {
		return 4 * c.img.W * c.img.H
	}
	return 0
}

// sweepImages frees the textures of images that have left the tree, the
// longest gone first, while together they hold more than imageSpare. The
// cells keep their source and decode it again when they are back.
func (u *UI) sweepImages() {
	ctx := &u.ctx
	spare := 0
	ctx.images = slices.DeleteFunc(ctx.images, func(c *ImageCell) bool {
		if c.home != ctx {
			return true // another window's now
		}
		if c.shown() {
			return false
		}
		n := c.textureBytes()
		spare += n
		if n == 0 {
			c.home = nil // back on the list when it is laid out again
		}
		return n == 0
	})
	for spare > imageSpare {
		var old *ImageCell
		for _, c := range ctx.images {
			if !c.shown() && c.textureBytes() > 0 && (old == nil || c.seen < old.seen) {
				old = c
			}
		}
		spare -= old.textureBytes()
		old.Release()
	}
}
