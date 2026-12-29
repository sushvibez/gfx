package pdf

import (
	"math"
	"strings"
)

// Want says what a font that is not in the file should look like.
type Want struct {
	Name                      string // as the file has it, without a subset's tag
	Bold, Italic, Serif, Mono bool
}

// char is one character of a string to show.
type char struct {
	code, cid int
	space     bool // a single byte 32, which word spacing applies to
}

// textFont is a font as a page uses it.
type textFont struct {
	*fontRes
	file  *fontFile // nil if there is nothing to draw with
	own   bool      // the file is the document's
	name  string
	flags int              // of its descriptor
	pick  func(c char) int // the glyph, -1 if it is not known
	codes *codeMap         // how strings are split, nil for one byte or two each

	diff   map[int]Name // the names that the document gives codes
	trust  bool         // the encoding says what the codes are
	symbol bool         // Symbol or ZapfDingbats, and not in the file
	std    bool         // the document gives no widths

	procs Dict // of a Type 3 font, by glyph name
	names map[int]Name
	m     matrix
	res   Dict
	empty map[int]bool // the codes looked at, whether they draw nothing

	down, up float64 // vertical writing: the step, and the origin above the baseline
}

// pageFont builds the font of a dictionary.
func (p *Painter) pageFont(d Dict) *textFont {
	doc := p.doc
	f := &textFont{fontRes: p.help.fontFromDict(d, "")}
	if d == nil {
		return f
	}
	sub, _ := doc.Resolve(d["Subtype"]).(Name)
	base, _ := doc.Resolve(d["BaseFont"]).(Name)
	var diff map[int]Name
	enc := doc.Resolve(d["Encoding"])
	if e, ok := enc.(Dict); ok {
		diff = p.differences(e)
	}
	if sub == "Type3" {
		f.procs, _ = doc.Resolve(d["CharProcs"]).(Dict)
		f.names, f.m = diff, p.matrixOf(d["FontMatrix"], matrix{a: 0.001, d: 0.001})
		f.res, _ = doc.Resolve(d["Resources"]).(Dict)
		return f
	}
	unknown := false // the codes are of a table that is not here
	holder := d      // what has the descriptor
	if sub == "Type0" {
		if a, ok := doc.Resolve(d["DescendantFonts"]).(Array); ok && len(a) > 0 {
			holder, _ = doc.Resolve(a[0]).(Dict)
		}
		if holder == nil {
			holder = Dict{}
		}
		if s, ok := enc.(*Stream); ok {
			f.codes = p.codeMap(s)
		} else if n, _ := enc.(Name); !strings.HasPrefix(string(n), "Identity") {
			unknown = true
			if s := string(n); strings.HasPrefix(s, "Uni") && (strings.Contains(s, "UCS2") || strings.Contains(s, "UTF16")) {
				f.toRune = nil // the codes are the text
				f.unicode = true
			}
		}
	}
	desc, _ := doc.Resolve(holder["FontDescriptor"]).(Dict)
	f.name, f.flags = string(base), intOr(doc, desc["Flags"], 0)
	data := f.ttf
	if len(data) == 0 {
		if s, ok := doc.Resolve(desc["FontFile"]).(*Stream); ok {
			data, _ = s.Decode()
		}
	}
	if len(data) > 0 {
		if file, err := readFont(data); err == nil {
			f.file, f.own = file, true
		}
	}
	f.diff = diff
	f.symbol = !f.own && isSymbolFont(base)
	named := enc
	if e, ok := enc.(Dict); ok {
		named = doc.Resolve(e["BaseEncoding"])
	}
	// Without an encoding in the file the font's own holds, which is the
	// standard one unless the font is one of symbols or is damaged.
	f.trust = named != nil || !f.own && len(data) == 0 && f.flags&4 == 0
	if a, ok := doc.Resolve(d["Widths"]).(Array); ok {
		first := intOr(doc, d["FirstChar"], 0)
		for i, o := range a {
			if w, ok := numOf(doc.Resolve(o)); ok && w == 0 {
				f.widths[first+i] = 0
			}
		}
	} else {
		f.std = sub != "Type0"
	}
	if !f.own {
		f.file = p.standIn(f.name, f.flags)
		wing := containsFold(f.name, "wingdings") || containsFold(f.name, "webdings")
		f.pick = func(c char) int {
			if f.file == nil {
				return -1
			}
			if wing {
				if g, ok := f.file.byCode[0xf000+c.code]; ok {
					return g
				}
				return -1
			}
			// Nothing if its meaning is not known: better a box than a
			// wrong letter.
			return f.file.forRune(f.shown(c.code))
		}
		return f
	}
	if sub == "Type0" {
		f.pick = p.cidPick(f.file, holder)
		if unknown {
			f.pick = func(char) int { return -1 }
		}
		if f.vertical {
			f.up, f.down = 0.88, -1
			if a, ok := doc.Resolve(holder["DW2"]).(Array); ok && len(a) == 2 {
				f.up, f.down = float64(floatOr(doc, a[0], 880))/1000, float64(floatOr(doc, a[1], -1000))/1000
			}
		}
		return f
	}
	f.pick = simplePick(f, diff, enc != nil, f.flags&4 != 0)
	return f
}

// cidPick finds the glyphs of a composite font.
func (p *Painter) cidPick(file *fontFile, holder Dict) func(char) int {
	if s, ok := p.doc.Resolve(holder["CIDToGIDMap"]).(*Stream); ok {
		if b, err := s.Decode(); err == nil {
			return func(c char) int { return be(b).u16(2 * c.cid) }
		}
	}
	if file.byCID != nil {
		return func(c char) int {
			if g, ok := file.byCID[c.cid]; ok {
				return g
			}
			return -1
		}
	}
	return func(c char) int { return c.cid }
}

// simplePick finds the glyphs of a font with one byte a character. What the
// standard asks for depends on flags that files often have wrong, so each
// way is tried in turn.
func simplePick(f *textFont, diff map[int]Name, encoded, symbolic bool) func(char) int {
	file := f.file
	named := func(c int) (int, bool) {
		if n, ok := diff[c]; ok {
			if g, ok := file.byName[string(n)]; ok {
				return g, true
			}
			if r, ok := glyphRune(n); ok {
				g := file.forRune(r)
				return g, g >= 0
			}
			if s := string(n); len(s) > 1 && s[0] == 'g' { // "g12", by number
				k := 0
				for _, d := range s[1:] {
					if d < '0' || d > '9' || k > maxGlyphs {
						return 0, false
					}
					k = k*10 + int(d-'0')
				}
				return k, true
			}
		}
		return 0, false
	}
	byText := func(c int) (int, bool) {
		g := file.forRune(f.shown(c))
		return g, g >= 0
	}
	symbols := !encoded || symbolic && len(diff) == 0
	byOwn := func(c int) (int, bool) {
		n, given := diff[c]
		known := f.trust && f.encoded[c] != 0
		if given {
			_, known = glyphRune(n)
		}
		if !symbols && c >= 32 && known {
			// The font does not have the character asked for. What it has
			// at this code is another one, but for a symbol font's.
			g, ok := file.byCode[0xf000+c]
			return g, ok
		}
		for _, k := range [4]int{c, 0xf000 + c, 0xf100 + c, 0xf200 + c} {
			if g, ok := file.byCode[k]; ok {
				return g, true
			}
		}
		g, ok := file.mac[c]
		return g, ok
	}
	order := []func(int) (int, bool){named, byText, byOwn}
	if symbols {
		order = []func(int) (int, bool){named, byOwn, byText}
	}
	return func(c char) int {
		for _, find := range order {
			if g, ok := find(c.code); ok {
				return g
			}
		}
		return -1
	}
}

// shown is the character that a code asks for, 0 if the file does not say it
// for certain: the names and the encoding of the font first, then its
// ToUnicode, which is meant for copying text.
func (f *textFont) shown(c int) rune {
	if n, ok := f.diff[c]; ok {
		if r, ok := glyphRune(n); ok {
			return r
		}
	} else if f.symbol {
		return symbolRune(f.name, c)
	} else if f.trust && !f.twoByte {
		if r := f.encoded[c]; r != 0 {
			return r
		}
	} else if f.unicode {
		return rune(c)
	}
	if f.several[c] != "" {
		return 0
	}
	return f.said[c]
}

// alike are characters that fonts have one or the other of.
var alike = map[rune]rune{
	0x2126: 0x3a9, 0x3a9: 0x2126, 0xb5: 0x3bc, 0x3bc: 0xb5, 0x2206: 0x394, 0x394: 0x2206,
	0xad: '-', 0x2010: '-', 0x2011: '-', 0xa0: ' ',
}

// forRune is the glyph of a character, -1 if the font has none.
func (f *fontFile) forRune(r rune) int {
	if r == 0 {
		return -1
	}
	if g, ok := f.byRune[r]; ok {
		return g
	}
	if a := alike[r]; a != 0 {
		if g, ok := f.byRune[a]; ok {
			return g
		}
	}
	return -1
}

func (p *Painter) differences(enc Dict) map[int]Name {
	arr, _ := p.doc.Resolve(enc["Differences"]).(Array)
	out := map[int]Name{}
	code := 0
	for _, el := range arr {
		switch v := p.doc.Resolve(el).(type) {
		case Name:
			out[code] = v
			code++
		default:
			if n, ok := numOf(v); ok {
				code = int(n)
			}
		}
	}
	return out
}

// standIn is a font for one that is not in the file.
func (p *Painter) standIn(name string, flags int) *fontFile {
	if i := strings.IndexByte(name, '+'); i >= 0 {
		name = name[i+1:]
	}
	has := func(parts ...string) bool {
		for _, s := range parts {
			if containsFold(name, s) {
				return true
			}
		}
		return false
	}
	w := Want{
		Name:   name[:min(len(name), 100)],
		Bold:   has("bold", "black", "heavy", "semibold", "demi") || flags&(1<<18) != 0,
		Italic: has("italic", "oblique") || flags&64 != 0,
		Mono:   has("courier", "mono", "consol") || flags&1 != 0,
		Serif: has("times", "serif", "roman", "georgia", "garamond", "palatino", "cambria", "book", "cmr") && !has("sans") ||
			flags&2 != 0 && !has("arial", "helvetica"),
	}
	if f, ok := p.stand[w]; ok {
		return f
	}
	var f *fontFile
	if p.opt.Font != nil {
		if b := p.opt.Font(w); b != nil {
			f, _ = readFont(b)
		}
	}
	if len(p.stand) > 200 {
		clear(p.stand)
	}
	p.stand[w] = f
	return f
}

// split is the characters of a string.
func (f *textFont) split(s String) []char {
	if f.codes != nil {
		return f.codes.split(s)
	}
	var out []char
	if f.twoByte {
		out = make([]char, 0, len(s)/2)
		for i := 0; i+1 < len(s); i += 2 {
			c := int(s[i])<<8 | int(s[i+1])
			out = append(out, char{code: c, cid: c})
		}
		return out
	}
	out = make([]char, len(s))
	for i, b := range s {
		out[i] = char{code: int(b), cid: int(b), space: b == 32}
	}
	return out
}

// codeMap is an embedded CMap: how long codes are, and which CID each is.
type codeMap struct {
	spaces [4][][2]int
	ranges [][3]int // from, to, first CID
	single map[int]int
}

func (p *Painter) codeMap(s *Stream) *codeMap {
	data, err := s.Decode()
	if err != nil {
		return nil
	}
	m := &codeMap{single: map[int]int{}}
	l := &lexer{b: data, doc: p.doc}
	var args []Object
	for l.pos < len(data) && p.doc.spend(1) {
		l.skipSpace()
		if l.pos >= len(data) {
			break
		}
		if c := data[l.pos]; c == '<' || c == '[' || c == '(' || c == '/' || c >= '0' && c <= '9' {
			o, err := l.object()
			if err != nil {
				l.pos++
				continue
			}
			args = append(args, o)
			continue
		}
		str := func(i int) (int, int) {
			s, _ := args[i].(String)
			return codeOf(s[:min(len(s), 4)]), len(s)
		}
		switch l.token() {
		case "endcodespacerange":
			for i := 0; i+1 < len(args); i += 2 {
				lo, n := str(i)
				hi, _ := str(i + 1)
				if n >= 1 && n <= 4 && len(m.spaces[n-1]) < 100 {
					m.spaces[n-1] = append(m.spaces[n-1], [2]int{lo, hi})
				}
			}
		case "endcidrange":
			for i := 0; i+2 < len(args) && len(m.ranges) < 20_000; i += 3 {
				lo, _ := str(i)
				hi, _ := str(i + 1)
				cid, _ := numOf(args[i+2])
				m.ranges = append(m.ranges, [3]int{lo, hi, int(cid)})
			}
		case "endcidchar":
			for i := 0; i+1 < len(args) && len(m.single) < maxGlyphs; i += 2 {
				c, _ := str(i)
				cid, _ := numOf(args[i+1])
				m.single[c] = int(cid)
			}
		}
		args = args[:0]
	}
	return m
}

func (m *codeMap) split(s String) []char {
	var out []char
	for i := 0; i < len(s); {
		n, code := 0, 0
	found:
		for k := range 4 {
			if i+k >= len(s) {
				break
			}
			code = code<<8 | int(s[i+k])
			for _, r := range m.spaces[k] {
				if code >= r[0] && code <= r[1] {
					n = k + 1
					break found
				}
			}
		}
		if n == 0 {
			n = min(2, len(s)-i)
			code = codeOf(s[i : i+n])
		}
		c := char{code: code, cid: m.cid(code), space: n == 1 && code == 32}
		out = append(out, c)
		i += n
	}
	return out
}

func (m *codeMap) cid(code int) int {
	if c, ok := m.single[code]; ok {
		return c
	}
	c := 0
	for _, r := range m.ranges {
		if code >= r[0] && code <= r[1] {
			c = r[2] + code - r[0]
			break
		}
	}
	if len(m.single) < 1<<18 {
		m.single[code] = c
	}
	return c
}

// outline is a glyph as a shape in pixels.
func outline(g []glyphStep, m matrix) shape {
	var out shape
	var cur []point
	end := func() {
		if len(cur) > 1 {
			out = append(out, line{pts: cur, closed: true})
		}
		cur = nil
	}
	for _, s := range g {
		switch s.op {
		case 'm':
			end()
			cur = append(cur, m.at(s.p[0].x, s.p[0].y))
		case 'l':
			if cur != nil {
				cur = append(cur, m.at(s.p[0].x, s.p[0].y))
			}
		case 'c':
			if cur != nil {
				cur = curve(cur, m.at(s.p[0].x, s.p[0].y), m.at(s.p[1].x, s.p[1].y), m.at(s.p[2].x, s.p[2].y))
			}
		}
	}
	end()
	return out
}

// Symbol's own encoding, from the codes 0x20, 0x40, 0x60, 0xa0 and 0xc0.
var symbolRows = map[int][]rune{
	0x20: []rune(" !∀#∃%&∍()∗+,−./0123456789:;<=>?"),
	0x40: []rune("≅ΑΒΧΔΕΦΓΗΙϑΚΛΜΝΟΠΘΡΣΤΥςΩΞΨΖ[∴]⊥_"),
	0x60: []rune("‾αβχδεφγηιϕκλμνοπθρστυϖωξψζ{|}∼"),
	0xa0: []rune("€ϒ′≤⁄∞ƒ♣♦♥♠↔←↑→↓°±″≥×∝∂•÷≠≡≈…⏐⎯↵"),
	0xc0: []rune("ℵℑℜ℘⊗⊕∅∩∪⊃⊇⊄⊂⊆∈∉∠∇®©™∏√⋅¬∧∨⇔⇐⇑⇒⇓"),
}

var dingbats = map[int]rune{0x33: '✓', 0x34: '✔', 0x37: '✗', 0x38: '✘', 0x48: '★', 0x6c: '●', 0x6e: '■', 0x75: '◆', 0x71: '❑'}

func symbolRune(base string, c int) rune {
	if strings.HasSuffix(base, "Dingbats") {
		return dingbats[c]
	}
	for at, row := range symbolRows {
		if c >= at && c < at+len(row) {
			return row[c-at]
		}
	}
	return 0
}

// widthEm is a character's width in ems.
func (f *textFont) widthEm(c char) float64 {
	code := c.code
	if f.twoByte {
		code = c.cid
	}
	if f.std && f.file != nil && f.file.advance != nil {
		// The table has the widths of ASCII; for the rest the stand-in's
		// are the best there is.
		r := f.shown(code)
		if w, ok := f.widths[int(r)]; ok && r < 127 && !f.own && !f.symbol {
			return float64(w) / 1000
		}
		if g := f.pick(c); g >= 0 && f.widths != nil {
			return max(0, min(f.file.advance(g), 50))
		}
	}
	w := float64(f.widthOf(code))
	if f.procs != nil {
		return max(-50, min(w*math.Abs(f.m.a), 50))
	}
	return max(-50, min(w/1000, 50))
}
