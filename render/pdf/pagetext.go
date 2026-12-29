package pdf

// The text of a page: what its characters say and where they are, for
// finding, selecting and copying.

import (
	"context"
	"image"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unknown stands for a character of which the file does not tell what it is.
const Unknown = "\uFFFD"

// Char is a character on a page. Its places are in points from the top left
// corner of the page as it is seen, y down.
type Char struct {
	Text   string  // mostly one letter, more for a ligature, or Unknown
	X, Y   float32 // on the base line, where it begins
	DX, DY float32 // from there to its end
	UX, UY float32 // from there up, as long as the font is high
	Hidden bool    // it is there and draws nothing, as behind a scan; never a space
	Break  byte    // what is between it and the one before: 0, ' ' or '\n'
}

// Corners are those of the box around it, in order.
func (c *Char) Corners() [4][2]float32 {
	const low, high = -0.22, 0.85
	return [4][2]float32{
		{c.X + low*c.UX, c.Y + low*c.UY},
		{c.X + c.DX + low*c.UX, c.Y + c.DY + low*c.UY},
		{c.X + c.DX + high*c.UX, c.Y + c.DY + high*c.UY},
		{c.X + high*c.UX, c.Y + high*c.UY},
	}
}

// Text reads the characters of a page in the order in which the file has
// them, without those in layers that are switched off. A character that is
// printed twice in one place, to look bold or shadowed, is there once.
func (p *Painter) Text(ctx context.Context, page int) (out []Char, err error) {
	defer caught(&err)
	pg := p.doc.Page(page)
	if pg == nil {
		return nil, ErrDamaged
	}
	w, h := pg.Size()
	scale := min(1, 1000/max(float64(w), float64(h), 1))
	part := image.Rect(0, 0, max(int(math.Ceil(float64(w)*scale)), 1), max(int(math.Ceil(float64(h)*scale)), 1))
	r := &reader{scale: scale, w: w, h: h, seen: map[place][]int32{}}
	p.read = r
	defer func() { p.read = nil }()
	p.draw(ctx, pg, scale, part)
	if p.doc.stopped() {
		return nil, ctx.Err()
	}
	return r.out, nil
}

// reader gathers the characters while a page is gone through.
type reader struct {
	scale float64
	w, h  float32
	out   []Char
	seen  map[place][]int32 // the characters that begin there
	end   point             // where the last one leaves off
	has   bool
}

type place struct{ x, y int32 }

// maxChars is how many characters of a page are read.
const maxChars = 2_000_000

// add takes a character: m has its em, w wide, and end is where the next one
// begins.
func (r *reader) add(s string, m matrix, w float64, end point, hidden bool) {
	if len(r.out) >= maxChars {
		return
	}
	k := 1 / r.scale
	at, to, up := m.at(0, 0), m.at(w, 0), m.at(0, 1)
	c := Char{Text: s, Hidden: hidden, X: float32(at.x * k), Y: float32(at.y * k),
		DX: float32((to.x - at.x) * k), DY: float32((to.y - at.y) * k), UX: float32((up.x - at.x) * k), UY: float32((up.y - at.y) * k)}
	end = point{end.x * k, end.y * k}
	size := c.size()
	blank := strings.TrimSpace(s) == ""
	c.Hidden = hidden && !blank
	x, y := c.X+c.DX/2+c.UX/3, c.Y+c.DY/2+c.UY/3
	if !(size > 0 && size < maxNumber && x >= 0 && y >= 0 && x <= r.w && y <= r.h) {
		return // not on the page
	}
	key := place{int32(c.X), int32(c.Y)}
	if !blank && r.again(&c, key, size) {
		r.end, r.has = end, true
		return
	}
	if n := len(r.out); n > 0 && r.has {
		c.Break = gap(&r.out[n-1], &c, r.end)
	}
	r.end, r.has = end, true
	if !blank {
		r.seen[key] = append(r.seen[key], int32(len(r.out)))
	}
	r.out = append(r.out, c)
}

// again reports that the same character is there already.
func (r *reader) again(c *Char, key place, size float64) bool {
	near := 0.12 * size
	reach := int32(min(math.Ceil(near), 3))
	for x := key.x - reach; x <= key.x+reach; x++ {
		for y := key.y - reach; y <= key.y+reach; y++ {
			for _, i := range r.seen[place{x, y}] {
				o := &r.out[i]
				if o.Text != c.Text || math.Hypot(float64(o.X-c.X), float64(o.Y-c.Y)) > near {
					continue
				}
				far := func(a, b float32) bool { return math.Abs(float64(a-b)) > 0.2*size }
				if !far(o.UX, c.UX) && !far(o.UY, c.UY) && !far(o.DX, c.DX) && !far(o.DY, c.DY) {
					o.Hidden = o.Hidden && c.Hidden
					return true
				}
			}
		}
	}
	return false
}

func (c *Char) size() float64 { return math.Hypot(float64(c.UX), float64(c.UY)) }

// gap says what lies between two characters that follow each other in the
// file; the first one leaves off at end.
func gap(a, b *Char, end point) byte {
	x, y := float64(b.X)-end.x, float64(b.Y)-end.y
	m, n := a.size(), b.size()
	ux, uy := float64(b.UX)/n, float64(b.UY)/n
	turn := (float64(a.UX)*ux + float64(a.UY)*uy) / m
	up := x*ux + y*uy
	along := math.Sqrt(max(x*x+y*y-up*up, 0))
	if float64(b.DX)*x+float64(b.DY)*y < 0 {
		along = -along
	}
	size := max(m, n)
	switch {
	case turn < 0.95 || math.Abs(up) > 0.6*size || along < -0.6*size:
		return '\n'
	case along > 0.17*size:
		return ' '
	}
	return 0
}

// Join is the text of characters that follow each other on a page.
func Join(chars []Char) string {
	var b strings.Builder
	space := true
	for i := range chars {
		c := &chars[i]
		blank := strings.TrimSpace(c.Text) == ""
		if i > 0 && (c.Break == '\n' || c.Break == ' ' && !space && !blank) {
			b.WriteByte(c.Break)
		}
		b.WriteString(c.Text)
		space = blank
	}
	return b.String()
}

// Folded is the text as Find looks at it: small letters, one space for any
// gap, and one character for those that look the same (micro and mu, ohm and
// omega, hyphens and minus). at has the character that each byte comes from.
func Folded(chars []Char) (s string, at []int32) {
	var b strings.Builder
	space := true
	put := func(r rune, i int) {
		if r == ' ' && space {
			return
		}
		space = r == ' '
		b.WriteRune(r)
		for len(at) < b.Len() {
			at = append(at, int32(i))
		}
	}
	for i := range chars {
		if i > 0 && chars[i].Break != 0 {
			put(' ', i)
		}
		for _, r := range chars[i].Text {
			fold(r, func(r rune) { put(r, i) })
		}
	}
	return b.String(), at
}

// FoldQuery is Folded for what is looked for.
func FoldQuery(q string) string {
	var b strings.Builder
	for _, r := range strings.Join(strings.Fields(q), " ") {
		fold(r, func(r rune) { b.WriteRune(r) })
	}
	return b.String()
}

func fold(r rune, put func(rune)) {
	switch r {
	case 0xad: // a hyphen that shows only at the end of a line
		return
	case 0x2010, 0x2011, 0x2012, 0x2013, 0x2212:
		r = '-'
	case 0x2018, 0x2019, 0x2032:
		r = '\''
	case 0x201c, 0x201d, 0x2033:
		r = '"'
	case 0xb5:
		r = 0x3bc
	case 0x2126:
		r = 0x3c9
	case 0x2300, 0x2205, 0xd8: // signs for a diameter
		r = 0xf8
	case 0xfb00, 0xfb01, 0xfb02, 0xfb03, 0xfb04, 0xfb05, 0xfb06:
		for _, r := range [...]string{"ff", "fi", "fl", "ffi", "ffl", "st", "st"}[r-0xfb00] {
			put(r)
		}
		return
	}
	if unicode.IsSpace(r) || unicode.IsControl(r) {
		r = ' '
	}
	put(unicode.ToLower(r))
}

// Find are the places of a text, as ranges of characters. query is from
// FoldQuery.
func Find(chars []Char, query string) (out [][2]int) {
	if query == "" {
		return nil
	}
	s, at := Folded(chars)
	for from := 0; ; {
		i := strings.Index(s[from:], query)
		if i < 0 {
			return out
		}
		i += from
		out = append(out, [2]int{int(at[i]), int(at[i+len(query)-1]) + 1})
		from = i + len(query)
	}
}

// seen reports that a character leaves something on the page. Some files have
// the page as outlines or as a picture and text that draws nothing over it,
// which may say something else. Text under other things counts as seen.
func (p *Painter) seen(f *textFont, c char, st *look) bool {
	switch st.mode & 3 {
	case 0:
		if st.fa <= 0 {
			return false
		}
	case 1:
		if st.la <= 0 {
			return false
		}
	case 2:
		if st.fa <= 0 && st.la <= 0 {
			return false
		}
	case 3:
		return false
	}
	if st.clip.box.Empty() {
		return false
	}
	empty, known := f.empty[c.code]
	if !known {
		empty = p.empty(f, c)
		if f.empty == nil {
			f.empty = map[int]bool{}
		}
		f.empty[c.code] = empty
	}
	return !empty
}

// empty reports that the glyph of a character has nothing to draw.
func (p *Painter) empty(f *textFont, c char) bool {
	if f.procs != nil {
		s, ok := p.doc.Resolve(f.procs[f.names[c.code]]).(*Stream)
		if !ok {
			return false // a box stands for it
		}
		data, err := s.Decode()
		if err != nil {
			return false
		}
		for scan := newScanner(data, p.doc); ; {
			o, ok := scan.next()
			if !ok {
				return true
			}
			switch o.name {
			case "f", "F", "f*", "B", "B*", "b", "b*", "S", "s", "sh", "Do", "INLINE_IMAGE", "Tj", "TJ", "'", "\"":
				return false
			}
		}
	}
	if f.file == nil || f.pick == nil {
		return false
	}
	gid := f.pick(c)
	if gid <= 0 || gid >= f.file.n {
		return false // another font or a box stands for it
	}
	steps, ok := f.file.glyph(gid)
	return ok && len(steps) == 0
}

// says is what a code of the font means, Unknown if that isn't certain.
func (f *textFont) says(c char) string {
	r := f.shown(c.code)
	if r == 0 {
		if s := f.several[c.code]; s != "" {
			return s
		}
		r = f.said[c.code]
	}
	switch {
	case r == 0 && c.space:
		return " "
	case r == 0 || !utf8.ValidRune(r) || r >= 0xe000 && r <= 0xf8ff:
		return Unknown
	}
	return string(r)
}
