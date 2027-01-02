// Package table shows CSV and TSV files and workbooks in a workbench:
//
//	workbench.FileTool(table.Viewer(nil), table.Books(nil))
//
// Rows can be sorted, by two columns, and filtered, columns hidden, and cells
// copied. That changes what is seen and never the file. Cells show the file's own text, in a workbook as
// it is formatted there.
package table

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
	"github.com/sushvibez/gfx/ui/workbench"
)

const (
	rowH    = 26
	headH   = 28
	barRoom = 12 // for the scrollbars
	cellPad = 8
	textPx  = 13
	minW    = 36
	usualW  = 360  // a column is not made wider than this by itself
	most    = 2000 // letters of a cell that are looked at for drawing
)

// Viewer is what to give to workbench.FileTool. kinds, which may be nil, is
// asked for each file that is opened what it may be beside a table.
func Viewer(kinds func() Kinds) workbench.Viewer {
	return workbench.Viewer{Name: "table", Exts: []string{".csv", ".tsv", ".tab"}, Raw: true,
		New: func(d workbench.Document) (workbench.DocumentView, error) {
			v := newView(d.Context, d.Path, "", kinds)
			v.how.Tabs = !strings.EqualFold(filepath.Ext(d.Path), ".csv")
			return v, v.Update(d.Data)
		}}
}

func newView(ctx workbench.Context, path, sheet string, kinds func() Kinds) *view {
	v := &view{s: ctx.Shell, ctx: ctx, path: path, sheet: sheet, head: -1, by: -1, q: ui.NewInput(""), pointer: pointer{edge: -1, hit: -1}}
	if kinds != nil {
		if v.kinds = kinds(); v.kinds.Choice != nil {
			v.choice = v.kinds.Choice(path, sheet)
		}
	}
	v.q.OnEdit(func(s string) { v.find = s; v.sort() })
	v.q.OnSubmit(func(string) { v.leave() })
	v.q.OnCancel(func() {
		if v.find != "" {
			v.q.SetText("")
			v.find = ""
			v.sort()
		}
		v.leave()
	})
	return v
}

// view is a file. Its rows are counted as they show: 0 is the first of order.
type view struct {
	s    *workbench.Workbench
	ctx  workbench.Context
	path string

	// Of a workbook, where a view is one sheet.
	sheet  string            // its name
	other  bool              // it is not the first
	reload func()            // reads it again after Cancel
	within func(link string) // goes to a place in the workbook
	seek   *xlsx.Place       // where to go once it is read

	turn    int // of reading
	stop    context.CancelFunc
	loading bool
	err     string
	data    *Data
	numbers []bool  // the columns with numbers only, which stand at the right
	how     Options // what the user has chosen
	head    int     // the row with the titles, -1 for none
	said    int     // the line of the user's choice for them, -1 for none, 0 without one

	order  []int32
	orders int // counts them
	added  summed
	by     int // the column that it is sorted by, -1 for the file's order
	down   bool
	then   int // the column for rows that are equal in it, and one; 0 for none
	find   string
	q      *ui.InputState
	done   asked // what order is for
	noted  noted // where the notes have what is looked for
	busy   bool
	widths []float32
	wide   map[int]float32 // those that the user has set
	hold   int             // columns that stay in view, and one; 0: as the file says
	hidden map[int]bool    // columns that the user has taken out of view

	thenDown bool

	white   bool // without the file's colours
	shades  map[shadeKey]shades
	shadeOf workbench.Colors

	kinds   Kinds
	choice  string  // the user's, for this file
	kind    *Kind   // what it shows as, nil for a plain table
	fits    []*Kind // what it could
	lacks   string  // why it is not what it is said to be
	list    List    // what kind makes of it
	only    *only   // the rows that list wants to show, nil for all
	filters *filters
	pick    *pick // the open list of a column's values
	want    int   // the row to choose, and one, once it is in order again
	wantCol int   // its cell, -1 for all of it

	x, y float64 // what is scrolled away
	w, h float32 // the space for the cells
	left float32 // the width of the rows' numbers
	rect ui.Rect
	tip  tip
	pin  *pinned // the open note; nil without one
	picked
	pointer
}

// asked is all that the order of the rows depends on.
type asked struct {
	data *Data
	from int
	by   int
	down bool
	then int
	find string
	only *only

	thenDown bool
	filters  *filters
}

// FileMoved keeps what is seen: see workbench.FileMover.
func (v *view) FileMoved(path string) { v.path = path }

// Update reads the file's new contents. What is seen stays until they are
// there.
func (v *view) Update(data []byte) error {
	o := v.how
	v.take(func(context.Context) (*Data, error) { return Read(data, o) })
	return nil
}

// choose has the file read in another way. If it is being read just now, that
// follows.
func (v *view) choose(o Options) {
	was := v.how
	v.how = o
	if d := v.data; d != nil && !v.loading && o != was {
		v.take(func(context.Context) (*Data, error) {
			if o.Encoding == was.Encoding {
				n := parse(d.text, d.Encoding, d.part, o)
				n.bytes = d.bytes
				return n, nil
			}
			return d.as(o)
		})
	}
}

func (v *view) take(read func(context.Context) (*Data, error)) {
	v.end()
	turn, how := v.turn, v.how
	ctx, stop := context.WithCancel(context.Background())
	v.stop, v.loading = stop, true
	v.s.Background(func() func() {
		defer stop()
		d, err := read(ctx)
		var numbers []bool
		head := -1
		if err == nil {
			head = d.Head()
			numbers = d.Numbers(max(head, 0) + 1) // the first row may be the titles
		}
		return func() {
			if v.turn != turn {
				return
			}
			v.loading, v.err = false, ""
			v.s.Redraw()
			if err != nil {
				v.err = "It could not be read: " + err.Error() + "."
				return
			}
			titles := head
			if v.said < 0 {
				titles = -1
			} else if i, ok := slices.BinarySearch(d.lines, uint32(v.said)); ok {
				titles = i
			}
			if len(v.hidden) > 0 {
				v.hidden = v.hiddenIn(d, titles)
			}
			if v.data == nil || v.data.Cols != d.Cols || v.data.Sep != d.Sep {
				v.by, v.down, v.wide = -1, false, map[int]float32{}
				v.then, v.thenDown = 0, false
				v.picked = picked{}
				v.x, v.y, v.hold = 0, 0, 0
			}
			v.closeNote()
			v.data, v.numbers, v.head, v.widths, v.only = d, numbers, titles, nil, nil
			if v.seek != nil {
				v.goPlace(*v.seek)
			}
			v.sort()
			v.reread()
			if o := v.how; o != how { // chosen meanwhile
				v.how = how
				v.choose(o)
			}
		}
	})
}

// end stops what is being read.
func (v *view) end() {
	v.turn++
	v.loading = false
	if v.stop != nil {
		v.stop()
		v.stop = nil
	}
}

// cancel is the user's word to stop.
func (v *view) cancel() {
	v.end()
	v.err = "It was not read."
	v.s.Redraw()
}

// goPlace goes to a cell of a sheet: to the next one that there is.
func (v *view) goPlace(p xlsx.Place) {
	if v.data == nil {
		v.seek = &p
		return
	}
	v.seek = nil
	row := v.first()
	for row < v.data.Rows()-1 && v.data.Line(row) < p.Row+1 {
		row++
	}
	v.goTo(row, p.Col)
}

// first is the first row below the titles.
func (v *view) first() int { return v.head + 1 }

// sort puts the rows in the order that is asked for, one time after the
// other: while it is at work, more may be asked.
func (v *view) sort() {
	v.s.Redraw()
	if v.data == nil || v.busy {
		return
	}
	a := asked{data: v.data, from: v.first(), by: v.by, down: v.down, then: v.then, thenDown: v.thenDown, find: v.find, only: v.only, filters: v.filters}
	if a == v.done {
		return
	}
	v.busy = true
	v.s.Background(func() func() {
		fs, ended := a.filters.on(a.data, a.from)
		rows := listed{a.data, a.from, a.find, a.only, fs}
		order := a.data.order(a.from, a.sortings(), rows.keep(-1))
		in := rows.inNotes(order)
		return func() {
			v.busy = false
			if v.data == nil { // closed
				return
			}
			if a.data == v.data {
				if v.filters == a.filters {
					v.filters, a.filters = fs, fs
					v.ended(ended)
				}
				v.keep(order)
				v.done, v.noted = a, in
				v.listValues()
				if v.want > 0 && a.find == "" && a.only == nil && a.filters == nil {
					row := v.want - 1
					v.want = 0
					v.goTo(row, v.wantCol)
				}
			}
			v.sort()
		}
	})
}

// keep takes a new order. The chosen cell stays the same one of the file, if
// it is still there.
func (v *view) keep(order []int32) {
	was := int32(-1)
	if v.on && v.to.row < len(v.order) {
		was = v.order[v.to.row]
	}
	v.closeNote()
	v.order = order
	v.orders++
	if !v.on {
		v.clamp()
		return
	}
	col := min(v.to.col, max(v.data.Cols-1, 0))
	v.on = false
	for i, r := range order {
		if r == was {
			v.on, v.to = true, cell{i, col}
			v.from = v.to
			v.reveal()
			break
		}
	}
	v.clamp()
}

func (v *view) Close() error {
	v.end()
	v.closeList()
	v.kind, v.fits, v.filters, v.pick, v.pin, v.tip = nil, nil, nil, nil, nil, tip{}
	v.data, v.order, v.done, v.added, v.noted = nil, nil, asked{}, summed{}, noted{}
	return nil
}

func sepName(b byte) string {
	switch b {
	case ',':
		return "commas"
	case ';':
		return "semicolons"
	case '\t':
		return "tabs"
	case '|':
		return "bars"
	}
	return fmt.Sprintf("%q", b)
}

// name is a column's title, or its letters where the file has none.
func (v *view) name(c int) string { return v.data.title(v.head, c) }

// where is what the numbers at the left count.
func (v *view) where() string {
	if v.sheet != "" {
		return "row"
	}
	return "line"
}

// ---- where the cells are ------------------------------------------------------

// measure sets the columns' widths by their titles and the first rows.
func (v *view) measure(r *render.Renderer2D, f *render.Font) {
	if v.widths != nil {
		return
	}
	v.widths = make([]float32, v.data.Cols)
	last := min(v.data.Rows(), v.first()+200)
	// In a sheet a text by itself in its row runs on over the empty cells.
	alone := map[place]bool{}
	for i := v.first(); v.data.sheet != nil && i < last; i++ {
		at, n := 0, 0
		for c := range v.data.Width(i) {
			if v.data.raw(i, c) != "" {
				at = c
				n++
			}
		}
		if n == 1 && v.data.Cols > 1 {
			alone[place{int32(i), int32(at)}] = true
		}
	}
	for c := range v.widths {
		if v.hidden[c] {
			continue
		}
		if w, ok := v.wide[c]; ok {
			v.widths[c] = w
			continue
		}
		w, _ := r.MeasureTextSize(f, line(v.name(c)), textPx)
		w += 14 + 8 + signW // for the arrow of the order, its number and the sign of the filter
		for i := v.first(); i < last && w < usualW; i++ {
			if _, wide := v.data.span(i, c); wide || alone[place{int32(i), int32(c)}] {
				continue
			}
			n, _ := r.MeasureTextSize(f, v.data.line(i, c), textPx)
			w = max(w, n)
		}
		v.widths[c] = min(max(w+2*cellPad+2, minW), usualW)
	}
}

func (v *view) contentW() (w float64) {
	for _, x := range v.widths {
		w += float64(x)
	}
	return w
}

func (v *view) contentH() float64 { return float64(len(v.order)) * rowH }

func (v *view) clamp() {
	v.x = max(0, min(v.x, v.contentW()-float64(v.w)+barRoom))
	v.y = max(0, min(v.y, v.contentH()-float64(v.h)+barRoom))
}

// colAt is where a column begins in the window.
func (v *view) colAt(c int) float32 {
	p := part{off: v.x}
	if n, _ := v.holds(); c < n {
		p.off = 0
	}
	return v.start(p, c)
}

// cellAt is the cell at a place of the window, or the one nearest to it.
func (v *view) cellAt(x, y float32) cell {
	row := int(math.Floor((float64(y-v.rect.Y-headH) + v.y) / rowH))
	return cell{min(max(row, 0), len(v.order)-1), v.columnAt(x)}
}

func (v *view) columnAt(x float32) int {
	n, room := v.holds()
	at := v.rect.X + v.left
	if x >= at+room {
		at -= float32(v.x)
	}
	for c, w := range v.widths {
		if at += w; x < at && (c < n || x >= v.rect.X+v.left+room) {
			return c
		}
	}
	return v.step(len(v.widths)-1, -1, len(v.widths)-1)
}

// edgeAt is the column whose right edge is at a place in the titles, or -1.
func (v *view) edgeAt(x, y float32) int {
	if y < v.rect.Y || y >= v.rect.Y+headH || x < v.rect.X+v.left || x >= v.rect.X+v.rect.W {
		return -1
	}
	n, room := v.holds()
	at := v.rect.X + v.left
	border := at + room
	for c, w := range v.widths {
		if c == n {
			at -= float32(v.x)
		}
		if at += w; w > 0 && math.Abs(float64(x-at)) <= 4 && (c < n || at > border) {
			return c
		}
	}
	return -1
}

// reveal brings the chosen cell into view.
func (v *view) reveal() {
	if v.widths == nil || v.h == 0 {
		return
	}
	v.revealRow()
	n, room := v.holds()
	if v.to.col < n {
		return
	}
	x := 0.0
	for _, w := range v.widths[:v.to.col] {
		x += float64(w)
	}
	v.x = max(v.x, x+float64(v.widths[v.to.col])+barRoom-float64(v.w))
	v.x = min(v.x, x-float64(room)) // its beginning counts more
	v.clamp()
}

func (v *view) revealRow() {
	if v.widths == nil || v.h == 0 {
		return
	}
	top := float64(v.to.row) * rowH
	v.y = min(v.y, top)
	v.y = max(v.y, top+rowH+barRoom-float64(v.h))
	v.clamp()
}

// ---- drawing ---------------------------------------------------------------------

// line is a cell's text in one line.
func line(s string) string {
	if len(s) > most {
		s = strings.ToValidUTF8(s[:most], "") + "…"
	}
	if !strings.ContainsAny(s, "\r\n\t") {
		return s
	}
	return strings.NewReplacer("\r\n", " ↵ ", "\n", " ↵ ", "\r", " ↵ ", "\t", " ").Replace(s)
}

// fit shortens a text to a width.
func fit(r *render.Renderer2D, f *render.Font, s string, room float32) (string, float32) {
	w, _ := r.MeasureTextSize(f, s, textPx)
	if w <= room {
		return s, w
	}
	all := []rune(s)
	lo, hi := 0, len(all)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if n, _ := r.MeasureTextSize(f, string(all[:mid])+"…", textPx); n <= room {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	s = string(all[:lo]) + "…"
	w, _ = r.MeasureTextSize(f, s, textPx)
	return s, w
}

func (v *view) draw(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if v.data == nil || f == nil {
		return
	}
	c := v.s.Colors()
	fresh := v.widths == nil || rect != v.rect
	v.measure(r, f)
	last := 1
	if n := v.data.Rows(); n > 0 {
		last = v.data.Line(n - 1)
	}
	v.left, _ = r.MeasureTextSize(f, fmt.Sprint(last), 12)
	v.left += 18
	v.rect, v.w, v.h = rect, max(rect.W-v.left, 1), max(rect.H-headH, 1)
	if fresh {
		switch {
		case v.on && v.from.col == 0 && v.to.col == v.data.Cols-1: // whole rows: their beginning is as good
			v.revealRow()
		case v.on:
			v.reveal()
		}
		v.clamp()
	}
	_, th := r.MeasureTextSize(f, "Ag", textPx)
	r.PushClip(rect.X, rect.Y, rect.W, rect.H)
	defer r.PopClip()
	r.FillRect(rect.X, rect.Y, rect.W, rect.H, c.Panel)

	from := int(v.y / rowH)
	to := min(from+int(v.h/rowH)+2, len(v.order))
	top := func(i int) float32 { return rect.Y + headH + float32(float64(i)*rowH-v.y) }

	// The cells.
	parts := v.parts()
	for _, p := range parts {
		r.PushClip(p.x, rect.Y+headH, p.w, v.h)
		r.FillRect(p.x, rect.Y+headH, p.w, v.h, c.Panel)
		x := v.start(p, p.from)
		for col := p.from; col < p.to; col++ {
			w := v.widths[col]
			if w > 0 && x+w > p.x && x < p.x+p.w {
				for i := from; i < to; i++ {
					if back := v.shade(v.data.look(int(v.order[i]), col), v.chose(i, col)).back; back != c.Panel {
						r.FillRect(x, top(i), w, rowH, back)
					}
				}
				r.FillRect(x+w-1, rect.Y+headH, 1, min(v.h, top(to)-rect.Y-headH), c.Line)
			}
			x += w
		}
		for i := from; i < to; i++ {
			r.FillRect(p.x, top(i)+rowH-1, min(p.w, x-p.x), 1, c.Line)
		}
		for i := from; i < to; i++ {
			row := int(v.order[i])
			v.drawMerged(r, f, p, i, top(i)+(rowH-th)/2)
			x := v.start(p, p.from)
			for col := p.from; col < p.to; col++ {
				w := v.widths[col]
				if w > 0 && x+w > p.x && x < p.x+p.w {
					if _, wide := v.data.span(row, col); !wide {
						v.drawText(r, f, row, col, x, top(i)+(rowH-th)/2, w, v.chose(i, col))
						v.drawNote(r, row, col, x, top(i), w, v.shade(v.data.look(row, col), v.chose(i, col)).back)
					}
				}
				x += w
			}
		}
		if v.on && v.to.row >= from && v.to.row < to && v.widths[v.to.col] > 0 {
			r.Quad(v.start(p, v.to.col), top(v.to.row), v.widths[v.to.col]-1, rowH-1, ui.RGBA{}, 0, 1, c.Accent)
		}
		r.PopClip()
	}

	// The rows' numbers: the lines of the file.
	r.PushClip(rect.X, rect.Y+headH, v.left, v.h)
	r.FillRect(rect.X, rect.Y+headH, v.left, v.h, c.Back)
	for i := from; i < to; i++ {
		row := int(v.order[i])
		s, col := fmt.Sprint(v.data.Line(row)), c.Faint
		if v.data.odd(row) || v.note(row) != "" {
			col = c.Yellow
			r.FillRect(rect.X, top(i), 3, rowH, c.Yellow)
		}
		n, nh := r.MeasureTextSize(f, s, 12)
		r.DrawTextSize(f, rect.X+v.left-8-n, top(i)+(rowH-nh)/2, s, col, 12)
	}
	r.PopClip()

	// The titles.
	r.FillRect(rect.X, rect.Y, rect.W, headH, c.Back)
	for _, p := range parts {
		r.PushClip(p.x, rect.Y, p.w, headH)
		x := v.start(p, p.from)
		for col := p.from; col < p.to; col++ {
			w := v.widths[col]
			if w > 0 && x+w > p.x && x < p.x+p.w {
				room := w - 2*cellPad
				nth, down, by := v.placed(col)
				if v.signed(col) {
					room -= signW - 4
					v.drawSign(r, c, col, x+w, rect.Y+headH/2)
				}
				if by {
					room -= 14
				}
				if nth > 0 {
					room -= 8
				}
				ink := c.Text
				if v.head < 0 {
					ink = c.Muted
				}
				s, n := fit(r, f, line(v.name(col)), room)
				r.DrawTextSize(f, x+cellPad, rect.Y+(headH-th)/2, s, ink, textPx)
				if by {
					arrow(r, x+cellPad+n+8, rect.Y+headH/2, down, c.Text)
				}
				if nth > 0 {
					r.DrawTextSize(f, x+cellPad+n+14, rect.Y+(headH-th)/2+2, fmt.Sprint(nth), c.Muted, 10)
				}
				if v.head >= 0 {
					if n := v.data.Note(v.head, col); n != nil {
						v.drawMark(r, x+w-1, rect.Y, n, c.Back)
					}
				}
				r.FillRect(x+w-1, rect.Y+6, 1, headH-12, c.Outline)
			}
			x += w
		}
		r.PopClip()
	}
	if n, w := v.holds(); n > 0 {
		r.FillRect(rect.X+v.left+w-1, rect.Y, 1, headH+min(v.h, top(to)-rect.Y-headH), c.Outline)
	}
	if len(v.order) == 0 && v.data.Rows() > v.first() && !v.busy {
		s := "No row fits the filter."
		n, _ := r.MeasureTextSize(f, s, textPx)
		r.DrawTextSize(f, rect.X+v.left+(v.w-n)/2, rect.Y+headH+min(v.h/3, 120), s, c.Muted, textPx)
	}
	r.FillRect(rect.X, rect.Y+headH-1, rect.W, 1, c.Outline)
	r.FillRect(rect.X+v.left-1, rect.Y, 1, rect.H, c.Outline)
	v.drawBars(r)
}

// drawText writes a cell that begins at x.
func (v *view) drawText(r *render.Renderer2D, f *render.Font, row, col int, x, y, w float32, chosen bool) {
	d := v.data
	s := d.line(row, col)
	if s == "" {
		return
	}
	c := v.s.Colors()
	look := d.look(row, col)
	cell := v.shade(look, chosen)
	ink, right := cell.ink, v.numbers[col]
	if d.sheet != nil {
		_, right = d.Number(row, col)
		if d.Again(row, col) {
			if ink = c.Faint; cell.back != c.Panel && !chosen {
				ink = theme.Mix(cell.ink, cell.back, 0.35)
			}
		}
	}
	// In a chosen cell a link's colour is hard to read; the foot has the link.
	if _, ok := d.Link(row, col); ok && !chosen {
		if ink = c.Accent; cell.back != c.Panel {
			ink = theme.ReadableOn(cell.back, ink)
		}
	}
	room := w - 2*cellPad
	n, _ := r.MeasureTextSize(f, s, textPx)
	if d.sheet != nil && !right { // on over what is empty, as in a spreadsheet
		for next := col + 1; n > room && next < d.Cols && d.raw(row, next) == "" && (v.white || d.look(row, next).Fill == look.Fill); next++ {
			room += v.widths[next]
		}
	}
	if n > room {
		s, n = fit(r, f, s, room)
	}
	if right {
		x += w - 2*cellPad - n
	}
	r.DrawTextSize(f, x+cellPad, y, s, ink, textPx)
}

// drawMerged draws the merged cells of a row that shows, without the lines
// between them.
func (v *view) drawMerged(r *render.Renderer2D, f *render.Font, p part, i int, y float32) {
	row := int(v.order[i])
	if v.data.sheet == nil {
		return
	}
	a, b := v.block()
	for _, m := range v.data.sheet.merged[int32(row)] {
		x, w := v.start(p, int(m.from)), float32(0)
		for _, n := range v.widths[m.from : m.to+1] {
			w += n
		}
		if w <= 0 || x+w <= p.x || x >= p.x+p.w {
			continue
		}
		chosen := v.on && i >= a.row && i <= b.row && int(m.to) >= a.col && int(m.from) <= b.col
		top, back := v.rect.Y+headH+float32(float64(i)*rowH-v.y), v.shade(v.data.look(row, int(m.from)), chosen).back
		r.FillRect(x, top, w-1, rowH-1, back)
		v.drawText(r, f, row, int(m.from), x, y, w, chosen)
		v.drawNote(r, row, int(m.from), x, top, w, back)
	}
}

// chose is whether a cell is among the chosen ones.
func (v *view) chose(row, col int) bool {
	a, b := v.block()
	return v.on && row >= a.row && row <= b.row && col >= a.col && col <= b.col
}

func arrow(r *render.Renderer2D, x, y float32, down bool, c ui.RGBA) {
	d := float32(3)
	if down {
		d = -3
	}
	var p render.Path
	p.MoveTo(x-4, y+d)
	p.LineTo(x+4, y+d)
	p.LineTo(x, y-d)
	p.Close()
	r.FillPath(&p, c)
}

// ---- the pane --------------------------------------------------------------------

func (v *view) View() ui.Element {
	c := v.s.Colors()
	switch {
	case v.data == nil && v.loading && v.sheet != "":
		return v.s.Empty("Reading "+v.sheet+"...", "", "Cancel", v.cancel)
	case v.data == nil && v.loading:
		return v.s.Empty("Reading "+filepath.Base(v.path)+"...", "", "", nil)
	case v.data == nil && v.reload != nil:
		return v.s.Empty("The sheet does not show.", v.err, "Read it", v.reload)
	case v.data == nil:
		return v.s.Empty("The table can't be shown.", v.err, "Open in another program", func() { v.s.OpenOutside(v.path) })
	}
	name := fmt.Sprintf("Table, %s, %s", count(v.data.Rows()-v.first(), "row"), count(v.data.Cols, "column"))
	at, note := "", ""
	if v.on && v.to.row < len(v.order) {
		row := int(v.order[v.to.row])
		at = fmt.Sprintf("%s, %s %d: %s", v.name(v.to.col), v.where(), v.data.Line(row), v.data.line(row, v.to.col))
		note = v.note(row)
	}
	if s := v.sum(); s != "" && (note == "" || v.from.row != v.to.row) {
		at, note = s, ""
	}
	said := at
	for _, n := range v.chosenNotes() {
		if n.at == "" {
			said = at + ". Note: " + plain(n.note)
		}
	}
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().
		Access(ui.Access{Role: ui.RoleTable, Name: name, Description: said, Checked: -1, Expanded: -1}).
		Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	if v.edge >= 0 || v.drag == dragEdge {
		box.Cursor(app.CursorEW)
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(v.bar(c))
	if b := v.body(); b != nil {
		if head := b.Head(); head != nil {
			col.Children(head)
		}
		for _, n := range v.data.notes() {
			col.Children(v.notice(c, n))
		}
		if s := v.notedSays(); s != "" {
			col.Children(v.notice(c, s+", which do not show here. The table has them."))
		}
		return col.Children(b.Body())
	}
	for i, s := range v.above() {
		note := ""
		if i < mostAbove {
			note = v.notesIn(i)
		}
		if s == "" && note != "" { // the row is there for it
			s, note = note, ""
		}
		label := v.small(s, c.Muted)
		text := ui.Div().Row().H(23).ItemsCenter().Gap(6)
		w := v.s.PaneWidth() - 20
		if note != "" {
			text.Children(workbench.Icon("notes", 13, c.Accent))
			w -= 19
		}
		text.Children(label.Truncate())
		if w > 0 {
			label.W(w)
			if text.W(v.s.PaneWidth() - 20); note != "" || v.s.TextWidth(s)*12/13 > w {
				v.s.Tip(text, s, note)
			}
		}
		col.Children(ui.Div().Row().CrossFill().H(24).PadXY(10, 0).ItemsCenter().BorderBottom(1, c.Line).Children(text))
	}
	if v.list != nil {
		if head := v.list.Head(); head != nil {
			col.Children(head)
		}
	}
	notes := v.data.notes()
	if v.lacks != "" {
		notes = append([]string{v.lacks}, notes...)
	}
	for _, n := range notes {
		col.Children(v.notice(c, n))
	}
	if v.data.Rows() <= v.first() {
		return col.Children(v.s.Empty("There are no rows in it.", "", "", nil))
	}
	col.Children(box, v.foot(c, at, note))
	if list := v.panel(c); list != nil {
		col.Children(list)
	}
	if note := v.noteBox(c); note != nil {
		col.Children(note)
	}
	return col
}

func (v *view) notice(c workbench.Colors, s string) ui.Element {
	return ui.Div().Row().CrossFill().H(24).PadXY(10, 0).Gap(6).ItemsCenter().BorderBottom(1, c.Line).
		Children(workbench.Icon("warning", 14, c.Yellow), v.small(s, c.Text).Truncate())
}

// mostAbove is how many of the rows above the titles show in lines.
const mostAbove = 4

// above is what stands above the titles, a line for each row.
func (v *view) above() (out []string) {
	for r := range max(v.head, 0) {
		if len(out) == mostAbove {
			return append(out, fmt.Sprintf("%s more above the titles. \"Titles\" can show them all", count(v.head-r, "row")))
		}
		var cells []string
		for c := range v.data.Width(r) {
			if s := v.data.line(r, c); s != "" {
				cells = append(cells, s)
			}
		}
		out = append(out, strings.Join(cells, "   "))
	}
	return out
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", max(n, 0), one)
}

func (v *view) small(s string, c ui.RGBA) *ui.TextEl { return ui.Text(s, c).SizePx(12) }

func (v *view) foot(c workbench.Colors, at, note string) ui.Element {
	rows := v.data.Rows() - v.first()
	says := count(rows, "row")
	if n := len(v.order); n != rows {
		says = fmt.Sprintf("%d of %s", n, says)
	}
	foot := ui.Div().Row().CrossFill().H(24).PadXY(10, 0).Gap(12).ItemsCenter().BorderTop(1, c.Line).
		Children(v.small(says, c.Muted), v.colsSaid(c))
	if b := v.notedButton(c); b != nil {
		foot.Children(b)
	}
	switch {
	case v.loading:
		foot.Children(v.small("Reading it again...", c.Muted))
	case v.err != "":
		foot.Children(v.small("Not read again: "+v.err, c.Red))
	case v.busy:
		foot.Children(v.small("Sorting...", c.Muted))
	case v.data.sheet != nil && v.data.sheet.quiet != "" && at == "":
		foot.Children(v.small(v.data.sheet.quiet, c.Muted).Truncate())
	}
	if b := v.noteButton(c); b != nil {
		foot.Children(b)
	}
	if note != "" { // it counts more than the cell, which can be seen above
		return foot.Children(workbench.Icon("warning", 14, c.Yellow), v.small(note, c.Text).Truncate())
	}
	if v.on && at != "" && v.added.says == "" {
		if l, ok := v.data.Link(int(v.order[v.to.row]), v.to.col); ok { // where to, as the text may say something else
			to := l.URL
			if to == "" {
				to = l.Inside
			}
			return foot.Children(ui.Div().Role(ui.RoleLink, "Open the link").HoverBg(c.Hover).Rounded(4).PadXY(4, 2).OnClick(func() { v.follow(l) }).
				Children(v.small("Open the link", c.Accent)), v.small(line(to), c.Text).Truncate())
		}
	}
	// The whole text of the chosen cell, which the column may cut.
	return foot.Children(v.small(at, c.Text).Truncate())
}

func (v *view) button(label string, on bool, tip string, run func()) ui.Element {
	c := v.s.Colors()
	b := ui.Div().Row().H(24).PadXY(8, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press).
		OnClick(run).Role(ui.RoleButton, label)
	if on {
		b.Bg(c.RowFocus)
	}
	return v.s.Tip(b.Children(v.small(label, c.Text)), tip, "")
}

func (v *view) bar(c workbench.Colors) ui.Element {
	field := float32(200)
	kind, wide := v.kindButton()
	chip, more := v.filterChip(c)
	wide += more
	if w := v.s.PaneWidth(); w > 0 {
		field = max(min(field, w-340-wide), 80)
	}
	row := ui.Div().Row().CrossFill().H(36).PadXY(6, 0).Gap(6).ItemsCenter().BorderBottom(1, c.Line)
	says := "Only rows with..."
	if field < 150 { // that would be cut
		says = "Filter"
		field = max(field-20, 80)
		row.Children(workbench.Icon("filter", 14, c.Icon))
	}
	row.Children(ui.Input(v.q, field).SizePx(13).Border(1, c.Outline).Bg(c.Panel).TextColor(c.Text).Placeholder(says, c.Faint))
	if v.only != nil {
		x := ui.Div().Row().H(24).PadXY(8, 0).Gap(6).Rounded(5).ItemsCenter().Bg(c.RowFocus).Border(1, c.Outline).HoverBg(c.Hover).
			OnClick(func() { v.only = nil; v.sort() }).Role(ui.RoleButton, "Show all rows").
			Children(v.small(line(v.only.label), c.Text), workbench.Icon("close", 12, c.Icon))
		row.Children(v.s.Tip(x, "Show all rows", ""))
	}
	if chip != nil {
		row.Children(chip)
	}
	if v.body() != nil { // the rest is about cells
		return row.Children(ui.Div().Grow(), kind)
	}
	if v.by >= 0 {
		row.Children(v.button("The file's order", false, "Sorting changes only what is seen here, not the file", func() { v.sortBy(-1, false) }))
	}
	row.Children(ui.Div().Grow())
	if kind != nil {
		row.Children(kind)
	}
	if v.sheet != "" {
		if v.colored() {
			row.Children(v.button("Colours", !v.white, "The colours that the file has for its cells", v.switchColors))
		}
		return row.Children(v.button("Titles", v.head >= 0, "Which row has the columns' titles", v.chooseTitles))
	}
	row.Children(
		v.button("Titles", v.head >= 0, "The first row has the columns' titles", v.switchTitles),
		v.button("Cells by "+sepName(v.data.Sep), v.how.Sep != 0, "What stands between the cells", v.chooseSep),
		v.button(v.data.Encoding, v.how.Encoding != "", "Letters look wrong? Choose another encoding", v.chooseEncoding))
	return row
}

func (v *view) chooseEncoding() {
	var items []workbench.MenuItem
	add := func(label, name string) {
		items = append(items, workbench.MenuItem{Label: label, Checked: v.how.Encoding == name, Run: func() {
			o := v.how
			o.Encoding = name
			v.choose(o)
		}})
	}
	add("As the file looks", "")
	items = append(items, workbench.MenuItem{})
	for _, e := range Encodings {
		add(e+encodingHints[e], e)
	}
	v.s.OpenMenu(v.mx, v.my, items)
}

var encodingHints = map[string]string{"Windows-1252": " (Western Europe)", "Windows-1250": " (Central Europe)", "Windows-1251": " (Cyrillic)", "DOS 850": " (old programs)"}

func (v *view) switchTitles() {
	if v.head >= 0 {
		v.setTitles(-1)
	} else {
		v.setTitles(0)
	}
}

func (v *view) setTitles(row int) {
	v.said, v.head, v.widths = -1, row, nil
	if row >= 0 && row < v.data.Rows() {
		v.said = v.data.Line(row)
	}
	v.closePick()
	if fs := v.filters; fs != nil { // they stay with their columns, which have other names now
		n := &filters{data: v.data, cols: map[int]*filter{}}
		for c, f := range fs.cols {
			x := *f
			x.name = v.name(c)
			n.cols[c] = &x
		}
		v.filters = n
	}
	v.sort()
	v.reread()
}

func (v *view) chooseTitles() {
	guess := v.data.Head()
	found := "As the sheet looks: none"
	if guess >= 0 {
		found = fmt.Sprintf("As the sheet looks: row %d", v.data.Line(guess))
	}
	items := []workbench.MenuItem{
		{Label: found, Checked: v.said == 0, Run: func() { v.setTitles(guess); v.said = 0 }},
		{Label: "None", Checked: v.said < 0, Run: func() { v.setTitles(-1) }}}
	if v.on && v.to.row < len(v.order) {
		row := int(v.order[v.to.row])
		items = append(items, workbench.MenuItem{Label: fmt.Sprintf("Row %d, which is chosen", v.data.Line(row)), Run: func() { v.on = false; v.setTitles(row) }})
	}
	v.s.OpenMenu(v.mx, v.my, items)
}

// Replaced in tests.
var openURL = app.OpenURL

// follow goes where a link leads, after a click of the user.
func (v *view) follow(l xlsx.Link) {
	if l.URL == "" {
		if v.within != nil {
			v.within(l.Inside)
		}
		return
	}
	u := workbench.WebAddress(l.URL)
	if u == "" {
		v.s.Say("Only links to web pages and mail addresses open from here. This one is " + line(l.URL[:min(len(l.URL), 200)]))
		return
	}
	if err := openURL(u); err != nil {
		v.s.Say("The link can't be opened: " + err.Error())
	}
}

func (v *view) chooseSep() {
	var items []workbench.MenuItem
	add := func(label string, sep byte) {
		items = append(items, workbench.MenuItem{Label: label, Checked: v.how.Sep == sep, Run: func() {
			o := v.how
			o.Sep = sep
			v.choose(o)
		}})
	}
	add("As the file looks", 0)
	items = append(items, workbench.MenuItem{})
	for _, b := range []byte{',', ';', '\t', '|'} {
		add("Cells by "+sepName(b), b)
	}
	v.s.OpenMenu(v.mx, v.my, items)
}
