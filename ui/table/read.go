package table

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sushvibez/gfx/core/xlsx"
)

// Limits on what is read of a file. What is beyond them is said, not shown.
const (
	maxFile  = 64 << 20 // the workbench reads no more of a file that is text
	maxRows  = 500_000
	maxCols  = 1_000
	maxCells = 10_000_000
)

// Data is a file of rows of cells. The cells are the file's own text: a
// number stays as it was written.
type Data struct {
	Sep      byte   // what stands between two cells
	Encoding string // for the user: "UTF-8", "Windows-1252"
	Cols     int    // of the widest row
	Usual    int    // cells of most rows
	Odd      int    // rows with more or fewer than that
	Open     int    // the line of a quote that is never closed, 0 for none
	Cut      bool   // there is more than the limits allow

	text  string
	quote byte
	bytes []byte   // the file's own, to read it in another encoding; nil if text has them
	part  bool     // text is only the beginning of the file
	rows  []uint32 // where a row begins in cells; one more at the end
	cells []uint32 // where a cell begins in text, and for each row where the one after its last would
	lines []uint32 // the line of the file that a row begins at, from 1
	sheet *sheet   // what the sheet of a workbook has besides; nil for other files
}

// Options are how to read a file.
type Options struct {
	Sep      byte   // what stands between the cells, 0 to find that out
	Encoding string // one of Encodings, "" to find it out
	Tabs     bool   // the file's name speaks for tabs
}

// Read reads a file. It keeps data unless that is UTF-8.
func Read(data []byte, o Options) (*Data, error) { return readPart(data, maxFile, o) }

func readPart(data []byte, limit int, o Options) (*Data, error) {
	part := len(data) >= limit
	if part { // without the last line, which may be cut, and in the middle of a letter
		data = data[:limit]
		if i := bytes.LastIndexAny(data, "\r\n"); i >= 0 {
			data = data[:i+1]
		}
	}
	return readAll(data, part, o)
}

// readAll: part is that data is not all of the file.
func readAll(data []byte, part bool, o Options) (*Data, error) {
	text, enc, err := decode(data, o.Encoding)
	if err != nil {
		return nil, err
	}
	d := parse(text, enc, part, o)
	if enc != "UTF-8" { // else the text is the same bytes
		d.bytes = data
	}
	return d, nil
}

func parse(text, enc string, part bool, o Options) *Data {
	d := &Data{Encoding: enc, text: text, part: part, Cut: part}
	sep, from := o.Sep, 0
	// Spreadsheets may say it themselves, in a line that is no row.
	if l, _, _ := strings.Cut(text, "\n"); len(l) < 8 {
		if s := strings.TrimSuffix(l, "\r"); len(s) == 5 && strings.EqualFold(s[:4], "sep=") {
			from = min(len(l)+1, len(text))
			if sep == 0 {
				sep = s[4]
			}
		}
	}
	d.quote = quoteOf(text[from:])
	if sep == 0 {
		sep = separator(text[from:], d.quote, o.Tabs)
	}
	d.Sep = sep
	d.split(from, maxRows)
	d.count()
	return d
}

// as reads the same file in another way.
func (d *Data) as(o Options) (*Data, error) {
	b := d.bytes
	if b == nil {
		b = []byte(d.text)
	}
	return readAll(b, d.part, o)
}

// separator is the one that most rows of the beginning agree on.
func separator(text string, quote byte, tabs bool) byte {
	best, most := byte(','), 0.0
	if tabs {
		best = '\t'
	}
	for _, sep := range []byte{',', ';', '\t', '|'} {
		d := &Data{Sep: sep, quote: quote, text: text[:min(len(text), 256<<10)]}
		d.split(0, 200)
		n := len(d.rows) - 1
		if len(d.text) < len(text) && n > 1 {
			d.rows = d.rows[:n] // the last one may be cut
		}
		d.count()
		if d.Usual < 2 {
			continue
		}
		score := float64(len(d.rows)-1-d.Odd) / float64(len(d.rows)-1)
		if sep == '\t' && tabs {
			score += 0.5
		}
		// Of two that agree as well, the one that makes more cells.
		if score += min(float64(d.Usual), 50) / 1000; score > most {
			best, most = sep, score
		}
	}
	return best
}

// quoteOf is what is around cells: ", or ' if the first line begins with a
// cell in those and ends with one, as some programs write them.
func quoteOf(text string) byte {
	l, _, _ := strings.Cut(text, "\n")
	if l = strings.TrimSuffix(l, "\r"); len(l) < 2 || l[0] != '\'' || l[len(l)-1] != '\'' || strings.Count(l, "'")%2 == 1 {
		return '"'
	}
	if end := strings.IndexByte(l[1:], '\'') + 2; end < len(l) && !strings.ContainsRune(",;\t|", rune(l[end])) {
		return '"'
	}
	return '\''
}

// split finds the rows and cells from a place in the text on.
func (d *Data) split(at, limit int) {
	s := d.text
	d.rows, d.cells, d.lines = append(d.rows[:0], 0), d.cells[:0], d.lines[:0]
	line := uint32(1 + strings.Count(s[:at], "\n"))
	for at < len(s) {
		if len(d.lines) == limit || len(d.cells) > maxCells {
			d.Cut = true
			break
		}
		// A line with nothing in it is no row.
		if s[at] == '\n' || s[at] == '\r' {
			if s[at] == '\n' || at+1 == len(s) || s[at+1] != '\n' {
				line++
			}
			at++
			continue
		}
		d.lines = append(d.lines, line)
		for n := 1; ; n++ {
			if n <= maxCols {
				d.cells = append(d.cells, uint32(at))
			} else {
				d.Cut = true
			}
			end := d.cell(at, &line)
			more := end < len(s) && s[end] == d.Sep
			if at = end + 1; !more {
				if n <= maxCols {
					d.cells = append(d.cells, uint32(end+1))
				}
				break
			}
			if n == maxCols {
				d.cells = append(d.cells, uint32(end+1))
			}
		}
		// The end of the line: \n, \r\n or \r.
		if at-1 < len(s) && s[at-1] == '\r' && at < len(s) && s[at] == '\n' {
			at++
		}
		line++
		d.rows = append(d.rows, uint32(len(d.cells)))
	}
}

// cell returns where the cell that begins at a place ends.
func (d *Data) cell(at int, line *uint32) int {
	s := d.text
	if at < len(s) && s[at] == d.quote {
		from := *line
		for i := at + 1; ; i++ {
			n := strings.IndexByte(s[i:], d.quote)
			if n < 0 {
				if d.Open == 0 {
					d.Open = int(from)
				}
				*line += uint32(strings.Count(s[i:], "\n"))
				return len(s)
			}
			*line += uint32(strings.Count(s[i:i+n], "\n"))
			if i += n; i+1 < len(s) && s[i+1] == d.quote {
				i++
				continue
			}
			at = i + 1
			break
		}
	}
	for at < len(s) && s[at] != d.Sep && s[at] != '\n' && s[at] != '\r' {
		at++
	}
	return at
}

// count sees how many cells the rows have.
func (d *Data) count() {
	of := map[int]int{}
	for r := range d.Rows() {
		n := d.Width(r)
		of[n]++
		d.Cols = max(d.Cols, n)
	}
	d.Usual, d.Odd = 0, 0
	for n, times := range of {
		if times > of[d.Usual] || times == of[d.Usual] && n > d.Usual {
			d.Usual = n
		}
	}
	d.Odd = d.Rows() - of[d.Usual]
}

// Rows is how many rows there are.
func (d *Data) Rows() int { return max(len(d.rows)-1, 0) }

// Width is how many cells a row has.
func (d *Data) Width(r int) int { return int(d.rows[r+1]-d.rows[r]) - 1 }

// Line is the line of the file that a row begins at.
func (d *Data) Line(r int) int { return int(d.lines[r]) }

// Cell is the text of a cell, "" where a row has none.
func (d *Data) Cell(r, c int) string { return unquote(d.raw(r, c), d.quote) }

// line is a cell in one line, and not all of a very long one.
func (d *Data) line(r, c int) string {
	s := d.raw(r, c)
	return line(unquote(s[:min(len(s), 2*most+8)], d.quote))
}

// raw is a cell with its quotes.
func (d *Data) raw(r, c int) string {
	if r < 0 || c < 0 || r >= d.Rows() || c >= d.Width(r) {
		return ""
	}
	i := int(d.rows[r]) + c
	return d.text[d.cells[i]:min(int(d.cells[i+1])-1, len(d.text))]
}

func unquote(s string, quote byte) string {
	if s == "" || s[0] != quote {
		return s
	}
	s = s[1:]
	// What follows the closing quote belongs to the cell too, wrong as it is.
	if s != "" && strings.IndexByte(s, quote) == len(s)-1 {
		return s[:len(s)-1]
	}
	var b strings.Builder
	for in := true; s != ""; {
		n := strings.IndexByte(s, quote)
		if !in || n < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:n])
		if s = s[n+1:]; s != "" && s[0] == quote {
			b.WriteByte(quote)
			s = s[1:]
		} else {
			in = false
		}
	}
	return b.String()
}

// Titled guesses whether the first row has the columns' names: each has one,
// none twice, and none is a number.
func (d *Data) Titled() bool {
	if d.Rows() < 2 || d.Width(0) < d.Usual {
		return false
	}
	seen := map[string]bool{}
	for c := range d.Width(0) {
		s := strings.ToLower(strings.TrimSpace(d.Cell(0, c)))
		if s == "" && c == d.Width(0)-1 { // a separator at the end of each line
			continue
		}
		if _, number := d.number(s); s == "" || number || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

// number is what a cell is worth. A comma stands for the decimal point only
// where it does not separate the cells and has not three digits after it,
// which could be thousands.
func (d *Data) number(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" || !strings.ContainsAny(s[:1], "+-.0123456789") {
		return 0, false
	}
	if i := strings.IndexByte(s, ','); i > 0 && d.Sep != ',' && len(s)-i != 4 && !strings.Contains(s, ".") {
		s = s[:i] + "." + s[i+1:]
	}
	for _, c := range s { // neither "0x10" nor "1_000" nor "+Inf"
		if !strings.ContainsRune("+-.eE0123456789", c) {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// Number is what a cell is worth, false for one that is no number. In a
// workbook that is what the cell has and not what it shows, in days for a
// date.
func (d *Data) Number(r, c int) (float64, bool) {
	if d.sheet != nil {
		if r < 0 || c < 0 || r >= d.Rows() || c >= d.Width(r) {
			return 0, false
		}
		v := d.sheet.values[int(d.rows[r])+c]
		return v, v == v
	}
	return d.number(d.Cell(r, c))
}

// Date is the day in a cell that a workbook has a date in. In other files a
// date is a text like any other.
func (d *Data) Date(r, c int) (day time.Time, ok bool) {
	if d.sheet == nil || r < 0 || c < 0 || r >= d.Rows() || c >= d.Width(r) || !d.sheet.dates[int(d.rows[r])+c] {
		return day, false
	}
	return xlsx.Day(d.sheet.values[int(d.rows[r])+c], d.sheet.old)
}

// Numbers says for each column whether it has numbers and nothing else, from a
// row on; empty cells don't count.
func (d *Data) Numbers(from int) []bool {
	some, other := make([]bool, d.Cols), make([]bool, d.Cols)
	for r := from; r < d.Rows(); r++ {
		for c := range d.Width(r) { // only the cells that are there
			if other[c] {
				continue
			}
			if strings.TrimSpace(d.Cell(r, c)) != "" {
				_, number := d.Number(r, c)
				some[c], other[c] = number, !number
			}
		}
	}
	return some
}

// Order are the rows from a row on that have a text in them, in the order of
// a column, -1 for the file's own. Empty cells come last either way.
func (d *Data) Order(from, by int, down bool, find string) []int32 {
	var one []sorted
	if by >= 0 {
		one = []sorted{{by, down}}
	}
	return d.order(from, one, listed{data: d, find: find}.keep(-1))
}

// order is Order for the rows that keep leaves, by several columns: the next one
// counts where those before are equal.
func (d *Data) order(from int, by []sorted, keep func(r int) bool) []int32 {
	var out []int32
	for r := from; r < d.Rows(); r++ {
		if keep(r) {
			out = append(out, int32(r))
		}
	}
	if len(by) == 0 {
		return out
	}
	type key struct {
		s      string
		v      float64
		number bool
	}
	var typed []bool
	if d.sheet == nil {
		typed = d.Numbers(from)
	}
	columns := make([]map[int32]key, len(by))
	for i, one := range by {
		// A workbook says of each cell what it is, so numbers can stand before
		// the texts of the same column.
		numbers := one.by < d.Cols && (d.sheet != nil || typed[one.by])
		keys := make(map[int32]key, len(out))
		for _, r := range out {
			k := key{s: strings.TrimSpace(d.Cell(int(r), one.by))}
			if numbers {
				k.v, k.number = d.Number(int(r), one.by)
			}
			keys[r] = k
		}
		columns[i] = keys
	}
	compare := func(x, y key, down bool) int {
		if x.s == "" || y.s == "" {
			return cmp.Compare(b2i(x.s == ""), b2i(y.s == ""))
		}
		n := 0
		switch {
		case x.number && y.number:
			n = cmp.Compare(x.v, y.v)
		case x.number != y.number:
			n = b2i(y.number) - b2i(x.number)
		default:
			n = Natural(x.s, y.s)
		}
		if down {
			return -n
		}
		return n
	}
	slices.SortStableFunc(out, func(a, b int32) int {
		for i, keys := range columns {
			if n := compare(keys[a], keys[b], by[i].down); n != 0 {
				return n
			}
		}
		return 0
	})
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (d *Data) has(r int, find string) bool {
	for c := range d.Width(r) {
		if strings.Contains(strings.ToLower(d.Cell(r, c)), find) {
			return true
		}
	}
	return false
}

// Natural compares as people count: R2 comes before R10. Capitals don't
// matter unless nothing else does.
func Natural(a, b string) int {
	x, y := a, b
	for x != "" && y != "" {
		i, j := digits(x), digits(y)
		if i > 0 && j > 0 {
			p, q := strings.TrimLeft(x[:i], "0"), strings.TrimLeft(y[:j], "0")
			if n := cmp.Or(cmp.Compare(len(p), len(q)), cmp.Compare(p, q)); n != 0 {
				return n
			}
			x, y = x[i:], y[j:]
			continue
		}
		p, i := utf8.DecodeRuneInString(x)
		q, j := utf8.DecodeRuneInString(y)
		if n := cmp.Compare(unicode.ToLower(p), unicode.ToLower(q)); n != 0 {
			return n
		}
		x, y = x[i:], y[j:]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(a, b))
}

func digits(s string) int {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	return n
}

// notes say what is not as it should be.
func (d *Data) notes() (out []string) {
	if d.sheet != nil {
		return d.sheet.notes
	}
	if d.Open > 0 {
		out = append(out, fmt.Sprintf("A quote in line %d is never closed: all that follows is in one cell.", d.Open))
	}
	switch {
	case d.Odd == 1:
		out = append(out, fmt.Sprintf("1 row has more or fewer than the usual %d cells. Its number is marked.", d.Usual))
	case d.Odd > 1:
		out = append(out, fmt.Sprintf("%d rows have more or fewer than the usual %d cells. Their numbers are marked.", d.Odd, d.Usual))
	}
	if d.Cut {
		out = append(out, fmt.Sprintf("The file is larger than what shows here: %d rows of it do.", d.Rows()))
	}
	return out
}
