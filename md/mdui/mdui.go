// Package mdui is Markdown as a ui element: a page laid out to the
// element's width, as tall as it needs.
//
//	ui.Div().Col().Children(
//		mdui.Markdown(src, 600, mdui.Dark(15)),
//	)
package mdui

import (
	"math"

	"github.com/sushvibez/gfx/md/mdrender"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// Options are how a Markdown element looks.
type Options struct {
	Style *mdrender.Style
	// OnLink, when set, is called with a link's destination when it is
	// clicked (see Element.Click).
	OnLink func(dest string)
	// Images, when set, supplies the pictures the document names; without
	// it a picture is shown as its alt text.
	Images *mdrender.Images
}

// Dark is light text on a dark page at a body size.
func Dark(size float32) Options { return Options{Style: mdrender.DarkStyle(size)} }

// Light is dark text on a light page at a body size.
func Light(size float32) Options { return Options{Style: mdrender.LightStyle(size)} }

// Element is a Markdown page in a ui tree.
type Element struct {
	*ui.Canvas
	doc  *document
	opts Options
	page *mdrender.Page
	rect ui.Rect
	// What it was last measured or drawn with.
	r    *render.Renderer2D
	font *render.Font

	// What a View adds: marks drawn under the page between two heights of
	// it, and their part of the paint signature.
	under    func(r *render.Renderer2D, rect ui.Rect, p *mdrender.Page, top, bottom float32)
	underSig func() uint64

	drawn int // ops drawn by the last paint, for tests
}

// Markdown renders src, w wide.
//
// The UI tree is rebuilt every frame, so what costs anything is kept for
// as long as the source is on screen: the parsed document, the fonts, and
// the laid-out pages (see cache.go).
func Markdown(src string, w float32, opts Options) *Element {
	if opts.Style == nil {
		opts.Style = mdrender.DarkStyle(15)
	}
	e := newElement(documentFor(src), w, opts)
	e.Canvas.Owner(e)
	return e
}

func newElement(doc *document, w float32, opts Options) *Element {
	e := &Element{doc: doc, opts: opts}
	e.Canvas = ui.NewCanvasFlow(w, func(r *render.Renderer2D, f *render.Font, w float32) float32 {
		e.r, e.font = r, f
		return e.layout(w).page.H
	}, func(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
		e.r, e.font, e.rect = r, f, rect
		p := e.layout(rect.W).page
		vis := e.Canvas.Visible()
		top, bottom := vis.Y-rect.Y, vis.Y+vis.H-rect.Y
		if e.under != nil {
			e.under(r, rect, p, top, bottom)
		}
		e.drawn = p.DrawIn(r, fontsFor(r, f, e.opts.Style.Size), rect.X, rect.Y, top, bottom)
	}).PaintSig(e.paintSig)
	return e
}

// paintSig stands for everything the page is drawn from: the page itself,
// which is a new one whenever the text, width, style or pictures are (see
// pageKey), the scale it is rasterised at, and a View's marks.
func (e *Element) paintSig(rect ui.Rect) uint64 {
	if e.r == nil {
		return 0 // never measured with a renderer, so nothing to draw either
	}
	sig := mix(e.layout(rect.W).rev, uint64(math.Float32bits(e.r.Scale())))
	if e.underSig != nil {
		sig = mix(sig, e.underSig())
	}
	return sig
}

// mix folds a word into a signature.
func mix(sig, v uint64) uint64 {
	sig = (sig ^ v) * 0x9e3779b97f4a7c15
	return sig ^ sig>>32
}

// Page is the laid-out page as last drawn, or nil before the first frame.
func (e *Element) Page() *mdrender.Page { return e.page }

// Click reports whether a point (in UI coordinates) is on a link, calls
// OnLink with it if so, and returns the destination.
func (e *Element) Click(x, y float32) (string, bool) {
	if e.page == nil {
		return "", false
	}
	// Where the element is, not where it was drawn: a page that has not
	// changed since the last frame is not drawn again.
	rect := e.Bounds()
	dest, ok := e.page.LinkAt(x-rect.X, y-rect.Y)
	if ok && e.opts.OnLink != nil {
		e.opts.OnLink(dest)
	}
	return dest, ok
}

// layout is the page at a width.
func (e *Element) layout(w float32) *laidPage {
	k := pageKey{r: e.r, w: w, st: *e.opts.Style, imgs: e.opts.Images}
	if k.imgs != nil {
		k.gen = k.imgs.Gen()
	}
	p := e.doc.layout(k, e.font)
	e.page = p.page
	return p
}
