package table

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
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
	part  bool     // text is only the beginning of the file
	rows  []uint32 // where a row begins in cells; one more at the end
	cells []uint32 // where a cell begins in text, and for each row where the one after its last would
	lines []uint32 // the line of the file that a row begins at, from 1
}

var errBinary = errors.New("it is not made of text")

// Read reads a file. sep is what stands between the cells, 0 to find that
// out; tabs says that the file's name speaks for tabs.
func Read(data []byte, sep byte, tabs bool) (*Data, error) {
	return readPart(data, maxFile, sep, tabs)
}

func readPart(data []byte, limit int, sep byte, tabs bool) (*Data, error) {
	part := len(data) >= limit
	if part { // without the last line, which may be cut, and in the middle of a letter
		data = data[:limit]
		data = data[:bytes.LastIndexByte(data, '\n')+1]
	}
	text, enc, err := decode(data)
	if err != nil {
		return nil, err
	}
	return parse(text, enc, part, sep, tabs), nil
}

// parse: part is that the text is not all of the file.
func parse(text, enc string, part bool, sep byte, tabs bool) *Data {
	d := &Data{Encoding: enc, text: text, part: part, Cut: part}
	from := 0
	// Spreadsheets may say it themselves, in a line that is no row.
	if l, _, _ := strings.Cut(text, "\n"); len(l) < 8 {
		if s := strings.TrimSuffix(l, "\r"); len(s) == 5 && strings.EqualFold(s[:4], "sep=") {
			from = min(len(l)+1, len(text))
			if sep == 0 {
				sep = s[4]
			}
		}
	}
	if sep == 0 {
		sep = separator(text[from:], tabs)
	}
	d.Sep = sep
	d.split(from, maxRows)
	d.count()
	return d
}

// decode makes UTF-8 of a file's bytes.
func decode(b []byte) (string, string, error) {
	switch {
	case bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}):
		b = b[3:]
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		return wide(b[2:], binary.LittleEndian), "UTF-16", nil
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		return wide(b[2:], binary.BigEndian), "UTF-16", nil
	}
	if bytes.IndexByte(b[:min(len(b), 64<<10)], 0) >= 0 {
		return "", "", errBinary
	}
	if utf8.Valid(b) {
		return string(b), "UTF-8", nil
	}
	var s strings.Builder
	s.Grow(len(b) + len(b)/8)
	for _, c := range b {
		if c >= 0x80 && c < 0xa0 {
			s.WriteRune(western[c-0x80])
		} else {
			s.WriteRune(rune(c))
		}
	}
	return s.String(), "Windows-1252", nil
}

func wide(b []byte, order binary.ByteOrder) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

// western are the characters of Windows-1252 from 0x80 on.
var western = [32]rune{0x20ac, 0xfffd, 0x201a, 0x192, 0x201e, 0x2026, 0x2020, 0x2021, 0x2c6, 0x2030, 0x160, 0x2039, 0x152, 0xfffd, 0x17d, 0xfffd,
	0xfffd, 0x2018, 0x2019, 0x201c, 0x201d, 0x2022, 0x2013, 0x2014, 0x2dc, 0x2122, 0x161, 0x203a, 0x153, 0xfffd, 0x17e, 0x178}

// separator is the one that most rows of the beginning agree on.
func separator(text string, tabs bool) byte {
	best, most := byte(','), 0.0
	if tabs {
		best = '\t'
	}
	for _, sep := range []byte{',', ';', '\t', '|'} {
		d := &Data{Sep: sep, text: text[:min(len(text), 256<<10)]}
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
	if at < len(s) && s[at] == '"' {
		from := *line
		for i := at + 1; ; i++ {
			n := strings.IndexByte(s[i:], '"')
			if n < 0 {
				if d.Open == 0 {
					d.Open = int(from)
				}
				*line += uint32(strings.Count(s[i:], "\n"))
				return len(s)
			}
			*line += uint32(strings.Count(s[i:i+n], "\n"))
			if i += n; i+1 < len(s) && s[i+1] == '"' {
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
func (d *Data) Cell(r, c int) string { return unquote(d.raw(r, c)) }

// line is a cell in one line, and not all of a very long one.
func (d *Data) line(r, c int) string {
	s := d.raw(r, c)
	return line(unquote(s[:min(len(s), 2*most+8)]))
}

// raw is a cell with its quotes.
func (d *Data) raw(r, c int) string {
	if r < 0 || c < 0 || r >= d.Rows() || c >= d.Width(r) {
		return ""
	}
	i := int(d.rows[r]) + c
	return d.text[d.cells[i]:min(int(d.cells[i+1])-1, len(d.text))]
}

func unquote(s string) string {
	if s == "" || s[0] != '"' {
		return s
	}
	s = s[1:]
	// What follows the closing quote belongs to the cell too, wrong as it is.
	if s != "" && strings.IndexByte(s, '"') == len(s)-1 {
		return s[:len(s)-1]
	}
	var b strings.Builder
	for in := true; s != ""; {
		n := strings.IndexByte(s, '"')
		if !in || n < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:n])
		if s = s[n+1:]; s != "" && s[0] == '"' {
			b.WriteByte('"')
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

// Numbers says for each column whether it has numbers and nothing else, from a
// row on; empty cells don't count.
func (d *Data) Numbers(from int) []bool {
	some, other := make([]bool, d.Cols), make([]bool, d.Cols)
	for r := from; r < d.Rows(); r++ {
		for c := range d.Width(r) { // only the cells that are there
			if other[c] {
				continue
			}
			if s := strings.TrimSpace(d.Cell(r, c)); s != "" {
				_, number := d.number(s)
				some[c], other[c] = number, !number
			}
		}
	}
	return some
}

// Order are the rows from a row on that have a text in them, in the order of
// a column, -1 for the file's own. Empty cells come last either way.
func (d *Data) Order(from, by int, down bool, find string) []int32 {
	find = strings.ToLower(strings.TrimSpace(find))
	var out []int32
	for r := from; r < d.Rows(); r++ {
		if find == "" || d.has(r, find) {
			out = append(out, int32(r))
		}
	}
	if by < 0 {
		return out
	}
	type key struct {
		s string
		v float64
	}
	numbers := by < d.Cols && d.Numbers(from)[by]
	keys := make(map[int32]key, len(out))
	for _, r := range out {
		k := key{s: strings.TrimSpace(d.Cell(int(r), by))}
		if numbers {
			k.v, _ = d.number(k.s)
		}
		keys[r] = k
	}
	slices.SortStableFunc(out, func(a, b int32) int {
		x, y := keys[a], keys[b]
		if x.s == "" || y.s == "" {
			return cmp.Compare(b2i(x.s == ""), b2i(y.s == ""))
		}
		n := 0
		if numbers {
			n = cmp.Compare(x.v, y.v)
		} else {
			n = Natural(x.s, y.s)
		}
		if down {
			return -n
		}
		return n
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
