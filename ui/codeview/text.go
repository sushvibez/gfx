package codeview

import (
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui/syntax"
)

// maxColoured is the size up to which a text is coloured.
const maxColoured = 8 << 20

// Text is a Source of a file's text to read. It does not change once made,
// so any goroutine may read it. A Doc is one that can be edited.
type Text struct {
	// Encoding says how the bytes were read: "UTF-8", "UTF-16" or
	// "Windows-1252".
	Encoding string

	rows
	lang   *syntax.Lang
	states []syntax.State // what each row begins in; nil for no colours
}

// Binary reports whether the start of a file is not text.
func Binary(head []byte) bool { return textbuf.Binary(head) }

// NewText reads the bytes of a file. The name decides its colours. It takes
// a while for a long one: do it on a goroutine.
func NewText(name string, data []byte) *Text {
	if len(data) > 1<<20 && !utf8.Valid(data) {
		// The end of a long file that was cut off may be half a letter.
		for n := len(data) - 1; n > len(data)-4; n-- {
			if utf8.Valid(data[:n]) {
				data = data[:n]
				break
			}
		}
	}
	s, f := textbuf.Decode(data)
	t := &Text{Encoding: f.Encoding.String(), rows: rowsOf(textbuf.Of(s)), lang: syntax.For(name, data[:min(len(data), 200)])}
	t.states = states(t.lang, t.rows)
	return t
}

// states is what each row begins in, nil where there are no colours.
func states(lang *syntax.Lang, r rows) []syntax.State {
	if lang == nil || r.text.Len() > maxColoured {
		return nil
	}
	out := make([]syntax.State, r.Rows())
	var spans []syntax.Span
	for i := range out[1:] {
		spans, out[i+1] = lang.Line(r.row(i), out[i], spans[:0])
	}
	return out
}

// Row makes it a Source, with the methods of rows.
func (t *Text) Row(i int) Row {
	r := t.plain(i)
	if t.states != nil {
		r.Spans, _ = t.lang.Line(r.Text, t.states[i], nil)
	}
	return r
}

// part is some lines of a Text.
type part struct {
	t              *Text
	from, n, width int // rows
}

// Part is the lines from..to of it, which count from 0, with their numbers and
// colours as they are there.
func (t *Text) Part(from, to int) Source {
	from = min(max(from, 0), t.Lines())
	to = min(max(to, from), t.Lines())
	at := func(line int) int {
		if line == t.Lines() {
			return t.Rows()
		}
		return t.rowOf(line)
	}
	p := &part{t: t, from: at(from), n: at(to) - at(from)}
	for i := range min(p.n, 10_000) {
		s := t.row(p.from + i)
		p.width = max(p.width, len(s)+(tabCols-1)*strings.Count(s, "\t"))
	}
	return p
}

func (p *part) Rows() int     { return p.n }
func (p *part) Row(i int) Row { return p.t.Row(p.from + i) }
func (p *part) Width() int    { return p.width }
