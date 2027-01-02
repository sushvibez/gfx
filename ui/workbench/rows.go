package workbench

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// Row is a line of a list or tree.
type Row struct {
	Depth      int
	Icon       string  // a registered icon's name
	IconColor  ui.RGBA // zero: the usual colour
	Avatar     string  // a name, drawn as its coloured initial in place of Icon
	Label      string
	LabelColor ui.RGBA // zero: the text colour
	Detail     string  // after the label, dim
	Chip       string  // at the end, in a box
	Sign       Sign    // before the Chip, which says what it stands for
	Mark       string  // a letter at the very end, in the label's colour
	Dot        ui.RGBA // or a dot there, zero for none
	State      string  // what Mark or Dot say, for a screen reader
	Faded      bool    // all of it is dim: it is about to go
	// More are dim lines below the label, each shortened to the width. The
	// row is as much higher. They are for a list with Fit.
	More []string
	// Tags stand after the last of More, as many as there is room for.
	Tags []Tag
	// Cells are figures in the list's Columns.
	Cells      []string
	Expandable bool
	Expanded   bool
	Heading    bool // a section title: not selectable
	// Button is for a line that does something, among others that are
	// things: a click is enough, also where those take two to open.
	Button bool
	// Key stays with the line when others come and go, and no two lines
	// share one: the selected line is found by it.
	Key any
	// Open is the line's action, Toggle expands and collapses it, Menu is
	// its context menu. Each may be nil.
	Open, Toggle func()
	Menu         func() []MenuItem
}

// describe is what a screen reader says after the label.
func (r *Row) describe() string {
	var parts []string
	faded := ""
	if r.Faded {
		faded = "cut"
	}
	for _, p := range append([]string{r.Detail, r.Chip, r.State, faded}, r.More...) {
		if p != "" {
			parts = append(parts, p)
		}
	}
	for _, t := range r.Tags {
		parts = append(parts, t.Name)
	}
	return strings.Join(parts, ", ")
}

// RowList draws rows and moves through them with the keyboard. A ListPane
// has one.
type RowList struct {
	// Build lists the rows as they are now. It is called for every frame
	// and every key.
	Build func() []Row
	// Selected is the Key of the selected row, nil for none.
	Selected any
	// Fit shortens the labels to the width. Without it the list scrolls
	// sideways to the end of the longest.
	Fit bool
	// Inline, with Fit, has the dim text right after the label, as in a list
	// without Fit. What is too long is cut, the label first down to three fifths
	// of the room; the chip and the sign always show. What was cut is in a tip.
	Inline bool
	// Columns stand at the right end of a list with Fit, below a line with
	// their titles. A row's Cells are in them.
	Columns []Column

	s    *Workbench
	pane string // the pane it is in: decides the selection's colour
	h    float32
	// In a pane of several lists, keys names the one with the keyboard and
	// part this one.
	keys *string
	part string
	// blank is the menu of the free part below the rows, nil for none.
	blank func() []MenuItem
	// marked: this row is where something would be dropped. nil for never.
	marked func(*Row) bool
	// drag follows the pointer from a press on a row on. nil for none.
	drag func(r *Row, x, y float32, ph ui.DragPhase)
	// several: this row can be chosen along with others. nil: one at a time.
	// picks are those, and anchor is where Shift begins: see isMany.
	several func(*Row) bool
	picks   map[any]bool
	anchor  any

	list ui.ListState
	rows []Row
	// The Keys of the last click and of the one before.
	last, before any
	// How wide the widest row is, of those that were looked at, and what
	// says that the rows are others now.
	widest float32
	of     [2]int
}

// Column is a column of figures, set at its right side.
type Column struct {
	Title string
	Width float32
}

// describe is what a screen reader says after a row's label, with its
// figures by their columns' titles.
func (l *RowList) describe(r *Row) string {
	var parts []string
	if d := r.describe(); d != "" {
		parts = append(parts, d)
	}
	for i, c := range r.Cells {
		if i < len(l.Columns) && c != "" {
			parts = append(parts, l.Columns[i].Title+" "+c)
		}
	}
	return strings.Join(parts, ", ")
}

// titles is the line above the columns, nil without any.
func (l *RowList) titles() ui.Element {
	if len(l.Columns) == 0 {
		return nil
	}
	line := ui.Div().Row().CrossFill().H(24).Padding(0, paneSide+rowEnd, 0, paneSide).Gap(rowGap).ItemsCenter().
		BorderBottom(1, l.s.colors.Line).Children(ui.Div().Grow())
	for _, c := range l.Columns {
		line.Children(ui.Div().Row().W(c.Width).Children(ui.Div().Grow(), ui.Text(c.Title, l.s.colors.Muted).SizePx(12)))
	}
	return line
}

// labelRoom is how long a label can be beside the columns.
func (l *RowList) labelRoom(r Row) float32 {
	r.Label = ""
	w := l.list.Scroll().ViewW()
	if w == 0 { // before the first frame
		w = l.s.partW
	}
	w -= l.width(r)
	for _, c := range l.Columns {
		w -= c.Width + rowGap
	}
	return max(w, 40)
}

// inline is the label and the dim text as far as there is room for them.
func (l *RowList) inline(r Row) (label, detail string) {
	room, dim := l.labelRoom(r)-rowGap, l.s.textWidth(r.Detail)
	own := l.s.textWidth(r.Label)
	if own+dim <= room {
		return r.Label, r.Detail
	}
	own = min(own, max(room-dim, room*3/5))
	label = l.s.elide(r.Label, own)
	if left := room - own; r.Detail != "" && left > 24 {
		detail = l.s.elide(r.Detail, left)
	}
	return label, detail
}

// height is a row's own.
func (l *RowList) height(r Row) float32 { return l.h + float32(len(r.More))*moreH }

// heights are those of all rows, nil if they are all the same.
func (l *RowList) heights() (out []float32) {
	if !slices.ContainsFunc(l.rows, func(r Row) bool { return len(r.More) > 0 }) {
		return nil
	}
	for _, r := range l.rows {
		out = append(out, l.height(r))
	}
	return out
}

// take gives this list of several the keyboard.
func (l *RowList) take() {
	if l.keys != nil {
		*l.keys = l.part
	}
}

func (l *RowList) index() int {
	for i, r := range l.rows {
		if !r.Heading && r.Key == l.Selected && l.Selected != nil {
			return i
		}
	}
	return -1
}

func (l *RowList) pick(i int) {
	l.one(l.rows[i].Key)
	l.show(i)
}

// show scrolls to a row.
func (l *RowList) show(i int) {
	l.list.ScrollToRow(i)
	// Sideways only as far as its beginning needs.
	x, sc := indent(l.rows[i]), l.list.Scroll()
	if part := x + min(120, sc.ViewW()/2) - sc.ViewW(); sc.X < part {
		sc.X = part
	}
	sc.X = min(sc.X, x)
	l.s.Redraw()
}

const (
	rowGap   = 6
	arrowW   = 16
	depthW   = 18
	chipPad  = 6
	rowEnd   = 8  // free at a row's right end
	barRoom  = 10 // of a scrollbar
	paneSide = 6  // free at a list's sides
	markW    = 14 // of a mark at the end
	moreH    = 16 // a line below a label

	fadedPart = 0.45 // what is left of a faded row's colours
)

// indent is where a row's first part begins.
func indent(r Row) float32 { return paneSide + float32(r.Depth)*depthW }

// width is what a row needs. The dim text after its label is shortened to
// what is left and does not count.
func (l *RowList) width(r Row) float32 {
	if r.Heading {
		return 0
	}
	w := indent(r) + l.s.textWidth(r.Label) + rowEnd
	if r.Expandable || r.Depth > 0 {
		w += arrowW + rowGap
	}
	if r.Avatar != "" || r.Icon != "" {
		w += depthW + rowGap
	}
	if r.Chip != "" {
		w += l.s.textWidth(r.Chip) + 2*chipPad + rowGap
	}
	if r.Sign != NoSign {
		w += signSize + rowGap
	}
	if r.Mark != "" || r.Dot.A > 0 {
		w += markW + rowGap
	}
	return w + 1 // for rounding
}

// contentWidth is the widest row's width. A list can be very long, so only
// the row that looks widest by its number of letters is measured, and those
// that are drawn; the width grows if one of them needs more.
func (l *RowList) contentWidth() float32 {
	if l.Fit {
		return 0
	}
	at, most := -1, 0
	for i := range l.rows {
		r := &l.rows[i]
		if n := len(r.Label) + len(r.Chip) + 3*r.Depth; !r.Heading && n > most {
			at, most = i, n
		}
	}
	if of := [2]int{len(l.rows), most}; of != l.of {
		l.of, l.widest = of, 0
	}
	if at >= 0 {
		l.widest = max(l.widest, l.width(l.rows[at]))
	}
	return l.widest
}

// HandleKey moves the selection, expands and opens. False leaves the key to
// the window.
func (l *RowList) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down || ev.Ctrl || ev.Alt || l.Build == nil {
		return false
	}
	l.rows = l.Build()
	l.tidy()
	if ev.Shift && l.several != nil && l.shiftKey(ev) {
		return true
	}
	i, n := l.index(), len(l.rows)
	move := func(from, d int) {
		for j := from; j >= 0 && j < n; j += d {
			if !l.rows[j].Heading {
				l.pick(j)
				return
			}
		}
	}
	switch ev.Key {
	case app.KeyDown:
		move(i+1, 1)
	case app.KeyUp:
		if i < 0 {
			i = n
		}
		move(i-1, -1)
	case app.KeyHome:
		move(0, 1)
	case app.KeyEnd:
		move(n-1, -1)
	case app.KeyRight:
		if i >= 0 && l.rows[i].Expandable && !l.rows[i].Expanded {
			l.rows[i].Toggle()
		} else if i >= 0 && l.rows[i].Expandable {
			move(i+1, 1)
		}
	case app.KeyLeft:
		if i >= 0 && l.rows[i].Expanded {
			l.rows[i].Toggle()
			break
		}
		for j := i - 1; j >= 0; j-- {
			if l.rows[j].Depth < l.rows[i].Depth && !l.rows[j].Heading {
				l.pick(j)
				break
			}
		}
	case app.KeyEnter:
		if i >= 0 {
			l.activate(l.rows[i])
		}
	default:
		return false
	}
	return true
}

func (l *RowList) activate(r Row) {
	switch {
	case r.Open != nil:
		r.Open()
	case r.Toggle != nil:
		r.Toggle()
	}
	l.s.Redraw()
}

// View draws the rows. A double click opens one, or with dbl false a click.
func (l *RowList) View(dbl bool) ui.Element {
	s, c := l.s, l.s.colors
	l.rows = l.Build()
	l.tidy()
	rows, all := l.rows, dbl
	focused := s.focus == l.pane && (l.keys == nil || *l.keys == l.part)
	col := ui.Div().Col().Grow().Padding(0, 0, 0, paneSide)
	if line := l.titles(); line != nil {
		col.Children(line)
	}
	if l.blank != nil {
		col.OnSecondaryClick(func() {
			l.take()
			s.OpenMenu(s.at[0], s.at[1], l.blank())
		})
	}
	return col.Children(ui.List(&l.list, l.h, len(rows), func(i int) ui.Element {
		r := rows[i]
		dbl := all && !r.Button
		if r.Heading {
			return ui.Div().Row().H(l.h).PadXY(8, 0).ItemsCenter().Children(ui.Text(r.Label, c.Faint).SizePx(12))
		}
		if w := l.width(r); !l.Fit && w > l.widest {
			l.widest = w
			s.Redraw()
		}
		// The end of the line is the end of what is in sight, wherever the
		// list is scrolled to: the dim text and the chip stay there.
		sc := l.list.Scroll()
		hidden := max(sc.MaxX()-sc.X, 0)
		box := ui.Div().Key(r.Key).Row().H(l.height(r)).Padding(0, rowEnd+hidden, 0, indent(r)).Gap(rowGap).Rounded(5).ItemsCenter().Clip().
			Access(ui.Access{Role: ui.RoleListItem, Name: r.Label, Description: l.describe(&r), Selected: l.chosen(&r), Checked: -1, Expanded: -1})
		switch {
		case l.marked != nil && l.marked(&r):
			box.Bg(c.DropFill)
		case l.chosen(&r) && focused:
			box.Bg(c.RowFocus)
		case l.chosen(&r):
			box.Bg(c.Row)
		default:
			box.HoverBg(c.Hover)
		}
		box.OnClick(func() {
			l.take()
			l.click(&r, s.ctrl, s.shift)
			l.before, l.last = l.last, r.Key
			if !dbl {
				l.activate(r)
			}
			s.Redraw()
		})
		if dbl {
			box.OnDoubleClick(func() {
				if l.before == r.Key && !(l.several != nil && (s.ctrl || s.shift)) { // else another row has come to this place between the clicks
					l.activate(r)
				}
			})
		}
		if l.drag != nil {
			box.OnPointer(func(x, y float32, ph ui.DragPhase) { l.drag(&r, x, y, ph) })
		}
		if r.Menu != nil {
			box.OnSecondaryClick(func() {
				l.take()
				if l.Selected = r.Key; !l.isMany() {
					l.one(r.Key)
				}
				b := box.Rect()
				s.OpenMenu(b.X+24, b.Y+b.H, r.Menu())
			})
		}
		if r.Expandable || r.Depth > 0 {
			arrow := ui.Div().Size(arrowW, l.h).JustifyCenter().ItemsCenter()
			if r.Expandable {
				name := "right"
				if r.Expanded {
					name = "down"
				}
				arrow.OnClick(r.Toggle).Children(Icon(name, 14, c.Muted))
			}
			box.Children(arrow)
		}
		if r.Avatar != "" {
			box.Children(s.avatar(r.Avatar, 18))
		} else if r.Icon != "" {
			col := r.IconColor
			if col.A == 0 {
				col = c.Icon
			}
			if r.Faded {
				col.A *= fadedPart
			}
			box.Children(Icon(r.Icon, 16, col))
		}
		col := r.LabelColor
		if col.A == 0 {
			col = c.Text
		}
		if r.Faded {
			col.A *= fadedPart
		}
		// The dim text takes the rest of the line and is shortened to it; in a
		// list that fits, the label does.
		switch {
		case !l.Fit && len(r.More) == 0:
			box.Children(s.text(r.Label, col), s.text(r.Detail, c.Faint).Grow().Truncate())
		case l.Inline && len(r.More) == 0:
			label, detail := l.inline(r)
			box.Children(s.text(label, col), s.text(detail, c.Faint).Grow().Truncate())
			if label != r.Label || detail != r.Detail {
				s.rowTip(box, r.Label, r.describe())
			}
		case len(l.Columns) > 0: // the dim text begins at the label's end
			box.Children(s.text(s.elide(r.Label, l.labelRoom(r)), col), s.text(r.Detail, c.Faint).Grow().Truncate())
		default:
			first := ui.Div().Row().CrossFill().H(18).Gap(rowGap).ItemsCenter().Children(s.text(r.Label, col).Grow().Truncate())
			if r.Detail != "" {
				first.Children(s.text(r.Detail, c.Faint))
			}
			lines := ui.Div().Col().Grow().Children(first)
			for i, m := range r.More {
				if i == len(r.More)-1 && len(r.Tags) > 0 {
					lines.Children(s.tagLine(m, r.Tags, l.labelRoom(r)))
					break
				}
				lines.Children(ui.Div().Row().CrossFill().H(moreH).ItemsCenter().Children(ui.Text(m, c.Muted).SizePx(12).Grow().Truncate()))
			}
			box.Children(lines)
		}
		for i, col := range l.Columns {
			cell := ""
			if i < len(r.Cells) {
				cell = r.Cells[i]
			}
			box.Children(ui.Div().Row().W(col.Width).Children(ui.Div().Grow(), s.text(cell, c.Text)))
		}
		if r.Sign != NoSign {
			box.Children(s.Sign(r.Sign))
		}
		if r.Chip != "" {
			box.Children(ui.Div().Row().H(20).PadXY(chipPad, 0).Rounded(4).Bg(c.Chip).ItemsCenter().Children(s.text(r.Chip, c.ChipText)))
		}
		if r.Mark != "" || r.Dot.A > 0 {
			sign := ui.Element(s.text(r.Mark, col))
			if r.Dot.A > 0 {
				sign = markDot(r.Dot)
			}
			box.Children(ui.Div().Row().W(markW).JustifyCenter().ItemsCenter().Children(sign))
		}
		return box
	}).Grow().Heights(l.heights()).Bars(barRoom, paneSide).ContentWidth(l.contentWidth()).BarColor(barColor))
}

// count is "1 problem", "3 problems".
func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// ListPane is a Pane that is a list or a tree, but for its View: embed it,
// give Rows a Build, and return Rows.View, or Shell.Empty when there is
// nothing to list.
type ListPane struct {
	Shell *Workbench
	Rows  RowList

	id, title string
}

// NewListPane starts the pane a Tool's New is asked for. rowH is a row's
// height: 24 for dense lists, 28 for short ones.
func NewListPane(c Context, rowH float32) ListPane {
	kind, _ := kindOf(c.ID)
	return ListPane{Shell: c.Shell, id: c.ID, title: c.Shell.tools[kind].Title, Rows: RowList{s: c.Shell, pane: c.ID, h: rowH}}
}

func (p *ListPane) ID() string                     { return p.id }
func (p *ListPane) Title() string                  { return p.title }
func (p *ListPane) SetFocused(bool)                {}
func (p *ListPane) HandleKey(ev app.KeyEvent) bool { return p.Rows.HandleKey(ev) }
func (p *ListPane) Close() error                   { return nil }
