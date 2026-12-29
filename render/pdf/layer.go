package pdf

import "image"

// col is a colour as a file gives it, not multiplied by its alpha.
type col struct{ r, g, b, a uint8 }

// source is what a shape is filled with: a colour a pixel.
type source interface{ at(x, y int) col }

// layer is a sheet of pixels, premultiplied: the page, or a group that is put
// on it as a whole.
type layer struct {
	r   image.Rectangle
	pix []uint8
}

func newLayer(r image.Rectangle) *layer {
	return &layer{r: r, pix: make([]uint8, 4*r.Dx()*r.Dy())}
}

func (l *layer) row(x0, y, x1 int) []uint8 {
	o := (y - l.r.Min.Y) * l.r.Dx()
	return l.pix[4*(o+x0-l.r.Min.X) : 4*(o+x1-l.r.Min.X)]
}

// clip is where drawing shows: inside box and, if there are any, under the
// masks.
type clip struct {
	box  image.Rectangle
	path *mask // covers box
	soft *mask // of the graphics state; nothing shows outside it
}

// put lays src over l where m covers. alpha is on top of the source's own.
func (l *layer) put(m *mask, c clip, src source, alpha uint8, blend Name) {
	r := m.r.Intersect(c.box).Intersect(l.r)
	if c.soft != nil {
		r = r.Intersect(c.soft.r)
	}
	if r.Empty() || alpha == 0 {
		return
	}
	one, flat := src.(col)
	plain := flat && one.a == 255 && alpha == 255 && blend == "" && c.path == nil && c.soft == nil
	for y := r.Min.Y; y < r.Max.Y; y++ {
		dst := l.row(r.Min.X, y, r.Max.X)
		cov := m.row(y)[r.Min.X-m.r.Min.X:]
		if plain { // most of what there is
			for i := range r.Dx() {
				switch d := dst[4*i : 4*i+4 : 4*i+4]; cov[i] {
				case 0:
				case 255:
					d[0], d[1], d[2], d[3] = one.r, one.g, one.b, 255
				default:
					over(d, one, cov[i], blend)
				}
			}
			continue
		}
		var path, soft []uint8
		if c.path != nil {
			path = c.path.row(y)[r.Min.X-c.path.r.Min.X:]
		}
		if c.soft != nil {
			soft = c.soft.row(y)[r.Min.X-c.soft.r.Min.X:]
		}
		for i := range r.Dx() {
			a := cov[i]
			if a == 0 {
				continue
			}
			if path != nil {
				a = mul8(a, path[i])
			}
			if soft != nil {
				a = mul8(a, soft[i])
			}
			if a = mul8(a, alpha); a == 0 {
				continue
			}
			p := one
			if !flat {
				p = src.at(r.Min.X+i, y)
			}
			over(dst[4*i:4*i+4:4*i+4], p, mul8(a, p.a), blend)
		}
	}
}

// over puts the colour of p on one pixel with the alpha a.
func over(d []uint8, p col, a uint8, blend Name) {
	if a == 0 {
		return
	}
	if blend != "" {
		p = blended(d, p, blend)
	}
	if a == 255 {
		d[0], d[1], d[2], d[3] = p.r, p.g, p.b, 255
		return
	}
	n := 255 - a
	d[0] = mul8(p.r, a) + mul8(d[0], n)
	d[1] = mul8(p.g, a) + mul8(d[1], n)
	d[2] = mul8(p.b, a) + mul8(d[2], n)
	d[3] = a + mul8(d[3], n)
}

// group lays a finished layer over l.
func (l *layer) group(g *layer, c clip, alpha uint8, blend Name) {
	all := &mask{r: g.r.Intersect(c.box)}
	if all.r.Empty() {
		return
	}
	all.a = make([]uint8, all.r.Dx()*all.r.Dy())
	for i := range all.a {
		all.a[i] = 255
	}
	l.put(all, c, layerSource{g}, alpha, blend)
}

type layerSource struct{ l *layer }

func (s layerSource) at(x, y int) col {
	p := s.l.row(x, y, x+1)
	return straight(p)
}

func straight(p []uint8) col {
	switch a := uint32(p[3]); a {
	case 0:
		return col{}
	case 255:
		return col{p[0], p[1], p[2], 255}
	default:
		f := func(v uint8) uint8 { return uint8(min((uint32(v)*255+a/2)/a, 255)) }
		return col{f(p[0]), f(p[1]), f(p[2]), p[3]}
	}
}

func (c col) at(int, int) col { return c }

// blended is the colour to lay over the pixel d for one of PDF's blend modes.
func blended(d []uint8, p col, mode Name) col {
	b := straight(d)
	if b.a == 0 {
		return p
	}
	bk := [3]float32{float32(b.r) / 255, float32(b.g) / 255, float32(b.b) / 255}
	s := [3]float32{float32(p.r) / 255, float32(p.g) / 255, float32(p.b) / 255}
	var out [3]float32
	switch mode {
	case "Hue":
		out = withLum(withSat(s, sat(bk)), lum(bk))
	case "Saturation":
		out = withLum(withSat(bk, sat(s)), lum(bk))
	case "Color":
		out = withLum(s, lum(bk))
	case "Luminosity":
		out = withLum(bk, lum(s))
	default:
		for i := range out {
			out[i] = separable(bk[i], s[i], mode)
		}
	}
	// Where there is nothing below, the colour stays what it is.
	ab := float32(b.a) / 255
	f := func(i int) uint8 { return uint8(clamp01f((1-ab)*s[i]+ab*out[i])*255 + 0.5) }
	return col{f(0), f(1), f(2), p.a}
}

func separable(b, s float32, mode Name) float32 {
	switch mode {
	case "Multiply":
		return b * s
	case "Screen":
		return b + s - b*s
	case "Overlay":
		return separable(s, b, "HardLight")
	case "Darken":
		return min(b, s)
	case "Lighten":
		return max(b, s)
	case "ColorDodge":
		if b == 0 {
			return 0
		}
		if b >= 1-s {
			return 1
		}
		return b / (1 - s)
	case "ColorBurn":
		if b >= 1 {
			return 1
		}
		if 1-b >= s {
			return 0
		}
		return 1 - (1-b)/s
	case "HardLight":
		if s <= 0.5 {
			return b * 2 * s
		}
		return b + (2*s - 1) - b*(2*s-1)
	case "SoftLight":
		if s <= 0.5 {
			return b - (1-2*s)*b*(1-b)
		}
		d := powf(b, 0.5)
		if b <= 0.25 {
			d = ((16*b-12)*b + 4) * b
		}
		return b + (2*s-1)*(d-b)
	case "Difference":
		return max(b, s) - min(b, s)
	case "Exclusion":
		return b + s - 2*b*s
	}
	return s
}

// blendName is a mode this package draws, "" for the normal one.
func blendName(d *Document, o Object) Name {
	switch v := d.Resolve(o).(type) {
	case Name:
		switch v {
		case "Multiply", "Screen", "Overlay", "Darken", "Lighten", "ColorDodge", "ColorBurn", "HardLight",
			"SoftLight", "Difference", "Exclusion", "Hue", "Saturation", "Color", "Luminosity":
			return v
		}
	case Array:
		for _, e := range v[:min(len(v), 16)] {
			if n, ok := d.Resolve(e).(Name); ok {
				if b := blendName(d, n); b != "" || n == "Normal" {
					return b
				}
			}
		}
	}
	return ""
}

func lum(c [3]float32) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func sat(c [3]float32) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func withLum(c [3]float32, l float32) [3]float32 {
	d := l - lum(c)
	for i := range c {
		c[i] += d
	}
	l = lum(c)
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	for i := range c {
		if lo < 0 {
			c[i] = l + (c[i]-l)*l/(l-lo)
		}
		if hi > 1 {
			c[i] = l + (c[i]-l)*(1-l)/(hi-l)
		}
	}
	return c
}

func withSat(c [3]float32, s float32) [3]float32 {
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	if hi == lo {
		return [3]float32{}
	}
	for i := range c {
		c[i] = (c[i] - lo) * s / (hi - lo)
	}
	return c
}
