package pdf

import (
	"bytes"
	"image"
	"image/draw"
	"io"
	"math"

	"golang.org/x/image/ccitt"

	"github.com/sushvibez/gfx/render"
)

// bitmap is a part of a picture, made smaller by whole numbers: what a page
// at some size needs of it. Colours are straight, four bytes a pixel.
type bitmap struct {
	w, h   int // of the whole picture, before it was made smaller
	x0, y0 int // where the part starts, in that
	fx, fy int // how many pixels became one
	pw, ph int
	pix    []uint8
	hard   bool // enlarged so much that its pixels are to be seen
}

// rows gives the pixels x0 to x1 of row y, false where the picture ends.
type rows func(y, x0, x1 int, out []uint8) bool

// drawPicture draws an image over the unit square of st.
func (p *Painter) drawPicture(s *Stream, res Dict, st *look) {
	doc := p.doc
	w, h := intOr(doc, s.Dict["Width"], 0), intOr(doc, s.Dict["Height"], 0)
	if w <= 0 || h <= 0 || w > maxSide || h > maxSide || w*h > maxPixels {
		p.lack(LackPicture)
		return
	}
	inv, ok := st.ctm.inverse()
	box := st.ctm.box(0, 0, 1, 1)
	if box.Dx() == 0 {
		box.Max.X++
	}
	if box.Dy() == 0 {
		box.Max.Y++
	}
	part := box.Intersect(st.clip.box)
	if f := s.filterNames(); len(f) > 0 && (f[len(f)-1] == "JPXDecode" || f[len(f)-1] == "JBIG2Decode") {
		on := box.Intersect(p.sheet)
		p.blind += float64(on.Dx()) * float64(on.Dy()) / (float64(p.sheet.Dx()) * float64(p.sheet.Dy()))
	}
	if !ok || part.Empty() {
		return
	}
	var cover *mask
	if m := st.ctm; m.b == 0 && m.c == 0 || m.a == 0 && m.d == 0 {
		// Whole pixels, so that strips of one picture have no seams.
		cover = fullMask(part)
	} else {
		cover = p.fill.fill(shape{{pts: []point{m.at(0, 0), m.at(1, 0), m.at(1, 1), m.at(0, 1)}, closed: true}}, false, part)
	}
	if cover == nil {
		return
	}
	src := &pictureSource{inv: inv}
	if v, _ := doc.Resolve(s.Dict["ImageMask"]).(bool); v {
		src.alpha = p.bitmap(s, res, st, part, inv, w, h, true)
		src.ink = st.fill.source()
		if src.alpha != nil {
			p.put(cover, st, src, st.fa)
		}
		return
	}
	if src.color = p.bitmap(s, res, st, part, inv, w, h, false); src.color == nil {
		return
	}
	for i, key := range [2]Name{"SMask", "Mask"} {
		m, ok := doc.Resolve(s.Dict[key]).(*Stream)
		if !ok {
			continue
		}
		mw, mh := intOr(doc, m.Dict["Width"], 0), intOr(doc, m.Dict["Height"], 0)
		if mw > 0 && mh > 0 && mw <= maxSide && mh <= maxSide && mw*mh <= maxPixels {
			src.alpha, src.grey = p.bitmap(m, nil, st, part, inv, mw, mh, i == 1), i == 0
		}
		break
	}
	p.put(cover, st, src, st.fa)
}

func fullMask(r image.Rectangle) *mask {
	return &mask{r: r, a: bytes.Repeat([]byte{255}, r.Dx()*r.Dy())}
}

// pictureSource is a picture as a source: colour, coverage, or both.
type pictureSource struct {
	inv          matrix
	color, alpha *bitmap
	grey         bool // the coverage is in the colours of alpha
	ink          source
}

func (s *pictureSource) at(x, y int) col {
	q := s.inv.at(float64(x)+0.5, float64(y)+0.5)
	u, v := q.x, 1-q.y
	var c col
	if s.color != nil {
		c = s.color.sample(u, v)
	} else {
		c = s.ink.at(x, y)
	}
	if s.alpha != nil {
		a := s.alpha.sample(u, v)
		if s.grey {
			a.a = a.r
		}
		c.a = mul8(c.a, a.a)
	}
	return c
}

// sample is the colour at a place in the unit square, y down, between the
// four nearest pixels.
func (b *bitmap) sample(u, v float64) col {
	x := (u*float64(b.w) - float64(b.x0)) / float64(b.fx)
	y := (v*float64(b.h) - float64(b.y0)) / float64(b.fy)
	if b.hard {
		i, j := max(0, min(int(x), b.pw-1)), max(0, min(int(y), b.ph-1))
		q := b.pix[4*(j*b.pw+i):]
		return col{q[0], q[1], q[2], q[3]}
	}
	x, y = max(0, min(x, float64(b.pw))-0.5), max(0, min(y, float64(b.ph))-0.5)
	ix, iy := int(x), int(y)
	jx, jy := min(ix+1, b.pw-1), min(iy+1, b.ph-1)
	kx, ky := int((x-float64(ix))*256), int((y-float64(iy))*256)
	p00, p10 := b.pix[4*(iy*b.pw+ix):], b.pix[4*(iy*b.pw+jx):]
	p01, p11 := b.pix[4*(jy*b.pw+ix):], b.pix[4*(jy*b.pw+jx):]
	if a := p00[3]; a != p10[3] || a != p01[3] || a != p11[3] {
		// What cannot be seen has no part in the colour.
		w := [4]int{(256 - kx) * (256 - ky) * int(p00[3]), kx * (256 - ky) * int(p10[3]), (256 - kx) * ky * int(p01[3]), kx * ky * int(p11[3])}
		sum := w[0] + w[1] + w[2] + w[3]
		if sum == 0 {
			return col{}
		}
		g := func(i int) uint8 {
			return uint8((w[0]*int(p00[i]) + w[1]*int(p10[i]) + w[2]*int(p01[i]) + w[3]*int(p11[i]) + sum/2) / sum)
		}
		return col{g(0), g(1), g(2), uint8((sum + 1<<15) >> 16)}
	}
	f := func(i int) uint8 {
		top := int(p00[i])*(256-kx) + int(p10[i])*kx
		low := int(p01[i])*(256-kx) + int(p11[i])*kx
		return uint8((top*(256-ky) + low*ky + 1<<15) >> 16)
	}
	return col{f(0), f(1), f(2), f(3)}
}

type bitmapKey struct {
	s       *Stream
	part    image.Rectangle
	fx, fy  int
	stencil bool
	hard    bool
}

// bitmap reads what of a picture shows in part.
func (p *Painter) bitmap(s *Stream, res Dict, st *look, part image.Rectangle, inv matrix, w, h int, stencil bool) *bitmap {
	m := st.ctm
	factor := func(n int, size float64) int { return max(1, min(int(float64(n)/max(size, 1)), n)) }
	b := &bitmap{w: w, h: h, fx: factor(w, math.Hypot(m.a, m.b)), fy: factor(h, math.Hypot(m.c, m.d))}
	smooth, _ := p.doc.Resolve(s.Dict["Interpolate"]).(bool)
	b.hard = !smooth && math.Hypot(m.a, m.b) >= 3*float64(w) && math.Hypot(m.c, m.d) >= 3*float64(h)
	c := [4]point{
		inv.at(float64(part.Min.X), float64(part.Min.Y)), inv.at(float64(part.Max.X), float64(part.Min.Y)),
		inv.at(float64(part.Max.X), float64(part.Max.Y)), inv.at(float64(part.Min.X), float64(part.Max.Y)),
	}
	lo, hi := c[0], c[0]
	for _, q := range c {
		lo.x, lo.y, hi.x, hi.y = min(lo.x, q.x), min(lo.y, q.y), max(hi.x, q.x), max(hi.y, q.y)
	}
	span := func(from, to float64, n, f int) (int, int) {
		a := int(max(0, min(from, 1))*float64(n)) - 2*f
		z := int(max(0, min(to, 1))*float64(n)) + 2*f
		a = min(max(a, 0)/f*f, (n-1)/f*f)
		return a, max(a+1, min(z, n))
	}
	x0, x1 := span(lo.x, hi.x, w, b.fx)
	y0, y1 := span(1-hi.y, 1-lo.y, h, b.fy)
	b.x0, b.y0 = x0, y0
	b.pw, b.ph = (x1-x0+b.fx-1)/b.fx, (y1-y0+b.fy-1)/b.fy
	key := bitmapKey{s, image.Rect(x0, y0, x1, y1), b.fx, b.fy, stencil, b.hard}
	if old, ok := p.bitmaps[key]; ok {
		return old
	}
	if b.pw*b.ph > 1<<26 {
		p.lack(LackPicture)
		return nil
	}
	read := p.rows(s, res, w, h, stencil)
	if read == nil {
		if !p.doc.stopped() {
			p.lack(LackPicture)
		}
		return nil
	}
	p.area += w * h / 8
	b.pix = make([]uint8, 4*b.pw*b.ph)
	line := make([]uint8, 4*(x1-x0))
	sums := make([]uint64, 5*b.pw)
	for y := y0; y < y1; y += b.fy {
		if p.doc.stopped() {
			return nil
		}
		out := b.pix[4*b.pw*((y-y0)/b.fy):][:4*b.pw]
		if b.fx == 1 && b.fy == 1 {
			if !read(y, x0, x1, line) {
				p.lack(LackPicture)
				break
			}
			copy(out, line)
			continue
		}
		clear(sums)
		for k := y; k < min(y+b.fy, y1); k++ {
			if !read(k, x0, x1, line) {
				p.lack(LackPicture)
				break
			}
			for x := range x1 - x0 {
				t, q := sums[5*(x/b.fx):], line[4*x:]
				a := uint64(q[3])
				t[0] += uint64(q[0]) * a
				t[1] += uint64(q[1]) * a
				t[2] += uint64(q[2]) * a
				t[3] += a
				t[4]++
			}
		}
		for x := range b.pw {
			t := sums[5*x:]
			if t[4] == 0 || t[3] == 0 {
				continue
			}
			for i := range 3 {
				out[4*x+i] = uint8((t[i] + t[3]/2) / t[3])
			}
			out[4*x+3] = uint8((t[3] + t[4]/2) / t[4])
		}
	}
	if p.held += len(b.pix); p.held > 256<<20 {
		clear(p.bitmaps)
		p.held = len(b.pix)
	}
	p.bitmaps[key] = b
	return b
}

// rows opens a picture. A stencil's coverage is its alpha.
func (p *Painter) rows(s *Stream, res Dict, w, h int, stencil bool) rows {
	doc := p.doc
	data, codec, err := s.DecodeImage()
	if err != nil {
		return nil
	}
	bpc := intOr(doc, s.Dict["BitsPerComponent"], 8)
	dec := p.help.floats(s.Dict["Decode"])
	inverted := len(dec) > 0 && dec[0] >= 1
	stride := 0
	comps := 0 // set if the codec says so
	switch codec {
	case "JPXDecode", "JBIG2Decode":
		p.lack(LackCodec)
		return func(_, _, _ int, out []uint8) bool {
			for i := range out {
				out[i] = 0xb0 // a grey sheet, half there where it is a mask
			}
			return true
		}
	case "CCITTFaxDecode":
		cols := intOr(doc, s.last["Columns"], 1728)
		k := intOr(doc, s.last["K"], 0)
		if cols < 1 || cols > maxSide || k > 0 {
			p.lack(LackCodec)
			return nil
		}
		kind := ccitt.Group3
		if k < 0 {
			kind = ccitt.Group4
		}
		black, _ := doc.Resolve(s.last["BlackIs1"]).(bool)
		align, _ := doc.Resolve(s.last["EncodedByteAlign"]).(bool)
		stride = (cols + 7) / 8
		if err := doc.unpack(stride * h); err != nil {
			return nil
		}
		// What comes before a fault is shown.
		data, _ = io.ReadAll(io.LimitReader(ccitt.NewReader(bytes.NewReader(data), ccitt.MSB, kind, cols, h,
			&ccitt.Options{Invert: black, Align: align}), int64(stride*h)))
		bpc = 1
	case "DCTDecode":
		img, err := decodePicture(data)
		if err != nil {
			return nil
		}
		g, ok := img.(*image.Gray)
		if !ok || g.Rect.Dx() != w || g.Rect.Dy() != h {
			return stdRows(img, w, h, inverted)
		}
		data, stride, bpc, comps = g.Pix, g.Stride, 8, 1
	}
	if stencil {
		if stride == 0 {
			stride = (w + 7) / 8
		}
		paints := byte(0)
		if inverted {
			paints = 1
		}
		return func(y, x0, x1 int, out []uint8) bool {
			row := y * stride
			if row >= len(data) {
				return false
			}
			for x := x0; x < x1; x++ {
				bit := 1 - paints
				if i := row + x/8; i < len(data) {
					bit = data[i] >> (7 - x%8) & 1
				}
				a := uint8(0)
				if bit == paints {
					a = 255
				}
				o := out[4*(x-x0):]
				o[0], o[1], o[2], o[3] = 0, 0, 0, a
			}
			return true
		}
	}
	if bpc != 1 && bpc != 2 && bpc != 4 && bpc != 8 && bpc != 16 {
		return nil
	}
	cs := p.help.colorSpaceObj(s.Dict["ColorSpace"], res, 0)
	n := 1
	if cs != nil {
		n = max(cs.n, 1)
	} else if stride == 0 && len(data) >= 3*w*h && bpc == 8 { // it does not say
		n = 3
	}
	if comps > 0 && n != comps {
		n, cs = comps, nil
	}
	if stride == 0 {
		stride = (w*n*bpc + 7) / 8
	}
	return p.rawRows(data, stride, n, bpc, cs, dec, p.help.floats(s.Dict["Mask"]))
}

// rawRows reads samples of n components.
func (p *Painter) rawRows(data []byte, stride, n, bpc int, cs *colorSpace, dec, key []float32) rows {
	top := float32(int(1)<<bpc - 1)
	lo, hi := make([]float32, n), make([]float32, n)
	for i := range n {
		lo[i], hi[i] = 0, 1
		switch {
		case len(dec) >= 2*i+2:
			lo[i], hi[i] = dec[2*i], dec[2*i+1]
		case cs != nil && cs.kind == "Indexed":
			hi[i] = top
		case cs != nil && cs.kind == "Lab" && i == 0:
			hi[i] = 100
		case cs != nil && cs.kind == "Lab":
			lo[i], hi[i] = -100, 100
		}
	}
	vals := make([]Object, n)
	color := func(raw []int) col {
		for i, v := range raw {
			vals[i] = float64(lo[i] + float32(v)/top*(hi[i]-lo[i]))
		}
		c, _ := cs.color(vals)
		return toCol(c)
	}
	var table []col // of the values of one component
	if n == 1 && bpc <= 8 {
		table = make([]col, 1<<bpc)
		for v := range table {
			table[v] = color([]int{v})
		}
	}
	plain := n == 3 && bpc == 8 && len(dec) == 0 && len(key) < 6 &&
		(cs == nil || cs.kind == "DeviceRGB" || cs.kind == "RGB" || cs.kind == "CalRGB" || cs.kind == "ICCBased")
	raw, last := make([]int, n), make([]int, n)
	var lastCol col
	fresh := true
	return func(y, x0, x1 int, out []uint8) bool {
		row := y * stride
		if row >= len(data) {
			return false
		}
		if plain {
			for x := x0; x < x1; x++ {
				o := out[4*(x-x0):]
				o[0], o[1], o[2], o[3] = 255, 255, 255, 255
				if i := row + 3*x; i+3 <= len(data) {
					copy(o[:3], data[i:i+3])
				}
			}
			return true
		}
		for x := x0; x < x1; x++ {
			same := !fresh
			for i := range raw {
				raw[i] = sampleBits(data, row, x*n+i, bpc)
				same = same && raw[i] == last[i]
			}
			var c col
			switch {
			case table != nil:
				c = table[raw[0]]
			case same:
				c = lastCol
			default:
				c = color(raw)
				copy(last, raw)
				lastCol, fresh = c, false
			}
			if len(key) >= 2*n { // these colours are not there
				gone := true
				for i, v := range raw {
					gone = gone && float32(v) >= key[2*i] && float32(v) <= key[2*i+1]
				}
				if gone {
					c.a = 0
				}
			}
			o := out[4*(x-x0):]
			o[0], o[1], o[2], o[3] = c.r, c.g, c.b, c.a
		}
		return true
	}
}

func toCol(c render.RGBA) col {
	f := func(v float32) uint8 { return uint8(clamp01f(v)*255 + 0.5) }
	return col{f(c.R), f(c.G), f(c.B), 255}
}

// stdRows reads a decoded JPEG, whose own size counts, not what the PDF says.
func stdRows(img image.Image, w, h int, inverted bool) rows {
	b := img.Bounds()
	line := image.NewRGBA(image.Rect(0, 0, b.Dx(), 1))
	have := -1
	ink, _ := img.(*image.CMYK)
	return func(y, x0, x1 int, out []uint8) bool {
		if sy := y * b.Dy() / h; sy != have {
			have = sy
			if ink != nil {
				// The decoder takes the inks for inverted, as some programs
				// write them; a PDF says so with Decode.
				for x := range b.Dx() {
					q := ink.Pix[sy*ink.Stride+4*x:]
					v := [4]float32{float32(q[0]) / 255, float32(q[1]) / 255, float32(q[2]) / 255, float32(q[3]) / 255}
					if !inverted {
						for i := range v {
							v[i] = 1 - v[i]
						}
					}
					c := toCol(cmyk(v[0], v[1], v[2], v[3]))
					o := line.Pix[4*x:]
					o[0], o[1], o[2], o[3] = c.r, c.g, c.b, 255
				}
			} else {
				draw.Draw(line, line.Rect, img, image.Pt(b.Min.X, b.Min.Y+sy), draw.Src)
				if inverted {
					for i := range line.Pix {
						if i%4 != 3 {
							line.Pix[i] = 255 - line.Pix[i]
						}
					}
				}
			}
		}
		if b.Dx() == w {
			copy(out, line.Pix[4*x0:4*x1])
			return true
		}
		for x := x0; x < x1; x++ {
			sx := x * b.Dx() / w
			copy(out[4*(x-x0):4*(x-x0)+4], line.Pix[4*sx:4*sx+4])
		}
		return true
	}
}
