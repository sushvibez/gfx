package pdf

// Font programs, read for their outlines only. A PDF brings subsets that the
// usual loaders refuse: without a cmap, without names, or bare CFF and Type 1.
// The PDF itself says which character is which glyph.

import (
	"encoding/binary"
	"errors"
)

// stroke is one step of an outline, in units of the em, y up.
type glyphStep struct {
	op byte // m, l, c
	p  [3]point
}

type fontFile struct {
	n       int  // glyphs
	zero    bool // glyph 0 is one like the others, not the sign for a missing one
	load    func(gid int) (steps []glyphStep, ok bool)
	advance func(gid int) float64 // in ems, nil if it is not known

	byName map[string]int
	byRune map[rune]int
	byCode map[int]int // its own encoding, or a symbol font's
	byCID  map[int]int // nil: the number is the glyph's
	mac    map[int]int

	cache map[int]loaded
}

type loaded struct {
	steps []glyphStep
	ok    bool
}

var errFont = errors.New("pdf: the font cannot be read")

const (
	maxGlyphSteps = 20_000
	maxGlyphs     = 1 << 16
)

// glyph is the outline of a glyph, empty for a space, and not ok if it is
// damaged.
func (f *fontFile) glyph(gid int) ([]glyphStep, bool) {
	if gid < 0 || gid >= f.n {
		return nil, false
	}
	if g, ok := f.cache[gid]; ok {
		return g.steps, g.ok
	}
	g, ok := f.load(gid)
	if !ok || len(g) > maxGlyphSteps {
		g, ok = nil, false
	}
	for i := range g {
		for j := range g[i].p {
			g[i].p[j].x, g[i].p[j].y = max(-100, min(g[i].p[j].x, 100)), max(-100, min(g[i].p[j].y, 100))
		}
	}
	if f.cache == nil || len(f.cache) > 5000 {
		f.cache = map[int]loaded{}
	}
	f.cache[gid] = loaded{g, ok}
	return g, ok
}

// name gives the glyph a name, and the character it stands for.
func (f *fontFile) name(s string, gid int) {
	if s == "" || s == ".notdef" {
		return
	}
	if _, ok := f.byName[s]; !ok {
		f.byName[s] = gid
	}
	if r, ok := glyphRune(Name(s)); ok {
		if _, ok := f.byRune[r]; !ok {
			f.byRune[r] = gid
		}
	}
}

// readFont reads TrueType, OpenType, CFF and Type 1.
func readFont(b []byte) (f *fontFile, err error) {
	switch {
	case len(b) < 12:
		return nil, errFont
	case string(b[:4]) == "ttcf":
		o := int(binary.BigEndian.Uint32(b[12:min(16, len(b))]))
		if len(b) < 16 || o >= len(b)-12 {
			return nil, errFont
		}
		return readSfnt(b, o)
	case string(b[:4]) == "OTTO" || string(b[:4]) == "true" || string(b[:4]) == "\x00\x01\x00\x00":
		return readSfnt(b, 0)
	case b[0] == 1 && b[1] <= 1 && b[2] >= 4 && b[3] >= 1 && b[3] <= 4:
		return readCFF(b)
	}
	return readType1(b)
}

// be reads big-endian numbers and gives 0 beyond the end.
type be []byte

func (b be) u8(i int) int {
	if i < 0 || i >= len(b) {
		return 0
	}
	return int(b[i])
}
func (b be) u16(i int) int { return b.u8(i)<<8 | b.u8(i+1) }
func (b be) i16(i int) int { return int(int16(b.u16(i))) }
func (b be) u32(i int) int { return b.u16(i)<<16 | b.u16(i+2) }
func (b be) from(i int) be {
	if i < 0 || i > len(b) {
		return nil
	}
	return b[i:]
}

func readSfnt(b []byte, at int) (*fontFile, error) {
	src := be(b)
	tables := map[string]be{}
	for i := range min(src.u16(at+4), 100) {
		rec := at + 12 + 16*i
		if rec+16 > len(b) {
			break
		}
		o, n := src.u32(rec+8), src.u32(rec+12)
		if o >= len(b) {
			continue
		}
		tables[string(b[rec:rec+4])] = src[o:min(o+n, len(b))]
	}
	upem := float64(tables["head"].u16(18))
	if upem < 16 || upem > 16384 {
		upem = 1000
		if tables["glyf"] != nil {
			upem = 2048
		}
	}
	var f *fontFile
	if cff := tables["CFF "]; cff != nil {
		var err error
		if f, err = readCFF(cff); err != nil {
			return nil, err
		}
	} else {
		glyf, loca := tables["glyf"], tables["loca"]
		if glyf == nil || loca == nil {
			return nil, errFont
		}
		long := tables["head"].u16(50) != 0
		n := len(loca)/2 - 1
		if long {
			n = len(loca)/4 - 1
		}
		if m := tables["maxp"].u16(4); m > 0 {
			n = min(n, m)
		}
		if n <= 0 {
			return nil, errFont
		}
		t := &trueType{glyf: glyf, loca: loca, long: long, n: n, upem: upem}
		f = &fontFile{n: n, byName: map[string]int{}, byRune: map[rune]int{}, load: t.outline}
	}
	if hmtx, n := tables["hmtx"], tables["hhea"].u16(34); hmtx != nil && n > 0 {
		f.advance = func(gid int) float64 { return float64(hmtx.u16(4*min(gid, n-1))) / upem }
	}
	f.cmaps(tables["cmap"])
	if post := tables["post"]; post.u32(0) == 0x20000 {
		// Its own names; the first 258 numbers are a fixed list, whose
		// glyphs a cmap finds as well.
		var names []string
		n := min(post.u16(32), f.n)
		for i := 34 + 2*n; i < len(post) && len(names) < maxGlyphs; {
			l := post.u8(i)
			names = append(names, string(post[i+1:min(i+1+l, len(post))]))
			i += 1 + l
		}
		for gid := range n {
			if k := post.u16(34+2*gid) - 258; k >= 0 && k < len(names) {
				f.name(names[k], gid)
			}
		}
	}
	return f, nil
}

// cmaps reads the tables that say which character is which glyph.
func (f *fontFile) cmaps(t be) {
	for i := range min(t.u16(2), 30) {
		platform, enc, o := t.u16(4+8*i), t.u16(6+8*i), t.u32(8+8*i)
		sub := t.from(o)
		if sub == nil {
			continue
		}
		switch {
		case platform == 3 && enc == 0:
			f.byCode = subtable(sub, f.byCode)
		case platform == 1 && enc == 0:
			f.mac = subtable(sub, f.mac)
		case platform == 0 || platform == 3 && (enc == 1 || enc == 10):
			for c, g := range subtable(sub, nil) {
				f.byRune[rune(c)] = g
			}
		}
	}
	for c := 32; c < 256; c++ {
		if g, ok := f.mac[c]; ok && macRomanEncoding[c] != 0 {
			if _, ok := f.byRune[macRomanEncoding[c]]; !ok {
				f.byRune[macRomanEncoding[c]] = g
			}
		}
	}
}

func subtable(t be, out map[int]int) map[int]int {
	if out == nil {
		out = map[int]int{}
	}
	put := func(c, g int) {
		if g > 0 && len(out) < 200_000 {
			out[c] = g
		}
	}
	switch t.u16(0) {
	case 0:
		for c := range 256 {
			put(c, t.u8(6+c))
		}
	case 4:
		n := t.u16(6) / 2
		ends, starts := 14, 16+2*n
		deltas, offs := starts+2*n, starts+4*n
		left := 1 << 17 // what the ranges may have together
		for i := range n {
			lo, hi := t.u16(starts+2*i), t.u16(ends+2*i)
			d, o := t.u16(deltas+2*i), t.u16(offs+2*i)
			for c := lo; c <= hi && c < 0xffff && left > 0; c++ {
				left--
				g := c + d
				if o != 0 {
					if g = t.u16(offs + 2*i + o + 2*(c-lo)); g != 0 {
						g += d
					}
				}
				put(c, g&0xffff)
			}
		}
	case 6:
		first := t.u16(6)
		for i := range t.u16(8) {
			put(first+i, t.u16(10+2*i))
		}
	case 12:
		left := 1 << 18
		for i := range min(t.u32(12), 1<<16) {
			lo, hi, g := t.u32(16+12*i), t.u32(20+12*i), t.u32(24+12*i)
			for c := lo; c <= hi && left > 0; c++ {
				left--
				put(c, g+c-lo)
			}
		}
	}
	return out
}

type trueType struct {
	glyf, loca be
	long       bool
	n          int
	upem       float64
	bad        bool // the glyph being read is damaged
}

func (t *trueType) outline(gid int) ([]glyphStep, bool) {
	left := 200 // parts
	t.bad = false
	g := t.read(gid, matrix{a: 1 / t.upem, d: 1 / t.upem}, 0, &left)
	return g, !t.bad
}

func (t *trueType) read(gid int, m matrix, depth int, left *int) []glyphStep {
	if *left--; *left < 0 || depth > 6 || gid < 0 || gid >= t.n {
		t.bad = true
		return nil
	}
	var a, b int
	if t.long {
		a, b = t.loca.u32(4*gid), t.loca.u32(4*gid+4)
	} else {
		a, b = 2*t.loca.u16(2*gid), 2*t.loca.u16(2*gid+2)
	}
	if b <= a || b > len(t.glyf) {
		t.bad = t.bad || a != b
		return nil
	}
	g := t.glyf[a:b]
	n := g.i16(0)
	if n < 0 {
		return t.compound(g, m, depth, left)
	}
	if n == 0 {
		return nil
	}
	total := g.u16(10+2*(n-1)) + 1
	pos := 10 + 2*n
	pos += 2 + g.u16(pos)
	if total > len(g) { // a flag can stand for many points, but not for so many
		if total > 256*len(g) || total > maxGlyphSteps {
			t.bad = true
			return nil
		}
	}
	flags := make([]byte, 0, total)
	for len(flags) < total {
		if pos >= len(g) {
			t.bad = true
			return nil
		}
		c := g[pos]
		pos++
		flags = append(flags, c)
		if c&8 != 0 {
			for r := g.u8(pos); r > 0 && len(flags) < total; r-- {
				flags = append(flags, c)
			}
			pos++
		}
	}
	xs, ys := make([]int, total), make([]int, total)
	axis := func(out []int, short, same byte) {
		v := 0
		for i, c := range flags {
			switch {
			case c&short != 0:
				d := g.u8(pos)
				pos++
				if c&same == 0 {
					d = -d
				}
				v += d
			case c&same == 0:
				v += g.i16(pos)
				pos += 2
			}
			out[i] = v
		}
	}
	axis(xs, 2, 16)
	axis(ys, 4, 32)
	if pos > len(g) {
		t.bad = true
		return nil
	}
	var out []glyphStep
	start := 0
	for i := range n {
		end := g.u16(10+2*i) + 1
		if end <= start || end > total {
			continue
		}
		pts := make([]point, end-start)
		on := make([]bool, end-start)
		for k := range pts {
			pts[k] = m.at(float64(xs[start+k]), float64(ys[start+k]))
			on[k] = flags[start+k]&1 != 0
		}
		out = quadratic(out, pts, on)
		start = end
	}
	return out
}

// quadratic adds a closed contour of on- and off-curve points.
func quadratic(out []glyphStep, pts []point, on []bool) []glyphStep {
	n := len(pts)
	if n < 2 {
		return out
	}
	mid := func(a, b point) point { return point{(a.x + b.x) / 2, (a.y + b.y) / 2} }
	first := -1
	for i, o := range on {
		if o {
			first = i
			break
		}
	}
	start := mid(pts[0], pts[n-1])
	from := 0
	if first >= 0 {
		start, from = pts[first], first+1
	}
	out = append(out, glyphStep{'m', [3]point{start}})
	cur := start
	var ctrl *point
	bend := func(c, to point) {
		out = append(out, glyphStep{'c', [3]point{
			{cur.x + (c.x-cur.x)*2/3, cur.y + (c.y-cur.y)*2/3},
			{to.x + (c.x-to.x)*2/3, to.y + (c.y-to.y)*2/3}, to,
		}})
		cur = to
	}
	for k := range n {
		i := (from + k) % n
		p := pts[i]
		if first >= 0 && k == n-1 { // the start again
			break
		}
		switch {
		case on[i] && ctrl == nil:
			out = append(out, glyphStep{'l', [3]point{p}})
			cur = p
		case on[i]:
			bend(*ctrl, p)
			ctrl = nil
		default:
			if ctrl != nil {
				bend(*ctrl, mid(*ctrl, p))
			}
			ctrl = &p
		}
	}
	if ctrl != nil {
		bend(*ctrl, start)
	}
	return out
}

func (t *trueType) compound(g be, m matrix, depth int, left *int) []glyphStep {
	var out []glyphStep
	for pos := 10; pos+4 <= len(g) && *left > 0 && len(out) < maxGlyphSteps; {
		flags, gid := g.u16(pos), g.u16(pos+2)
		pos += 4
		c := unit
		var dx, dy int
		if flags&1 != 0 {
			dx, dy = g.i16(pos), g.i16(pos+2)
			pos += 4
		} else {
			dx, dy = int(int8(g.u8(pos))), int(int8(g.u8(pos+1)))
			pos += 2
		}
		if flags&2 != 0 { // else they are points to put on each other: rare
			c.e, c.f = float64(dx), float64(dy)
		}
		num := func(i int) float64 { return float64(g.i16(i)) / (1 << 14) }
		switch {
		case flags&8 != 0:
			c.a, c.d = num(pos), num(pos)
			pos += 2
		case flags&0x40 != 0:
			c.a, c.d = num(pos), num(pos+2)
			pos += 4
		case flags&0x80 != 0:
			c.a, c.b, c.c, c.d = num(pos), num(pos+2), num(pos+4), num(pos+6)
			pos += 8
		}
		out = append(out, t.read(gid, m.mul(c), depth+1, left)...)
		if flags&0x20 == 0 {
			break
		}
	}
	return out
}
