package table

import (
	"fmt"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// cell is a place among the rows as they show.
type cell struct{ row, col int }

// picked is what is chosen: the cells between two.
type picked struct {
	on       bool
	from, to cell // to is the one that the keys move
}

type dragging uint8

const (
	noDrag dragging = iota
	dragCells
	dragTable // with the middle button
	dragDown  // the scrollbars
	dragAcross
	dragEdge // of a column
)

type pointer struct {
	mx, my float32
	drag   dragging
	held   int // the button
	grab   float64
	edge   int // the column whose edge is under the pointer, -1 for none
	col    int // the one that is being made wider
	hit    int // the row that was pressed, for a click on it; -1 for none
}

// maxCopy is how much text goes to the clipboard.
const maxCopy = 32 << 20

// block are the first and the last of the chosen cells.
func (v *view) block() (a, b cell) {
	return cell{min(v.from.row, v.to.row), min(v.from.col, v.to.col)}, cell{max(v.from.row, v.to.row), max(v.from.col, v.to.col)}
}

// current is the text of the cell that the keys move.
func (v *view) current() string {
	if !v.on || v.to.row >= len(v.order) {
		return ""
	}
	return v.data.Cell(int(v.order[v.to.row]), v.to.col)
}

func (v *view) has(x, y float32) bool {
	r := v.rect
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// Frame gets the window's pointer.
func (v *view) Frame(dt float32, mouse []app.MouseEvent) {
	if b := v.body(); b != nil && v.data != nil {
		for _, m := range mouse { // for the menus of the toolbar
			if m.Kind == app.MouseMove || m.Kind == app.MouseDown {
				v.mx, v.my = m.X, m.Y
			}
		}
		b.Frame(dt, mouse)
		return
	}
	if v.data == nil || v.widths == nil {
		return
	}
	if v.pick != nil { // it lies over the cells and takes the pointer
		v.drag, v.held, v.hit = noDrag, 0, -1
		for _, m := range mouse {
			switch m.Kind {
			case app.MouseMove, app.MouseDown:
				v.mx, v.my = m.X, m.Y
			case app.MouseCancel:
				v.closePick()
			}
		}
		return
	}
	if v.pin != nil { // the same
		v.drag, v.held, v.hit = noDrag, 0, -1
		for _, m := range mouse {
			switch m.Kind {
			case app.MouseMove, app.MouseDown:
				v.mx, v.my = m.X, m.Y
			case app.MouseCancel:
				v.closeNote()
			}
		}
		return
	}
	v.restNote(dt)
	for _, m := range mouse {
		switch m.Kind {
		case app.MouseMove:
			dx, dy := m.X-v.mx, m.Y-v.my
			v.mx, v.my = m.X, m.Y
			v.moved(dx, dy)
			v.overNote()
		case app.MouseScroll:
			v.dropTip()
			switch {
			case !v.has(v.mx, v.my) || m.Ctrl:
			case m.Shift:
				v.scroll(float64(m.ScrollY+m.ScrollX), 0)
			default:
				v.scroll(float64(m.ScrollX), float64(m.ScrollY))
			}
		case app.MouseDown:
			v.mx, v.my = m.X, m.Y
			v.endTip()
			if v.has(m.X, m.Y) && v.drag == noDrag {
				v.pressed(m)
			}
		case app.MouseUp:
			if m.Button == v.held {
				v.drag, v.held = noDrag, 0
				// Told only now: what follows may move the table.
				if v.hit >= 0 && v.hit == v.from.row && v.hit == v.to.row {
					v.tell(true)
				}
				v.hit = -1
			}
		case app.MouseCancel:
			v.drag, v.held, v.hit = noDrag, 0, -1
			v.dropTip()
		}
	}
	if dx, dy := v.pulls(); dx != 0 || dy != 0 { // choosing beyond the edge scrolls
		v.scroll(dx*float64(dt)*12, dy*float64(dt)*12)
		v.to = v.cellAt(v.inside())
	}
}

// inside is the pointer, or the nearest place among the cells.
func (v *view) inside() (x, y float32) {
	r := v.rect
	return min(max(v.mx, r.X+v.left), r.X+r.W-1), min(max(v.my, r.Y+headH), r.Y+r.H-1)
}

// pulls is how far beyond the edges cells are being chosen.
func (v *view) pulls() (dx, dy float64) {
	if v.drag != dragCells {
		return 0, 0
	}
	x, y := v.inside()
	return float64(v.mx - x), float64(v.my - y)
}

// Animating: frames without input are for that only, and for the moment that
// the pointer rests on a cell with a note.
func (v *view) Animating() bool {
	dx, dy := v.pulls()
	return v.body() == nil && (dx != 0 || dy != 0 || v.waits())
}

func (v *view) scroll(dx, dy float64) {
	v.x, v.y = v.x+dx, v.y+dy
	v.clamp()
	v.s.Redraw()
}

func (v *view) pressed(m app.MouseEvent) {
	down, across := v.bars()
	r := v.rect
	v.held = m.Button
	inBar := func(b ui.Rect) bool { return m.X >= b.X && m.Y >= b.Y && m.X < b.X+b.W && m.Y < b.Y+b.H }
	switch {
	case m.Button == 2:
		v.drag = dragTable
	case m.Button == 3:
		v.held = 0
		v.menu()
	case m.Button != 1:
		v.held = 0
	case down.W > 0 && m.X >= r.X+r.W-barRoom && m.Y >= r.Y+headH:
		v.drag, v.grab = dragDown, float64(down.H/2)
		if inBar(down) {
			v.grab = float64(m.Y - down.Y)
		}
		v.moved(0, 0)
	case across.W > 0 && m.Y >= r.Y+r.H-barRoom:
		v.drag, v.grab = dragAcross, float64(across.W/2)
		if inBar(across) {
			v.grab = float64(m.X - across.X)
		}
		v.moved(0, 0)
	case m.Y < r.Y+headH:
		if c := v.edgeAt(m.X, m.Y); c >= 0 {
			v.drag, v.col = dragEdge, c
			v.grab = float64(m.X) - float64(v.widths[c])
			return
		}
		if c := v.signAt(m.X, m.Y); c >= 0 {
			v.held = 0
			v.openPick(c)
			return
		}
		c := v.columnAt(m.X)
		if m.X < r.X+v.left || m.X >= v.colAt(c)+v.widths[c] {
			return
		}
		v.titlePressed(c, m.Shift)
	case len(v.order) == 0 || float64(m.Y-r.Y-headH)+v.y >= v.contentH():
		v.on = false
		v.s.Redraw()
	case m.X < r.X+v.left: // a row's number takes the row
		row := v.cellAt(m.X, m.Y).row
		if !m.Shift || !v.on {
			v.from = cell{row, 0}
		}
		v.on, v.from.col, v.to = true, 0, cell{row, v.data.Cols - 1}
		if !m.Shift {
			v.hit = row
		}
		v.s.Redraw()
	default:
		if at := v.cellAt(m.X, m.Y); m.Ctrl && m.X < v.colAt(at.col)+v.widths[at.col] {
			if l, ok := v.data.Link(int(v.order[at.row]), at.col); ok {
				v.on, v.from, v.to = true, at, at
				v.follow(l)
				return
			}
		}
		v.drag = dragCells
		v.to = v.cellAt(m.X, m.Y)
		if !m.Shift || !v.on {
			v.from = v.to
		}
		if !m.Shift {
			v.hit = v.to.row
		}
		v.on = true
		v.s.Redraw()
	}
}

func (v *view) moved(dx, dy float32) {
	down, across := v.bars()
	switch v.drag {
	case noDrag:
		if v.signAt(v.mx, v.my) != v.signAt(v.mx-dx, v.my-dy) {
			v.s.Redraw()
		}
		edge := -1
		if v.has(v.mx, v.my) {
			edge = v.edgeAt(v.mx, v.my)
		}
		if edge != v.edge {
			v.edge = edge
			v.s.Redraw()
		}
	case dragCells:
		if to := v.cellAt(v.inside()); to != v.to {
			v.to = to
			v.s.Redraw()
		}
	case dragTable:
		v.scroll(float64(-dx), float64(-dy))
	case dragDown:
		v.y = (float64(v.my-v.rect.Y-headH) - v.grab) / max(float64(v.h-down.H), 1) * (v.contentH() + barRoom - float64(v.h))
		v.scroll(0, 0)
	case dragAcross:
		w := v.w - barRoom
		v.x = (float64(v.mx-v.rect.X-v.left) - v.grab) / max(float64(w-across.W), 1) * (v.contentW() + barRoom - float64(v.w))
		v.scroll(0, 0)
	case dragEdge:
		w := min(max(float32(float64(v.mx)-v.grab), minW), 4000)
		v.widths[v.col], v.wide[v.col] = w, w
		v.scroll(0, 0)
	}
}

// bars are the thumbs of the scrollbars, of no width where all fits.
func (v *view) bars() (down, across ui.Rect) {
	r := v.rect
	if all, h := v.contentH()+barRoom, float64(v.h); all > h+1 {
		long := max(h*h/all, 28)
		down = ui.Rect{X: r.X + r.W - 9, Y: r.Y + headH + float32(v.y/(all-h)*(h-long)), W: 7, H: float32(long)}
	}
	if all, w := v.contentW()+barRoom, float64(v.w); all > w+1 {
		room := w - barRoom
		long := max(room*w/all, 28)
		across = ui.Rect{X: r.X + v.left + float32(v.x/(all-w)*(room-long)), Y: r.Y + r.H - 9, W: float32(long), H: 7}
	}
	return down, across
}

func (v *view) drawBars(r *render.Renderer2D) {
	down, across := v.bars()
	for _, b := range []ui.Rect{down, across} {
		if b.W > 0 {
			r.FillRoundRect(b.X, b.Y, b.W, b.H, 3.5, ui.RGBA{R: 0.5, G: 0.5, B: 0.5, A: 0.6})
		}
	}
}

func (v *view) menu() {
	c, title := v.columnAt(v.mx), v.my < v.rect.Y+headH
	if !title && len(v.order) > 0 {
		at := v.cellAt(v.mx, v.my)
		if a, b := v.block(); !v.on || at.row < a.row || at.row > b.row || at.col < a.col || at.col > b.col {
			v.on, v.from, v.to = true, at, at
		}
	}
	items := []workbench.MenuItem{
		{Label: "Copy", Keys: "Ctrl+C", Disabled: !v.on, Run: v.copy},
		{Label: "Select all", Keys: "Ctrl+A", Run: v.selectAll}}
	for _, more := range [][]workbench.MenuItem{v.sortMenu(c), v.filterMenu(c, !title), v.holdMenu(c), v.hideMenu(c)} {
		items = append(items, more...)
	}
	if s := strings.TrimSpace(v.current()); !title && s != "" && len(s) < 200 && !strings.ContainsAny(s, "\r\n") {
		items = append(items, workbench.MenuItem{}, workbench.MenuItem{Label: "Only rows with this text", Run: func() {
			v.q.SetText(s)
			v.find = s
			v.sort()
		}})
	}
	if !title && len(v.chosenNotes()) > 0 {
		items = append([]workbench.MenuItem{{Label: "Show the note", Keys: "Shift+F2", Run: v.openNote}, {}}, items...)
	}
	if !title && v.on && v.to.row < len(v.order) {
		if l, ok := v.data.Link(int(v.order[v.to.row]), v.to.col); ok {
			open := []workbench.MenuItem{{Label: "Open the link", Keys: "Ctrl+Click", Run: func() { v.follow(l) }}}
			if l.URL != "" {
				open = append(open, workbench.MenuItem{Label: "Copy the address", Run: func() { ui.CopyText(l.URL); v.s.Say("Copied.") }})
			}
			items = append(append(open, workbench.MenuItem{}), items...)
		}
	}
	v.s.OpenMenu(v.mx, v.my, items)
	v.s.Redraw()
}

// ---- copying ---------------------------------------------------------------------

func (v *view) selectAll() {
	if len(v.order) == 0 {
		return
	}
	v.on, v.from, v.to = true, cell{}, cell{len(v.order) - 1, v.data.Cols - 1}
	v.s.Redraw()
}

// chosen is the chosen cells' text, as spreadsheets take it: tabs between
// the cells, a line for each row. all is false if it was too much.
func (v *view) chosen(limit int) (text string, rows int, all bool) {
	if !v.on || len(v.order) == 0 {
		return "", 0, true
	}
	a, b := v.block()
	if a == b {
		return v.current(), 1, true
	}
	var out strings.Builder
	for i := a.row; i <= min(b.row, len(v.order)-1); i++ {
		if out.Len() > limit {
			return out.String(), rows, false
		}
		if rows > 0 {
			out.WriteByte('\n')
		}
		for c, some := a.col, false; c <= b.col; c++ {
			if v.hidden[c] {
				continue
			}
			if some {
				out.WriteByte('\t')
			}
			some = true
			s := v.data.Cell(int(v.order[i]), c)
			if strings.ContainsAny(s, "\t\r\n\"") {
				s = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
			}
			out.WriteString(s)
		}
		rows++
	}
	return out.String(), rows, true
}

func (v *view) copy() {
	text, rows, all := v.chosen(maxCopy)
	if rows == 0 {
		return
	}
	ui.CopyText(text)
	switch {
	case all && rows > 1 && len(v.order) < v.data.Rows()-v.first():
		v.s.Say(fmt.Sprintf("Copied %d rows: only those that show.", rows))
	case all && v.across():
		v.s.Say("Copied, without the hidden columns.")
	case all:
		v.s.Say("Copied.")
	default:
		v.s.Say(fmt.Sprintf("Only the first %d rows are copied: more is too much for the clipboard.", rows))
	}
}

// Selection is the chosen cells, for a note.
func (v *view) Selection() string {
	if b := v.body(); b != nil {
		return b.Selection()
	}
	text, rows, _ := v.chosen(20_000)
	if rows == 0 {
		return ""
	}
	a, _ := v.block()
	line := v.data.Line(int(v.order[a.row]))
	if v.sheet != "" {
		return fmt.Sprintf("Sheet %s, row %d\n%s", v.sheet, line, text)
	}
	return fmt.Sprintf("Line %d\n%s", line, text)
}

// ---- keys ------------------------------------------------------------------------

func (v *view) leave() {
	if a := v.ctx.App; a != nil && a.UI != nil {
		a.UI.Focus(nil)
	}
	v.s.Redraw()
}

func (v *view) openFind() {
	v.q.SelectAll()
	v.q.RequestFocus()
	v.s.Redraw()
}

// HandleKey: the arrows and pages move among the cells, with Shift they
// choose more.
func (v *view) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && v.pick != nil && v.data != nil {
		if ev.Key == app.KeyEscape {
			v.closePick()
			return true
		}
		return false // it has the keyboard
	}
	if ev.Down {
		if v.pin != nil {
			if done := v.noteKey(ev); done || v.pin != nil {
				return done
			}
		}
		v.dropTip()
	}
	if ev.Down && ev.Alt && !ev.Ctrl && ev.Key == app.KeyDown && v.data != nil && v.body() == nil && v.widths != nil {
		col := 0
		if v.on {
			col = v.to.col
			v.reveal()
		}
		v.openPick(v.step(col, 1, v.step(col, -1, col)))
		return true
	}
	if !ev.Down || ev.Alt || v.data == nil {
		return false
	}
	if ev.Ctrl && ev.Rune == 'f' {
		v.openFind()
		return true
	}
	if v.q.HasFocus() {
		return false
	}
	if b := v.body(); b != nil {
		return b.HandleKey(ev)
	}
	if ev.Ctrl && ev.Rune == 'c' && v.on {
		v.copy()
		return true
	}
	if ev.Ctrl && ev.Rune == 'a' {
		v.selectAll()
		return true
	}
	if isNoteKey(ev) && len(v.chosenNotes()) > 0 {
		v.openNote()
		return true
	}
	if ev.Key == app.KeyEscape && v.on {
		v.on = false
		v.s.Redraw()
		return true
	}
	if len(v.order) == 0 {
		return false
	}
	to, last := v.to, cell{len(v.order) - 1, v.data.Cols - 1}
	page := max(int(v.h/rowH)-1, 1)
	switch ev.Key {
	case app.KeyUp:
		to.row--
	case app.KeyDown:
		to.row++
	case app.KeyLeft:
		to.col = v.step(to.col-1, -1, to.col)
	case app.KeyRight:
		to.col = v.step(to.col+1, 1, to.col)
	case app.KeyPageUp:
		to.row -= page
	case app.KeyPageDown:
		to.row += page
	case app.KeyHome:
		to.col = v.step(0, 1, 0)
		if ev.Ctrl {
			to.row = 0
		}
	case app.KeyEnd:
		to.col = v.step(last.col, -1, last.col)
		if ev.Ctrl {
			to.row = last.row
		}
	default:
		return false
	}
	was := v.to.row
	if !v.on { // the first key only shows where it is
		was = -1
		to = v.cellAt(v.rect.X+v.left, v.rect.Y+headH)
	}
	v.to = cell{min(max(to.row, 0), last.row), min(max(to.col, 0), last.col)}
	if !ev.Shift || !v.on {
		v.from = v.to
	}
	v.on = true
	v.reveal()
	v.s.Redraw()
	if !ev.Shift && v.to.row != was {
		v.tell(false)
	}
	return true
}

// EditAction is for the Edit menu.
func (v *view) EditAction(a ui.EditAction) func() {
	if v.data == nil {
		return nil
	}
	if v.body() != nil && a != ui.EditFind {
		return nil
	}
	switch a {
	case ui.EditCopy:
		if v.on {
			return v.copy
		}
	case ui.EditSelectAll:
		return v.selectAll
	case ui.EditFind:
		return v.openFind
	}
	return nil
}
