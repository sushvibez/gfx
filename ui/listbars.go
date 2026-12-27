package ui

// Bars shows scrollbars for as long as the content overflows, in room of
// their own beside and below the rows, so that they cover nothing. A bar
// takes room pixels; where there is none, margin pixels stay free. Its thumb
// can be dragged, and a press beside it brings it there. BarColor colours
// them. It is not for a Horizontal list.
func (e *ListEl) Bars(room, margin float32) *ListEl {
	e.barRoom, e.barMargin = room, margin
	return e
}

// ContentWidth lays the rows out at least px wide, and the list scrolls
// sideways when that is more than it has. It is not for a Horizontal list.
func (e *ListEl) ContentWidth(px float32) *ListEl { e.contentW = px; return e }

// fitBars takes the bars' room off the list's rectangle: a bar can be the
// reason for the other one.
func (e *ListEl) fitBars(r Rect, content float32) Rect {
	if e.barRoom <= 0 || e.horiz {
		return r
	}
	w, h := r.W-e.barMargin, r.H-e.barMargin
	down := content > h
	if down {
		w = r.W - e.barRoom
	}
	if e.contentW > w {
		h = r.H - e.barRoom
		if !down && content > h {
			w = r.W - e.barRoom
		}
	}
	r.W, r.H = max(w, 0), max(h, 0)
	return r
}

// barThumbs are the two bars' thumbs, as wide as nothing where all fits.
func (e *ListEl) barThumbs() (down, across Rect) {
	const least = 24
	s, v := &e.st.scroll, e.view
	thick := e.barRoom - 4
	if m := s.maxY(); m > 0 && v.H > 0 {
		h := min(max(v.H*v.H/s.contentH, least), v.H)
		down = Rect{v.X + v.W + 2, v.Y + (v.H-h)*(s.Y/m), thick, h}
	}
	if m := s.maxX(); m > 0 && v.W > 0 {
		w := min(max(v.W*v.W/s.contentW, least), v.W)
		across = Rect{v.X + (v.W-w)*(s.X/m), v.Y + v.H + 2, w, thick}
	}
	return down, across
}

func (e *ListEl) paintBars(ctx *Context) {
	c := RGBA{R: 0.5, G: 0.5, B: 0.5, A: 0.45}
	if e.hasBarC {
		c = e.barC
	}
	down, across := e.barThumbs()
	for _, b := range []Rect{down, across} {
		if b.W > 0 && b.H > 0 {
			ctx.R.FillRoundRect(b.X, b.Y, b.W, b.H, min(b.W, b.H)/2, c)
		}
	}
}

// listBars is the drag region of the bars. What a drag started from is in
// the state, since the element lives for one frame.
type listBars struct{ e *ListEl }

func (l listBars) contains(x, y float32) bool {
	e, v := l.e, l.e.view
	if !e.rect.contains(x, y) {
		return false
	}
	s := &e.st.scroll
	return s.maxY() > 0 && x >= v.X+v.W && y < v.Y+v.H || s.maxX() > 0 && y >= v.Y+v.H && x < v.X+v.W
}

// pressAt begins a drag, and brings the thumb under the pointer first.
func (l listBars) pressAt(x, y float32) {
	e, s := l.e, &l.e.st.scroll
	down, across := e.barThumbs()
	e.st.across = y >= e.view.Y+e.view.H
	if e.st.across {
		if m := x - across.X; m < 0 || m > across.W {
			l.to(s.X + (m-across.W/2)*s.maxX()/max(e.view.W-across.W, 1))
		}
	} else if m := y - down.Y; m < 0 || m > down.H {
		l.to(s.Y + (m-down.H/2)*s.maxY()/max(e.view.H-down.H, 1))
	}
	s.dragX0, s.dragY0 = s.X, s.Y
}

func (l listBars) drag(dx, dy float32, phase DragPhase) {
	if phase == DragStart {
		return
	}
	e, s := l.e, &l.e.st.scroll
	down, across := e.barThumbs()
	if e.st.across {
		l.to(s.dragX0 + dx*s.maxX()/max(e.view.W-across.W, 1))
	} else {
		l.to(s.dragY0 + dy*s.maxY()/max(e.view.H-down.H, 1))
	}
}

func (l listBars) to(v float32) {
	s := &l.e.st.scroll
	if l.e.st.across {
		s.X = min(max(v, 0), s.maxX())
	} else {
		s.Y = min(max(v, 0), s.maxY())
	}
}
