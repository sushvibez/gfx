// Package table shows CSV and TSV files in a workbench:
//
//	workbench.FileTool(table.Viewer(nil))
//
// Rows can be sorted and filtered, and cells copied. That changes what is
// seen and never the file. Cells show the file's own text.
package table

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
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
			v := &view{s: d.Shell, ctx: d.Context, path: d.Path, by: -1, q: ui.NewInput(""), pointer: pointer{edge: -1, hit: -1},
				how: Options{Tabs: !strings.EqualFold(filepath.Ext(d.Path), ".csv")}}
			if kinds != nil {
				if v.kinds = kinds(); v.kinds.Choice != nil {
					v.choice = v.kinds.Choice(v.path)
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
			return v, v.Update(d.Data)
		}}
}

// view is a file. Its rows are counted as they show: 0 is the first of order.
type view struct {
	s    *workbench.Workbench
	ctx  workbench.Context
	path string

	turn    int // of reading
	loading bool
	err     string
	data    *Data
	numbers []bool  // the columns with numbers only, which stand at the right
	how     Options // what the user has chosen
	titled  bool
	title   *bool // what the user says of the first row

	order  []int32
	by     int // the column that it is sorted by, -1 for the file's order
	down   bool
	find   string
	q      *ui.InputState
	done   asked // what order is for
	busy   bool
	widths []float32
	wide   map[int]float32 // those that the user has set

	kinds  Kinds
	choice string  // the user's, for this file
	kind   *Kind   // what it shows as, nil for a plain table
	fits   []*Kind // what it could
	lacks  string  // why it is not what it is said to be
	list   List    // what kind makes of it
	want   int     // the row to choose, and one, once it is in order again

	x, y float64 // what is scrolled away
	w, h float32 // the space for the cells
	left float32 // the width of the rows' numbers
	rect ui.Rect
	picked
	pointer
}

// asked is all that the order of the rows depends on.
type asked struct {
	data *Data
	from int
	by   int
	down bool
	find string
}

// FileMoved keeps what is seen: see workbench.FileMover.
func (v *view) FileMoved(path string) { v.path = path }

// Update reads the file's new contents. What is seen stays until they are
// there.
func (v *view) Update(data []byte) error {
	o := v.how
	v.take(func() (*Data, error) { return Read(data, o) })
	return nil
}

// choose has the file read in another way. If it is being read just now, that
// follows.
func (v *view) choose(o Options) {
	was := v.how
	v.how = o
	if d := v.data; d != nil && !v.loading && o != was {
		v.take(func() (*Data, error) {
			if o.Encoding == was.Encoding {
				n := parse(d.text, d.Encoding, d.part, o)
				n.bytes = d.bytes
				return n, nil
			}
			return d.as(o)
		})
	}
}

func (v *view) take(read func() (*Data, error)) {
	v.turn++
	turn, how := v.turn, v.how
	v.loading = true
	v.s.Background(func() func() {
		d, err := read()
		var numbers []bool
		titled := false
		if err == nil {
			titled = d.Titled()
			numbers = d.Numbers(1) // the first row may be the titles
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
			if v.data == nil || v.data.Cols != d.Cols || v.data.Sep != d.Sep {
				v.by, v.down, v.wide = -1, false, map[int]float32{}
				v.picked = picked{}
				v.x, v.y = 0, 0
			}
			v.data, v.numbers, v.titled, v.widths = d, numbers, titled, nil
			if v.title != nil {
				v.titled = *v.title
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

// first is the first row that is not the titles'.
func (v *view) first() int {
	if v.titled {
		return 1
	}
	return 0
}

// sort puts the rows in the order that is asked for, one time after the
// other: while it is at work, more may be asked.
func (v *view) sort() {
	v.s.Redraw()
	if v.data == nil || v.busy {
		return
	}
	a := asked{v.data, v.first(), v.by, v.down, v.find}
	if a == v.done {
		return
	}
	v.busy = true
	v.s.Background(func() func() {
		order := a.data.Order(a.from, a.by, a.down, a.find)
		return func() {
			v.busy = false
			if v.data == nil { // closed
				return
			}
			if a.data == v.data {
				v.keep(order)
				v.done = a
				if v.want > 0 && a.find == "" {
					row := v.want - 1
					v.want = 0
					(&Table{v}).Goto(row)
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
	v.order = order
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
	v.turn++
	v.closeList()
	v.kind, v.fits = nil, nil
	v.data, v.order, v.done = nil, nil, asked{}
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
func (v *view) name(c int) string {
	if v.titled {
		if s := strings.TrimSpace(v.data.line(0, c)); s != "" {
			return s
		}
	}
	return letters(c)
}

func letters(c int) string {
	s := ""
	for c++; c > 0; c = (c - 1) / 26 {
		s = string(rune('A'+(c-1)%26)) + s
	}
	return s
}

// ---- where the cells are ------------------------------------------------------

// measure sets the columns' widths by their titles and the first rows.
func (v *view) measure(r *render.Renderer2D, f *render.Font) {
	if v.widths != nil {
		return
	}
	v.widths = make([]float32, v.data.Cols)
	for c := range v.widths {
		if w, ok := v.wide[c]; ok {
			v.widths[c] = w
			continue
		}
		w, _ := r.MeasureTextSize(f, line(v.name(c)), textPx)
		w += 14 // for the arrow of the order
		for i := v.first(); i < min(v.data.Rows(), 200) && w < usualW; i++ {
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
	x := float64(v.rect.X+v.left) - v.x
	for _, w := range v.widths[:c] {
		x += float64(w)
	}
	return float32(x)
}

// cellAt is the cell at a place of the window, or the one nearest to it.
func (v *view) cellAt(x, y float32) cell {
	row := int(math.Floor((float64(y-v.rect.Y-headH) + v.y) / rowH))
	return cell{min(max(row, 0), len(v.order)-1), v.columnAt(x)}
}

func (v *view) columnAt(x float32) int {
	at := v.colAt(0)
	for c, w := range v.widths {
		if at += w; x < at {
			return c
		}
	}
	return len(v.widths) - 1
}

// edgeAt is the column whose right edge is at a place in the titles, or -1.
func (v *view) edgeAt(x, y float32) int {
	if y < v.rect.Y || y >= v.rect.Y+headH || x < v.rect.X+v.left || x >= v.rect.X+v.rect.W {
		return -1
	}
	at := v.colAt(0)
	for c, w := range v.widths {
		if at += w; math.Abs(float64(x-at)) <= 4 {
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
	x := 0.0
	for _, w := range v.widths[:v.to.col] {
		x += float64(w)
	}
	v.x = max(v.x, x+float64(v.widths[v.to.col])+barRoom-float64(v.w))
	v.x = min(v.x, x) // its beginning counts more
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
		if v.on {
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
	r.PushClip(rect.X+v.left, rect.Y+headH, v.w, v.h)
	a, b := v.block()
	x := v.colAt(0)
	for col, w := range v.widths {
		if x+w > rect.X+v.left && x < rect.X+rect.W {
			for i := from; i < to; i++ {
				y := top(i)
				if v.on && i >= a.row && i <= b.row && col >= a.col && col <= b.col {
					r.FillRect(x, y, w, rowH, c.RowFocus)
				}
				s := v.data.line(int(v.order[i]), col)
				if s == "" {
					continue
				}
				s, n := fit(r, f, s, w-2*cellPad)
				tx := x + cellPad
				if v.numbers[col] {
					tx = x + w - cellPad - n
				}
				r.DrawTextSize(f, tx, y+(rowH-th)/2, s, c.Text, textPx)
			}
			r.FillRect(x+w-1, rect.Y+headH, 1, min(v.h, top(to)-rect.Y-headH), c.Line)
		}
		x += w
	}
	for i := from; i < to; i++ {
		r.FillRect(rect.X+v.left, top(i)+rowH-1, min(v.w, x-rect.X-v.left), 1, c.Line)
	}
	if v.on && v.to.row >= from && v.to.row < to {
		r.Quad(v.colAt(v.to.col), top(v.to.row), v.widths[v.to.col]-1, rowH-1, ui.RGBA{}, 0, 1, c.Accent)
	}
	r.PopClip()

	// The rows' numbers: the lines of the file.
	r.PushClip(rect.X, rect.Y+headH, v.left, v.h)
	r.FillRect(rect.X, rect.Y+headH, v.left, v.h, c.Back)
	for i := from; i < to; i++ {
		row := int(v.order[i])
		s, col := fmt.Sprint(v.data.Line(row)), c.Faint
		if v.data.Width(row) != v.data.Usual || v.note(row) != "" {
			col = c.Yellow
			r.FillRect(rect.X, top(i), 3, rowH, c.Yellow)
		}
		n, nh := r.MeasureTextSize(f, s, 12)
		r.DrawTextSize(f, rect.X+v.left-8-n, top(i)+(rowH-nh)/2, s, col, 12)
	}
	r.PopClip()

	// The titles.
	r.FillRect(rect.X, rect.Y, rect.W, headH, c.Back)
	r.PushClip(rect.X+v.left, rect.Y, v.w, headH)
	x = v.colAt(0)
	for col, w := range v.widths {
		if x+w > rect.X+v.left && x < rect.X+rect.W {
			room := w - 2*cellPad
			if col == v.by {
				room -= 14
			}
			ink := c.Text
			if !v.titled {
				ink = c.Muted
			}
			s, n := fit(r, f, line(v.name(col)), room)
			r.DrawTextSize(f, x+cellPad, rect.Y+(headH-th)/2, s, ink, textPx)
			if col == v.by {
				arrow(r, x+cellPad+n+8, rect.Y+headH/2, v.down, c.Text)
			}
			r.FillRect(x+w-1, rect.Y+6, 1, headH-12, c.Outline)
		}
		x += w
	}
	r.PopClip()
	r.FillRect(rect.X, rect.Y+headH-1, rect.W, 1, c.Outline)
	r.FillRect(rect.X+v.left-1, rect.Y, 1, rect.H, c.Outline)
	v.drawBars(r)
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
	case v.data == nil && v.loading:
		return v.s.Empty("Reading "+filepath.Base(v.path)+"...", "", "", nil)
	case v.data == nil:
		return v.s.Empty("The table can't be shown.", v.err, "", nil)
	}
	name := fmt.Sprintf("Table, %s, %s", count(v.data.Rows()-v.first(), "row"), count(v.data.Cols, "column"))
	at, note := "", ""
	if v.on && v.to.row < len(v.order) {
		row := int(v.order[v.to.row])
		at = fmt.Sprintf("%s, line %d: %s", v.name(v.to.col), v.data.Line(row), v.data.line(row, v.to.col))
		note = v.note(row)
	}
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().
		Access(ui.Access{Role: ui.RoleTable, Name: name, Description: at, Checked: -1, Expanded: -1}).
		Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	if v.edge >= 0 || v.drag == dragEdge {
		box.Cursor(app.CursorEW)
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(v.bar(c))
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
		col.Children(ui.Div().Row().CrossFill().H(24).PadXY(10, 0).Gap(6).ItemsCenter().BorderBottom(1, c.Line).
			Children(workbench.Icon("warning", 14, c.Yellow), v.small(n, c.Text).Truncate()))
	}
	if v.data.Rows() <= v.first() {
		return col.Children(v.s.Empty("There are no rows in it.", "", "", nil))
	}
	return col.Children(box, v.foot(c, at, note))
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
		Children(v.small(says, c.Muted), v.small(count(v.data.Cols, "column"), c.Muted))
	switch {
	case v.loading:
		foot.Children(v.small("Reading it again...", c.Muted))
	case v.err != "":
		foot.Children(v.small("Not read again: "+v.err, c.Red))
	case v.busy:
		foot.Children(v.small("Sorting...", c.Muted))
	}
	if note != "" { // it counts more than the cell, which can be seen above
		return foot.Children(workbench.Icon("warning", 14, c.Yellow), v.small(note, c.Text).Truncate())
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
	if w := v.s.PaneWidth(); w > 0 {
		field = max(min(field, w-340-wide), 80)
	}
	row := ui.Div().Row().CrossFill().H(36).PadXY(6, 0).Gap(6).ItemsCenter().BorderBottom(1, c.Line).Children(
		ui.Input(v.q, field).SizePx(13).Border(1, c.Outline).Bg(c.Panel).TextColor(c.Text).Placeholder("Only rows with...", c.Faint))
	if v.by >= 0 {
		row.Children(v.button("The file's order", false, "Sorting changes only what is seen here, not the file", func() { v.sortBy(-1, false) }))
	}
	row.Children(ui.Div().Grow())
	if kind != nil {
		row.Children(kind)
	}
	row.Children(
		v.button("Titles", v.titled, "The first row has the columns' titles", v.switchTitles),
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
	on := !v.titled
	v.title, v.titled, v.widths = &on, on, nil
	v.sort()
	v.reread()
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

func (v *view) sortBy(col int, down bool) {
	v.by, v.down = col, down
	v.sort()
}
