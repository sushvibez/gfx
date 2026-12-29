package pdf

import (
	"image"
	"math"
)

// shading is a gradient as a source, for the units that m maps to pixels.
func (p *Painter) shading(o Object, res Dict, m matrix) source {
	doc := p.doc
	o = doc.Resolve(o)
	d, _ := o.(Dict)
	if s, ok := o.(*Stream); ok {
		d = s.Dict
	}
	inv, ok := m.inverse()
	if d == nil || !ok {
		p.lack(LackGradient)
		return nil
	}
	cs := p.help.colorSpaceObj(d["ColorSpace"], res, 0)
	fn := p.help.function(d["Function"])
	at := func(in ...float32) (col, bool) {
		out := fn.eval(in)
		if len(out) == 0 {
			return col{}, false
		}
		args := make([]Object, len(out))
		for i, v := range out {
			args[i] = float64(v)
		}
		c, ok := cs.color(args)
		return toCol(c), ok
	}
	kind := intOr(doc, d["ShadingType"], 0)
	coords := p.help.floats(d["Coords"])
	dom := p.help.floats(d["Domain"])
	switch {
	case kind == 1 && fn != nil:
		if len(dom) != 4 {
			dom = []float32{0, 1, 0, 1}
		}
		own, ok := p.matrixOf(d["Matrix"], unit).inverse()
		if !ok {
			break
		}
		return areaSource{own.mul(inv), dom, func(x, y float32) col {
			p.area += 100
			if p.stopped() {
				return col{}
			}
			c, _ := at(x, y)
			return c
		}}
	case (kind == 2 && len(coords) == 4 || kind == 3 && len(coords) == 6) && fn != nil:
		g := &gradient{inv: inv, round: kind == 3}
		if len(dom) != 2 {
			dom = []float32{0, 1}
		}
		for i := range g.colors {
			c, ok := at(dom[0] + float32(i)/float32(len(g.colors)-1)*(dom[1]-dom[0]))
			if !ok {
				p.lack(LackGradient)
				return nil
			}
			g.colors[i] = c
		}
		for i, v := range coords {
			g.c[i] = float64(v)
		}
		if a, ok := doc.Resolve(d["Extend"]).(Array); ok && len(a) == 2 {
			g.before, _ = doc.Resolve(a[0]).(bool)
			g.after, _ = doc.Resolve(a[1]).(bool)
		}
		return g
	}
	p.lack(LackGradient)
	if fn != nil && kind != 1 { // a mesh: the middle of its colours
		t := float32(0.5)
		if len(dom) == 2 {
			t = (dom[0] + dom[1]) / 2
		}
		if c, ok := at(t); ok {
			return c
		}
	}
	return nil
}

type areaSource struct {
	inv matrix
	dom []float32
	f   func(x, y float32) col
}

func (a areaSource) at(x, y int) col {
	q := a.inv.at(float64(x)+0.5, float64(y)+0.5)
	u, v := float32(q.x), float32(q.y)
	if u < a.dom[0] || u > a.dom[1] || v < a.dom[2] || v > a.dom[3] {
		return col{}
	}
	return a.f(u, v)
}

// gradient runs along a line or between two circles.
type gradient struct {
	inv           matrix
	round         bool
	c             [6]float64
	before, after bool // whether it goes on past its ends
	colors        [512]col
}

func (g *gradient) at(x, y int) col {
	q := g.inv.at(float64(x)+0.5, float64(y)+0.5)
	var t float64
	if !g.round {
		dx, dy := g.c[2]-g.c[0], g.c[3]-g.c[1]
		l := dx*dx + dy*dy
		if l == 0 {
			return col{}
		}
		t = ((q.x-g.c[0])*dx + (q.y-g.c[1])*dy) / l
	} else {
		var ok bool
		if t, ok = g.circle(q); !ok {
			return col{}
		}
	}
	if t < 0 && !g.before || t > 1 && !g.after || t != t {
		return col{}
	}
	return g.colors[int(max(0, min(t, 1))*float64(len(g.colors)-1)+0.5)]
}

// circle is the largest t whose circle goes through q.
func (g *gradient) circle(q point) (float64, bool) {
	x0, y0, r0 := g.c[0], g.c[1], g.c[2]
	dx, dy, dr := g.c[3]-x0, g.c[4]-y0, g.c[5]-r0
	px, py := q.x-x0, q.y-y0
	a := dx*dx + dy*dy - dr*dr
	b := px*dx + py*dy + r0*dr
	c := px*px + py*py - r0*r0
	good := func(t float64) bool {
		return r0+t*dr >= 0 && (t >= 0 || g.before) && (t <= 1 || g.after)
	}
	if math.Abs(a) < 1e-9 {
		if b == 0 {
			return 0, false
		}
		t := c / (2 * b)
		return t, good(t)
	}
	disc := b*b - a*c
	if disc < 0 {
		return 0, false
	}
	s := math.Sqrt(disc)
	t1, t2 := (b+s)/a, (b-s)/a
	if t1 < t2 {
		t1, t2 = t2, t1
	}
	if good(t1) {
		return t1, true
	}
	return t2, good(t2)
}

type cellKey struct {
	s     *Stream
	m     matrix
	under col
}

// pattern is what a pattern paints, nil if it cannot be drawn. base is the
// matrix of the content that uses it, before anything changed it.
func (p *Painter) pattern(o Object, res Dict, base matrix, under col, depth int) source {
	doc := p.doc
	o = doc.Resolve(o)
	if d, ok := o.(Dict); ok {
		return p.shading(d["Shading"], res, base.mul(p.matrixOf(d["Matrix"], unit)))
	}
	s, ok := o.(*Stream)
	if !ok {
		return nil
	}
	m := base.mul(p.matrixOf(s.Dict["Matrix"], unit))
	if intOr(doc, s.Dict["PaintType"], 1) != 2 {
		under = col{a: 255}
	}
	k := cellKey{s, m, under}
	if c, ok := p.cells[k]; ok {
		return c
	}
	box, ok := p.rect(s.Dict["BBox"])
	dx, dy := math.Abs(p.number(s.Dict["XStep"])), math.Abs(p.number(s.Dict["YStep"]))
	inv, ok2 := m.inverse()
	if !ok || !ok2 || box[2] <= box[0] || box[3] <= box[1] || p.groups > 4 || depth > 8 {
		return nil
	}
	if dx == 0 {
		dx = box[2] - box[0]
	}
	if dy == 0 {
		dy = box[3] - box[1]
	}
	sx, sy := math.Hypot(m.a, m.b), math.Hypot(m.c, m.d)
	const most = 2048
	w, h := max(1, min(math.Round(dx*sx), most)), max(1, min(math.Round(dy*sy), most))
	t := &tiles{inv: inv, x: box[0], y: box[1], dx: dx, dy: dy, w: int(w), h: int(h)}
	data, err := s.Decode()
	if err != nil {
		return nil
	}
	if r, ok := doc.Resolve(s.Dict["Resources"]).(Dict); ok {
		res = r
	}
	lay, region := p.lay, p.region
	t.cell = newLayer(image.Rect(0, 0, t.w, t.h))
	p.lay, p.region = t.cell, t.cell.r
	p.area += t.w * t.h
	p.groups++
	kx, ky := w/dx, h/dy
	// What reaches past a cell lies on its neighbours.
	nx, ny := min(int(math.Ceil((box[2]-box[0])/dx-1e-6)), 4), min(int(math.Ceil((box[3]-box[1])/dy-1e-6)), 4)
	for j := range max(ny, 1) {
		for i := range max(nx, 1) {
			in := look{
				ctm: matrix{a: kx, d: ky, e: -(box[0] + float64(i)*dx) * kx, f: -(box[1] + float64(j)*dy) * ky},
				fa:  1, la: 1, hscale: 1, pen: pen{width: 1, limit: 10}, clip: clip{box: t.cell.r},
				fill: ink{col: under}, line: ink{col: under},
			}
			c := in.ctm
			in.clip = p.narrow(in.clip, shape{{pts: []point{c.at(box[0], box[1]), c.at(box[2], box[1]), c.at(box[2], box[3]), c.at(box[0], box[3])}, closed: true}}, false)
			p.run(data, res, in, depth+1, intOr(doc, s.Dict["PaintType"], 1) == 2)
		}
	}
	p.groups--
	p.lay, p.region = lay, region
	p.cells[k] = t
	return t
}

func (p *Painter) number(o Object) float64 {
	v, _ := numOf(p.doc.Resolve(o))
	return v
}

// tiles repeats a cell without end.
type tiles struct {
	inv          matrix
	x, y, dx, dy float64
	w, h         int
	cell         *layer
}

func (t *tiles) at(x, y int) col {
	q := t.inv.at(float64(x)+0.5, float64(y)+0.5)
	u, v := (q.x-t.x)/t.dx, (q.y-t.y)/t.dy
	u, v = u-math.Floor(u), v-math.Floor(v)
	i, j := min(int(u*float64(t.w)), t.w-1), min(int(v*float64(t.h)), t.h-1)
	return straight(t.cell.pix[4*(j*t.w+i):])
}
