package drawing

import (
	"errors"
	"math"
	"strings"
	"unicode/utf8"
	"unsafe"

	"github.com/sushvibez/gfx/ui"
)

// prim is a form as the shader reads it: a line a to b, an arc about a with its
// radius and start in b, or a part of a fill: see fill. Places are from the
// scene's origin.
type prim struct {
	ax, ay, bx, by float32
	sweep, along   float32 // along: how far into its dashes it begins
	style          float32 // an index of colours
	kind           float32 // 0 line, 1 dot, 2 arc; and 4 times the dash. 3 fill, 7 a faint one
}

const (
	primSize = int(unsafe.Sizeof(prim{}))
	// maxPrims is how many forms a drawing may have: 128 MB.
	maxPrims  = 4 << 20
	maxStyles = 1024
	maxDashes = 256
	chunkSize = 128
)

const (
	// The first styles are for what is over the drawing.
	styleSelect = iota
	styleHover
	styleText // the colour of texts
	styleFree
)

var errMany = errors.New("It has too many lines to be shown.")

// ref names a curve.
type ref struct{ shape, curve int32 }

// chunk is a run of curves of one layer, and of their forms.
type chunk struct {
	box      Box
	from, to int // in refs
	pf, pt   int // in prims
}

type layerScene struct {
	chunks []chunk
	box    Box
	size   Box // without notes
	count  int // of its shapes, fills and texts
}

// filled is the forms of a fill.
type filled struct {
	layer int
	chunk
}

// scene is a drawing made ready to be drawn and searched.
type scene struct {
	d      *Drawing
	layers []layerScene
	refs   []ref
	prims  []prim // until they are on the GPU
	sent   bool   // they are, or were
	origin Point
	box    Box // of all shapes
	size   Box // of those that are no notes
	styles []ui.RGBA
	dashes [][]float64
	fills  []filled
	dense  int // hatches of too many lines, which are filled instead
	undone int // fills that are too much work
}

func colorKey(c ui.RGBA) [3]uint8 {
	return [3]uint8{uint8(c.R*255 + 0.5), uint8(c.G*255 + 0.5), uint8(c.B*255 + 0.5)}
}

// newScene takes a drawing apart. It is called away from the UI.
func newScene(d *Drawing) (*scene, error) {
	s := &scene{d: d, layers: make([]layerScene, len(d.Layers)), box: NoBox, size: NoBox, styles: make([]ui.RGBA, styleFree)}
	for i := range s.layers {
		s.layers[i].box, s.layers[i].size = NoBox, NoBox
	}
	by := make([][]int32, len(d.Layers))
	for i := range d.Shapes {
		x := &d.Shapes[i]
		if x.Layer < 0 || x.Layer >= len(by) {
			return nil, errors.New("A line is on a layer that is not there.")
		}
		by[x.Layer] = append(by[x.Layer], int32(i))
		for j := range x.Curves {
			c := &x.Curves[j]
			if !c.finite() {
				return nil, errors.New("It has places that are too far away.")
			}
			b := c.box()
			s.box = s.box.Union(b)
			if !x.Note {
				s.size = s.size.Union(b)
				s.layers[x.Layer].size = s.layers[x.Layer].size.Union(b)
			}
		}
	}
	for i := range d.Fills {
		x := &d.Fills[i]
		if x.Layer < 0 || x.Layer >= len(by) {
			return nil, errors.New("A filled area is on a layer that is not there.")
		}
		for _, l := range x.Loops {
			for j := range l {
				if !l[j].finite() {
					return nil, errors.New("It has places that are too far away.")
				}
			}
		}
		b, l := x.box(), &s.layers[x.Layer]
		s.box, l.box = s.box.Union(b), l.box.Union(b)
		if !x.Note {
			s.size, l.size = s.size.Union(b), l.size.Union(b)
		}
		l.count++
	}
	for i := range d.Texts {
		x := &d.Texts[i]
		if x.Layer < 0 || x.Layer >= len(by) || !ok(x.At.X) || !ok(x.At.Y) || !ok(x.Height) || !ok(x.Angle) || !ok(x.Width) || !ok(x.Wrap) || !ok(x.Fit) {
			return nil, errors.New("A text has no place.")
		}
		s.layers[x.Layer].count++
	}
	for _, p := range d.Dashes[:min(len(d.Dashes), maxDashes)] {
		p = p[:min(len(p), 8)]
		total := 0.0
		for _, x := range p {
			total += math.Abs(x)
		}
		if !(total > 0) || !ok(total) {
			p = nil // solid
		}
		s.dashes = append(s.dashes, p)
	}
	if !s.box.Empty() {
		s.origin = s.box.center()
	}
	known := map[[3]uint8]int{}
	for l, list := range by {
		out := &s.layers[l]
		out.count += len(list)
		var c chunk
		open := func() { c = chunk{box: NoBox, from: len(s.refs), pf: len(s.prims)} }
		shut := func() {
			if c.to, c.pt = len(s.refs), len(s.prims); c.to > c.from {
				out.chunks = append(out.chunks, c)
				out.box = out.box.Union(c.box)
			}
			open()
		}
		open()
		for _, i := range list {
			x := &d.Shapes[i]
			style := styleText
			if x.Color.A > 0 {
				style = s.style(known, x.Color)
			}
			along := 0.0
			for j := range x.Curves {
				v := &x.Curves[j]
				s.refs = append(s.refs, ref{i, int32(j)})
				c.box = c.box.Union(v.box())
				s.add(v, style, x.Dash, &along)
				if len(s.prims) > maxPrims {
					return nil, errMany
				}
				if len(s.refs)-c.from >= chunkSize || len(s.prims)-c.pf >= 8*chunkSize {
					shut()
				}
			}
		}
		shut()
	}
	f := filler{prims: min(maxFillPrims, maxPrims-len(s.prims)), work: maxFillWork, cuts: maxCuts}
	fill := func(x *Fill) {
		style := styleText
		if x.Color.A > 0 {
			style = s.style(known, x.Color)
		}
		from := len(s.prims)
		dense, undone := s.fill(&f, x, style)
		if dense {
			s.dense++
		}
		if undone {
			s.undone++
		}
		if to := len(s.prims); to > from {
			s.fills = append(s.fills, filled{x.Layer, chunk{box: x.box(), pf: from, pt: to}})
		}
	}
	for i := range d.Fills {
		fill(&d.Fills[i])
	}
	for i := range d.Shapes {
		if x := &d.Shapes[i]; x.Filled {
			fill(&Fill{Layer: x.Layer, Color: x.Color, Loops: [][]Curve{x.Curves}})
		}
	}
	return s, nil
}

// style is the index of a colour. Where a drawing has too many it is the
// nearest of those that were first.
func (s *scene) style(known map[[3]uint8]int, c ui.RGBA) int {
	k := colorKey(c)
	if i, ok := known[k]; ok {
		return i
	}
	i := len(s.styles)
	if i == maxStyles {
		best := math.Inf(1)
		for j, o := range s.styles[styleFree:] {
			if n := math.Hypot(math.Hypot(float64(o.R-c.R), float64(o.G-c.G)), float64(o.B-c.B)); n < best {
				best, i = n, j+styleFree
			}
		}
		if len(known) > 1<<16 {
			return i
		}
	} else {
		s.styles = append(s.styles, c)
	}
	known[k] = i
	return i
}

// line adds a straight one. along is how far into its dashes it begins.
func (s *scene) line(a, b Point, style, dash int, along float64) {
	a, b = a.sub(s.origin), b.sub(s.origin)
	s.prims = append(s.prims, prim{ax: float32(a.X), ay: float32(a.Y), bx: float32(b.X), by: float32(b.Y),
		along: float32(along), style: float32(style), kind: 4 * float32(dash)})
}

// add makes the forms of a curve.
func (s *scene) add(c *Curve, style, dash int, along *float64) {
	if dash < 0 || dash >= len(s.dashes) || s.dashes[dash] == nil {
		dash = 0
	}
	line := func(a, b Point, kind float32) {
		s.line(a, b, style, dash, *along)
		s.prims[len(s.prims)-1].kind += kind
		*along += a.dist(b)
	}
	switch c.kind {
	case dotKind:
		line(c.a(), c.a(), 1)
	case arcKind:
		// One that is almost straight, about a centre far away, would lose
		// its place in a float32.
		if size := s.box.W() + s.box.H(); c.r() > 4*size && size > 0 {
			n := min(max(int(math.Ceil(c.n[4]*math.Sqrt(c.r()/(8e-6*size)))), 1), 2000)
			for i := range n {
				line(c.at(c.n[3]+c.n[4]*float64(i)/float64(n)), c.at(c.n[3]+c.n[4]*float64(i+1)/float64(n)), 0)
			}
			return
		}
		m := c.a().sub(s.origin)
		s.prims = append(s.prims, prim{ax: float32(m.X), ay: float32(m.Y), bx: float32(c.r()), by: float32(c.n[3]), sweep: float32(c.n[4]),
			along: float32(*along), style: float32(style), kind: 2 + 4*float32(dash)})
		*along += c.length()
	case chainKind:
		for i := 1; i < len(c.pts); i++ {
			line(c.pts[i-1], c.pts[i], 0)
		}
	default:
		line(c.a(), c.b(), 0)
	}
}

func (s *scene) curve(r ref) *Curve { return &s.d.Shapes[r.shape].Curves[r.curve] }

// hit is the curve closest to p, no farther away than reach, on a layer that
// shows.
func (s *scene) hit(p Point, reach float64, shows []bool) (best ref, found bool) {
	s.around(p, reach, shows, func(r ref, d float64) {
		if d < reach || !found && d <= reach {
			best, reach, found = r, d, true
		}
	})
	return best, found
}

// around gives the curves within reach of p.
func (s *scene) around(p Point, reach float64, shows []bool, f func(r ref, dist float64)) {
	for l := range s.layers {
		if !shows[l] || s.layers[l].box.away(p) > reach {
			continue
		}
		for _, c := range s.layers[l].chunks {
			if c.box.away(p) > reach {
				continue
			}
			for _, r := range s.refs[c.from:c.to] {
				if d := s.curve(r).nearest(p).dist(p); d <= reach {
					f(r, d)
				}
			}
		}
	}
}

// snap is the place a measurement takes near p, and what is there: an end, a
// middle, a centre, else a place on a line.
func (s *scene) snap(p Point, reach float64, shows []bool) (Point, string) {
	best, what, dist := p, "", reach
	try := func(q Point, name string) {
		if d := q.dist(p); d < dist {
			best, what, dist = q, name, d
		}
	}
	line, off := p, math.Inf(1)
	s.around(p, reach, shows, func(r ref, d float64) {
		c := s.curve(r)
		if d < off {
			line, off = c.nearest(p), d
		}
		if c.whole() {
			for i := range 4 {
				try(c.at(float64(i)*math.Pi/2), "Edge")
			}
			return
		}
		a, b := c.ends()
		try(a, "End")
		try(b, "End")
		if c.kind != dotKind {
			try(c.middle(), "Middle")
		}
	})
	// A centre is far from its circle.
	for l := range s.layers {
		if !shows[l] || s.layers[l].box.Empty() {
			continue
		}
		for _, c := range s.layers[l].chunks {
			for _, r := range s.refs[c.from:c.to] {
				if v := s.curve(r); v.round() {
					try(v.a(), "Centre")
				}
			}
		}
	}
	if what == "" && !math.IsInf(off, 1) {
		return line, "On the line"
	}
	return best, what
}

// shownBox is the area of what shows, shownSize the same without notes.
func (s *scene) shownBox(shows []bool) Box {
	b := NoBox
	for i := range s.layers {
		if shows[i] {
			b = b.Union(s.layers[i].box)
		}
	}
	return b
}

func (s *scene) shownSize(shows []bool) Box {
	b := NoBox
	for i := range s.layers {
		if shows[i] {
			b = b.Union(s.layers[i].size)
		}
	}
	return b
}

// box is about where the text is: how wide it is depends on the font.
func (t *Text) box() Box {
	long, lines := 0, 1
	for l := range strings.SplitSeq(t.S, "\n") {
		long = max(long, utf8.RuneCountInString(l))
	}
	lines += strings.Count(t.S, "\n")
	wide := float64(long) * t.Height * 0.85
	if t.Width > 0 {
		wide *= t.Width
	}
	if t.Wrap > 0 && wide > t.Wrap {
		lines += int(min(wide/t.Wrap, 100))
		wide = t.Wrap
	}
	if t.Fit > 0 {
		wide = t.Fit
	}
	high := t.Height * (1 + float64(lines-1)*5/3)
	x := -wide * float64(t.H) / 2
	top := t.Height
	switch t.V {
	case 1:
		top = high
	case 2:
		top = high / 2
	case 3:
		top = 0
	}
	sin, cos := math.Sincos(t.Angle)
	b := NoBox
	for _, p := range [4]Point{{x, top}, {x + wide, top}, {x, top - high}, {x + wide, top - high}} {
		b = b.With(t.At.add(Point{p.X*cos - p.Y*sin, p.X*sin + p.Y*cos}))
	}
	return b
}

// fitBox is what "Fit" brings into view: what shows, with its texts.
func (s *scene) fitBox(shows []bool) Box {
	b := s.shownBox(shows)
	for i := range s.d.Texts {
		if t := &s.d.Texts[i]; shows[t.Layer] {
			b = b.Union(t.box())
		}
	}
	if b.Empty() {
		b = s.box
	}
	if b.Empty() {
		b = Box{0, 0, 1, 1}
	}
	return b
}
