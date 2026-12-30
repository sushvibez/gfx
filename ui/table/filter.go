package table

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/core/dates"
	"github.com/sushvibez/gfx/core/xlsx"
)

// ---- what a column is measured by ----------------------------------------------

// scale is what the cells of a column are worth, for filters from and to.
type scale uint8

const (
	noScale scale = iota
	numbers
	days       // each day is written so that it can only be one
	dayFirst   // 3/4/2027 is in April
	monthFirst // and here in March
)

func (s scale) dates() bool { return s >= days }

// scale finds that out: most of the cells have to be numbers or dates. Dates
// that could be two days each, with nothing in the column that says which, are
// none.
func (d *Data) scale(from, c int) scale {
	all, number, date, both := 0, 0, 0, 0
	first, second := false, false // a 25/3, a 3/25
	for r := from; r < d.Rows(); r++ {
		s := key(d, r, c)
		if s == "" {
			continue
		}
		all++
		if _, ok := d.Date(r, c); ok {
			date++
		} else if _, ok := d.amount(r, c); ok {
			number++
		} else if x, ok := readDay(s); ok {
			if date++; x.Both() {
				both++
			} else {
				first, second = first || !x.OkMonth, second || !x.OkDay
			}
		}
	}
	switch {
	case 2*number > all:
		return numbers
	case 2*date <= all:
		return noScale
	case first && !second:
		return dayFirst
	case second && !first:
		return monthFirst
	case both > 0:
		return noScale
	}
	return days
}

// readDay is dates.Read, quick for what is no date.
func readDay(s string) (dates.Reading, bool) {
	if len(s) > 60 || !strings.ContainsAny(s, "0123456789") {
		return dates.Reading{}, false
	}
	return dates.Read(s)
}

// day is what a text says on that scale.
func (s scale) day(text string) (float64, bool) {
	x, ok := readDay(text)
	switch {
	case !ok || x.Both() && s == days:
		return 0, false
	case s == monthFirst && x.OkMonth || !x.OkDay:
		return float64(x.MonthFirst), x.OkMonth
	}
	return float64(x.DayFirst), true
}

// amount is a cell's number; 50% is a half, as in a workbook.
func (d *Data) amount(r, c int) (float64, bool) {
	v, ok := d.Number(r, c)
	if !ok {
		if s, percent := strings.CutSuffix(key(d, r, c), "%"); percent {
			v, ok = d.number(strings.TrimSpace(s))
			v /= 100
		}
	}
	return v, ok
}

// worth is a cell's place on the scale.
func (d *Data) worth(r, c int, s scale) (float64, bool) {
	if !s.dates() {
		return d.amount(r, c)
	}
	if t, ok := d.Date(r, c); ok {
		return float64(dates.Of(t)), true
	}
	return s.day(key(d, r, c))
}

// bound is one end of a stretch, as the user has written it.
type bound struct {
	text string
	v    float64
	on   bool
}

// bound reads one. ok is false for a text that is no place on the scale.
func (d *Data) bound(text string, s scale) (b bound, ok bool) {
	if b.text = strings.TrimSpace(text); b.text == "" {
		return b, true
	}
	if s.dates() {
		b.v, b.on = s.day(b.text)
	} else if n, percent := strings.CutSuffix(b.text, "%"); percent {
		b.v, b.on = d.number(n)
		b.v /= 100
	} else {
		b.v, b.on = d.number(n)
	}
	return b, b.on
}

// ---- the filters -----------------------------------------------------------------

// key is what makes two cells the same value: their text.
func key(d *Data, r, c int) string { return strings.TrimSpace(d.Cell(r, c)) }

// filter is what the user wants to see of a column. It is never changed: a tick
// more makes another one.
type filter struct {
	name     string // the column's title
	keys     map[string]bool
	out      bool // keys are the values that do not show, else those that do
	scale    scale
	from, to bound
}

func (f *filter) shows(key string) bool { return f == nil || f.keys[key] != f.out }

func (f *filter) within(d *Data, r, c int) bool {
	if f == nil || !f.from.on && !f.to.on {
		return true
	}
	v, ok := d.worth(r, c, f.scale)
	return ok && (!f.from.on || v >= f.from.v) && (!f.to.on || v <= f.to.v)
}

// idle is a filter that leaves everything.
func (f *filter) idle() bool {
	return f == nil || f.out && len(f.keys) == 0 && !f.from.on && !f.to.on
}

// filters are those of all columns; nil while there are none. They are never
// changed either.
type filters struct {
	data *Data // what they were made for
	cols map[int]*filter
}

func (fs *filters) of(c int) *filter {
	if fs == nil {
		return nil
	}
	return fs.cols[c]
}

// with is fs with another filter for a column.
func (fs *filters) with(d *Data, c int, f *filter) *filters {
	n := &filters{data: d, cols: map[int]*filter{}}
	if fs != nil {
		n.data = fs.data
		maps.Copy(n.cols, fs.cols)
	}
	if delete(n.cols, c); !f.idle() {
		n.cols[c] = f
	}
	if len(n.cols) == 0 {
		return nil
	}
	return n
}

// keep is whether the filters leave a row. Of the column with the list only the
// stretch counts, as the list is what the rest of its filter is chosen from.
func (fs *filters) keep(d *Data, r, list int) bool {
	if fs == nil {
		return true
	}
	for c, f := range fs.cols {
		if c != list && !f.shows(key(d, r, c)) || !f.within(d, r, c) {
			return false
		}
	}
	return true
}

// sameFor is whether two of them make the same list for a column.
func (fs *filters) sameFor(o *filters, list int) bool {
	n := func(fs *filters) (n int) {
		if fs != nil {
			for c := range fs.cols {
				n += b2i(c != list)
			}
		}
		return n
	}
	if n(fs) != n(o) {
		return false
	}
	if fs != nil {
		for c, f := range fs.cols {
			if c != list && o.of(c) != f {
				return false
			}
		}
	}
	a, b := fs.of(list), o.of(list)
	if a == nil {
		a = &filter{}
	}
	if b == nil {
		b = &filter{}
	}
	return a.from == b.from && a.to == b.to
}

// on takes them over to a file that was read again. A filter follows the title
// of its column. It ends when the column is gone or none of the values that it
// shows is there any more; ended are the names of those.
func (fs *filters) on(d *Data, from int) (now *filters, ended []string) {
	if fs == nil || fs.data == d {
		return fs, nil
	}
	now = &filters{data: d, cols: map[int]*filter{}}
	for _, c := range slices.Sorted(maps.Keys(fs.cols)) {
		f := *fs.cols[c]
		if c >= d.Cols || d.title(from-1, c) != f.name {
			at := -1
			for i := range d.Cols {
				if d.title(from-1, i) == f.name {
					if at >= 0 { // there are two
						at = -1
						break
					}
					at = i
				}
			}
			c = at
		}
		if c < 0 || now.cols[c] != nil {
			ended = append(ended, f.name)
			continue
		}
		if f.from.on || f.to.on {
			if s := d.scale(from, c); s.dates() == f.scale.dates() && s != noScale {
				f.scale = s
			} else {
				f.from, f.to = bound{}, bound{}
			}
		}
		// The texts are copied, or they would keep the old file in memory.
		keys := make(map[string]bool, len(f.keys))
		if f.out {
			for k := range f.keys {
				keys[strings.Clone(k)] = true
			}
		} else {
			for r := from; r < d.Rows() && len(keys) < len(f.keys); r++ {
				if k := key(d, r, c); f.keys[k] {
					keys[k] = true
				}
			}
		}
		gone := !f.out && len(keys) == 0 && len(f.keys) > 0
		if f.keys = keys; gone || f.idle() {
			ended = append(ended, f.name)
			continue
		}
		now.cols[c] = &f
	}
	if len(now.cols) == 0 {
		now = nil
	}
	return now, ended
}

// title is a column's name, or its letters where the file has none.
func (d *Data) title(head, c int) string {
	if head >= 0 {
		s := d.line(head, c)
		if d.sheet != nil { // there the lines of a title only save width
			s = strings.Join(strings.Fields(strings.ReplaceAll(s, "↵", " ")), " ")
		}
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return xlsx.Letters(c)
}

// ---- the values of a column ------------------------------------------------------

// value is one of them.
type value struct {
	key    string
	n      int // how many rows have it
	at     float64
	placed bool // it has a place on the scale: at
}

// values are those of a column in the rows that keep leaves, in order: what has a
// place on the scale first, the empty cells last.
func (d *Data) values(from, c int, keep func(r int) bool) ([]value, scale) {
	s := d.scale(from, c)
	at := map[string]int{}
	var out []value
	for r := from; r < d.Rows(); r++ {
		if !keep(r) {
			continue
		}
		k := key(d, r, c)
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			x := value{key: k}
			if s != noScale {
				x.at, x.placed = d.worth(r, c, s)
			}
			out = append(out, x)
		}
		out[i].n++
	}
	slices.SortFunc(out, func(a, b value) int {
		if a.key == "" || b.key == "" {
			return cmp.Compare(b2i(a.key == ""), b2i(b.key == ""))
		}
		if a.placed != b.placed {
			return b2i(b.placed) - b2i(a.placed)
		}
		if a.placed {
			if n := cmp.Compare(a.at, b.at); n != 0 {
				return n
			}
		}
		return Natural(a.key, b.key)
	})
	return out, s
}
