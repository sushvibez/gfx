package pdf

// CFF fonts and the charstrings of CFF and Type 1. After Adobe's Technical
// Notes 5176 and 5177 and "Adobe Type 1 Font Format".

import (
	"math"
	"strconv"
	"strings"
)

// cffStrings are the first standard strings; the rest are names of expert
// fonts, which stay without a name here.
var cffStrings = strings.Fields(`.notdef space exclam quotedbl numbersign dollar percent ampersand quoteright
parenleft parenright asterisk plus comma hyphen period slash zero one two three four five six seven eight nine
colon semicolon less equal greater question at A B C D E F G H I J K L M N O P Q R S T U V W X Y Z bracketleft
backslash bracketright asciicircum underscore quoteleft a b c d e f g h i j k l m n o p q r s t u v w x y z
braceleft bar braceright asciitilde exclamdown cent sterling fraction yen florin section currency quotesingle
quotedblleft guillemotleft guilsinglleft guilsinglright fi fl endash dagger daggerdbl periodcentered paragraph
bullet quotesinglbase quotedblbase quotedblright guillemotright ellipsis perthousand questiondown grave acute
circumflex tilde macron breve dotaccent dieresis ring cedilla hungarumlaut ogonek caron emdash AE ordfeminine
Lslash Oslash OE ordmasculine ae dotlessi lslash oslash oe germandbls onesuperior logicalnot mu trademark Eth
onehalf plusminus Thorn onequarter divide brokenbar degree thorn threequarters twosuperior registered minus eth
multiply threesuperior copyright Aacute Acircumflex Adieresis Agrave Aring Atilde Ccedilla Eacute Ecircumflex
Edieresis Egrave Iacute Icircumflex Idieresis Igrave Ntilde Oacute Ocircumflex Odieresis Ograve Otilde Scaron
Uacute Ucircumflex Udieresis Ugrave Yacute Ydieresis Zcaron aacute acircumflex adieresis agrave aring atilde
ccedilla eacute ecircumflex edieresis egrave iacute icircumflex idieresis igrave ntilde oacute ocircumflex
odieresis ograve otilde scaron uacute ucircumflex udieresis ugrave yacute ydieresis zcaron`)

const cffStandard = 391 // strings before the font's own

type cffDict map[int][]float64 // escaped operators are 1200 and more

func (d cffDict) num(op int, def float64) float64 {
	if v := d[op]; len(v) > 0 {
		return v[len(v)-1]
	}
	return def
}

// place is an offset in the file, -1 if it is no such thing.
func (d cffDict) place(op int) int {
	v := d.num(op, -1)
	if !(v >= 0 && v < 1<<31) {
		return -1
	}
	return int(v)
}

func (d cffDict) matrix() matrix {
	if v := d[1207]; len(v) == 6 {
		m := matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
		if s := m.size(); s > 1e-7 && s < 10 {
			return m
		}
	}
	return matrix{a: 0.001, d: 0.001}
}

// index reads a CFF INDEX and where it ends.
func (b be) index(at int) (items []be, end int) {
	n := b.u16(at)
	if n == 0 {
		return nil, at + 2
	}
	size := b.u8(at + 2)
	if size < 1 || size > 4 || at+3+(n+1)*size > len(b) {
		return nil, len(b)
	}
	off := func(i int) int {
		v := 0
		for k := range size {
			v = v<<8 | b.u8(at+3+i*size+k)
		}
		return v
	}
	base := at + 2 + (n+1)*size
	items = make([]be, n)
	end = base + 1
	for i := range items {
		lo, hi := base+off(i), base+off(i+1)
		if lo > base && lo <= hi && hi <= len(b) {
			items[i] = b[lo:hi]
		}
		end = max(end, min(hi, len(b)))
	}
	return items, end
}

func (b be) dict() cffDict {
	d := cffDict{}
	var args []float64
	for i := 0; i < len(b); {
		c := int(b[i])
		i++
		switch {
		case c <= 21:
			if c == 12 {
				c = 1200 + b.u8(i)
				i++
			}
			d[c] = args
			args = nil
		case c == 28:
			args = append(args, float64(b.i16(i)))
			i += 2
		case c == 29:
			args = append(args, float64(int32(b.u32(i))))
			i += 4
		case c == 30:
			var s []byte
			for done := false; !done && i < len(b); i++ {
				for _, n := range [2]byte{b[i] >> 4, b[i] & 15} {
					switch {
					case n == 15:
						done = true
					case n == 12:
						s = append(s, 'E', '-')
					case n < 15:
						s = append(s, "0123456789.E?-?"[n])
					}
					if done {
						break
					}
				}
			}
			v, _ := strconv.ParseFloat(string(s), 64)
			args = append(args, number(v))
		case c >= 32 && c <= 246:
			args = append(args, float64(c-139))
		case c >= 247 && c <= 250:
			args = append(args, float64((c-247)*256+b.u8(i)+108))
			i++
		case c >= 251 && c <= 254:
			args = append(args, float64(-(c-251)*256-b.u8(i)-108))
			i++
		}
		if len(args) > 100 {
			args = args[:0]
		}
	}
	return d
}

type cffFont struct {
	chars   []be
	global  []be
	local   [][]be // of each font of a set
	mats    []matrix
	sel     func(gid int) int
	charset []int
	std     map[string]int // for accented letters made of two
}

func readCFF(b []byte) (*fontFile, error) {
	src := be(b)
	_, at := src.index(src.u8(2)) // its name
	tops, at := src.index(at)
	strs, at := src.index(at)
	global, _ := src.index(at)
	if len(tops) == 0 {
		return nil, errFont
	}
	top := tops[0].dict()
	c := &cffFont{global: global, sel: func(int) int { return 0 }}
	if o := top.place(17); o > 0 {
		c.chars, _ = src.index(o)
	}
	n := len(c.chars)
	if n == 0 {
		return nil, errFont
	}
	private := func(d cffDict) []be {
		p := d[18]
		if len(p) != 2 || !(p[0] >= 0 && p[1] >= 0 && p[0]+p[1] <= float64(len(b))) {
			return nil
		}
		o := int(p[1])
		if s := src[o : o+int(p[0])].dict().place(19); s > 0 {
			subrs, _ := src.index(o + s)
			return subrs
		}
		return nil
	}
	_, isCID := top[1230]
	if isCID {
		fonts, _ := src.index(top.place(1236))
		_, own := top[1207]
		for _, d := range fonts[:min(len(fonts), 256)] {
			fd := d.dict()
			m := fd.matrix()
			if own { // the set scales, and each font on top of it
				m = top.matrix()
				if _, both := fd[1207]; both {
					m = m.mul(fd.matrix())
				}
			}
			c.local, c.mats = append(c.local, private(fd)), append(c.mats, m)
		}
		if len(c.local) == 0 {
			return nil, errFont
		}
		c.sel = fdSelect(src.from(top.place(1237)), n)
	} else {
		c.local, c.mats = [][]be{private(top)}, []matrix{top.matrix()}
	}
	c.charset = charset(src, top.place(15), n)
	f := &fontFile{n: n, byName: map[string]int{}, byRune: map[rune]int{}, load: c.outline}
	if isCID {
		f.byCID = make(map[int]int, n)
		for gid, cid := range c.charset {
			f.byCID[cid] = gid
		}
		return f, nil
	}
	bySID := map[int]int{}
	for gid, sid := range c.charset {
		bySID[sid] = gid
		switch {
		case sid < len(cffStrings):
			f.name(cffStrings[sid], gid)
		case sid >= cffStandard && sid-cffStandard < len(strs):
			f.name(string(strs[sid-cffStandard][:min(len(strs[sid-cffStandard]), 200)]), gid)
		}
	}
	c.std = f.byName
	// The font's own encoding.
	if o := top.place(16); o > 1 {
		f.byCode = map[int]int{}
		k := src.u8(o + 1)
		pos := o + 2
		switch src.u8(o) & 127 {
		case 0:
			for i := range k {
				f.byCode[src.u8(pos+i)] = i + 1
			}
			pos += k
		case 1:
			gid := 1
			for range k {
				for j := range src.u8(pos+1) + 1 {
					f.byCode[src.u8(pos)+j] = gid
					gid++
				}
				pos += 2
			}
		}
		if src.u8(o)&128 != 0 {
			for i := range src.u8(pos) {
				if gid, ok := bySID[src.u16(pos+2+3*i)]; ok {
					f.byCode[src.u8(pos+1+3*i)] = gid
				}
			}
		}
	}
	return f, nil
}

// charset is the string number or CID of every glyph.
func charset(src be, at, n int) []int {
	out := make([]int, 1, n)
	if at <= 2 { // the first of the fixed ones is just the numbers
		for i := 1; i < n; i++ {
			out = append(out, i)
		}
		return out
	}
	format, pos := src.u8(at), at+1
	for len(out) < n && pos < len(src) {
		first := src.u16(pos)
		pos += 2
		more := 0
		switch format {
		case 1:
			more = src.u8(pos)
			pos++
		case 2:
			more = src.u16(pos)
			pos += 2
		}
		for i := 0; i <= more && len(out) < n; i++ {
			out = append(out, first+i)
		}
	}
	return out
}

func fdSelect(t be, n int) func(int) int {
	if t.u8(0) == 0 {
		return func(gid int) int { return t.u8(1 + gid) }
	}
	sel := make([]uint8, n)
	k, from := t.u16(1), 0
	for i := range k { // they rise
		for g := max(from, t.u16(3+3*i)); g < min(t.u16(6+3*i), n); g++ {
			sel[g] = uint8(t.u8(5 + 3*i))
			from = g + 1
		}
		if 6+3*i > len(t) {
			break
		}
	}
	return func(gid int) int { return int(sel[gid]) }
}

func (c *cffFont) outline(gid int) ([]glyphStep, bool) {
	fd := c.sel(gid)
	if fd >= len(c.local) || len(c.chars[gid]) == 0 {
		return nil, false
	}
	r := &charstring{m: c.mats[fd], global: c.global, local: c.local[fd], left: 200_000}
	r.accent = func(code int) be {
		if code < 0 || code > 255 || standardEncoding[code] == 0 {
			return nil
		}
		for name, gid := range c.std {
			if v, ok := glyphNames[name]; ok && v == standardEncoding[code] && gid < len(c.chars) {
				return c.chars[gid]
			}
		}
		return nil
	}
	r.run(c.chars[gid], 0)
	return r.out, !r.bad
}

// charstring runs the small programs that draw glyphs.
type charstring struct {
	m             matrix
	global, local []be
	type1         bool
	accent        func(code int) be // the glyph of a code in the standard encoding

	out    []glyphStep
	stack  []float64
	x, y   float64
	hints  int
	wide   bool // the first operator has been seen, which may bring a width
	left   int  // steps
	done   bool
	bad    bool // something in it is damaged or not known here
	nested bool // it is part of an accented letter
	ps     []float64
	flex   []point
	bend   bool
}

func (r *charstring) move(dx, dy float64) {
	r.x += dx
	r.y += dy
	if r.bend { // Type 1 draws the middle of a flex with moves
		r.flex = append(r.flex, point{r.x, r.y})
		return
	}
	r.out = append(r.out, glyphStep{'m', [3]point{r.m.at(r.x, r.y)}})
}

func (r *charstring) line(dx, dy float64) {
	r.x += dx
	r.y += dy
	r.out = append(r.out, glyphStep{'l', [3]point{r.m.at(r.x, r.y)}})
}

func (r *charstring) curve(a, b, c, d, e, f float64) {
	x1, y1 := r.x+a, r.y+b
	x2, y2 := x1+c, y1+d
	r.x, r.y = x2+e, y2+f
	r.out = append(r.out, glyphStep{'c', [3]point{r.m.at(x1, y1), r.m.at(x2, y2), r.m.at(r.x, r.y)}})
}

// width drops the width that may come before the operands of the first
// operator: there is one if there are more than the operator takes.
func (r *charstring) width(takes int, even bool) {
	if r.type1 || r.wide {
		return
	}
	r.wide = true
	if n := len(r.stack); even && n%2 == 1 || !even && n > takes {
		r.stack = r.stack[1:]
	}
}

func (r *charstring) call(subrs []be, depth int) {
	n := len(r.stack)
	if n == 0 {
		return
	}
	i := int(r.stack[n-1])
	r.stack = r.stack[:n-1]
	if !r.type1 {
		switch {
		case len(subrs) < 1240:
			i += 107
		case len(subrs) < 33900:
			i += 1131
		default:
			i += 32768
		}
	}
	if i >= 0 && i < len(subrs) {
		r.run(subrs[i], depth+1)
	} else {
		r.bad = true
	}
}

func (r *charstring) run(b be, depth int) {
	if depth > 10 {
		r.bad = true
		return
	}
	for i := 0; i < len(b) && !r.done; {
		if r.left--; r.left < 0 || len(r.out) > maxGlyphSteps {
			r.done, r.bad = true, true
			return
		}
		c := int(b[i])
		i++
		// Numbers.
		v, isNum := 0.0, true
		switch {
		case c == 28 && !r.type1:
			v = float64(b.i16(i))
			i += 2
		case c >= 32 && c <= 246:
			v = float64(c - 139)
		case c >= 247 && c <= 250:
			v = float64((c-247)*256 + b.u8(i) + 108)
			i++
		case c >= 251 && c <= 254:
			v = float64(-(c-251)*256 - b.u8(i) - 108)
			i++
		case c == 255:
			v = float64(int32(b.u32(i)))
			if !r.type1 {
				v /= 65536
			}
			i += 4
		default:
			isNum = false
		}
		if isNum {
			if len(r.stack) >= 192 {
				r.done, r.bad = true, true
				return
			}
			r.stack = append(r.stack, v)
			continue
		}
		switch c { // what leaves the stack
		case 10:
			r.call(r.local, depth)
			continue
		case 29:
			r.call(r.global, depth)
			continue
		case 11:
			return
		case 12:
			c = 1200 + b.u8(i)
			i++
			if r.type1 && r.type1Escape(c) {
				continue
			}
		}
		switch c {
		case 21:
			r.width(2, false)
		case 22, 4:
			r.width(1, false)
		case 1, 3, 18, 23, 19, 20:
			r.width(0, true)
		case 14:
			if n := len(r.stack); n == 1 || n == 5 {
				r.width(0, true)
			}
		}
		s := r.stack
		n := len(s)
		switch c {
		case 13: // hsbw
			if n >= 2 && r.type1 {
				r.x += s[0]
			}
		case 21:
			if n >= 2 {
				r.move(s[n-2], s[n-1])
			}
		case 22:
			if n >= 1 {
				r.move(s[n-1], 0)
			}
		case 4:
			if n >= 1 {
				r.move(0, s[n-1])
			}
		case 1, 3, 18, 23:
			r.hints += n / 2
		case 19, 20:
			r.hints += n / 2
			i += (r.hints + 7) / 8
		case 5:
			for ; len(s) >= 2; s = s[2:] {
				r.line(s[0], s[1])
			}
		case 6, 7:
			for k, v := range s {
				if (c == 6) == (k%2 == 0) {
					r.line(v, 0)
				} else {
					r.line(0, v)
				}
			}
		case 8, 24:
			for ; len(s) >= 6; s = s[6:] {
				r.curve(s[0], s[1], s[2], s[3], s[4], s[5])
			}
			if c == 24 && len(s) >= 2 {
				r.line(s[0], s[1])
			}
		case 25:
			for ; len(s) >= 8; s = s[2:] {
				r.line(s[0], s[1])
			}
			if len(s) >= 6 {
				r.curve(s[0], s[1], s[2], s[3], s[4], s[5])
			}
		case 26, 27:
			d := 0.0
			if len(s)%4 == 1 {
				d, s = s[0], s[1:]
			}
			for ; len(s) >= 4; s = s[4:] {
				if c == 26 {
					r.curve(d, s[0], s[1], s[2], 0, s[3])
				} else {
					r.curve(s[0], d, s[1], s[2], s[3], 0)
				}
				d = 0
			}
		case 30, 31:
			for level := c == 31; len(s) >= 4; level = !level {
				last := 0.0
				if len(s) == 5 {
					last = s[4]
				}
				if level {
					r.curve(s[0], 0, s[1], s[2], last, s[3])
				} else {
					r.curve(0, s[0], s[1], s[2], s[3], last)
				}
				s = s[4:]
			}
		case 14:
			if n >= 4 && !r.type1 {
				r.seac(s[n-4], s[n-3], int(s[n-2]), int(s[n-1]), depth)
			}
			r.done = true
		case 1234: // hflex
			if n >= 7 {
				r.curve(s[0], 0, s[1], s[2], s[3], 0)
				r.curve(s[4], 0, s[5], -s[2], s[6], 0)
			}
		case 1235: // flex
			if n >= 12 {
				r.curve(s[0], s[1], s[2], s[3], s[4], s[5])
				r.curve(s[6], s[7], s[8], s[9], s[10], s[11])
			}
		case 1236: // hflex1
			if n >= 9 {
				r.curve(s[0], s[1], s[2], s[3], s[4], 0)
				r.curve(s[5], 0, s[6], s[7], s[8], -(s[1] + s[3] + s[7]))
			}
		case 1237: // flex1
			if n >= 11 {
				dx := s[0] + s[2] + s[4] + s[6] + s[8]
				dy := s[1] + s[3] + s[5] + s[7] + s[9]
				r.curve(s[0], s[1], s[2], s[3], s[4], s[5])
				if math.Abs(dx) > math.Abs(dy) {
					r.curve(s[6], s[7], s[8], s[9], s[10], -dy)
				} else {
					r.curve(s[6], s[7], s[8], s[9], -dx, s[10])
				}
			}
		case 9: // closepath: every contour is closed
		default: // arithmetic, which fonts do not use, or damage
			r.bad = true
		}
		r.stack = r.stack[:0]
	}
}

// seac draws a letter and its accent, which is moved by (dx, dy).
func (r *charstring) seac(dx, dy float64, letter, accent, depth int) {
	if r.nested || r.accent == nil {
		return
	}
	for _, p := range []struct {
		code   int
		dx, dy float64
	}{{letter, 0, 0}, {accent, dx, dy}} {
		sub := &charstring{m: r.m, global: r.global, local: r.local, type1: r.type1, left: r.left, nested: true, x: p.dx, y: p.dy}
		b := r.accent(p.code)
		sub.run(b, depth+1)
		r.bad = r.bad || sub.bad || len(b) == 0
		r.out = append(r.out, sub.out...)
	}
}

// type1Escape runs what only Type 1 has, and reports whether it did.
func (r *charstring) type1Escape(c int) bool {
	s := r.stack
	n := len(s)
	switch c {
	case 1212: // div
		if n >= 2 && s[n-1] != 0 {
			s[n-2] /= s[n-1]
			r.stack = s[:n-1]
		}
		return true
	case 1216: // callothersubr
		if n < 2 {
			break
		}
		which, k := int(s[n-1]), int(s[n-2])
		s = s[:n-2]
		k = max(0, min(k, len(s)))
		args := s[len(s)-k:]
		r.ps = r.ps[:0]
		switch which {
		case 1:
			r.bend, r.flex = true, nil
		case 0:
			if p := r.flex; len(p) >= 7 {
				for j := 1; j+2 < 7; j += 3 {
					r.out = append(r.out, glyphStep{'c', [3]point{r.m.at(p[j].x, p[j].y), r.m.at(p[j+1].x, p[j+1].y), r.m.at(p[j+2].x, p[j+2].y)}})
				}
			}
			r.bend, r.flex = false, nil
			r.ps = append(r.ps, r.y, r.x)
		case 3:
			r.ps = append(r.ps, 3)
		case 2:
		default:
			for j := len(args) - 1; j >= 0; j-- {
				r.ps = append(r.ps, args[j])
			}
		}
		r.stack = s[:len(s)-k]
		return true
	case 1217: // pop
		v := 0.0
		if k := len(r.ps); k > 0 {
			v, r.ps = r.ps[k-1], r.ps[:k-1]
		}
		if n < 192 {
			r.stack = append(r.stack, v)
		}
		return true
	case 1206: // seac
		if n >= 5 {
			// asb adx ady bchar achar; the letter brings its own bearing.
			r.seac(r.x+s[1]-s[0], s[2], int(s[3]), int(s[4]), 0)
		}
		r.done = true
		return true
	case 1207: // sbw
		if n >= 4 {
			r.x, r.y = r.x+s[0], r.y+s[1]
		}
	case 1233: // setcurrentpoint
	case 1200, 1201, 1202: // hints
	default:
		return false
	}
	r.stack = r.stack[:0]
	return true
}
