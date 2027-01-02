package mdpane

import (
	"math"
	"sort"
	"strings"

	"github.com/sushvibez/gfx/md/mdrender"
)

// Above and below the page in its view.
const (
	padTop    = 20
	padBottom = 40
)

// place is where the page is, as a line of its text: workbench.Follower. It stays
// there when the page is laid out again, for an edit, another width or a picture
// that has come.
//
// The line is at the top of the view at the page's top, at the bottom at its end,
// and as far down as the page is scrolled in between, as in codeview.
type place struct {
	line  float64 // from 1; 0 is 1
	caret int     // to keep in sight, 0 for none
	moved bool    // by the user

	at, viewH float32 // where line was, in a view of that height
	marks     []mark  // of the last layout; nil before it
}

// mark is where a line is in what is scrolled.
type mark struct{ line, y float64 }

// marksOf are the lines of a page, with its two ends.
func marksOf(p *mdrender.Page, lines int) []mark {
	out := []mark{{1, 0}}
	for _, x := range p.Places {
		if l, y := float64(x.Line), float64(x.Y)+padTop; l <= float64(lines+1) && x.Y <= p.H {
			out = append(out, mark{l, y})
		}
	}
	return append(out, mark{float64(lines + 1), float64(p.H) + padTop + padBottom})
}

func between(x, x0, x1, y0, y1 float64) float64 {
	if x1 <= x0 {
		return y0
	}
	return y0 + (y1-y0)*min(max((x-x0)/(x1-x0), 0), 1)
}

// yOf is where a line is, and lineOf which line is there.
func yOf(m []mark, line float64) float64 {
	i := sort.Search(len(m), func(i int) bool { return m[i].line > line })
	if i == len(m) {
		return m[i-1].y
	}
	if i == 0 {
		return 0
	}
	return between(line, m[i-1].line, m[i].line, m[i-1].y, m[i].y)
}

func lineOf(m []mark, y float64) float64 {
	i := sort.Search(len(m), func(i int) bool { return m[i].y > y })
	if i == len(m) {
		return m[i-1].line
	}
	if i == 0 {
		return 1
	}
	return between(y, m[i-1].y, m[i].y, m[i-1].line, m[i].line)
}

// most is how far the page can be scrolled, and how high it is.
func (p *page) most() (most, high float64) {
	high = p.marks[len(p.marks)-1].y
	return max(high-float64(p.scroll.ViewH()), 0), high
}

// laid is told that the page has a new layout.
func (p *page) laid(l *mdrender.Page) {
	p.marks = marksOf(l, strings.Count(p.src, "\n")+1)
	p.settle()
}

// settle scrolls to the line.
func (p *page) settle() {
	if p.marks == nil {
		return
	}
	most, high := p.most()
	y := yOf(p.marks, max(p.line, 1)) * most / high
	if view := float64(p.scroll.ViewH()); p.caret > 0 && view > 0 {
		at, end := yOf(p.marks, float64(p.caret)), yOf(p.marks, float64(p.caret+1))
		if end+10 > y+view {
			y = end + 10 - view
		}
		if at-10 < y {
			y = at - 10
		}
	}
	p.scroll.Y = float32(min(max(y, 0), most))
	p.at, p.viewH = p.scroll.Y, p.scroll.ViewH()
}

// track sees whether the user has scrolled the page since.
func (p *page) track() {
	switch {
	case p.marks == nil:
	case p.viewH != p.scroll.ViewH():
		p.settle()
	case math.Abs(float64(p.scroll.Y-p.at)) > 1:
		most, high := p.most()
		p.line, p.caret, p.moved, p.at = 1, 0, true, p.scroll.Y
		if most > 0 {
			p.line = lineOf(p.marks, float64(p.scroll.Y)*high/most)
		}
	}
}

func (p *page) Place() (line float64, moved bool) {
	p.track()
	moved, p.moved = p.moved, false
	return max(p.line, 1), moved
}

func (p *page) ShowPlace(line float64, caret int) {
	p.line, p.caret, p.moved = line, caret, false
	p.settle()
}

// Follow is Update that keeps the pictures.
func (p *page) Follow(data []byte) error {
	if err := check(data); err != nil {
		return err
	}
	if p.src = strings.TrimPrefix(string(data), "\ufeff"); p.view != nil {
		p.view.SetSource(p.src)
	}
	return nil
}
