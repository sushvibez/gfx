package workbench

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the formats
	_ "image/jpeg"
	_ "image/png"
	"math"
	"path/filepath"
	"strings"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

const (
	maxPixels  = 120_000_000 // more is not decoded
	maxTexture = 4096        // more is scaled down
	maxMoving  = 8 << 20     // a longer GIF stands still
)

func imageViewer() Viewer {
	return Viewer{Name: "picture", Exts: []string{".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".tif", ".tiff", ".svg"},
		New: func(d Document) (DocumentView, error) {
			p := &picture{d: d, s: d.Shell}
			return p, p.Update(d.Data)
		}}
}

// picture shows a picture: as large as fits and no larger than it is, or at
// the size and place the user gave it.
type picture struct {
	d Document
	s *Workbench

	w, h   float32 // its own size
	format string
	pix    *image.NRGBA  // decoded and not on the GPU yet
	img    *render.Image // made from pix when drawn
	svg    *render.SVG
	cell   *ui.ImageCell // a GIF that moves
	err    string
	load   int

	zoom         float32 // 0: it is made to fit
	x, y         float32 // its middle, from the pane's
	dragX, dragY float32
	rect         ui.Rect
	box          *ui.DivEl // of the last frame
}

func (p *picture) FileMoved(path string) { p.d.Path = path }

func (p *picture) Update(data []byte) error {
	p.load++
	p.release()
	p.svg, p.pix, p.cell, p.err = nil, nil, nil, ""
	if strings.EqualFold(filepath.Ext(p.d.Path), ".svg") {
		s, err := render.ParseSVG(data)
		if err != nil {
			return errors.New("It has nothing in it that can be drawn here.")
		}
		p.svg, p.format = s, "SVG"
		p.w, p.h = s.Size()
		return nil
	}
	c, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return errors.New("It is no picture that can be read here, or it is damaged.")
	}
	p.w, p.h, p.format = float32(c.Width), float32(c.Height), strings.ToUpper(format)
	if c.Width <= 0 || c.Height <= 0 || c.Width*c.Height > maxPixels {
		return fmt.Errorf("It is too large: %d x %d.", c.Width, c.Height)
	}
	if n := tiffPages(data); format == "tiff" && n > 1 {
		p.format = fmt.Sprintf("TIFF, the first of %d pages", n)
	}
	if format == "gif" && len(data) < maxMoving && c.Width*c.Height < 4_000_000 && bytes.Count(data, []byte{0x21, 0xf9, 0x04}) > 1 {
		p.cell = &ui.ImageCell{Data: data}
		return nil
	}
	id := p.load
	p.s.background(func() func() {
		out, err := decodePicture(data)
		return func() {
			if p.load != id {
				return
			}
			if p.pix = out; err != nil {
				p.err = "It is damaged: " + err.Error()
			}
		}
	})
	return nil
}

// decodePicture also ends well where a decoder gives up over a damaged file.
func decodePicture(data []byte) (out *image.NRGBA, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("%v", r)
		}
	}()
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return shrunk(src), nil
}

// tiffPages is how many pictures a TIFF file has: each names the place of the
// next. The decoder reads the first.
func tiffPages(data []byte) int {
	if len(data) < 8 {
		return 0
	}
	var o binary.ByteOrder = binary.LittleEndian
	if data[0] == 'M' {
		o = binary.BigEndian
	}
	const most = 1000 // also ends a circle
	n := 0
	for at := int64(o.Uint32(data[4:])); at > 0 && at+2 <= int64(len(data)) && n < most; n++ {
		next := at + 2 + 12*int64(o.Uint16(data[at:]))
		if next+4 > int64(len(data)) {
			return n + 1
		}
		at = int64(o.Uint32(data[next:]))
	}
	return n
}

// shrunk is a picture as straight alpha, no larger than a texture may be.
func shrunk(src image.Image) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if n := max(w, h); n > maxTexture {
		w, h = max(w*maxTexture/n, 1), max(h*maxTexture/n, 1)
		out := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.BiLinear.Scale(out, out.Bounds(), src, b, draw.Src, nil)
		return out
	}
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	return out
}

func (p *picture) release() {
	if p.img != nil {
		p.img.Release()
		p.img = nil
	}
	if p.cell != nil {
		p.cell.Release()
	}
}

func (p *picture) Close() error {
	p.load++
	p.release()
	return nil
}

func (p *picture) fit() float32 {
	if p.w <= 0 || p.h <= 0 {
		return 1
	}
	s := min((p.rect.W-32)/p.w, (p.rect.H-32)/p.h)
	if p.svg == nil || p.w >= 200 {
		s = min(s, 1)
	}
	return max(s, 0.001)
}

func (p *picture) scale() float32 {
	if p.zoom > 0 {
		return p.zoom
	}
	return p.fit()
}

func (p *picture) zoomBy(f float32) {
	z := min(max(p.scale()*f, 0.02), 32)
	k := z / p.scale()
	p.zoom, p.x, p.y = z, p.x*k, p.y*k
	p.s.Redraw()
}

// HandleKey: + and - for the size, 0 to fit, 1 for its own size.
func (p *picture) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down || ev.Ctrl || ev.Alt {
		return false
	}
	switch ev.Rune {
	case '+', '=':
		p.zoomBy(1.25)
	case '-':
		p.zoomBy(0.8)
	case '0':
		p.zoom, p.x, p.y = 0, 0, 0
	case '1':
		p.zoom, p.x, p.y = 1, 0, 0
	default:
		return false
	}
	p.s.Redraw()
	return true
}

func (p *picture) View() ui.Element {
	if p.err != "" {
		return p.s.Choices("The picture cannot be shown.", p.err, p.s.outsideItems(p.d.Path)...)
	}
	c := p.s.colors
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().Key(p).
		OnDrag(func(dx, dy float32, ph ui.DragPhase) {
			if ph == ui.DragStart {
				p.dragX, p.dragY = p.x, p.y
			}
			p.x, p.y = p.dragX+dx, p.dragY+dy
			p.s.Redraw()
		}).
		OnWheel(func(_, dy float32) bool {
			p.zoomBy(float32(math.Exp(-float64(dy) / 300)))
			return true
		}).
		OnDoubleClick(func() { p.zoom, p.x, p.y = 0, 0, 0; p.s.Redraw() })
	if p.cell != nil { // it moves by itself
		if p.rect = (ui.Rect{W: max(p.s.partW, 200), H: 400}); p.box != nil {
			p.rect = p.box.Rect()
		}
		p.box = box.JustifyCenter().ItemsCenter()
		s := p.scale()
		box.Children(ui.LazyImage(p.cell, max(p.w*s, 1), max(p.h*s, 1)))
	} else {
		box.Children(ui.NewCanvas(0, 0, p.draw).Grow().CrossFill())
	}
	foot := ui.Div().Row().CrossFill().H(28).PadXY(10, 0).Gap(14).ItemsCenter().BorderTop(1, c.Line).Children(
		p.s.text(fmt.Sprintf("%s, %g x %g", p.format, p.w, p.h), c.Muted), ui.Div().Grow(),
		p.s.button("hide", "Smaller", 22, c.Icon, func() { p.zoomBy(0.8) }),
		p.s.text(fmt.Sprintf("%.0f%%", p.scale()*100), c.Muted),
		p.s.button("plus", "Larger", 22, c.Icon, func() { p.zoomBy(1.25) }))
	return ui.Div().Col().Grow().CrossFill().Shrink().Children(box, foot)
}

func (p *picture) draw(r *render.Renderer2D, rect ui.Rect) {
	if p.rect != rect {
		p.rect = rect
		p.s.Redraw() // the size in per cent follows
	}
	if p.pix != nil && p.img == nil {
		p.img = r.NewImage(p.pix.Rect.Dx(), p.pix.Rect.Dy(), p.pix.Pix)
		p.pix = nil
	}
	s := p.scale()
	w, h := p.w*s, p.h*s
	x, y := rect.X+(rect.W-w)/2+p.x, rect.Y+(rect.H-h)/2+p.y
	if p.svg == nil && p.img == nil {
		return
	}
	// Squares behind what can be seen through.
	c, d := p.s.colors.Checker[0], p.s.colors.Checker[1]
	r.PushClip(max(x, rect.X), max(y, rect.Y), max(min(x+w, rect.X+rect.W)-max(x, rect.X), 0), max(min(y+h, rect.Y+rect.H)-max(y, rect.Y), 0))
	r.FillRect(rect.X, rect.Y, rect.W, rect.H, c)
	const sq = 12
	for j := 0; float32(j)*sq < rect.H; j++ {
		for i := j % 2; float32(i)*sq < rect.W; i += 2 {
			r.FillRect(rect.X+float32(i)*sq, rect.Y+float32(j)*sq, sq, sq, d)
		}
	}
	if p.svg != nil {
		r.DrawSVG(p.svg, x, y, s, render.White)
	} else {
		r.DrawImage(p.img, x, y, w, h, render.White)
	}
	r.PopClip()
}
