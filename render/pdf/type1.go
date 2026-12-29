package pdf

// Type 1 fonts: a PostScript program whose second half is encrypted with a
// key that everybody knows. It is not run; the few entries that matter are
// looked up.

import (
	"bytes"
	"strconv"
)

func readType1(b []byte) (*fontFile, error) {
	b = noPFB(b)
	i := bytes.Index(b, []byte("eexec"))
	if i < 0 {
		return nil, errFont
	}
	head, body := b[:i], b[i+5:]
	for len(body) > 0 && isWhite(body[0]) {
		body = body[1:]
	}
	if len(body) < 8 {
		return nil, errFont
	}
	hex := true
	for _, c := range body[:4] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			hex = false
		}
	}
	if hex {
		body = asciiHexDecode(body)
	}
	body = decrypt(body, 55665, 4)

	m := matrix{a: 0.001, d: 0.001}
	if i := bytes.Index(head, []byte("/FontMatrix")); i >= 0 {
		l := &lexer{b: head, pos: i + len("/FontMatrix")}
		if o, err := l.object(); err == nil {
			if a, ok := o.(Array); ok && len(a) == 6 {
				var v [6]float64
				for k := range v {
					v[k], _ = numOf(a[k])
				}
				n := matrix{v[0], v[1], v[2], v[3], v[4], v[5]}
				if s := n.size(); s > 1e-7 && s < 10 {
					m = n
				}
			}
		}
	}
	lenIV := 4
	if i := bytes.Index(body, []byte("/lenIV")); i >= 0 {
		l := &lexer{b: body, pos: i + 6}
		if v, err := strconv.Atoi(l.token()); err == nil && v >= -1 && v < 100 {
			lenIV = v
		}
	}
	// program reads "<length> RD <bytes>" and leaves l behind it.
	program := func(l *lexer) (be, bool) {
		n, err := strconv.Atoi(l.token())
		if err != nil || n < 0 || n > len(l.b) {
			return nil, false
		}
		l.token() // RD or -|
		at := l.pos + 1
		if at+n > len(l.b) {
			return nil, false
		}
		l.pos = at + n
		if lenIV < 0 {
			return l.b[at : at+n], true
		}
		return decrypt(l.b[at:at+n], 4330, lenIV), true
	}
	chars := bytes.Index(body, []byte("/CharStrings"))
	if chars < 0 {
		return nil, errFont
	}
	var subrs []be
	if i := bytes.Index(body, []byte("/Subrs")); i >= 0 {
		l := &lexer{b: body, pos: i + 6}
		for l.pos < len(body) {
			t := l.token()
			if t == "" || t == "/" { // the next entry
				break
			}
			if t != "dup" {
				continue
			}
			k, err := strconv.Atoi(l.token())
			p, ok := program(l)
			if err != nil || !ok || k < 0 || k >= maxGlyphs {
				break
			}
			for len(subrs) <= k {
				subrs = append(subrs, nil)
			}
			subrs[k] = p
		}
	}
	f := &fontFile{byName: map[string]int{}, byRune: map[rune]int{}}
	var glyphs []be
	l := &lexer{b: body, pos: chars + len("/CharStrings")}
	for l.pos < len(body) && len(glyphs) < maxGlyphs {
		t := l.token()
		if t == "" || t == "end" && len(glyphs) > 0 {
			break
		}
		if t != "/" {
			continue
		}
		name := l.name()
		p, ok := program(l)
		if !ok {
			break
		}
		f.name(string(name), len(glyphs))
		glyphs = append(glyphs, p)
	}
	if len(glyphs) == 0 {
		return nil, errFont
	}
	f.n, f.zero = len(glyphs), true
	f.load = func(gid int) ([]glyphStep, bool) {
		r := &charstring{m: m, local: subrs, type1: true, left: 200_000}
		r.accent = func(code int) be {
			if code < 0 || code > 255 {
				return nil
			}
			if gid, ok := f.byRune[standardEncoding[code]]; ok {
				return glyphs[gid]
			}
			return nil
		}
		r.run(glyphs[gid], 0)
		return r.out, !r.bad
	}
	// "dup 65 /A put", as often as there are characters.
	if i := bytes.Index(head, []byte("/Encoding")); i >= 0 {
		l := &lexer{b: head, pos: i + len("/Encoding")}
		for l.pos < len(head) {
			t := l.token()
			if t == "" || t == "def" || t == "StandardEncoding" {
				break
			}
			if t != "dup" {
				continue
			}
			code, err := strconv.Atoi(l.token())
			if err != nil || l.token() != "/" {
				continue
			}
			if gid, ok := f.byName[string(l.name())]; ok {
				if f.byCode == nil {
					f.byCode = map[int]int{}
				}
				f.byCode[code] = gid
			}
		}
	}
	return f, nil
}

// decrypt undoes Type 1's encryption and drops the first bytes.
func decrypt(b []byte, key uint16, drop int) be {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ byte(key>>8)
		key = (uint16(c)+key)*52845 + 22719
	}
	return out[min(drop, len(out)):]
}

// noPFB takes the headers out that Windows' files have between their parts.
func noPFB(b []byte) []byte {
	if len(b) < 6 || b[0] != 0x80 {
		return b
	}
	var out []byte
	for len(b) >= 6 && b[0] == 0x80 && (b[1] == 1 || b[1] == 2) {
		n := int(b[2]) | int(b[3])<<8 | int(b[4])<<16 | int(b[5])<<24
		n = min(n, len(b)-6)
		out = append(out, b[6:6+n]...)
		b = b[6+n:]
	}
	return out
}
