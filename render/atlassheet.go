package render

import (
	"image"

	"github.com/sushvibez/gfx/gpu"
)

// A font's glyphs live on sheets, and there can be more than one.
//
// One sheet used to be all there was, and a glyph that did not fit was
// dropped — the text simply had a hole in it, permanently, and the
// comment where that happened said multi-page atlases would come with
// the real batcher. They can come now: the batcher already breaks a
// batch when the bind group changes, so a second sheet costs one more
// draw call on the frames that use both and nothing on the frames that
// do not.
//
// This matters more since sub-pixel positioning went to sixteen phases:
// sixteen rasterisations of every glyph is sixteen times the sheet, and
// a heading face at forty points now fills one.
//
// A sheet starts small and grows. Every pixel size of every face has
// sheets of its own, and most of them hold a few dozen glyphs: a full
// 1024-square sheet for each was a megabyte on the CPU and another on the
// GPU (four and four for LCD text) to hold a few kilobytes of coverage.
// So a sheet opens at atlasStartSize and doubles when it fills, up to
// atlasSize; only then does the font open another. Growing keeps the
// glyphs where they are — the old rows are copied into the corner of the
// new sheet — so only their uv, which is a fraction of the sheet, changes
// (regrid), and a font still draws from one texture, in one batch.
type atlasSheet struct {
	pix  []byte // size² × bpt
	size int    // side in texels: atlasStartSize, doubling to atlasSize
	bpt  int    // 1 for coverage, 4 for colour
	lcd  bool   // an LCD sheet: its bind group carries the text parameters
	tex  *Image
	pack packer
	r    *Renderer2D // whose Repack moves it

	dirty    bool
	dy0, dy1 int // the band of rows written since the last upload
}

// atlasStartSize is the side a sheet opens with. A variable so the test
// that compares against the old sheets can ask for them (atlasSize: every
// sheet full-sized from the start, and so never grown).
var atlasStartSize = 256

// atlasLead is the empty column kept at the left edge of a sheet, as
// atlasPad is kept between glyphs. A glyph at texel 0 has nothing to its
// left, so text that is sampled between texels — synthetic italic is a
// shear — reads the glyph's own first column there instead of nothing,
// and its left edge comes out heavier than its neighbours'. The first
// glyph of every shelf was drawn that way, and a small sheet has four
// times the shelves to the glyph, so the sheets that start small keep
// the column clear. (The old sheets, for the comparing test, do not.)
var atlasLead = atlasPad

// newAtlasSheet allocates a sheet and its texture. bpt picks the
// format: one byte a texel for a coverage mask, four for colour.
func newAtlasSheet(r *Renderer2D, bpt, size int, lcd bool) *atlasSheet {
	s := &atlasSheet{pix: make([]byte, size*size*bpt), size: size, bpt: bpt, lcd: lcd, r: r}
	s.pack.reset(size, size)
	s.pack.lead = atlasLead
	s.makeTex(r)
	r.keep(s)
	return s
}

func (s *atlasSheet) letGo() { s.tex.Release() }

// makeAgain makes the texture in the place of the released one, which others
// may point to.
func (s *atlasSheet) makeAgain(r *Renderer2D) {
	was := s.tex
	s.makeTex(r)
	*was, s.tex = *s.tex, was
}

// makeTex builds the texture for pix as it stands. The coverage and
// colour textures are written whole as they are made; the LCD one is
// not, so whatever it already holds is marked for the next upload.
func (s *atlasSheet) makeTex(r *Renderer2D) {
	switch {
	case s.lcd:
		// A bind group of its own, because the LCD pipeline takes the
		// text-parameter uniform alongside the texture.
		tex := r.device.CreateTexture2D(s.size, s.size, gpu.FormatRGBA8Unorm,
			gpu.TextureBinding|gpu.TextureCopyDst)
		view := tex.CreateView()
		bind := r.device.CreateBindGroup(r.subpixelLayout,
			gpu.BindGroupEntry{Binding: 0, Sampler: r.sampler},
			gpu.BindGroupEntry{Binding: 1, TextureView: view},
			gpu.BindGroupEntry{Binding: 2, Buffer: r.textParamsBuf},
		)
		s.tex = &Image{tex: tex, view: view, bind: bind, W: s.size, H: s.size}
		s.dirty = false
		if s.pack.top > 0 {
			s.mark(0, s.pack.top)
		}
	case s.bpt == 1:
		s.tex = r.NewAlphaImage(s.size, s.size, s.pix)
		s.dirty = false
	default:
		s.tex = r.NewImage(s.size, s.size, s.pix)
		s.dirty = false
	}
}

// The three kinds of sheet, as sheetFor asks for them.
func newAlphaSheet(r *Renderer2D, size int) *atlasSheet    { return newAtlasSheet(r, 1, size, false) }
func newColorSheet(r *Renderer2D, size int) *atlasSheet    { return newAtlasSheet(r, 4, size, false) }
func newSubpixelSheet(r *Renderer2D, size int) *atlasSheet { return newAtlasSheet(r, 4, size, true) }

// grow doubles the sheet's side, keeping every glyph at the texel it is
// on. The old texture may be behind quads this frame has already queued,
// so it first takes the rows it was still owed and is then retired, to
// be released a frame later, rather than released here.
func (s *atlasSheet) grow(r *Renderer2D) {
	s.upload(r)
	old, oldSize := s.tex, s.size
	s.size *= 2
	pix := make([]byte, s.size*s.size*s.bpt)
	orow, nrow := oldSize*s.bpt, s.size*s.bpt
	for y := 0; y < s.pack.top; y++ {
		copy(pix[y*nrow:y*nrow+orow], s.pix[y*orow:(y+1)*orow])
	}
	s.pix = pix
	// The shelves keep their rows and simply run on to the new right
	// edge; new shelves open below them.
	s.pack.w, s.pack.h = s.size, s.size
	s.makeTex(r)
	if old != nil {
		r.retired = append(r.retired, retiredImage{old, r.frame})
	}
}

// retiredImage is a sheet texture that grow replaced, and the frame it
// was replaced in.
type retiredImage struct {
	img   *Image
	frame uint32
}

// sweepRetired releases the textures grown sheets left behind, once the
// frame that could still be drawing from them is over (or all of them,
// when the renderer is going away). It waits one frame more than Begin
// strictly needs, in case that frame's commands are submitted late.
func (r *Renderer2D) sweepRetired(all bool) {
	if len(r.retired) == 0 {
		return
	}
	keep := r.retired[:0]
	for _, e := range r.retired {
		if all || r.frame-e.frame >= 2 {
			e.img.Release()
			continue
		}
		keep = append(keep, e)
	}
	clear(r.retired[len(keep):])
	r.retired = keep
}

// offset is the index into pix of a texel.
func (s *atlasSheet) offset(x, y int) int { return (y*s.size + x) * s.bpt }

// rgba wraps a colour sheet for the image/draw calls that fill it.
func (s *atlasSheet) rgba() *image.RGBA {
	return &image.RGBA{Pix: s.pix, Stride: s.size * 4, Rect: image.Rect(0, 0, s.size, s.size)}
}

// uv is a texel rectangle as the fractions of the sheet a quad carries.
// Every side is a power of two, so these are exact, and so is regrid.
func (s *atlasSheet) uv(x, y, w, h int) (u0, v0, u1, v1 float32) {
	k := 1 / float32(s.size)
	return float32(x) * k, float32(y) * k, float32(x+w) * k, float32(y+h) * k
}

// mark records that rows [y0, y1) changed.
func (s *atlasSheet) mark(y0, y1 int) {
	if !s.dirty {
		s.dy0, s.dy1, s.dirty = y0, y1, true
		return
	}
	s.dy0, s.dy1 = min(s.dy0, y0), max(s.dy1, y1)
}

// upload sends the changed band, which is usually a few rows. A sheet
// is up to a megabyte and a new letter is a few hundred texels.
func (s *atlasSheet) upload(r *Renderer2D) {
	if !s.dirty || s.tex == nil {
		return
	}
	row := s.size * s.bpt
	r.queue.WriteTextureRows(s.tex.tex, s.size, s.dy0, s.dy1-s.dy0, s.pix[s.dy0*row:s.dy1*row])
	s.dirty = false
}

func (s *atlasSheet) release() {
	if s.tex != nil {
		s.tex.Release()
		s.tex = nil
	}
	delete(s.r.repacks, s)
}

// sheetFor finds room for a w×h glyph on one of the pages, growing a
// page that is full and not yet atlasSize, and opening a new one when
// every existing page is. The page index goes in the glyph, so drawing
// knows which texture to bind.
//
// regrid is told when a page grew, with the page and the factor its
// side changed by (a half, usually): the glyphs already on that page
// have uv that were fractions of the old side.
func sheetFor(r *Renderer2D, pages *[]*atlasSheet, mk func(*Renderer2D, int) *atlasSheet, w, h int, regrid func(page int, k float32)) (page, x, y int, ok bool) {
	// A glyph that will not fit an EMPTY sheet is not going to fit a
	// new one either, so refuse before opening one: a run of them would
	// otherwise take a megabyte apiece. Zero-sized rects are the same
	// case and the one that actually happened — a space has an advance
	// and no bitmap.
	if w <= 0 || h <= 0 || atlasLead+w+atlasPad > atlasSize || h+atlasPad > atlasSize {
		return 0, 0, 0, false
	}
	for i, s := range *pages {
		if x, y, ok := s.pack.alloc(w, h); ok {
			return i, x, y, true
		}
		// Only the last page can be short of full size: a new one opens
		// only once those before it could grow no further.
		for was := s.size; s.size < atlasSize; {
			s.grow(r)
			if x, y, ok := s.pack.alloc(w, h); ok {
				regrid(i, float32(was)/float32(s.size))
				return i, x, y, true
			}
			if s.size == atlasSize {
				regrid(i, float32(was)/float32(s.size))
			}
		}
	}
	size := min(atlasStartSize, atlasSize)
	for size < atlasSize && (atlasLead+w+atlasPad > size || h+atlasPad > size) {
		size *= 2
	}
	s := mk(r, size)
	*pages = append(*pages, s)
	x, y, ok = s.pack.alloc(w, h)
	return len(*pages) - 1, x, y, ok
}

// regridGlyphs rescales the uv of the glyphs on a page that grew: k is
// old side over new, and the texels have not moved.
func regridGlyphs[K comparable](glyphs map[K]glyph, page int, color bool, k float32) {
	for key, g := range glyphs {
		if g.page != page || g.color != color || g.w == 0 {
			continue
		}
		g.u0, g.v0, g.u1, g.v1 = g.u0*k, g.v0*k, g.u1*k, g.v1*k
		glyphs[key] = g
	}
}
