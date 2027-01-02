package table

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
	"github.com/sushvibez/gfx/ui/workbench"
)

// What people have written at the cells of a workbook: a mark in the cell's
// corner, and the text in a box beside it, for the cell that the pointer rests
// on or, with Shift+F2, for the chosen one.

const (
	noteW    = 320
	noteRest = 0.5 // seconds until the box shows
	markPx   = 7
)

// withNotes is a sheet with a row for each note that stands in an empty one.
func withNotes(s *xlsx.Sheet) *xlsx.Sheet {
	if len(s.Notes) == 0 {
		return s
	}
	last := 0
	if len(s.Rows) > 0 {
		last = s.Rows[len(s.Rows)-1].Number
	}
	more := map[int]bool{}
	for at := range s.Notes {
		n := at.Row + 1
		if s.Cut && n > last {
			continue // the rows end before it
		}
		if _, ok := slices.BinarySearchFunc(s.Rows, n, func(r xlsx.Row, n int) int { return r.Number - n }); !ok {
			more[n] = true
		}
	}
	if len(more) == 0 {
		return s
	}
	x := *s
	x.Rows = slices.Grow(slices.Clone(s.Rows), len(more))
	for n := range more {
		x.Rows = append(x.Rows, xlsx.Row{Number: n})
	}
	slices.SortFunc(x.Rows, func(a, b xlsx.Row) int { return a.Number - b.Number })
	return &x
}

// Note is what is written at a cell, nil for nothing. Merged cells have that
// of any of them.
func (d *Data) Note(r, c int) *xlsx.Note {
	if d.sheet == nil || len(d.sheet.remarks) == 0 {
		return nil
	}
	m := merge{int32(c), int32(c)}
	if one, ok := d.span(r, c); ok {
		m = one
	}
	for c := m.from; c <= m.to; c++ {
		if n := d.sheet.remarks[place{int32(r), c}]; n != nil {
			return n
		}
	}
	return nil
}

// plain is a note in one line.
func plain(n *xlsx.Note) string {
	var out []string
	for _, r := range n.Remarks[:min(len(n.Remarks), 10)] {
		s := line(r.Text)
		if r.Author != "" {
			s = r.Author + ": " + s
		}
		out = append(out, s)
	}
	return line(strings.Join(out, " / "))
}

// notesIn is what is written at the cells of a row, for where it does not show
// as cells.
func (v *view) notesIn(row int) string {
	d := v.data
	if d.sheet == nil || len(d.sheet.remarks) == 0 {
		return ""
	}
	var out []string
	for c := range d.Cols {
		if n := d.sheet.remarks[place{int32(row), int32(c)}]; n != nil {
			out = append(out, fmt.Sprintf("Note at %s: %s", d.address(row, c), plain(n)))
		}
	}
	return strings.Join(out, "\n")
}

func (d *Data) address(r, c int) string { return xlsx.Place{Row: d.Line(r) - 1, Col: c}.Name() }

// drawMark is the sign of a note, in the corner that ends at x and begins at y.
func (v *view) drawMark(r *render.Renderer2D, x, y float32, n *xlsx.Note, back ui.RGBA) {
	c := v.s.Colors()
	ink := c.Accent
	if n.Done {
		ink = c.Muted
	}
	var p render.Path
	p.MoveTo(x-markPx, y)
	p.LineTo(x, y)
	p.LineTo(x, y+markPx)
	p.Close()
	r.FillPath(&p, theme.ReadableOn(back, ink))
}

// tip is the note under the pointer.
type tip struct {
	on     bool
	at     place // a row of the file, and a column
	beside ui.Rect
	rest   float32 // how long the pointer is there
	shown  bool
	dead   bool // it does not show until the pointer has been elsewhere
}

// pinned is the box that the user has asked for.
type pinned struct {
	said   []said
	beside ui.Rect
	scroll ui.ScrollState
}

// said is a note, and where it is if that is not the chosen cell.
type said struct {
	at   string
	note *xlsx.Note
}

// noteAt is the cell with a note at a place of the window.
func (v *view) noteAt(x, y float32) (at place, beside ui.Rect, ok bool) {
	if v.data.sheet == nil || len(v.data.sheet.remarks) == 0 || !v.has(x, y) || x < v.rect.X+v.left {
		return at, beside, false
	}
	col := v.columnAt(x)
	if x >= v.colAt(col)+v.widths[col] {
		return at, beside, false
	}
	i := -1
	row := v.head
	if y >= v.rect.Y+headH {
		if len(v.order) == 0 || float64(y-v.rect.Y-headH)+v.y >= v.contentH() {
			return at, beside, false
		}
		i = v.cellAt(x, y).row
		row = int(v.order[i])
	}
	if row < 0 || v.data.Note(row, col) == nil {
		return at, beside, false
	}
	return place{int32(row), int32(col)}, v.cellRect(i, col), true
}

// cellRect is where a cell shows: i counts as the rows show, -1 is the titles.
func (v *view) cellRect(i, col int) ui.Rect {
	if i < 0 {
		return ui.Rect{X: v.colAt(col), Y: v.rect.Y, W: v.widths[col], H: headH}
	}
	r := ui.Rect{X: v.colAt(col), Y: v.rect.Y + headH + float32(float64(i)*rowH-v.y), W: v.widths[col], H: rowH}
	if m, ok := v.data.span(int(v.order[i]), col); ok {
		r.X, r.W = v.colAt(int(m.from)), 0
		for _, w := range v.widths[m.from : m.to+1] {
			r.W += w
		}
	}
	return r
}

// restNote counts the time that the pointer rests.
func (v *view) restNote(dt float32) {
	if v.waits() {
		if v.tip.rest += dt; v.tip.rest >= noteRest {
			v.tip.shown = true
			v.s.Redraw()
		}
	}
}

func (v *view) waits() bool {
	return v.tip.on && !v.tip.shown && !v.tip.dead && v.pick == nil && v.pin == nil && v.data != nil && v.widths != nil
}

// overNote follows the pointer.
func (v *view) overNote() {
	at, beside, ok := v.noteAt(v.mx, v.my)
	if ok = ok && v.drag == noDrag; ok && v.tip.on && v.tip.at == at {
		return
	}
	v.dropTip()
	if ok {
		v.tip = tip{on: true, at: at, beside: beside}
	}
}

func (v *view) dropTip() {
	if v.tip.shown {
		v.s.Redraw()
	}
	v.tip = tip{}
}

// endTip takes the box away until the pointer comes back to the cell.
func (v *view) endTip() {
	if v.tip.shown {
		v.s.Redraw()
	}
	v.tip.shown, v.tip.dead = false, true
}

// chosenNotes are those of the chosen cell and of its column's title.
func (v *view) chosenNotes() (out []said) {
	if !v.on || v.data == nil || v.to.row >= len(v.order) {
		return nil
	}
	if n := v.data.Note(int(v.order[v.to.row]), v.to.col); n != nil {
		out = append(out, said{"", n})
	}
	if v.head >= 0 {
		if n := v.data.Note(v.head, v.to.col); n != nil {
			out = append(out, said{"At the title " + v.name(v.to.col), n})
		}
	}
	return out
}

// openNote shows the notes of the chosen cell until the user has done with
// them.
func (v *view) openNote() {
	s := v.chosenNotes()
	if len(s) == 0 || v.widths == nil {
		return
	}
	v.dropTip()
	v.reveal()
	v.pin = &pinned{said: s, beside: v.cellRect(v.to.row, v.to.col)}
	v.s.Redraw()
}

func (v *view) closeNote() {
	v.dropTip()
	if v.pin != nil {
		v.pin = nil
		v.s.Redraw()
	}
}

// noteKey is the keyboard while the box is open. What is not for it closes it
// and does what it does otherwise.
func (v *view) noteKey(ev app.KeyEvent) bool {
	s := &v.pin.scroll
	page := max(s.ViewH()-40, 40)
	y := s.Y
	switch {
	case ev.Key == app.KeyEscape, isNoteKey(ev):
		v.closeNote()
		return true
	case ev.Key == app.KeyNone && ev.Rune == 0: // Ctrl or Shift alone
		return false
	case ev.Ctrl || ev.Alt || ev.Shift || s.MaxY() == 0:
		v.closeNote()
		return false
	case ev.Key == app.KeyUp:
		y -= 40
	case ev.Key == app.KeyDown:
		y += 40
	case ev.Key == app.KeyPageUp:
		y -= page
	case ev.Key == app.KeyPageDown:
		y += page
	case ev.Key == app.KeyHome:
		y = 0
	case ev.Key == app.KeyEnd:
		y = s.MaxY()
	default:
		v.closeNote()
		return false
	}
	s.Y = min(max(y, 0), s.MaxY())
	v.s.Redraw()
	return true
}

func isNoteKey(ev app.KeyEvent) bool {
	return ev.Key == app.KeyF2 && ev.Shift && !ev.Ctrl && !ev.Alt
}

// some is the beginning of a note's remarks: so many of them, and so many
// bytes and lines of each.
func some(all []xlsx.Remark, n, size, lines int) (out []xlsx.Remark, cut bool) {
	cut = len(all) > n
	for _, r := range all[:min(len(all), n)] {
		s := r.Text
		if l := strings.SplitN(s, "\n", lines+1); len(l) > lines {
			s = strings.Join(l[:lines], "\n")
		}
		if len(s) > size {
			s = strings.ToValidUTF8(s[:size], "")
		}
		if s != r.Text {
			r.Text, cut = s+"…", true
		}
		out = append(out, r)
	}
	return out, cut
}

// noteBox is the box with the notes, nil without one.
func (v *view) noteBox(c workbench.Colors) ui.Element {
	if v.data == nil || v.widths == nil {
		return nil
	}
	const inner = noteW - 22
	col := ui.Div().Col().W(inner).Gap(8)
	text := func(s string, ink ui.RGBA, w float32) *ui.Paragraph { return ui.Wrapped(s, ink, w).SizePx(textPx) }
	write := func(n *xlsx.Note, all []xlsx.Remark) {
		if n.Done {
			col.Children(v.small("Resolved", c.Muted))
		}
		for i, r := range all {
			one, w := ui.Div().Col().Gap(2), float32(inner)
			if i > 0 { // a reply
				w -= 14
				one.Padding(0, 0, 0, 14)
			}
			if r.Author != "" || !r.At.IsZero() {
				head := ui.Div().Col()
				if r.Author != "" {
					head.Children(text(r.Author, c.Text, w).Bold().Lines(2))
				}
				if !r.At.IsZero() {
					head.Children(v.small(r.At.Format("2006-01-02"), c.Muted))
				}
				one.Children(head)
			}
			col.Children(one.Children(text(r.Text, c.Text, w)))
		}
	}
	var beside ui.Rect
	var body ui.Element = col
	var close func()
	name := "Note"
	switch {
	case v.pin != nil:
		beside, close = v.pin.beside, v.closeNote
		for _, s := range v.pin.said {
			if s.at != "" {
				col.Children(v.small(s.at, c.Muted))
			}
			all, cut := some(s.note.Remarks, 200, 32<<10, 1000)
			write(s.note, all)
			if cut {
				col.Children(v.small("There is more than shows here.", c.Muted))
			}
			name += ": " + plain(s.note)
		}
		body = ui.Scroll(&v.pin.scroll).W(inner + 8).FitWindow(150).BarColor(ui.RGBA{R: 0.5, G: 0.5, B: 0.5, A: 0.6}).Children(col)
	case v.tip.shown:
		beside = v.tip.beside
		n := v.data.Note(int(v.tip.at.row), int(v.tip.at.col))
		if n == nil {
			return nil
		}
		all, cut := some(n.Remarks, 5, 500, 10)
		write(n, all)
		if cut {
			col.Children(v.small("There is more: choose the cell and press Shift+F2.", c.Muted))
		}
		name += ": " + plain(n)
	default:
		return nil
	}
	box := ui.Div().Col().W(noteW).Padding(8, 2, 10, 11).Rounded(6).Border(1, c.Outline).Bg(c.Back).Role(ui.RoleToolTip, name).Children(body)
	// At the right of the cell, or at its left where there is no room.
	x := beside.X + beside.W + 4
	if end := v.rect.X + v.rect.W; x+noteW > end {
		if x = beside.X - noteW - 4; x < v.rect.X {
			x = end - noteW - 4 // a wide cell: over its end, and below its text
			beside.Y += beside.H + 2
		}
	}
	over := ui.Overlay(box, x, beside.Y).SnapToWindow(8)
	if close != nil {
		over.OnClickOutside(close)
	}
	return over
}

// noteButton is for the foot, where the chosen cell or its title has a note.
func (v *view) noteButton(c workbench.Colors) ui.Element {
	s := v.chosenNotes()
	if len(s) == 0 {
		return nil
	}
	label := "Note"
	if s[0].at != "" {
		label = "Note at the title"
	}
	b := ui.Div().Row().Gap(4).ItemsCenter().PadXY(4, 2).Rounded(4).HoverBg(c.Hover).OnClick(v.openNote).Role(ui.RoleButton, label).
		Children(workbench.Icon("notes", 13, c.Accent), v.small(label, c.Accent))
	return v.s.Tip(b, "Show the note (Shift+F2)", "")
}
