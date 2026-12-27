package codeview

import (
	"slices"

	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
)

// MaxRow is the longest row, in bytes: a longer line continues on the next
// row, so that no row is dear to draw, however a file was written.
const MaxRow = 4000

// rowStep is where a long line is cut, before looking for the start of a
// character up to 128 bytes back.
const rowStep = MaxRow - 128

// rows are a text's lines as they show: each a row, a long one several. It
// does not change, so any goroutine may read it.
type rows struct {
	text  textbuf.Text
	longs []long
}

// long is a line of more than one row.
type long struct{ line, row, more int }

func rowsOf(t textbuf.Text) rows {
	r := rows{text: t}
	r.longs = r.cut(0, t.Lines())
	r.number(0)
	return r
}

// cut finds the long ones among the lines from..to.
func (r *rows) cut(from, to int) []long {
	var out []long
	for _, line := range r.text.LongLines(from, to, MaxRow) {
		if n := r.text.LineEnd(line) - r.text.LineStart(line); n > MaxRow {
			out = append(out, long{line: line, more: (n - 1) / rowStep})
		}
	}
	return out
}

// number says in which rows the long lines begin, from the i-th on.
func (r *rows) number(i int) {
	for ; i < len(r.longs); i++ {
		l := &r.longs[i]
		l.row = l.line
		if i > 0 {
			p := r.longs[i-1]
			l.row = p.row + p.more + l.line - p.line
		}
	}
}

// with is the rows after the lines from..was became the lines from..now of t.
func (r rows) with(t textbuf.Text, from, was, now int) rows {
	out := rows{text: t}
	first, _ := slices.BinarySearchFunc(r.longs, from, func(l long, at int) int { return l.line - at })
	past, _ := slices.BinarySearchFunc(r.longs, was, func(l long, at int) int { return l.line - at })
	if first == 0 && past == len(r.longs) {
		out.longs = out.cut(from, now)
	} else {
		out.longs = append(slices.Clone(r.longs[:first]), out.cut(from, now)...)
		for _, l := range r.longs[past:] {
			l.line += now - was
			out.longs = append(out.longs, l)
		}
	}
	out.number(first)
	return out
}

func (r rows) Rows() int {
	n := r.text.Lines()
	if k := len(r.longs); k > 0 {
		l := r.longs[k-1]
		n += l.row + l.more - l.line
	}
	return n
}

// Lines is how many lines there are.
func (r rows) Lines() int { return r.text.Lines() }

// Width is about how many columns the widest row has.
func (r rows) Width() int { return min(r.text.Widest(), MaxRow) }

// String is the whole text.
func (r rows) String() string { return r.text.String() }

// line is the line that a row is of, and the how manieth of it.
func (r rows) line(row int) (line, part int) {
	i, ok := slices.BinarySearchFunc(r.longs, row, func(l long, at int) int { return l.row - at })
	if ok {
		return r.longs[i].line, 0
	}
	if i == 0 {
		return row, 0
	}
	l := r.longs[i-1]
	if n := row - l.row; n <= l.more {
		return l.line, n
	} else {
		return l.line + n - l.more, 0
	}
}

// rowOf is the row where a line begins; lines count from 0.
func (r rows) rowOf(line int) int {
	i, _ := slices.BinarySearchFunc(r.longs, line, func(l long, at int) int { return l.line - at })
	if i == 0 {
		return line
	}
	l := r.longs[i-1]
	return l.row + l.more + line - l.line
}

// RowOf is the row where a line starts; lines count from 1.
func (r rows) RowOf(line int) int { return r.rowOf(min(max(line, 1), r.Lines()) - 1) }

// cutAt is where the part of a line begins.
func (r rows) cutAt(line, part int) int {
	start := r.text.LineStart(line)
	if part == 0 {
		return start
	}
	at := start + part*rowStep
	from := at - 128
	s := r.text.Slice(from, at+4)
	k := 0
	for k < 3 && s[k]&0xc0 == 0x80 {
		k++
	}
	best := 128
	for best > 125 && s[best]&0xc0 == 0x80 {
		best-- // the start of a rune, if no character is found
	}
	if !ascii(s) {
		for _, b := range ui.Graphemes(s[k:]) {
			if b += k; b <= 128 && b > 32 {
				best = b
			}
		}
	}
	return from + best
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// span is where a row begins and ends in the text.
func (r rows) span(row int) (from, to int) {
	line, part := r.line(row)
	from = r.cutAt(line, part)
	if len(r.longs) > 0 {
		if i, ok := slices.BinarySearchFunc(r.longs, line, func(l long, at int) int { return l.line - at }); ok && part < r.longs[i].more {
			return from, r.cutAt(line, part+1)
		}
	}
	return from, r.text.LineEnd(line)
}

// row is a row's text, without the line's end.
func (r rows) row(i int) string { return r.text.Slice(r.span(i)) }

// plain is a row without colours.
func (r rows) plain(i int) Row {
	out := Row{Text: r.row(i)}
	if line, part := r.line(i); part == 0 {
		out.Num[0] = line + 1
	} else {
		out.Cont = true
	}
	return out
}

// offset is where a place is in the text.
func (r rows) offset(p Pos) int {
	from, to := r.span(min(max(p.Row, 0), r.Rows()-1))
	return min(from+max(p.Byte, 0), to)
}

// pos is the row of a byte of the text. Between two rows of a line it is
// the second. Within a line's end it is before that.
func (r rows) pos(at int) Pos {
	line := r.text.LineOf(at)
	row := r.rowOf(line)
	if i, ok := slices.BinarySearchFunc(r.longs, line, func(l long, at int) int { return l.line - at }); ok {
		part := min((at-r.text.LineStart(line))/rowStep+1, r.longs[i].more)
		for part > 0 && r.cutAt(line, part) > at {
			part--
		}
		row += part
	}
	from, to := r.span(row)
	return Pos{row, min(max(at, 0), to) - from}
}

// snapshot is a Source of plain rows for another goroutine.
type snapshot struct{ rows }

func (s snapshot) Row(i int) Row { return s.plain(i) }
