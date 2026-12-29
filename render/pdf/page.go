package pdf

// Painter draws pages into memory: the whole of PDF's imaging model but for
// what Lack names. Unlike Renderer it runs on any goroutine and without a
// GPU, can be cancelled, and uses the glyphs of the fonts in the file.

import (
	"context"
	"image"
	"math"
	"reflect"
	"slices"
	"unicode"

	"github.com/sushvibez/gfx/render"
)

// Lack is something in which a drawn page differs from what the file asks
// for. Its text can be shown to a person.
type Lack string

// What Paint may say.
const (
	LackScan     Lack = "This page is a scan that can't be shown here."
	LackText     Lack = "Some characters cannot be shown. A box stands in their place."
	LackFont     Lack = "A font is not in the file. Another one stands in for it, so letters can look different."
	LackPicture  Lack = "A picture is damaged or too large and is missing or not complete."
	LackCodec    Lack = "A picture is of a kind that cannot be read here. It is grey or missing."
	LackGradient Lack = "A colour gradient is shown as one colour or is missing."
	LackForm     Lack = "A part of the page is damaged and is missing."
	LackDamaged  Lack = "The file is damaged. Text and lines can be wrong or missing."
	LackTable    Lack = "The file's own list of its parts is wrong. They were found without it, and one could be missing or out of date."
	LackRest     Lack = "The page asks for too much, and the rest of it is missing."
)

// Options are what a Painter needs from outside.
type Options struct {
	// Font returns a font file for one that is not in the document, nil if
	// there is none.
	Font func(Want) []byte
}

// Painter draws the pages of a document. It keeps the fonts between them; one
// goroutine at a time may use it and its document.
type Painter struct {
	doc  *Document
	opt  Options
	help *Renderer // what it knows of fonts, colours and functions

	fonts   map[any]*textFont
	stand   map[Want]*fontFile
	bitmaps map[bitmapKey]*bitmap
	held    int // bytes in them
	masks   map[maskKey]*mask
	cells   map[cellKey]source
	fill    filler
	lay     *layer
	region  image.Rectangle
	sheet   image.Rectangle // the whole page
	lacks   []Lack
	area    int // pixels touched
	groups  int
	off     map[int]bool // layers that are switched off, by object number
	hidden  int          // how many of those the drawing is in

	read  *reader // set while the text is read and nothing is drawn
	boxes int     // characters that could not be shown
	blind float64 // the share of the page under pictures that can't be read
}

const maxArea = 3 << 29

// NewPainter returns a Painter for d.
func NewPainter(d *Document, o Options) *Painter {
	p := &Painter{doc: d, opt: o, help: NewRenderer(d, nil), fonts: map[any]*textFont{}, stand: map[Want]*fontFile{}}
	p.off = p.layersOff()
	return p
}

// Paint draws the part of a page that is given in pixels, at a scale in
// pixels a point, on white. It is an error if the page does not exist, part
// is too large or ctx is done.
func (p *Painter) Paint(ctx context.Context, page int, scale float64, part image.Rectangle) (img *image.RGBA, lacks []Lack, err error) {
	defer caught(&err)
	pg := p.doc.Page(page)
	switch {
	case pg == nil:
		return nil, nil, ErrDamaged
	case part.Empty() || !(scale > 0 && scale < 1000) || part.Dx() > maxSide || part.Dy() > maxSide || part.Dx()*part.Dy() > 32<<20:
		return nil, nil, ErrLarge
	}
	p.draw(ctx, pg, scale, part)
	if p.doc.stopped() {
		return nil, nil, ctx.Err()
	}
	if p.stopped() {
		p.lack(LackRest)
	}
	if p.doc.damaged {
		p.lack(LackDamaged)
	} else if p.doc.rebuilt {
		p.lack(LackTable)
	}
	lacks = slices.Clone(p.lacks)
	if i := slices.Index(lacks, LackCodec); i >= 0 && p.blind > 0.5 {
		lacks[i] = lacks[0]
		lacks[0] = LackScan // it says the same, and more
	}
	out := &image.RGBA{Pix: p.lay.pix, Stride: 4 * part.Dx(), Rect: part}
	p.lay = nil
	return out, lacks, nil
}

// draw goes through a page. With p.read set it draws nothing.
func (p *Painter) draw(ctx context.Context, pg *Page, scale float64, part image.Rectangle) {
	if len(p.fonts) > 500 {
		clear(p.fonts)
	}
	p.doc.begin(ctx)
	p.bitmaps, p.masks, p.cells, p.held = map[bitmapKey]*bitmap{}, map[maskKey]*mask{}, map[cellKey]source{}, 0
	p.lacks, p.area, p.fill.work, p.groups, p.hidden, p.boxes, p.blind = nil, 0, 0, 0, 0, 0, 0
	p.fill.stop = p.stopped
	p.region = part
	p.lay = nil
	if p.read == nil {
		p.lay = newLayer(part)
		for i := range p.lay.pix {
			p.lay.pix[i] = 255
		}
	}
	base := pg.base(scale)
	w, h := pg.Size()
	p.sheet = image.Rect(0, 0, int(math.Ceil(float64(w)*scale)), int(math.Ceil(float64(h)*scale)))
	st := look{
		ctm: base, fa: 1, la: 1, hscale: 1,
		clip: clip{box: part.Intersect(p.sheet)},
		pen:  pen{width: 1, limit: 10},
		fill: ink{col: col{a: 255}}, line: ink{col: col{a: 255}},
	}
	p.run(pg.Content(), pg.Resources, st, 0, false)
	p.notes(pg, st)
	p.bitmaps, p.masks, p.cells = nil, nil, nil
}

// stopped reports that the drawing ends, cancelled or at its limits.
func (p *Painter) stopped() bool {
	return p.doc.stopped() || p.doc.large || p.area+p.fill.work > maxArea
}

func (p *Painter) lack(l Lack) {
	if !slices.Contains(p.lacks, l) {
		p.lacks = append(p.lacks, l)
	}
}

// base maps the page's own units to pixels.
func (pg *Page) base(scale float64) matrix {
	w, h := float64(pg.Width), float64(pg.Height)
	m := matrix{a: 1, d: 1, e: -float64(pg.originX), f: -float64(pg.originY)}
	switch pg.Rotate {
	case 90:
		m = matrix{b: 1, c: 1}.mul(m)
	case 180:
		m = matrix{a: -1, d: 1, e: w}.mul(m)
	case 270:
		m = matrix{b: -1, c: -1, e: h, f: w}.mul(m)
	default:
		m = matrix{a: 1, d: -1, f: h}.mul(m)
	}
	return matrix{a: scale, d: scale}.mul(m)
}

// ink is what is drawn with: a colour or, if there is one, a pattern.
type ink struct {
	cs  *colorSpace
	col col
	pat source
}

func (i ink) source() source {
	if i.pat != nil {
		return i.pat
	}
	return i.col
}

// look is the graphics state.
type look struct {
	ctm        matrix
	fill, line ink
	fa, la     float64 // their alphas
	blend      Name
	clip       clip
	pen        pen

	font                                        *textFont
	size, charSp, wordSp, hscale, leading, rise float64
	mode                                        int
}

// put paints src where m covers.
func (p *Painter) put(m *mask, st *look, src source, alpha float64) {
	if m == nil || p.hidden > 0 || p.read != nil {
		return
	}
	p.area += m.r.Dx() * m.r.Dy()
	p.lay.put(m, st.clip, src, uint8(max(0, min(alpha, 1))*255+0.5), st.blend)
}

func (p *Painter) paintFill(s shape, st *look, evenOdd bool) {
	if p.hidden == 0 && p.read == nil {
		p.put(p.fill.fill(s, evenOdd, st.clip.box), st, st.fill.source(), st.fa)
	}
}

func (p *Painter) paintLine(s shape, st *look) {
	if p.hidden > 0 || p.read != nil {
		return
	}
	n := st.pen
	n.m = st.ctm
	out := n.outline(s, 2_000_000)
	p.area += 64 * len(out)
	p.put(p.fill.fill(out, false, st.clip.box), st, st.line.source(), st.la)
}

// paintBoth fills and strokes. The stroke lies on what was there before the
// fill and not on the fill, which shows if it is not opaque.
func (p *Painter) paintBoth(s shape, st *look, evenOdd bool) {
	if p.hidden > 0 || p.read != nil {
		return
	}
	if st.la >= 1 && st.blend == "" && st.line.pat == nil {
		p.paintFill(s, st, evenOdd)
		p.paintLine(s, st)
		return
	}
	n := st.pen
	n.m = st.ctm
	out := n.outline(s, 2_000_000)
	p.area += 64 * len(out)
	m := p.fill.fill(out, false, st.clip.box)
	if m == nil {
		p.paintFill(s, st, evenOdd)
		return
	}
	before := newLayer(m.r)
	for y := m.r.Min.Y; y < m.r.Max.Y; y++ {
		copy(before.row(m.r.Min.X, y, m.r.Max.X), p.lay.row(m.r.Min.X, y, m.r.Max.X))
	}
	p.area += 3 * m.r.Dx() * m.r.Dy()
	before.put(fullMask(m.r), clip{box: m.r}, st.line.source(), uint8(max(0, min(st.la, 1))*255+0.5), st.blend)
	p.paintFill(s, st, evenOdd)
	if st.clip.path != nil {
		m = both(m, st.clip.path, m.r)
	}
	if st.clip.soft != nil {
		m = both(m, st.clip.soft, m.r)
	}
	for y := m.r.Min.Y; y < m.r.Max.Y; y++ {
		from, to := before.row(m.r.Min.X, y, m.r.Max.X), p.lay.row(m.r.Min.X, y, m.r.Max.X)
		for i, a := range m.row(y) {
			for k := 4 * i; a > 0 && k < 4*i+4; k++ {
				to[k] = uint8((int(to[k])*(255-int(a)) + int(from[k])*int(a) + 127) / 255)
			}
		}
	}
}

// narrow adds a shape to the clip.
func (p *Painter) narrow(c clip, s shape, evenOdd bool) clip {
	if r, ok := s.upright(); ok {
		c.box = c.box.Intersect(r)
		return c
	}
	m := p.fill.fill(s, evenOdd, c.box)
	if m == nil {
		c.box, c.path = image.Rectangle{}, nil
		return c
	}
	p.area += m.r.Dx() * m.r.Dy()
	if c.path != nil {
		m = both(m, c.path, m.r)
	}
	c.box, c.path = m.r, m
	return c
}

// text is where the next character goes.
type text struct {
	m, line matrix
	clip    shape // what the text adds to the clip at its end
}

// run draws one content stream. plain is set for glyphs that take the colour
// of the text.
func (p *Painter) run(content []byte, res Dict, st look, depth int, plain bool) {
	if depth > 12 || len(content) == 0 {
		return
	}
	base := st.ctm
	sc := newScanner(content, p.doc)
	var stack []look
	var marks []bool // whether each opened mark hides what is in it
	hidden := p.hidden
	defer func() { p.hidden = hidden }()
	var path shape
	var cur, start point // in the units of the content
	pending := 0         // a clip to come: 1 non-zero, 2 even-odd
	t := text{m: unit, line: unit}
	unsure := 0 // in how many parts whose operators may be unknown

	move := func(x, y float64) {
		path = append(path, line{pts: []point{st.ctm.at(x, y)}})
		cur, start = point{x, y}, point{x, y}
	}
	last := func() *line {
		if len(path) == 0 || path[len(path)-1].closed {
			move(cur.x, cur.y)
		}
		return &path[len(path)-1]
	}
	bend := func(a, b, c point) {
		l := last()
		l.pts = curve(l.pts, st.ctm.at(a.x, a.y), st.ctm.at(b.x, b.y), st.ctm.at(c.x, c.y))
		cur = c
	}
	shut := func() {
		if len(path) > 0 {
			path[len(path)-1].closed = true
			cur = start
		}
	}
	done := func() {
		if pending != 0 {
			st.clip = p.narrow(st.clip, path, pending == 2)
			pending = 0
		}
		path = nil
	}
	show := func(s String) { p.show(s, &st, &t, res, depth) }

	for {
		if p.stopped() {
			return
		}
		o, ok := sc.next()
		if !ok {
			return
		}
		var v [6]float64
		num := func(n int) { // the last n operands
			if len(o.args) < n {
				p.doc.harm()
			}
			for i := range n {
				if j := len(o.args) - n + i; j >= 0 {
					v[i], _ = numOf(o.args[j])
				}
			}
		}
		switch o.name {
		case "q":
			if len(stack) < 10_000 {
				stack = append(stack, st)
			}
		case "Q":
			if n := len(stack); n > 0 {
				st, stack = stack[n-1], stack[:n-1]
			}
		case "cm":
			num(6)
			st.ctm = st.ctm.mul(matrix{v[0], v[1], v[2], v[3], v[4], v[5]})
		case "w":
			num(1)
			st.pen.width = math.Abs(v[0])
		case "J":
			num(1)
			st.pen.cap = int(v[0])
		case "j":
			num(1)
			st.pen.join = int(v[0])
		case "M":
			num(1)
			st.pen.limit = v[0]
		case "d":
			if len(o.args) >= 2 {
				p.dash(&st, o.args[len(o.args)-2], o.args[len(o.args)-1])
			}
		case "gs":
			p.extra(&st, res, nameArg(o, 0), depth)

		case "g", "G", "rg", "RG", "k", "K", "cs", "CS", "sc", "scn", "SC", "SCN":
			if !plain {
				p.colour(&st, o, res, base, depth)
			}

		case "m":
			num(2)
			move(v[0], v[1])
		case "l":
			num(2)
			l := last()
			l.pts = append(l.pts, st.ctm.at(v[0], v[1]))
			cur = point{v[0], v[1]}
		case "c":
			num(6)
			bend(point{v[0], v[1]}, point{v[2], v[3]}, point{v[4], v[5]})
		case "v":
			num(4)
			bend(cur, point{v[0], v[1]}, point{v[2], v[3]})
		case "y":
			num(4)
			bend(point{v[0], v[1]}, point{v[2], v[3]}, point{v[2], v[3]})
		case "h":
			shut()
		case "re":
			num(4)
			x, y, w, h := v[0], v[1], v[2], v[3]
			move(x, y)
			l := last()
			l.pts = append(l.pts, st.ctm.at(x+w, y), st.ctm.at(x+w, y+h), st.ctm.at(x, y+h))
			shut()
		case "n":
			done()
		case "f", "F", "f*":
			p.paintFill(path, &st, o.name == "f*")
			done()
		case "S", "s":
			if o.name == "s" {
				shut()
			}
			p.paintLine(path, &st)
			done()
		case "B", "B*", "b", "b*":
			if o.name[0] == 'b' {
				shut()
			}
			p.paintBoth(path, &st, len(o.name) == 2)
			done()
		case "W":
			pending = 1
		case "W*":
			pending = 2

		case "Do":
			p.object(res, nameArg(o, 0), &st, depth)
		case "INLINE_IMAGE":
			if p.hidden == 0 {
				p.drawPicture(inline(o.inline), res, &st)
			}
		case "sh":
			if p.hidden > 0 || p.read != nil || st.clip.box.Empty() {
				break
			}
			if src := p.shading(dictGet(p.doc, res, "Shading", nameArg(o, 0)), res, st.ctm); src != nil {
				p.put(fullMask(st.clip.box), &st, src, st.fa)
			}

		case "BMC":
			marks = append(marks, false)
		case "BDC":
			hide := nameArg(o, 0) == "OC" && len(o.args) > 1 && p.isOff(o.args[1], res)
			marks = append(marks, hide)
			if hide {
				p.hidden++
			}
		case "EMC":
			if n := len(marks); n > 0 {
				if marks[n-1] {
					p.hidden--
				}
				marks = marks[:n-1]
			}

		case "BT":
			t = text{m: unit, line: unit}
		case "ET":
			if t.clip != nil {
				st.clip = p.narrow(st.clip, t.clip, false)
				t.clip = nil
			}
		case "Tf":
			num(1)
			st.font, st.size = p.font(res, nameArg(o, 0)), v[0]
		case "Td", "TD":
			num(2)
			if o.name == "TD" {
				st.leading = -v[1]
			}
			t.next(v[0], v[1])
		case "Tm":
			num(6)
			t.line = matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
			t.m = t.line
		case "T*":
			t.next(0, -st.leading)
		case "TL":
			num(1)
			st.leading = v[0]
		case "Tc":
			num(1)
			st.charSp = v[0]
		case "Tw":
			num(1)
			st.wordSp = v[0]
		case "Tz":
			num(1)
			st.hscale = v[0] / 100
		case "Ts":
			num(1)
			st.rise = v[0]
		case "Tr":
			num(1)
			st.mode = int(v[0])
		case "Tj", "'", "\"":
			if o.name == "\"" {
				num(3)
				st.wordSp, st.charSp = v[0], v[1]
			}
			if o.name != "Tj" {
				t.next(0, -st.leading)
			}
			if s, ok := lastString(o.args); ok {
				show(s)
			}
		case "TJ":
			if len(o.args) == 0 {
				break
			}
			arr, _ := o.args[len(o.args)-1].(Array)
			for _, el := range arr {
				if s, ok := el.(String); ok {
					show(s)
				} else if n, ok := numOf(el); ok {
					d := -n / 1000 * st.size
					if st.font != nil && st.font.vertical {
						t.advance(0, d)
					} else {
						t.advance(d*st.hscale, 0)
					}
				}
			}

		case "BX":
			unsure++
		case "EX":
			unsure--
		case "d0", "d1", "ri", "i", "MP", "DP": // nothing to draw
		default: // no operator of any PDF
			if unsure <= 0 {
				p.doc.harm()
			}
		}
	}
}

func (t *text) next(x, y float64) {
	t.line = t.line.mul(matrix{a: 1, d: 1, e: x, f: y})
	t.m = t.line
}

func (t *text) advance(x, y float64) { t.m = t.m.mul(matrix{a: 1, d: 1, e: x, f: y}) }

func (p *Painter) dash(st *look, pattern, phase Object) {
	st.pen.dash = nil
	for _, v := range p.help.floats(pattern) {
		st.pen.dash = append(st.pen.dash, float64(v))
		if len(st.pen.dash) >= 64 {
			break
		}
	}
	st.pen.phase, _ = numOf(p.doc.Resolve(phase))
}

func (p *Painter) matrixOf(o Object, def matrix) matrix {
	a, ok := p.doc.Resolve(o).(Array)
	if !ok || len(a) != 6 {
		return def
	}
	var v [6]float64
	for i := range v {
		v[i], _ = numOf(p.doc.Resolve(a[i]))
	}
	return matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
}

func (p *Painter) rect(o Object) (r [4]float64, ok bool) {
	a, _ := p.doc.Resolve(o).(Array)
	if len(a) != 4 {
		return r, false
	}
	for i := range r {
		r[i], _ = numOf(p.doc.Resolve(a[i]))
	}
	return [4]float64{min(r[0], r[2]), min(r[1], r[3]), max(r[0], r[2]), max(r[1], r[3])}, true
}

// inline is an image from the content itself, with its short names spelled out.
func inline(s *Stream) *Stream {
	if n, ok := s.Dict["ColorSpace"].(Name); ok {
		s.Dict["ColorSpace"] = longName(n)
	}
	if a, ok := s.Dict["ColorSpace"].(Array); ok {
		for i := range a[:min(len(a), 2)] {
			if n, ok := a[i].(Name); ok {
				a[i] = longName(n)
			}
		}
	}
	return s
}

func longName(n Name) Name {
	switch n {
	case "G":
		return "DeviceGray"
	case "RGB":
		return "DeviceRGB"
	case "CMYK":
		return "DeviceCMYK"
	case "I":
		return "Indexed"
	}
	return n
}

// colour runs the operators that choose one.
func (p *Painter) colour(st *look, o op, res Dict, base matrix, depth int) {
	i := &st.fill
	name := o.name
	if name[0] < 'a' {
		i = &st.line
	}
	set := func(cs *colorSpace, args []Object) {
		if c, ok := cs.color(args); ok {
			i.cs, i.col, i.pat = cs, toCol(c), nil
		}
	}
	switch name {
	case "g", "G":
		set(&colorSpace{kind: "DeviceGray", n: 1}, o.args)
	case "rg", "RG":
		set(&colorSpace{kind: "DeviceRGB", n: 3}, o.args)
	case "k", "K":
		set(&colorSpace{kind: "DeviceCMYK", n: 4}, o.args)
	case "cs", "CS":
		cs := p.space(res, nameArg(o, 0))
		i.cs, i.pat, i.col = cs, nil, toCol(cs.initial())
		if cs != nil && (cs.kind == "Separation" || cs.kind == "DeviceN") {
			full := make([]Object, cs.n) // they start with all of the ink
			for k := range full {
				full[k] = 1.0
			}
			set(cs, full)
		}
	default:
		pat, ok := Name(""), false
		if n := len(o.args); n > 0 {
			pat, ok = o.args[n-1].(Name)
		}
		if !ok {
			set(i.cs, o.args)
			return
		}
		under := i.col
		if i.cs != nil && i.cs.base != nil {
			if c, ok := i.cs.base.color(o.args[:len(o.args)-1]); ok {
				under = toCol(c)
			}
		}
		if i.pat = p.pattern(dictGet(p.doc, res, "Pattern", pat), res, base, under, depth); i.pat == nil {
			i.pat = col{} // nothing rather than a guess
			p.lack(LackGradient)
		}
	}
}

// space is a colour space by name.
func (p *Painter) space(res Dict, name Name) *colorSpace {
	cs := p.help.colorSpace(res, name)
	if cs != nil && cs.kind == "Pattern" && cs.base == nil {
		if a, ok := p.doc.Resolve(dictGet(p.doc, res, "ColorSpace", name)).(Array); ok && len(a) > 1 {
			cs.base = p.help.colorSpaceObj(a[1], res, 0)
		}
	}
	return cs
}

// key is what a font, form or pattern is remembered by.
func key(o Object) any {
	switch v := o.(type) {
	case Ref:
		return v
	case Dict:
		return reflect.ValueOf(v).Pointer()
	case *Stream:
		return v
	}
	return nil
}

func (p *Painter) font(res Dict, name Name) *textFont {
	o := dictGet(p.doc, res, "Font", name)
	return p.fontOf(o)
}

func (p *Painter) fontOf(o Object) *textFont {
	k := key(o)
	if f, ok := p.fonts[k]; ok && k != nil {
		return f
	}
	d, _ := p.doc.Resolve(o).(Dict)
	f := p.pageFont(d)
	if k != nil && !p.stopped() {
		p.fonts[k] = f
	}
	return f
}

// extra applies an ExtGState.
func (p *Painter) extra(st *look, res Dict, name Name, depth int) {
	doc := p.doc
	d, ok := doc.Resolve(dictGet(doc, res, "ExtGState", name)).(Dict)
	if !ok {
		doc.harm()
	}
	num := func(k Name, to *float64) {
		if v, ok := numOf(doc.Resolve(d[k])); ok {
			*to = v
		}
	}
	num("ca", &st.fa)
	num("CA", &st.la)
	num("LW", &st.pen.width)
	num("ML", &st.pen.limit)
	if v, ok := numOf(doc.Resolve(d["LC"])); ok {
		st.pen.cap = int(v)
	}
	if v, ok := numOf(doc.Resolve(d["LJ"])); ok {
		st.pen.join = int(v)
	}
	if a, ok := doc.Resolve(d["D"]).(Array); ok && len(a) == 2 {
		p.dash(st, a[0], a[1])
	}
	if a, ok := doc.Resolve(d["Font"]).(Array); ok && len(a) == 2 {
		st.font = p.fontOf(a[0])
		st.size, _ = numOf(doc.Resolve(a[1]))
	}
	if b, ok := d["BM"]; ok {
		st.blend = blendName(doc, b)
	}
	if m, ok := d["SMask"]; ok {
		st.clip.soft = nil
		if md, ok := doc.Resolve(m).(Dict); ok && p.read == nil {
			st.clip.soft = p.softMask(md, st, depth)
		}
	}
}

type maskKey struct {
	form *Stream
	m    matrix
	kind Name
	r    image.Rectangle
}

// softMask draws the group whose brightness or coverage is the mask.
func (p *Painter) softMask(d Dict, st *look, depth int) *mask {
	doc := p.doc
	form, _ := doc.Resolve(d["G"]).(*Stream)
	kind, _ := doc.Resolve(d["S"]).(Name)
	k := maskKey{form, st.ctm, kind, p.region}
	if m, ok := p.masks[k]; ok {
		return m
	}
	if form == nil || p.groups > 4 || depth > 8 {
		p.lack(LackForm)
		return nil
	}
	back := render.RGBA{A: 1}
	if a, ok := doc.Resolve(d["BC"]).(Array); ok {
		grp, _ := doc.Resolve(form.Dict["Group"]).(Dict)
		args := make([]Object, 0, len(a))
		for _, v := range a[:min(len(a), 32)] {
			args = append(args, doc.Resolve(v))
		}
		if c, ok := p.help.colorSpaceObj(grp["CS"], nil, 0).color(args); ok {
			back = c
		}
	}
	under := p.lay
	p.lay = newLayer(p.region)
	p.groups++
	hidden := p.hidden
	p.hidden = 0
	in := look{
		ctm: st.ctm, fa: 1, la: 1, hscale: 1, clip: clip{box: p.region}, pen: pen{width: 1, limit: 10},
		fill: ink{col: col{a: 255}}, line: ink{col: col{a: 255}},
	}
	p.form(form, nil, &in, depth, true)
	p.hidden = hidden
	p.groups--
	sheet := p.lay
	p.lay = under
	m := &mask{r: p.region, a: make([]uint8, p.region.Dx()*p.region.Dy())}
	p.area += 2 * len(m.a)
	var table [256]uint8
	fn := p.help.function(d["TR"])
	for i := range table {
		table[i] = uint8(i)
		if out := fn.eval([]float32{float32(i) / 255}); len(out) > 0 {
			table[i] = uint8(clamp01f(out[0])*255 + 0.5)
		}
	}
	bl := lum([3]float32{back.R, back.G, back.B}) * 255
	for i := range m.a {
		q := sheet.pix[4*i:]
		if kind == "Alpha" {
			m.a[i] = table[q[3]]
			continue
		}
		v := 0.3*float32(q[0]) + 0.59*float32(q[1]) + 0.11*float32(q[2]) + bl*float32(255-q[3])/255
		m.a[i] = table[uint8(min(v+0.5, 255))]
	}
	p.masks[k] = m
	return m
}

// object draws what a name in the resources stands for.
func (p *Painter) object(res Dict, name Name, st *look, depth int) {
	s, ok := p.doc.Resolve(dictGet(p.doc, res, "XObject", name)).(*Stream)
	if !ok {
		p.lack(LackForm)
		return
	}
	if p.hidden > 0 || st.clip.box.Empty() || s.Dict["OC"] != nil && p.isOff(s.Dict["OC"], nil) {
		return
	}
	switch sub, _ := p.doc.Resolve(s.Dict["Subtype"]).(Name); sub {
	case "Image":
		if p.read == nil {
			p.drawPicture(s, res, st)
		}
	case "Form":
		p.form(s, res, st, depth, false)
	}
}

// form draws a content stream of its own. bare is set if the caller has
// already made the layer it goes on.
func (p *Painter) form(s *Stream, res Dict, st *look, depth int, bare bool) {
	doc := p.doc
	if depth > 11 {
		p.lack(LackForm)
		return
	}
	in := *st
	in.ctm = st.ctm.mul(p.matrixOf(s.Dict["Matrix"], unit))
	if b, ok := p.rect(s.Dict["BBox"]); ok {
		m := in.ctm
		in.clip = p.narrow(in.clip, shape{{pts: []point{m.at(b[0], b[1]), m.at(b[2], b[1]), m.at(b[2], b[3]), m.at(b[0], b[3])}, closed: true}}, false)
	}
	if in.clip.box.Empty() {
		return
	}
	if r, ok := doc.Resolve(s.Dict["Resources"]).(Dict); ok {
		res = r
	}
	data, err := s.Decode()
	if err != nil {
		p.lack(LackForm)
		return
	}
	grp, _ := doc.Resolve(s.Dict["Group"]).(Dict)
	isolated, _ := doc.Resolve(grp["I"]).(bool)
	knock, _ := doc.Resolve(grp["K"]).(bool)
	kind, _ := doc.Resolve(grp["S"]).(Name)
	if bare || p.read != nil || kind != "Transparency" || !isolated && !knock && st.fa >= 1 && st.blend == "" && st.clip.soft == nil {
		p.run(data, res, in, depth+1, false)
		return
	}
	if p.groups > 8 {
		p.lack(LackForm)
		return
	}
	under, outer := p.lay, in.clip
	p.lay = newLayer(in.clip.box)
	p.area += 2 * in.clip.box.Dx() * in.clip.box.Dy()
	p.groups++
	in.clip = clip{box: in.clip.box}
	in.fa, in.la, in.blend = 1, 1, ""
	p.run(data, res, in, depth+1, false)
	p.groups--
	sheet := p.lay
	p.lay = under
	p.lay.group(sheet, outer, uint8(max(0, min(st.fa, 1))*255+0.5), st.blend)
}

// show draws a string and moves on.
func (p *Painter) show(s String, st *look, t *text, res Dict, depth int) {
	f := st.font
	if f == nil {
		f = p.pageFont(nil)
		st.font = f
	}
	for _, c := range f.split(s) {
		if p.stopped() {
			return
		}
		w := f.widthEm(c)
		m := st.ctm.mul(t.m).mul(matrix{a: st.size * st.hscale, d: st.size, f: st.rise})
		if f.vertical {
			m = m.mul(matrix{a: 1, d: 1, e: -w / 2, f: -f.up})
		}
		if st.size != 0 && p.hidden == 0 && p.read == nil {
			if f.procs != nil {
				p.drawn(f, c, m, st, res, depth)
			} else {
				p.glyph(f, c, m, w, st, t)
			}
		}
		gap := st.charSp
		if c.space {
			gap += st.wordSp
		}
		if f.vertical {
			t.advance(0, f.down*st.size+gap)
		} else {
			t.advance((w*st.size+gap)*st.hscale, 0)
		}
		if st.size != 0 && p.hidden == 0 && p.read != nil {
			p.read.add(f.says(c), m, w, st.ctm.mul(t.m).at(0, st.rise), !p.seen(f, c, st))
		}
	}
}

// drawn runs the drawing that a Type 3 font has for a character.
func (p *Painter) drawn(f *textFont, c char, m matrix, st *look, res Dict, depth int) {
	name, ok := f.names[c.code]
	s, found := p.doc.Resolve(f.procs[name]).(*Stream)
	if !ok || !found {
		if r := f.runeOf(c.code); r != ' ' && st.mode != 3 {
			p.missing(m, 0.5, st)
		}
		return
	}
	if st.mode == 3 {
		return
	}
	data, err := s.Decode()
	if err != nil || depth > 10 {
		p.missing(m, 0.5, st)
		return
	}
	if f.res != nil {
		res = f.res
	}
	in := *st
	in.ctm = m.mul(f.m)
	in.pen = pen{width: 1, limit: 10}
	// A glyph that says d1 has a shape and no colours of its own.
	first := newScanner(data, p.doc)
	o, _ := first.next()
	p.run(data, res, in, depth+1, o.name == "d1")
}

// glyph draws one character of a font with outlines.
func (p *Painter) glyph(f *textFont, c char, m matrix, w float64, st *look, t *text) {
	r := f.shown(c.code)
	blank := unicode.IsSpace(r) || r >= 0x200b && r <= 0x200f || r == 0xfeff || r == 0 && c.space
	file, gid := f.file, -1
	if f.pick != nil {
		gid = f.pick(c)
	}
	own := f.own
	if file == nil || gid < 0 || gid >= file.n || own && gid == 0 && !blank && !file.zero {
		if blank {
			return
		}
		// Another font may have it, if the file says what it is.
		file, gid = nil, -1
		if own && r != unicode.ReplacementChar && (r < 0xe000 || r > 0xf8ff) {
			if s := p.standIn(f.name, f.flags); s != nil {
				if g := s.forRune(r); g >= 0 {
					file, gid, own = s, g, false
				}
			}
		}
		if file == nil {
			if st.mode != 3 {
				p.missing(m, w, st)
			}
			return
		}
	}
	steps, ok := file.glyph(gid)
	if !ok {
		if st.mode != 3 {
			p.missing(m, w, st)
		}
		return
	}
	if len(steps) == 0 || st.mode == 3 {
		return
	}
	if !own {
		p.lack(LackFont)
		if file.advance != nil && w > 0 { // as wide as the one it stands for
			if a := file.advance(gid); a > 0 {
				m = m.mul(matrix{a: max(0.4, min(w/a, 2)), d: 1})
			}
		}
	}
	s := outline(steps, m)
	switch st.mode & 3 {
	case 0:
		p.paintFill(s, st, false)
	case 1:
		p.paintLine(s, st)
	case 2:
		p.paintBoth(s, st, false)
	}
	if st.mode >= 4 && st.mode <= 7 && len(t.clip) < 1_000_000 {
		t.clip = append(t.clip, s...)
	}
}

// missing draws a box for a character that cannot be shown.
func (p *Painter) missing(m matrix, w float64, st *look) {
	p.lack(LackText)
	p.boxes++
	if w < 0.1 {
		w = 0.5
	}
	box := func(x0, y0, x1, y1 float64, flip bool) line {
		l := line{pts: []point{m.at(x0, y0), m.at(x1, y0), m.at(x1, y1), m.at(x0, y1)}, closed: true}
		if flip {
			slices.Reverse(l.pts)
		}
		return l
	}
	p.paintFill(shape{box(0.08*w, 0, 0.92*w, 0.7, false), box(0.08*w+0.06, 0.06, 0.92*w-0.06, 0.64, true)}, st, true)
}

// layersOff are the layers that a reader starts with switched off.
func (p *Painter) layersOff() map[int]bool {
	doc := p.doc
	out := map[int]bool{}
	root, _ := doc.Resolve(doc.trailer["Root"]).(Dict)
	props, _ := doc.Resolve(root["OCProperties"]).(Dict)
	d, _ := doc.Resolve(props["D"]).(Dict)
	all := func(o Object, to bool) {
		a, _ := doc.Resolve(o).(Array)
		for _, v := range a[:min(len(a), 100_000)] {
			if r, ok := v.(Ref); ok {
				out[r.Num] = to
			}
		}
	}
	if n, _ := doc.Resolve(d["BaseState"]).(Name); n == "OFF" {
		all(props["OCGs"], true)
		all(d["ON"], false)
	}
	all(d["OFF"], true)
	return out
}

// isOff reports whether a layer, or a set of layers, is switched off.
func (p *Painter) isOff(o Object, res Dict) bool {
	if n, ok := o.(Name); ok {
		o = dictGet(p.doc, res, "Properties", n)
	}
	if r, ok := o.(Ref); ok && p.off[r.Num] {
		return true
	}
	d, _ := p.doc.Resolve(o).(Dict)
	if n, _ := p.doc.Resolve(d["Type"]).(Name); n != "OCMD" {
		return false
	}
	set := []Object{d["OCGs"]}
	if a, ok := p.doc.Resolve(d["OCGs"]).(Array); ok {
		set = a[:min(len(a), 1000)]
	}
	on, off := 0, 0
	for _, v := range set {
		if r, ok := v.(Ref); ok {
			if p.off[r.Num] {
				off++
			} else {
				on++
			}
		}
	}
	if on+off == 0 {
		return false
	}
	switch n, _ := p.doc.Resolve(d["P"]).(Name); n {
	case "AllOn":
		return off > 0
	case "AnyOff":
		return off == 0
	case "AllOff":
		return on > 0
	}
	return on == 0
}

// notes draws what lies on a page: filled-in forms, stamps, comments.
func (p *Painter) notes(pg *Page, st look) {
	doc := p.doc
	a, _ := doc.Resolve(pg.dict["Annots"]).(Array)
	for _, o := range a[:min(len(a), 20_000)] {
		if p.stopped() {
			return
		}
		d, _ := doc.Resolve(o).(Dict)
		if sub, _ := doc.Resolve(d["Subtype"]).(Name); d == nil || sub == "Popup" || intOr(doc, d["F"], 0)&(2|32) != 0 {
			continue
		}
		if d["OC"] != nil && p.isOff(d["OC"], nil) {
			continue
		}
		look, _ := doc.Resolve(d["AP"]).(Dict)
		n := doc.Resolve(look["N"])
		if states, ok := n.(Dict); ok {
			as, _ := doc.Resolve(d["AS"]).(Name)
			n = doc.Resolve(states[as])
		}
		s, ok := n.(*Stream)
		to, ok2 := p.rect(d["Rect"])
		box, ok3 := p.rect(s.dict()["BBox"])
		if !ok || !ok2 || !ok3 {
			continue
		}
		m := p.matrixOf(s.Dict["Matrix"], unit)
		lo, hi := point{math.Inf(1), math.Inf(1)}, point{math.Inf(-1), math.Inf(-1)}
		for _, c := range [4]point{m.at(box[0], box[1]), m.at(box[2], box[1]), m.at(box[2], box[3]), m.at(box[0], box[3])} {
			lo, hi = point{min(lo.x, c.x), min(lo.y, c.y)}, point{max(hi.x, c.x), max(hi.y, c.y)}
		}
		if hi.x-lo.x <= 0 || hi.y-lo.y <= 0 {
			continue
		}
		sx, sy := (to[2]-to[0])/(hi.x-lo.x), (to[3]-to[1])/(hi.y-lo.y)
		in := st
		in.ctm = st.ctm.mul(matrix{a: sx, d: sy, e: to[0] - lo.x*sx, f: to[1] - lo.y*sy})
		p.form(s, pg.Resources, &in, 1, false)
	}
}

// dict is the stream's dictionary, also of none.
func (s *Stream) dict() Dict {
	if s == nil {
		return nil
	}
	return s.Dict
}
