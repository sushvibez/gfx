package codeview

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sushvibez/gfx/ui/syntax"
)

// MaxRow is the longest row, in bytes: a longer line continues on the next
// row, so that no row is dear to draw, however a file was written.
const MaxRow = 4000

// maxColoured is the size up to which a text is coloured.
const maxColoured = 8 << 20

// Text is a Source of a file's text. It does not change once made, so any
// goroutine may read it.
type Text struct {
	// Encoding says how the bytes were read: "UTF-8", "UTF-16" or
	// "Windows-1252".
	Encoding string

	s      string
	rows   []uint32 // where each starts
	conts  []uint32 // the rows that continue a line, in order
	lang   *syntax.Lang
	states []syntax.State // what each row begins in; nil for no colours
	wide   int
}

// Binary reports whether the start of a file is not text.
func Binary(head []byte) bool {
	if bytes.HasPrefix(head, []byte{0xff, 0xfe}) || bytes.HasPrefix(head, []byte{0xfe, 0xff}) {
		return false // UTF-16
	}
	return bytes.IndexByte(head[:min(len(head), 8192)], 0) >= 0
}

// NewText reads the bytes of a file. The name decides its colours. It takes
// a while for a long one: do it on a goroutine.
func NewText(name string, data []byte) *Text {
	t := &Text{}
	t.s, t.Encoding = decode(data)
	t.rows = append(make([]uint32, 0, len(t.s)/40+1), 0)
	start := 0
	cut := func(end int) { // the line start..end in rows
		for end-start > MaxRow {
			n := start + MaxRow
			for k := 0; k < 3 && !utf8.RuneStart(t.s[n]); k++ {
				n--
			}
			t.conts = append(t.conts, uint32(len(t.rows)))
			t.rows = append(t.rows, uint32(n))
			start = n
			t.wide = MaxRow
		}
		t.wide = max(t.wide, end-start+3*strings.Count(t.s[start:end], "\t"))
	}
	for {
		n := strings.IndexByte(t.s[start:], '\n')
		if n < 0 {
			break
		}
		n += start
		cut(n)
		start = n + 1
		t.rows = append(t.rows, uint32(start))
	}
	cut(len(t.s))
	if t.lang = syntax.For(name, data[:min(len(data), 200)]); t.lang != nil && len(t.s) <= maxColoured {
		t.states = make([]syntax.State, len(t.rows))
		var spans []syntax.Span
		for i := range t.rows[1:] {
			spans, t.states[i+1] = t.lang.Line(t.row(i), t.states[i], spans[:0])
		}
	}
	return t
}

func decode(b []byte) (text, encoding string) {
	order := 0
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		b = b[3:]
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		order = 1
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		order = 2
	}
	if order > 0 {
		b = b[2:]
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i+order-1])<<0 | uint16(b[2*i+2-order])<<8
		}
		return string(utf16.Decode(u)), "UTF-16"
	}
	if utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return string(b), "UTF-8" // what is no UTF-8 in it shows as a mark
	}
	// The end of a long file that was cut off may be half a letter.
	for n := len(b) - 1; n > 1<<20 && n > len(b)-4; n-- {
		if utf8.Valid(b[:n]) {
			return string(b[:n]), "UTF-8"
		}
	}
	var out strings.Builder
	out.Grow(len(b) + len(b)/8)
	for _, c := range b {
		if c >= 0x80 && c < 0xa0 {
			out.WriteRune(cp1252[c-0x80])
		} else {
			out.WriteRune(rune(c))
		}
	}
	return out.String(), "Windows-1252"
}

var cp1252 = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

// row is a row's text, without the line's end.
func (t *Text) row(i int) string {
	from, to := int(t.rows[i]), len(t.s)
	if i+1 < len(t.rows) {
		to = int(t.rows[i+1])
	}
	s := t.s[from:to]
	if n := len(s); n > 0 && s[n-1] == '\n' {
		s = s[:n-1]
	}
	if n := len(s); n > 0 && s[n-1] == '\r' {
		s = s[:n-1]
	}
	return s
}

// Rows and Row make it a Source.
func (t *Text) Rows() int { return len(t.rows) }

func (t *Text) Row(i int) Row {
	r := Row{Text: t.row(i)}
	n, cont := slices.BinarySearch(t.conts, uint32(i))
	r.Cont = cont
	if !cont {
		r.Num[0] = i + 1 - n
	}
	if t.states != nil {
		r.Spans, _ = t.lang.Line(r.Text, t.states[i], nil)
	}
	return r
}

// Width is about how many columns the widest row has.
func (t *Text) Width() int { return t.wide }

// Lines is how many lines there are.
func (t *Text) Lines() int { return len(t.rows) - len(t.conts) }

// RowOf is the row where a line starts; lines count from 1.
func (t *Text) RowOf(line int) int {
	line = min(max(line, 1), t.Lines())
	i := line - 1
	for { // each continuation at or before it moves it down
		n, _ := slices.BinarySearch(t.conts, uint32(i+1))
		if j := line - 1 + n; j == i {
			return i
		} else {
			i = j
		}
	}
}

// String is the whole text.
func (t *Text) String() string { return t.s }
