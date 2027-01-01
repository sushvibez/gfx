// Package changes is a list of what has changed between two states of
// something, for the panes that show it: each entry with its sign and colour,
// what is of little weight in grey, and switches for the kinds. The pictures
// beside it use the same signs and colours.
package changes

import (
	"math"
	"slices"
	"strconv"

	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Op is what happened to something.
type Op int8

const (
	Added Op = iota
	Removed
	Moved
	Changed
)

// Ops is how many there are.
const Ops = 4

func (o Op) String() string { return [...]string{"added", "removed", "moved", "changed"}[o] }

// Color tells the kinds apart, as far as the user can see colours.
func (o Op) Color(dark bool) ui.RGBA {
	c := [...][2]uint32{{0x3fc97a, 0x0b7a3b}, {0xff6b5e, 0xc62f22}, {0x59a8ff, 0x1763c6}, {0xf0b429, 0x9a6200}}[o]
	if dark {
		return ui.RGB(c[0])
	}
	return ui.RGB(c[1])
}

// SignSize is that of the signs in the list.
const SignSize = 16

// DrawSign draws the sign of what happened, about its middle: each has a form
// of its own, for those who can't tell the colours apart.
func DrawSign(r *render.Renderer2D, c workbench.Colors, op Op, x, y, size float32) {
	col, h := op.Color(c.Dark), size/2
	switch op {
	case Removed:
		r.Quad(x-h, y-h, size, size, c.Panel, 3, 1.6, col)
	case Moved:
		r.Quad(x-h, y-h, size, size, c.Panel, h, 1.6, col)
	case Added:
		r.FillRoundRect(x-h, y-h, size, size, h, col)
	default:
		r.FillRoundRect(x-h, y-h, size, size, 3, col)
	}
	// Of boxes, not of paths: there may be hundreds in every frame.
	q, w := size*0.26, max(1.5, size/9)
	switch op {
	case Added:
		r.FillRoundRect(x-q-w/2, y-w/2, 2*q+w, w, w/2, c.Panel)
		r.FillRoundRect(x-w/2, y-q-w/2, w, 2*q+w, w/2, c.Panel)
	case Removed:
		r.FillRoundRect(x-q-w/2, y-w/2, 2*q+w, w, w/2, col)
	case Moved:
		r.FillRoundRect(x-q-w/2, y-w/2, 2*q+w*0.7, w, w/2, col)
		for i := range 4 { // the head, from its tip back
			d := float32(i) * q * 0.27
			for _, s := range []float32{-1, 1} {
				r.FillRoundRect(x+q-d-w/2, y+s*d-w/2, w, w, w/2, col)
			}
		}
	default:
		const n = 7
		for i := range n {
			t := float32(i)/(n-1)*2 - 1
			dy := q * 0.5 * float32(math.Sin(float64(t)*math.Pi))
			r.FillRoundRect(x+t*q-w/2, y+dy-w/2, w, w, w/2, c.Panel)
		}
	}
}

// NumberWidth is how wide a sign with a number is: as wide as high for one digit.
func NumberWidth(r *render.Renderer2D, f *render.Font, n int, size float32) float32 {
	w, _ := r.MeasureTextSize(f, strconv.Itoa(n), size*0.7)
	return max(size, float32(math.Ceil(float64(w+size*0.45))))
}

// DrawNumber is DrawSign with a number in the sign instead of what it stands for:
// filled and round for what was added, filled and square for what was changed,
// and only a border for what was removed (square) and moved (round).
func DrawNumber(r *render.Renderer2D, f *render.Font, c workbench.Colors, op Op, n int, x, y, size float32) {
	col, w, h := op.Color(c.Dark), NumberWidth(r, f, n, size), size/2
	ink := col
	switch op {
	case Removed:
		r.Quad(x-w/2, y-h, w, size, c.Panel, 3, 1.6, col)
	case Moved:
		r.Quad(x-w/2, y-h, w, size, c.Panel, h, 1.6, col)
	case Added:
		r.FillRoundRect(x-w/2, y-h, w, size, h, col)
		ink = c.Panel
	default:
		r.FillRoundRect(x-w/2, y-h, w, size, 3, col)
		ink = c.Panel
	}
	s := strconv.Itoa(n)
	tw, th := r.MeasureTextSize(f, s, size*0.7)
	r.DrawTextSize(f, x-tw/2, y-th/2, s, ink, size*0.7)
}

// Row is a line of the list: a heading, a note or a change.
type Row struct {
	Head string // of the rows below it
	Note string

	Op    Op
	Lines []string
	More  []string // is only there while the change is chosen
	N     int      // is in its sign, unless it is 0
	Quiet bool     // of little weight: grey, and without a sign
	// ID is the caller's name for a change, or for what a heading is about.
	ID int
}

func (r *Row) change() bool { return r.Head == "" && r.Note == "" }

// None is that no change is chosen.
const None = -1

// List is the panel. The fields are set before View; the functions may be nil.
type List struct {
	Summary string
	Chosen  int // the ID of a change, or None
	On      [Ops]bool
	Choose  func(id int)
	Head    func(id int) // a heading was clicked
	Toggle  func(Op)
	Below   func() ui.Element // stands between the list and the switches; nil and a nil element are nothing

	rows   []Row
	list   ui.ListState
	reveal bool
}

// Width is that of the panel.
const Width = 330

// SetRows sets what is listed.
func (l *List) SetRows(rows []Row) {
	l.rows = rows
	l.list.ResetRows()
}

// Reveal brings the chosen change into view.
func (l *List) Reveal() { l.reveal = true }

func (l *List) at() int {
	return slices.IndexFunc(l.rows, func(r Row) bool { return r.change() && r.ID == l.Chosen })
}

// Next is the change after the chosen one, or with -1 the one before, round
// the end; None if there are none.
func (l *List) Next(d int) int {
	at := l.at()
	if at < 0 && d < 0 {
		at = len(l.rows)
	}
	for range l.rows {
		at = (at + d + len(l.rows)) % len(l.rows)
		if l.rows[at].change() {
			return l.rows[at].ID
		}
	}
	return None
}

func signOf(c workbench.Colors, op Op) ui.Element {
	return ui.NewCanvas(20, 20, func(r *render.Renderer2D, b ui.Rect) { DrawSign(r, c, op, b.X+b.W/2, b.Y+b.H/2, SignSize) })
}

// View is the panel, for the right side of a pane.
func (l *List) View(s *workbench.Workbench) ui.Element {
	c := s.Colors()
	box := ui.Div().Col().W(Width).CrossFill().BorderLeft(1, c.Line)
	box.Children(ui.Div().Row().CrossFill().PadXY(12, 7).ItemsCenter().BorderBottom(1, c.Line).Children(ui.Wrapped(l.Summary, c.Text, Width-26).SizePx(13)))
	if l.reveal {
		l.reveal = false
		if i := l.at(); i >= 0 {
			l.list.ScrollToRow(i)
		}
	}
	box.Children(ui.List(&l.list, 28, len(l.rows), func(i int) ui.Element { return l.row(c, &l.rows[i]) }).Measured().Grow().AutoHideBar())
	if l.Below != nil {
		if e := l.Below(); e != nil {
			box.Children(e)
		}
	}
	legend := ui.Div().Row().CrossFill().H(34).PadXY(6, 0).Gap(2).ItemsCenter().BorderTop(1, c.Line)
	for op := Added; op < Ops; op++ {
		fg, on, tip := c.Text, int8(1), "Hide what was "+op.String()
		if !l.On[op] {
			fg, on, tip = c.Faint, 0, "Show what was "+op.String()
		}
		b := ui.Div().Row().H(26).PadXY(4, 0).Gap(3).Rounded(5).ItemsCenter().HoverBg(c.Hover).PressBg(c.Press).
			OnClick(func() {
				if l.Toggle != nil {
					l.Toggle(op)
				}
			}).
			Access(ui.Access{Role: ui.RoleCheckBox, Name: op.String(), Checked: on, Expanded: -1})
		if on == 0 {
			b.Opacity(0.5)
		}
		legend.Children(s.Tip(b.Children(signOf(c, op), ui.Text(op.String(), fg).SizePx(12)), tip, ""))
	}
	return box.Children(legend)
}

func (l *List) row(c workbench.Colors, r *Row) ui.Element {
	switch {
	case r.Note != "":
		return ui.Div().Row().CrossFill().PadXY(10, 5).Gap(8).Children(workbench.Icon("info", 16, c.Muted), ui.Wrapped(r.Note, c.Muted, Width-56).SizePx(12))
	case r.Head != "":
		id := r.ID
		row := ui.Div().Row().CrossFill().H(28).PadXY(12, 0).ItemsCenter()
		if l.Head != nil {
			row.HoverBg(c.Hover).OnClick(func() { l.Head(id) }).Role(ui.RoleButton, r.Head)
		}
		return row.Children(ui.Text(r.Head, c.Faint).SizePx(12).Truncate())
	}
	col := c.Text
	if r.Quiet {
		col = c.Faint
	}
	lines := ui.Div().Col().Grow().Shrink()
	name := ""
	for i, s := range r.Lines {
		if i == 0 {
			name = s
		}
		lines.Children(ui.Wrapped(s, col, Width-60).SizePx(13))
	}
	id := r.ID
	if id == l.Chosen {
		for _, s := range r.More {
			lines.Children(ui.Wrapped(s, c.Muted, Width-60).SizePx(12))
		}
	}
	row := ui.Div().Row().CrossFill().PadXY(10, 4).Gap(6).ItemsCenter().HoverBg(c.Hover).
		OnClick(func() {
			if l.Choose != nil {
				l.Choose(id)
			}
		}).
		Access(ui.Access{Role: ui.RoleListItem, Name: name, Selected: id == l.Chosen, Checked: -1, Expanded: -1})
	if id == l.Chosen {
		row.Bg(c.RowFocus)
	}
	if r.Quiet {
		return row.Children(ui.Div().W(20), lines)
	}
	if r.N > 0 {
		wide := float32(24)
		for n := r.N; n > 99; n /= 10 {
			wide += 9
		}
		return row.Children(ui.NewCanvasFont(wide, 20, func(d *render.Renderer2D, f *render.Font, b ui.Rect) {
			DrawNumber(d, f, c, r.Op, r.N, b.X+b.W/2, b.Y+b.H/2, SignSize+1)
		}), lines)
	}
	return row.Children(signOf(c, r.Op), lines)
}
