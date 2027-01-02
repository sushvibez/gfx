package table

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/ui/workbench"
)

// sheet is what a sheet of a workbook has besides its texts.
type sheet struct {
	values []float64 // beside Data.cells, NaN for what is no number
	dates  []bool    // the same: it is one
	old    bool      // they are counted from 1904
	links  map[place]xlsx.Link
	merged map[int32][]merge // the cells of a row that show as one
	again  map[place]bool    // a merged cell's text in the rows below it
	hints  []int             // numbers of rows that may have the titles
	notes  []string
	quiet  string // for the user, where nothing more is to be said

	remarks map[place]*xlsx.Note // what people have written at cells

	hold    int // columns that the file keeps in view
	paint   []xlsx.Paint
	cols    []xlsx.Span
	tops    map[place]int32 // the first row of a cell merged with those below it
	colored int             // the last row with colours, -1 for none
}

type place struct{ row, col int32 }

type merge struct{ from, to int32 } // columns, with both

// maxText is how much text a sheet makes; the file has one that stands in many
// cells only once.
const maxText = 256 << 20

// fromSheet puts a sheet into the form of a file of rows.
func fromSheet(s *xlsx.Sheet) *Data {
	s = withNotes(s)
	x := &sheet{links: map[place]xlsx.Link{}, remarks: map[place]*xlsx.Note{}, merged: map[int32][]merge{}, again: map[place]bool{}, tops: map[place]int32{}, hold: s.FrozenCols, cols: s.Cols, colored: -1, old: s.From1904}
	d := &Data{Cut: s.Cut, sheet: x}
	for _, r := range s.Rows {
		if n := len(r.Cells); n > 0 { // else it is there for a note
			d.Cols = max(d.Cols, int(r.Cells[n-1].Col)+1)
		}
	}
	noted := map[int][]int{} // the columns with notes, of a row
	for at := range s.Notes {
		d.Cols = max(d.Cols, at.Col+1)
		noted[at.Row+1] = append(noted[at.Row+1], at.Col)
	}
	below := x.merge(s, d.Cols)

	var text strings.Builder
	d.rows = append(d.rows, 0)
	for i, r := range s.Rows {
		cells := r.Cells
		if more := below[i]; more != nil {
			cells = append(slices.Clone(cells), more...)
			slices.SortStableFunc(cells, func(a, b xlsx.Cell) int { return int(a.Col - b.Col) })
			cells = slices.CompactFunc(cells, func(a, b xlsx.Cell) bool { return a.Col == b.Col })
		}
		if len(cells) == 0 {
			cells = []xlsx.Cell{{}}
		}
		last := int(cells[len(cells)-1].Col)
		if len(d.cells)+last > maxCells || text.Len() > maxText {
			d.Cut = true
			break
		}
		for c, n := 0, 0; c <= last; c++ {
			d.cells = append(d.cells, uint32(text.Len()))
			v, date := math.NaN(), false
			if int(cells[n].Col) == c {
				if k := cells[n].Kind; k == xlsx.Number || k == xlsx.Date {
					v, date = cells[n].Value, k == xlsx.Date
				}
				text.WriteString(cells[n].Text)
				if l, ok := s.Links[xlsx.Place{Row: r.Number - 1, Col: c}]; ok {
					x.links[place{int32(i), int32(c)}] = l
				}
				n = min(n+1, len(cells)-1)
			}
			x.values, x.dates = append(x.values, v), append(x.dates, date)
			text.WriteByte('\t')
		}
		d.cells = append(d.cells, uint32(text.Len()))
		x.values, x.dates = append(x.values, math.NaN()), append(x.dates, false)
		d.rows = append(d.rows, uint32(len(d.cells)))
		d.lines = append(d.lines, uint32(r.Number))
		x.paint = append(x.paint, r.Paint)
		for _, c := range noted[r.Number] {
			x.remarks[place{int32(i), int32(c)}] = s.Notes[xlsx.Place{Row: r.Number - 1, Col: c}]
		}
	}
	x.findColors(d.Cols)
	d.text = text.String()

	// What a filter's buttons or the frozen part stand on are the titles, as a
	// rule.
	for _, n := range []int{s.Filter, s.Frozen} {
		if n > 0 {
			x.hints = append(x.hints, n)
		}
	}
	if s.NoResult > 0 {
		are, them := "formulas have", "them"
		if s.NoResult == 1 {
			are, them = "formula has", "it"
		}
		x.notes = append(x.notes, fmt.Sprintf("%d %s no stored result, such as the one in %s. To get %s, open the file in a spreadsheet program and save it.", s.NoResult, are, s.First.Name(), them))
	}
	if d.Cut {
		x.notes = append(x.notes, fmt.Sprintf("The sheet is larger than what shows here: %s and up to %d columns.", count(d.Rows(), "row"), xlsx.MaxCols))
	}
	if s.NotesLost {
		x.notes = append(x.notes, "Some of the notes at cells could not be read.")
	}
	var hidden []string
	if s.HiddenRows > 0 {
		hidden = append(hidden, count(s.HiddenRows, "row"))
	}
	if s.HiddenCols > 0 {
		hidden = append(hidden, count(s.HiddenCols, "column"))
	}
	var quiet []string
	if len(hidden) > 0 {
		quiet = append(quiet, "Hidden in the file: "+strings.Join(hidden, ", "))
	}
	if s.Rules && d.Rows() > 0 {
		quiet = append(quiet, "Colours that the file sets by rules (conditional formatting) are not shown")
	}
	x.quiet = strings.Join(quiet, ". ")
	return d
}

// merge finds the cells that show as one, and what stands again in the rows
// below: texts only, as a number would count more than once.
func (x *sheet) merge(s *xlsx.Sheet, cols int) map[int][]xlsx.Cell {
	below := map[int][]xlsx.Cell{}
	work := 0
	for _, m := range s.Merged {
		from, to := int32(m.From.Col), int32(min(m.To.Col, cols-1))
		if to < from {
			continue
		}
		first, _ := slices.BinarySearchFunc(s.Rows, m.From.Row+1, func(r xlsx.Row, n int) int { return r.Number - n })
		var text *xlsx.Cell
		if first < len(s.Rows) && s.Rows[first].Number == m.From.Row+1 {
			for i := range s.Rows[first].Cells {
				if c := &s.Rows[first].Cells[i]; c.Col == from && c.Kind == xlsx.Text {
					text = c
				}
			}
		}
		for i := first; i < len(s.Rows) && s.Rows[i].Number <= m.To.Row+1; i++ {
			if work++; work > xlsx.MaxCols*1000 {
				return below
			}
			if i > first && s.Rows[first].Number == m.From.Row+1 {
				x.tops[place{int32(i), from}] = int32(first)
			}
			if to > from {
				x.merged[int32(i)] = append(x.merged[int32(i)], merge{from, to})
			}
			if text != nil && i > first && !slices.ContainsFunc(s.Rows[i].Cells, func(c xlsx.Cell) bool { return c.Col == from }) {
				below[i] = append(below[i], *text)
				x.again[place{int32(i), from}] = true
			}
		}
	}
	return below
}

// titleRows is how far from the top the titles of a sheet are looked for.
const titleRows = 20

// Head guesses which row has the columns' names, -1 for none. In a file that
// can only be the first one. In a sheet others may stand above it.
func (d *Data) Head() int {
	if d.sheet == nil {
		if d.Titled() {
			return 0
		}
		return -1
	}
	top := min(d.Rows(), titleRows)
	for _, n := range d.sheet.hints {
		for r := range top {
			if d.Line(r) == n && d.names(r, true) {
				return r
			}
		}
	}
	for r := range top {
		if d.names(r, false) {
			return r
		}
	}
	return -1
}

// names is whether a sheet's row can have the names of the columns: over
// half of those that are used below it, and no two the same. Where the file
// itself points at the row, some may be numbers, such as those of weeks.
func (d *Data) names(row int, said bool) bool {
	seen := map[string]bool{}
	texts, numbers := 0, 0
	for c := range d.Width(row) {
		s := strings.ToLower(strings.Join(strings.Fields(d.Cell(row, c)), " "))
		if s == "" {
			continue
		}
		if _, ok := d.Number(row, c); ok {
			numbers++
			continue
		}
		if texts++; seen[s] {
			return false
		}
		seen[s] = true
	}
	if texts < 2 || numbers > 0 && !said {
		return false
	}
	used := map[int]bool{}
	for r := row + 1; r < min(d.Rows(), row+1+titleRows); r++ {
		for c := range d.Width(r) {
			if d.raw(r, c) != "" {
				used[c] = true
			}
		}
	}
	return len(used) > 0 && 2*(texts+numbers) > len(used)
}

// odd is whether a row has not as many cells as most.
func (d *Data) odd(r int) bool { return d.sheet == nil && d.Width(r) != d.Usual }

// Again says that a cell only repeats the text of a merged one above it.
func (d *Data) Again(r, c int) bool {
	return d.sheet != nil && d.sheet.again[place{int32(r), int32(c)}]
}

// span is the cells that show as one with a cell.
func (d *Data) span(r, c int) (m merge, ok bool) {
	if d.sheet == nil {
		return m, false
	}
	for _, m := range d.sheet.merged[int32(r)] {
		if int(m.from) <= c && c <= int(m.to) {
			return m, true
		}
	}
	return m, false
}

// Link is where a cell leads: what a workbook says, or the cell's own text if
// that is an address.
func (d *Data) Link(r, c int) (l xlsx.Link, ok bool) {
	if d.sheet != nil {
		if l, ok = d.sheet.links[place{int32(r), int32(c)}]; ok {
			return l, true
		}
	}
	s := strings.TrimSpace(d.raw(r, c))
	if len(s) > workbench.MaxAddress || len(s) < 10 || !strings.EqualFold(s[:4], "http") {
		return l, false
	}
	if s = strings.TrimSpace(unquote(s, d.quote)); workbench.WebAddress(s) == "" {
		return l, false
	}
	return xlsx.Link{URL: s}, true
}
