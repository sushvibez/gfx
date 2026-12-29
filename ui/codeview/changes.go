package codeview

import (
	"slices"

	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// What has changed in a Doc against an older state of it, as marks between
// the numbers and the text, and beside the scrollbar. The caller compares,
// and gives the new marks after each edit.

// ChangeKind is what has become of lines. Each has a form as well as a colour.
type ChangeKind uint8

const (
	ChangeNew  ChangeKind = iota // lines that are new: a bar
	ChangeMade                   // lines that are other ones now: a bar with gaps
	ChangeGone                   // lines were here that are gone: a wedge
)

// Change marks the lines From..To, which count from 0. A ChangeGone has none:
// it stands before the line From.
type Change struct {
	From, To int
	Kind     ChangeKind
}

const (
	changeX = 12 // from the text's left edge back to a mark
	changeW = 4
	wedge   = 5
)

// SetChanges gives the marks, in order. Only a Doc shows them.
func (v *View) SetChanges(list []Change) {
	v.changes = list
	v.o.Redraw()
}

// Changes are the marks as they were given.
func (v *View) Changes() []Change { return v.changes }

// ChangeAt is the one that the cursor is in or, of ChangeGone, before whose
// line it is; -1 for none.
func (v *View) ChangeAt() int {
	line, _ := v.Caret()
	return v.changeOf(line - 1)
}

func (v *View) changeOf(line int) int {
	return slices.IndexFunc(v.changes, func(c Change) bool { from, to := v.changeLines(c); return from <= line && line <= to })
}

// changeLines are its first and its last line, for the cursor.
func (v *View) changeLines(c Change) (first, last int) {
	first = c.From
	if v.doc != nil { // what is gone may have been at the end
		first = min(first, v.doc.Lines()-1)
	}
	return first, max(first, c.To-1)
}

// NextChange is the one after the cursor's line, or with -1 the one before,
// and beyond the last the first again; -1 for none.
func (v *View) NextChange(step int) int {
	n := len(v.changes)
	if n == 0 {
		return -1
	}
	at, _ := v.Caret()
	at--
	if step > 0 {
		i := slices.IndexFunc(v.changes, func(c Change) bool { from, _ := v.changeLines(c); return from > at })
		return max(i, 0)
	}
	for i, c := range slices.Backward(v.changes) {
		if _, last := v.changeLines(c); last < at {
			return i
		}
	}
	return n - 1
}

// GoToChange puts the cursor on its first line.
func (v *View) GoToChange(i int) {
	if i >= 0 && i < len(v.changes) {
		v.GoTo(v.changes[i].From + 1)
	}
}

// changeRows are the rows that one covers.
func (v *View) changeRows(c Change) (from, to int) {
	at := func(line int) int {
		if line >= v.doc.Lines() {
			return v.doc.Rows()
		}
		return v.doc.rowOf(line)
	}
	return at(c.From), at(c.To)
}

// ChangeBox is where the lines of a mark are now, from the top of the view:
// both can be out of sight.
func (v *View) ChangeBox(i int) (top, bottom float32) {
	if v.doc == nil || i < 0 || i >= len(v.changes) {
		return 0, 0
	}
	from, to := v.changeRows(v.changes[i])
	at := func(row int) float32 { return float32(float64(row)*float64(v.rowH) - v.y) }
	return at(from), at(to)
}

// Box is where the text was drawn last, below its search field, and TextX
// where its letters begin in there.
func (v *View) Box() ui.Rect   { return v.rect }
func (v *View) TextX() float32 { return v.numW }

// RowHeight is how high a row is, once it was drawn.
func (v *View) RowHeight() float32 { return v.rowH }

func (v *View) changeColor(k ChangeKind) ui.RGBA {
	st := &v.o.Style
	return [...]ui.RGBA{ChangeNew: st.New, ChangeMade: st.Made, ChangeGone: st.Gone}[k]
}

func (v *View) drawChanges(r *render.Renderer2D) {
	if v.doc == nil || len(v.changes) == 0 {
		return
	}
	x, high := v.rect.X+v.numW-changeX, v.rect.H
	first, _ := v.doc.line(min(v.Top(), v.doc.Rows()-1))
	i, _ := slices.BinarySearchFunc(v.changes, first, func(c Change, at int) int { return max(c.To, c.From+1) - at })
	for ; i < len(v.changes); i++ {
		c := v.changes[i]
		top, bottom := v.ChangeBox(i)
		if top > high {
			break
		}
		col := v.changeColor(c.Kind)
		switch y := v.rect.Y; c.Kind {
		case ChangeNew:
			top, bottom = max(top, 0), min(bottom, high)
			r.FillRect(x, y+top, changeW, bottom-top, col)
		case ChangeMade:
			const long, gap = 5, 2
			if top < 0 { // the gaps move along with the text
				top += float32(int(-top/(long+gap))) * (long + gap)
			}
			for ; top < min(bottom, high); top += long + gap {
				r.FillRect(x, y+top, changeW, min(long, bottom-top), col)
			}
		case ChangeGone:
			for k := range 2*wedge - 1 {
				w := float32(wedge - max(k-wedge+1, wedge-1-k))
				r.FillRect(x, y+top-wedge+float32(k)+0.5, w, 1, col)
			}
		}
	}

	// Beside the scrollbar, all of them.
	if down, _ := v.bars(); down.W > 0 {
		rows, last := float32(max(v.doc.Rows(), 1)), float32(-1)
		for _, c := range v.changes {
			from, to := v.changeRows(c)
			top := float32(int(high * float32(from) / rows))
			if h := max(high*float32(to)/rows-top, 2); top+h > last+1 {
				top = max(top, last)
				r.FillRect(v.rect.X+v.rect.W-3, v.rect.Y+min(top, high-2), 3, h, v.changeColor(c.Kind))
				last = top + h
			}
		}
	}
}

// pressedChange is the mark at a place, -1 for none.
func (v *View) pressedChange(x, y float32) int {
	left := v.rect.X + v.numW - changeX
	if v.doc == nil || x < left-4 || x > left+changeW+4 {
		return -1
	}
	y -= v.rect.Y
	hit := -1
	for i, c := range v.changes {
		top, bottom := v.ChangeBox(i)
		switch {
		case top > y+wedge+1:
			return hit
		case c.Kind == ChangeGone && y <= top+wedge+1:
			return i // it is the smaller one to hit
		case y >= top && y < bottom:
			hit = i
		}
	}
	return hit
}
