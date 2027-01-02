package codeview

import "github.com/sushvibez/gfx/ui"

// A place in a text, for a view of something else that scrolls with it: a line,
// from 1, with a fraction. It is at the top of the view when the text is at its
// top, at the bottom when it is at its end, and in between it is as far down the
// view as the text is scrolled, so that two views of different heights come to
// both ends together.

// Scrolled is how far down the text is scrolled, in pixels.
func (v *View) Scrolled() float64 { return v.y }

// Rect is where the text was last drawn.
func (v *View) Rect() ui.Rect { return v.rect }

// byLine is a source with lines that may take several rows.
type byLine interface {
	Lines() int
	Rows() int
	line(row int) (line, part int)
	rowOf(line int) int
}

func (v *View) high() float64 { return float64(v.src.Rows()+1) * float64(v.rowH) }

// Place is where the view is.
func (v *View) Place() float64 {
	_, most := v.limits()
	if most <= 0 || v.y <= 0 {
		return 1
	}
	at := min(v.y*v.high()/most/float64(v.rowH), float64(v.src.Rows()))
	l, ok := v.src.(byLine)
	if !ok {
		return at + 1
	}
	if at >= float64(l.Rows()) {
		return float64(l.Lines() + 1)
	}
	line, part := l.line(int(at))
	return 1 + float64(line) + (float64(part)+at-float64(int(at)))/float64(rowsIn(l, line))
}

func rowsIn(l byLine, line int) int {
	if line+1 >= l.Lines() {
		return max(l.Rows()-l.rowOf(line), 1)
	}
	return max(l.rowOf(line+1)-l.rowOf(line), 1)
}

// ShowPlace goes to a place.
func (v *View) ShowPlace(place float64) {
	if v.rect.H == 0 { // its size is not known yet
		v.wantPlace = place
		v.o.Redraw()
		return
	}
	v.toPlace(place)
	v.o.Redraw()
}

func (v *View) toPlace(place float64) {
	_, most := v.limits()
	at := max(place-1, 0)
	if l, ok := v.src.(byLine); ok {
		if at >= float64(l.Lines()) {
			v.y = most
			return
		}
		line := int(at)
		at = float64(l.rowOf(line)) + (at-float64(line))*float64(rowsIn(l, line))
	}
	if at >= float64(v.src.Rows()) {
		v.y = most
		return
	}
	v.y = at * float64(v.rowH) * most / v.high()
	v.clamp()
}
