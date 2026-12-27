// Package codeview shows long text with line numbers and colours: source to
// read (Text), a diff, or a document to edit (Doc). Only the rows in sight
// are laid out, so its cost does not grow with the text. Text can be selected
// and copied, searched (Ctrl+F, F3) and gone to by line (Ctrl+G).
//
//	v := codeview.New(codeview.Options{Style: style, Redraw: redraw})
//	v.SetSource(codeview.NewText("main.go", data))
//	... each frame: v.View()
//	... each key: v.HandleKey(ev)
//
// With a Doc the same View is an editor:
//
//	doc, err := codeview.OpenDoc("main.go", 0)
//	v.SetSource(doc)
//	... on Ctrl+S: err = doc.Save()
package codeview

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/syntax"
)

// Source is what a View shows. Any goroutine may read it: it must not
// change. A Doc does; searches read its Snapshot.
type Source interface {
	Rows() int
	Row(i int) Row
	// Width is about how many columns the widest row has.
	Width() int
}

// Mark is what a row is in a diff.
type Mark uint8

const (
	None Mark = iota
	Added
	Removed
	Hunk // a heading between parts
)

// Row is one row.
type Row struct {
	Text  string
	Spans []syntax.Span
	// Num are the numbers beside it, 0 for none. The second column shows
	// only in a Source whose Numbers is 2.
	Num  [2]int
	Mark Mark
	// Emph is what changed within the line, in bytes.
	Emph [][2]int
	// Cont: it goes on with the line of the row before.
	Cont bool
}

// Style is how it looks.
type Style struct {
	Family string  // a registered font; the interface's own without it
	Size   float64 // 13 if zero

	Back, Text, Number, Select, Found, FoundNow ui.RGBA
	Field, FieldLine, Muted                     ui.RGBA // the search field
	Bar                                         ui.RGBA // the scrollbar
	AddBack, DelBack, AddEmph, DelEmph          ui.RGBA
	HunkBack, HunkText                          ui.RGBA
	Kinds                                       [syntax.Kinds]ui.RGBA

	// For editing: the cursor (Text without it), the row it is in (nothing)
	// and a bracket with its partner (Select).
	Caret, Line, Match ui.RGBA
}

// Options configures a View.
type Options struct {
	Style  Style
	Redraw func() // asks for a frame
	// Post runs f on the UI goroutine. Nil: searching is not done in the
	// background.
	Post func(f func())
	// Menu is asked for at a right click.
	Menu func(x, y float32)
	// Copy takes copied text and Paste gives it; without them it is the
	// clipboard of the text fields, which is the system's in a window.
	Copy  func(string)
	Paste func() string
	// Mac is for the keys of a Mac, where the Command key comes as Ctrl:
	// lines with Command, words with Option. It is found out by itself.
	Mac bool
}

// Pos is a place in the text, before the byte of a row.
type Pos struct{ Row, Byte int }

func (a Pos) less(b Pos) bool { return a.Row < b.Row || a.Row == b.Row && a.Byte < b.Byte }

// View is the state of a text on screen. It belongs to the UI goroutine.
type View struct {
	// ReadOnly keeps a Doc from being changed here. Cursor and keys stay.
	ReadOnly bool

	o   Options
	src Source
	doc *Doc // src, if it is one

	x, y float64 // scrolled, in pixels: too many for a float32

	// Measured when last drawn.
	font           *render.Font
	cw, rowH, base float32
	rect           ui.Rect
	numW           float32 // the numbers' column

	anchor, caret Pos
	drag          int // 1 selects, 2 and 3 move the scrollbars
	grab          float32
	dragX, dragY  float32 // where the pointer is meanwhile
	from, to      Pos     // what the press selected, which stays selected
	clicks        int
	clickAt       time.Time
	clickPos      Pos

	goal  float32 // the column that Up and Down keep to, -1 for the caret's
	away  bool    // it does not have the keyboard: see SetFocused
	pair  [2]int  // the brackets at the caret, in the text; -1 for none
	pairs pairKey // what pair was found for

	box     int // 0, or which field is open
	query   string
	goLine  string
	found   []Pos
	at      int // which of found, -1 for none
	looking int // the search under way
	stop    chan struct{}
	want    int // row to bring into view once the size is known, -1
}

const (
	boxFind = 1 + iota
	boxLine
)

const (
	barW     = 10
	padX     = 8
	tabCols  = 4
	maxFound = 10000
)

// New makes a view of nothing.
func New(o Options) *View {
	if o.Style.Size == 0 {
		o.Style.Size = 13
	}
	if o.Redraw == nil {
		o.Redraw = func() {}
	}
	if o.Copy == nil {
		o.Copy = ui.CopyText
	}
	if o.Paste == nil {
		o.Paste = ui.PasteText
	}
	o.Mac = o.Mac || app.MacKeys()
	return &View{o: o, src: NewText("", nil), at: -1, want: -1, cw: 8, rowH: 20, goal: -1}
}

// SetFocused says whether it has the keyboard, which it takes for granted
// until told: without it no cursor is drawn.
func (v *View) SetFocused(on bool) { v.away = !on }

// SetStyle changes how it looks.
func (v *View) SetStyle(s Style) {
	if s.Size == 0 {
		s.Size = 13
	}
	v.o.Style = s
}

// SetSource shows another text, from its top; nil shows none. A View that is
// done with a Doc that lives on is given nil.
func (v *View) SetSource(s Source) {
	if s == nil {
		s = NewText("", nil)
	}
	v.x, v.y, v.anchor, v.caret, v.want = 0, 0, Pos{}, Pos{}, -1
	v.Replace(s)
}

// Replace shows a newer state of the same text: the view stays where it is,
// and so does the selection where the text in it is the same.
func (v *View) Replace(s Source) {
	old := v.src
	v.src = s
	if v.doc != nil {
		v.doc.views = slices.DeleteFunc(v.doc.views, func(w *View) bool { return w == v })
	}
	if v.doc, _ = s.(*Doc); v.doc != nil {
		v.doc.views = append(v.doc.views, v)
	}
	v.goal, v.pairs = -1, pairKey{}
	if v.anchor != v.caret && !v.sameSelected(old) {
		v.caret = v.inside(v.caret)
		v.anchor = v.caret
	}
	v.anchor, v.caret = v.inside(v.anchor), v.inside(v.caret)
	v.search(false)
	v.o.Redraw()
}

// sameSelected reports whether the selected rows are as they were in the old
// source. A very long selection is not compared, and counts as changed.
func (v *View) sameSelected(old Source) bool {
	from, to := v.anchor.Row, v.caret.Row
	if from > to {
		from, to = to, from
	}
	if old == nil || to-from > 2000 || to >= v.src.Rows() || to >= old.Rows() {
		return false
	}
	for i := from; i <= to; i++ {
		if old.Row(i).Text != v.src.Row(i).Text {
			return false
		}
	}
	return true
}

// Source is what it shows.
func (v *View) Source() Source { return v.src }

func (v *View) inside(p Pos) Pos {
	p.Row = min(max(p.Row, 0), max(v.src.Rows()-1, 0))
	if p.Byte > 0 && v.src.Rows() > 0 {
		p.Byte = min(p.Byte, len(v.src.Row(p.Row).Text))
	}
	return p
}

// ---- drawing ------------------------------------------------------------

// View is the element, for this frame. It fills its box.
func (v *View) View() ui.Element {
	grid := ui.Div().Col().Grow().CrossFill().Shrink().Cursor(app.CursorText).Key(v).
		OnPointer(v.pointer).OnWheel(v.wheel).
		Access(v.access()).
		Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	if v.o.Menu != nil {
		grid.OnSecondaryClick(func() { v.o.Menu(v.rect.X+v.numW, v.rect.Y+8) })
	}
	root := ui.Div().Col().Grow().CrossFill().Shrink().Bg(v.o.Style.Back)
	if v.box != 0 {
		root.Children(v.field())
	}
	return root.Children(grid)
}

func (v *View) field() ui.Element {
	st := &v.o.Style
	label, text, note := "Find", v.query, ""
	if v.box == boxLine {
		label, text = "Go to line", v.goLine
		if t, ok := v.src.(lined); ok {
			note = fmt.Sprintf("of %d", t.Lines())
		}
	} else if v.query != "" {
		switch n := len(v.found); {
		case v.stop != nil:
			note = "Searching..."
		case n == 0:
			note = "Not found"
		case n >= maxFound:
			note = fmt.Sprintf("%d of %d or more", v.at+1, n)
		default:
			note = fmt.Sprintf("%d of %d", v.at+1, n)
		}
	}
	if r := []rune(text); len(r) > 60 {
		text = "..." + string(r[len(r)-57:])
	}
	return ui.Div().Row().CrossFill().H(32).PadXY(10, 0).Gap(8).ItemsCenter().Bg(st.Field).BorderBottom(1, st.FieldLine).
		Access(ui.Access{Role: ui.RoleTextField, Name: label, Value: text, Checked: -1, Expanded: -1}).
		Children(ui.Text(label, st.Muted).SizePx(13), ui.Text(text+"|", st.Text).SizePx(13), ui.Div().Grow(), ui.Text(note, st.Muted).SizePx(13))
}

func digits(n int) int { return len(strconv.Itoa(n)) }

func (v *View) measure(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	st := &v.o.Style
	if v.font = r.NamedFont(st.Family, st.Size); v.font == nil && f != nil {
		v.font = f.AtSize(st.Size)
	}
	v.rect = rect
	if v.font == nil {
		return
	}
	v.cw = v.font.TextWidth(strings.Repeat("0", 32)) / 32
	v.rowH = math32.Round(v.font.FaceHeight() * 1.2)
	v.base = math32.Round((v.rowH - v.font.FaceHeight()) / 2)
	v.numW = v.numbers()
	if v.want >= 0 {
		row := v.want
		v.want = -1
		v.show(row)
	}
	v.clamp()
}

// numbers is the width of the column of line numbers.
func (v *View) numbers() float32 {
	n := v.src.Rows()
	w := float32(max(digits(n), 3)) * v.cw
	if two, ok := v.src.(interface{ Numbers() int }); ok {
		w = float32(max(digits(two.Numbers()), 3))*v.cw*2 + v.cw
	}
	return padX + w + 2*padX
}

func (v *View) draw(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	v.measure(r, f, rect)
	st := &v.o.Style
	if v.font == nil || v.rowH <= 0 {
		return
	}
	n := v.src.Rows()
	v.dragOn()
	first := max(int(v.y/float64(v.rowH)), 0)
	from, to := v.selection()
	var pair []Pos
	if v.doc != nil {
		if !v.doc.colour(first+int(rect.H/v.rowH)+2, 256<<10) {
			v.o.Redraw() // the rest in the next frames
		}
		pair = v.pairAt()
	}
	_, two := v.src.(interface{ Numbers() int })
	textX := rect.X + v.numW
	hit, _ := slices.BinarySearchFunc(v.found, Pos{Row: first}, func(a, b Pos) int { return a.Row - b.Row })
	for i := first; i < n; i++ {
		y := rect.Y + float32(float64(i)*float64(v.rowH)-v.y)
		if y >= rect.Y+rect.H {
			break
		}
		row := v.src.Row(i)
		emph := st.AddEmph
		switch row.Mark {
		case Added:
			r.FillRect(rect.X, y, rect.W, v.rowH, st.AddBack)
		case Removed:
			r.FillRect(rect.X, y, rect.W, v.rowH, st.DelBack)
			emph = st.DelEmph
		case Hunk:
			r.FillRect(rect.X, y, rect.W, v.rowH, st.HunkBack)
		}
		if v.doc != nil && i == v.caret.Row && from == to && st.Line.A > 0 {
			r.FillRect(rect.X, y, rect.W, v.rowH, st.Line)
		}
		number := func(k int, right float32) {
			if k > 0 {
				s := strconv.Itoa(k)
				r.DrawText(v.font, right-float32(len(s))*v.cw, y+v.base, s, st.Number)
			}
		}
		if two {
			col := (v.numW - 3*padX - v.cw) / 2
			number(row.Num[0], rect.X+padX+col)
			number(row.Num[1], rect.X+padX+2*col+v.cw)
		} else {
			number(row.Num[0], rect.X+v.numW-2*padX)
		}

		r.PushClip(textX-2, y, max(rect.X+rect.W-textX+2, 0), v.rowH)
		x0 := textX - float32(v.x)
		mark := func(a, b int, c ui.RGBA) {
			xa, xb := v.xOf(row.Text, a), v.xOf(row.Text, b)
			r.FillRect(x0+xa, y, xb-xa, v.rowH, c)
		}
		for _, e := range row.Emph {
			mark(e[0], e[1], emph)
		}
		for ; hit < len(v.found) && v.found[hit].Row == i; hit++ {
			c := st.Found
			if hit == v.at {
				c = st.FoundNow
			}
			mark(v.found[hit].Byte, min(v.found[hit].Byte+v.foundLen(row.Text[v.found[hit].Byte:]), len(row.Text)), c)
		}
		if from != to && i >= from.Row && i <= to.Row {
			a, b := 0, len(row.Text)
			if i == from.Row {
				a = min(from.Byte, b)
			}
			if i == to.Row {
				b = min(to.Byte, b)
			}
			mark(a, b, st.Select)
			if i < to.Row { // the line's end is in it
				r.FillRect(x0+v.xOf(row.Text, b), y, v.cw/2, v.rowH, st.Select)
			}
		}
		for _, p := range pair {
			if p.Row == i {
				c := st.Match
				if c.A == 0 {
					c = st.Select
				}
				mark(p.Byte, p.Byte+1, c)
			}
		}
		v.drawRow(r, row, x0, y+v.base, textX, rect.X+rect.W)
		if v.doc != nil && i == v.caret.Row && !v.away {
			c := st.Caret
			if c.A == 0 {
				c = st.Text
			}
			r.FillRect(x0+v.xOf(row.Text, v.caret.Byte), y, 1.5, v.rowH, c)
		}
		r.PopClip()
	}
	v.drawBars(r)
}

// drawRow draws a row's text, only what is between the two edges.
func (v *View) drawRow(r *render.Renderer2D, row Row, x, y, left, right float32) {
	st := &v.o.Style
	base := st.Text
	if row.Mark == Hunk {
		base = st.HunkText
	}
	span := 0
	for i := 0; i < len(row.Text) && x < right; {
		// A run of plain letters in one colour, else a single rune.
		for span < len(row.Spans) && row.Spans[span].To <= i {
			span++
		}
		c, end := base, len(row.Text)
		if span < len(row.Spans) {
			if s := row.Spans[span]; s.From <= i {
				end = min(end, s.To)
				if k := st.Kinds[s.Kind]; k.A > 0 {
					c = k
				}
			} else {
				end = min(end, s.From)
			}
		}
		n := i
		for n < end && row.Text[n] >= ' ' && row.Text[n] < 0x7f {
			n++
		}
		if n > i {
			w := float32(n-i) * v.cw
			a, b := i, n
			if x < left {
				a += min(int((left-x)/v.cw), n-i)
			}
			if x+w > right {
				b = min(a+int((right-x-float32(a-i)*v.cw)/v.cw)+1, n)
			}
			if a < b {
				r.DrawText(v.font, x+float32(a-i)*v.cw, y, row.Text[a:b], c)
			}
			x += w
			i = n
			continue
		}
		q, size := utf8.DecodeRuneInString(row.Text[i:])
		w := v.runeW(q, x-(left-float32(v.x)))
		if x+w > left && q != '\t' {
			r.DrawText(v.font, x, y, visible(q), c)
		}
		x += w
		i += size
	}
}

// visible is what is drawn for a rune: a control character has no picture.
func visible(q rune) string {
	if q < ' ' || q == 0x7f {
		return "·"
	}
	return string(q)
}

// runeW is how wide a rune is that starts x pixels into its row.
func (v *View) runeW(q rune, x float32) float32 {
	switch {
	case q == '\t':
		cols := math32.Round(x / v.cw)
		return (tabCols - math32.Mod(cols, tabCols)) * v.cw
	case q >= ' ' && q < 0x7f || q < 0x80:
		return v.cw
	case unicode.Is(unicode.Mn, q) || q == 0x200d || q >= 0xfe00 && q <= 0xfe0f:
		return 0
	case v.font == nil:
		return v.cw
	}
	return max(math32.Ceil(v.font.TextWidth(string(q))/v.cw-0.15), 1) * v.cw
}

// xOf is where the byte n of a row is drawn, from the row's start.
func (v *View) xOf(s string, n int) float32 {
	x := float32(0)
	for i, q := range s {
		if i >= n {
			break
		}
		x += v.runeW(q, x)
	}
	return x
}

// byteAt is the byte before which a place in a row is, never within a
// character.
func (v *View) byteAt(s string, at float32) int {
	if ascii(s) {
		x := float32(0)
		for i, q := range s {
			w := v.runeW(q, x)
			if at < x+w/2 {
				return i
			}
			x += w
		}
		return len(s)
	}
	x, bounds := float32(0), ui.Graphemes(s)
	for k, from := range bounds[:len(bounds)-1] {
		w := float32(0)
		for _, q := range s[from:bounds[k+1]] {
			w += v.runeW(q, x+w)
		}
		if at < x+w/2 {
			return from
		}
		x += w
	}
	return len(s)
}

// ---- scrolling ----------------------------------------------------------

func (v *View) textW() float32 { return max(v.rect.W-v.numW-barW, 0) }

func (v *View) limits() (x, y float64) {
	// Room for one more row, so that the last is not under the bar.
	y = max(float64(v.src.Rows()+1)*float64(v.rowH)-float64(v.rect.H), 0)
	x = max(float64(v.src.Width()+2)*float64(v.cw)-float64(v.textW()), 0)
	return x, y
}

func (v *View) clamp() {
	x, y := v.limits()
	v.x, v.y = min(max(v.x, 0), x), min(max(v.y, 0), y)
}

func (v *View) wheel(dx, dy float32) bool {
	x, y := v.x, v.y
	v.x += float64(dx)
	v.y += float64(dy)
	v.clamp()
	if x == v.x && y == v.y {
		return false
	}
	v.o.Redraw()
	return true
}

// Top is the first row in sight.
func (v *View) Top() int { return int(v.y / float64(v.rowH)) }

// ShowRow brings a row into view, in the upper half if it is not in sight.
func (v *View) ShowRow(i int) {
	if v.rect.H == 0 {
		v.want = i
	} else {
		v.show(i)
	}
	v.o.Redraw()
}

func (v *View) show(i int) {
	y := float64(i) * float64(v.rowH)
	if y < v.y || y+float64(2*v.rowH) > v.y+float64(v.rect.H) {
		v.y = y - float64(v.rect.H)/3
	}
	v.clamp()
}

// bars are the thumbs of the two scrollbars; an empty one is not needed.
func (v *View) bars() (down, across ui.Rect) {
	x, y := v.limits()
	r := v.rect
	if y > 0 && r.H > 0 {
		h := max(r.H*float32(float64(r.H)/(y+float64(r.H))), 24)
		down = ui.Rect{X: r.X + r.W - barW + 2, Y: r.Y + (r.H-h)*float32(v.y/y), W: barW - 4, H: h}
	}
	if w := v.textW(); x > 0 && w > 0 {
		t := max(w*float32(float64(w)/(x+float64(w))), 24)
		across = ui.Rect{X: r.X + v.numW + (w-t)*float32(v.x/x), Y: r.Y + r.H - barW + 2, W: t, H: barW - 4}
	}
	return down, across
}

func (v *View) drawBars(r *render.Renderer2D) {
	down, across := v.bars()
	for _, b := range []ui.Rect{down, across} {
		if b.W > 0 {
			r.FillRoundRect(b.X, b.Y, b.W, b.H, 3, v.o.Style.Bar)
		}
	}
}

// ---- the pointer --------------------------------------------------------

func (v *View) posAt(x, y float32) Pos {
	if v.src.Rows() == 0 {
		return Pos{}
	}
	row := int((float64(y-v.rect.Y) + v.y) / float64(v.rowH))
	switch {
	case float64(y-v.rect.Y)+v.y < 0:
		return Pos{}
	case row >= v.src.Rows():
		row = v.src.Rows() - 1
		return Pos{row, len(v.src.Row(row).Text)}
	}
	return Pos{row, v.byteAt(v.src.Row(row).Text, x-v.rect.X-v.numW+float32(v.x))}
}

// doubleClick is how soon and how near a second click is one of a pair.
const doubleClick = 400 * time.Millisecond

func (v *View) pointer(x, y float32, phase ui.DragPhase) {
	defer v.o.Redraw()
	switch phase {
	case ui.DragStart:
		down, across := v.bars()
		if down.W > 0 && x >= v.rect.X+v.rect.W-barW {
			v.drag, v.grab = 2, y-down.Y
			if v.grab < 0 || v.grab > down.H {
				v.grab = down.H / 2
				v.dragBar(x, y)
			}
			return
		}
		if across.W > 0 && y >= v.rect.Y+v.rect.H-barW && x >= v.rect.X+v.numW {
			v.drag, v.grab = 3, x-across.X
			if v.grab < 0 || v.grab > across.W {
				v.grab = across.W / 2
				v.dragBar(x, y)
			}
			return
		}
		p, now := v.posAt(x, y), time.Now()
		if now.Sub(v.clickAt) < doubleClick && p == v.clickPos {
			v.clicks++
		} else {
			v.clicks = 1
		}
		v.clickAt, v.clickPos, v.drag, v.dragX, v.dragY = now, p, 1, x, y
		if x < v.rect.X+v.numW-padX {
			v.clicks = 3 // a line's number selects the line
		}
		if shift, _ := ui.DragModifiers(); shift && v.clicks == 1 {
			v.from, v.to = v.anchor, v.anchor
		} else {
			v.from, v.to = v.unitAt(p)
		}
		v.dragTo(p)
	case ui.DragMove:
		v.dragX, v.dragY = x, y
		switch v.drag {
		case 1:
			v.dragScroll()
		case 2, 3:
			v.dragBar(x, y)
		}
	case ui.DragEnd:
		v.drag = 0
	}
}

// unitAt is what a press selects: nothing, a word or a line, by how many
// there have been.
func (v *View) unitAt(p Pos) (from, to Pos) {
	switch v.clicks % 3 {
	case 0:
		return v.lineAt(p.Row)
	case 2:
		if v.src.Rows() > 0 {
			a, b := wordAt(v.src.Row(p.Row).Text, p.Byte)
			return Pos{p.Row, a}, Pos{p.Row, b}
		}
	}
	return p, p
}

// dragTo selects from what was pressed to a place, by whole units.
func (v *View) dragTo(p Pos) {
	a, b := v.unitAt(p)
	if a.less(v.from) {
		v.anchor, v.caret = v.to, a
	} else {
		v.anchor, v.caret = v.from, b
	}
	v.goal = -1
	if v.doc != nil {
		v.doc.buf.Seal()
	}
}

// dragScroll selects to the pointer and scrolls if it is outside the text.
func (v *View) dragScroll() bool {
	x, y := v.x, v.y
	if v.dragY < v.rect.Y {
		v.y += float64(v.dragY - v.rect.Y)
	} else if low := v.rect.Y + v.rect.H; v.dragY > low {
		v.y += float64(v.dragY - low)
	}
	if v.dragX > v.rect.X+v.rect.W-barW {
		v.x += float64(4 * v.cw)
	} else if v.dragX < v.rect.X+v.numW-padX {
		v.x -= float64(4 * v.cw)
	}
	v.clamp()
	v.dragTo(v.posAt(v.dragX, v.dragY))
	return x != v.x || y != v.y
}

// dragOn goes on scrolling while the pointer is held outside the text.
func (v *View) dragOn() {
	r := v.rect
	out := v.dragY < r.Y || v.dragY > r.Y+r.H || v.dragX < r.X+v.numW-padX || v.dragX > r.X+r.W-barW
	if v.drag == 1 && out && v.dragScroll() {
		v.o.Redraw()
	}
}

func (v *View) dragBar(x, y float32) {
	down, across := v.bars()
	mx, my := v.limits()
	if room := v.rect.H - down.H; v.drag == 2 && room > 0 {
		v.y = float64((y-v.grab-v.rect.Y)/room) * my
	}
	if room := v.textW() - across.W; v.drag == 3 && room > 0 {
		v.x = float64((x-v.grab-v.rect.X-v.numW)/room) * mx
	}
	v.clamp()
}

// lineAt is the whole line that a row is part of.
func (v *View) lineAt(row int) (a, b Pos) {
	from, to := row, row
	for from > 0 && v.src.Row(from).Cont {
		from--
	}
	for to+1 < v.src.Rows() && v.src.Row(to+1).Cont {
		to++
	}
	if to+1 < v.src.Rows() {
		return Pos{from, 0}, Pos{to + 1, 0}
	}
	return Pos{from, 0}, Pos{to, len(v.src.Row(to).Text)}
}

// wordAt is the word around a byte, or the one rune there.
func wordAt(s string, at int) (from, to int) {
	word := func(q rune) bool { return q == '_' || unicode.IsLetter(q) || unicode.IsDigit(q) }
	from, to = at, at
	for to < len(s) {
		q, n := utf8.DecodeRuneInString(s[to:])
		if !word(q) {
			break
		}
		to += n
	}
	for from > 0 {
		q, n := utf8.DecodeLastRuneInString(s[:from])
		if !word(q) {
			break
		}
		from -= n
	}
	if from == to && to < len(s) {
		_, n := utf8.DecodeRuneInString(s[to:])
		to += n
	}
	return from, to
}

// ---- the selection ------------------------------------------------------

func (v *View) selection() (from, to Pos) {
	if v.caret.less(v.anchor) {
		return v.caret, v.anchor
	}
	return v.anchor, v.caret
}

// Selected is the selected text, "" for none.
func (v *View) Selected() string {
	from, to := v.selection()
	if from == to {
		return ""
	}
	var out strings.Builder
	for i := from.Row; i <= to.Row && i < v.src.Rows(); i++ {
		row := v.src.Row(i)
		a, b := 0, len(row.Text)
		if i == from.Row {
			a = min(from.Byte, b)
		} else if !row.Cont {
			out.WriteByte('\n')
		}
		if i == to.Row {
			b = min(to.Byte, b)
		}
		out.WriteString(row.Text[a:max(a, b)])
	}
	return out.String()
}

// SelectedLines are the numbers of the first and the last selected line, 0
// for none. In a difference they are the new file's, and the old one's
// where only removed lines are selected.
func (v *View) SelectedLines() (from, to int) {
	a, b := v.selection()
	if a == b {
		return 0, 0
	}
	last := b.Row
	if b.Byte == 0 && b.Row > a.Row {
		last-- // it ends before that line begins
	}
	for a.Row > 0 && v.src.Row(a.Row).Cont {
		a.Row--
	}
	for col := 1; col >= 0 && from == 0; col-- {
		for i := a.Row; i <= last && i < v.src.Rows(); i++ {
			if n := v.src.Row(i).Num[col]; n > 0 {
				if from == 0 {
					from = n
				}
				to = n
			}
		}
	}
	return from, to
}

// CopySelection copies the selected text, reporting false for none.
func (v *View) CopySelection() bool {
	s := v.Selected()
	if s != "" {
		v.o.Copy(s)
	}
	return s != ""
}

// SelectAll selects the whole text.
func (v *View) SelectAll() {
	n := max(v.src.Rows()-1, 0)
	v.anchor, v.caret = Pos{}, v.inside(Pos{n, 1 << 30})
	v.o.Redraw()
}

// Mark is the row that SetMark chose, or where the selection begins.
func (v *View) Mark() int { from, _ := v.selection(); return from.Row }

// SetMark selects nothing and puts the place to go on from at a row, which
// it brings into view.
func (v *View) SetMark(row int) {
	v.anchor = v.inside(Pos{Row: row})
	v.caret = v.anchor
	v.ShowRow(v.anchor.Row)
}

// lined is a Source whose rows are lines, or parts of long ones.
type lined interface {
	Lines() int
	RowOf(line int) int
}

// GoTo shows a line and selects it, or puts the cursor there in a Doc; lines
// count from 1.
func (v *View) GoTo(line int) {
	row := line - 1
	if t, ok := v.src.(lined); ok {
		row = t.RowOf(line)
	}
	row = v.inside(Pos{Row: row}).Row
	v.anchor, v.caret = v.lineAt(row)
	if v.doc != nil {
		v.caret = v.anchor
		v.moved()
	}
	v.x = 0
	v.ShowRow(row)
}

// ---- searching ----------------------------------------------------------

// OpenFind shows the search field, with the selected word in it.
func (v *View) OpenFind() {
	if s := v.Selected(); s != "" && len(s) < 200 && !strings.Contains(s, "\n") {
		v.query = s
	}
	v.box = boxFind
	v.search(true)
	v.o.Redraw()
}

// OpenGoTo asks for a line's number.
func (v *View) OpenGoTo() {
	v.box, v.goLine = boxLine, ""
	v.o.Redraw()
}

// Find looks for text, whatever the case of its letters, from the selection
// on.
func (v *View) Find(text string) {
	v.query, v.box = text, boxFind
	v.search(true)
	v.o.Redraw()
}

func (v *View) closeBox() {
	v.box, v.query, v.goLine = 0, "", ""
	v.search(false)
	v.o.Redraw()
}

// search finds every place, and with move goes to the next one.
func (v *View) search(move bool) {
	if v.stop != nil {
		close(v.stop)
		v.stop = nil
	}
	v.looking++
	v.found, v.at = nil, -1
	if v.query == "" {
		return
	}
	src, query, id, stop := v.src, []rune(v.query), v.looking, make(chan struct{})
	if v.doc != nil {
		src = v.doc.Snapshot()
	}
	from, _ := v.selection()
	if move && from == (Pos{}) {
		from = Pos{Row: v.Top()}
	}
	done := func(found []Pos) {
		if v.looking != id {
			return
		}
		v.found, v.stop = found, nil
		if len(found) > 0 && move {
			i, _ := slices.BinarySearchFunc(found, from, compare)
			v.goFound(i % len(found))
		}
		v.o.Redraw()
	}
	if v.o.Post == nil {
		done(findAll(src, query, stop))
		return
	}
	v.stop = stop
	go func() {
		found := findAll(src, query, stop)
		v.o.Post(func() { done(found) })
	}()
}

func compare(a, b Pos) int {
	if a.Row != b.Row {
		return a.Row - b.Row
	}
	return a.Byte - b.Byte
}

func (v *View) goFound(i int) {
	v.at = i
	p := v.found[i]
	s := v.src.Row(p.Row).Text
	v.anchor, v.caret = p, Pos{p.Row, p.Byte + v.foundLen(s[p.Byte:])}
	v.ShowRow(p.Row)
	if a, w := float64(v.xOf(s, p.Byte)), float64(v.textW()); w > 0 && (a < v.x || a+float64(v.cw)*float64(len(v.query)) > v.x+w) {
		v.x = max(a-w/3, 0)
	}
}

// Next goes to the next place found, or with -1 the one before.
func (v *View) Next(step int) {
	if n := len(v.found); n > 0 {
		v.goFound(((v.at+step)%n + n) % n)
	}
}

// foundLen is how long a match at the start of s is.
func (v *View) foundLen(s string) int { return matchAt(s, []rune(v.query)) }

func findAll(src Source, query []rune, stop chan struct{}) []Pos {
	var out []Pos
	lo, up := string(unicode.ToLower(query[0])), string(unicode.ToUpper(query[0]))
	for i := range src.Rows() {
		if i%1024 == 0 {
			select {
			case <-stop:
				return nil
			default:
			}
		}
		s := textOf(src, i)
		for at := 0; at < len(s); {
			n := strings.Index(s[at:], lo)
			if up != lo {
				end := len(s)
				if n >= 0 {
					end = at + n
				}
				if m := strings.Index(s[at:end], up); m >= 0 {
					n = m
				}
			}
			if n < 0 {
				break
			}
			at += n
			if k := matchAt(s[at:], query); k > 0 {
				out = append(out, Pos{i, at})
				if len(out) >= maxFound {
					return out
				}
				at += k
			} else {
				_, k := utf8.DecodeRuneInString(s[at:])
				at += k
			}
		}
	}
	return out
}

// textOf is a row's text without the cost of its colours, where the source
// has a way.
func textOf(src Source, i int) string {
	if t, ok := src.(interface{ row(int) string }); ok {
		return t.row(i)
	}
	return src.Row(i).Text
}

func matchAt(s string, query []rune) int {
	at := 0
	for _, q := range query {
		r, n := utf8.DecodeRuneInString(s[at:])
		if n == 0 || r != q && unicode.ToLower(r) != unicode.ToLower(q) {
			return 0
		}
		at += n
	}
	return at
}

// ---- keys ---------------------------------------------------------------

// HandleKey takes a key, reporting whether it used it.
func (v *View) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down {
		return false
	}
	if v.box != 0 && ev.Alt == ev.Ctrl && v.boxKey(ev) {
		return true
	}
	if v.doc != nil && v.editKey(ev) {
		v.o.Redraw()
		return true
	}
	if ev.Alt {
		return false
	}
	if ev.Ctrl && !ev.Shift {
		switch unicode.ToLower(ev.Rune) {
		case 'f':
			v.OpenFind()
			return true
		case 'g':
			v.OpenGoTo()
			return true
		case 'a':
			v.SelectAll()
			return true
		case 'c':
			v.CopySelection()
			return true
		}
	}
	if ev.Key == app.KeyF3 && !ev.Ctrl {
		if ev.Shift {
			v.Next(-1)
		} else {
			v.Next(1)
		}
		return true
	}
	page := float64(max(v.rect.H-2*v.rowH, v.rowH))
	switch {
	case ev.Key == app.KeyHome && ev.Ctrl:
		v.x, v.y = 0, 0
	case ev.Key == app.KeyEnd && ev.Ctrl:
		_, v.y = v.limits()
	case ev.Ctrl:
		return false
	case ev.Key == app.KeyUp:
		v.y -= float64(v.rowH)
	case ev.Key == app.KeyDown:
		v.y += float64(v.rowH)
	case ev.Key == app.KeyPageUp:
		v.y -= page
	case ev.Key == app.KeyPageDown:
		v.y += page
	case ev.Key == app.KeyLeft:
		v.x -= float64(4 * v.cw)
	case ev.Key == app.KeyRight:
		v.x += float64(4 * v.cw)
	case ev.Key == app.KeyHome:
		v.x = 0
	case ev.Key == app.KeyEnd:
		v.x, _ = v.limits()
	default:
		return false
	}
	v.clamp()
	v.o.Redraw()
	return true
}

func (v *View) boxKey(ev app.KeyEvent) bool {
	text := &v.query
	if v.box == boxLine {
		text = &v.goLine
	}
	switch {
	case ev.Key == app.KeyEscape:
		v.closeBox()
		return true
	case ev.Key == app.KeyEnter && v.box == boxLine:
		n, err := strconv.Atoi(v.goLine)
		v.closeBox()
		if err == nil {
			v.GoTo(n)
		}
		return true
	case ev.Key == app.KeyEnter && ev.Shift:
		v.Next(-1)
		return true
	case ev.Key == app.KeyEnter:
		v.Next(1)
		return true
	case ev.Key == app.KeyBackspace:
		_, n := utf8.DecodeLastRuneInString(*text)
		*text = (*text)[:len(*text)-n]
	case ev.Ctrl && !ev.Alt || ev.Rune < ' ' || ev.Rune == 0x7f:
		return false
	case v.box == boxLine && (ev.Rune < '0' || ev.Rune > '9' || len(v.goLine) > 8):
		return true
	default:
		*text += string(ev.Rune)
	}
	if v.box == boxFind {
		from, _ := v.selection() // it goes on from where the match began
		v.anchor, v.caret = from, from
		v.search(true)
	}
	v.o.Redraw()
	return true
}
