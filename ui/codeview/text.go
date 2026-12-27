package codeview

import (
	"bytes"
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
func Binary(head []byte) bool {
	if bytes.HasPrefix(head, []byte{0xff, 0xfe}) || bytes.HasPrefix(head, []byte{0xfe, 0xff}) {
		return false // UTF-16
	}
	return bytes.IndexByte(head[:min(len(head), 8192)], 0) >= 0
}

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
