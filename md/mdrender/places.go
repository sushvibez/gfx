package mdrender

import "github.com/sushvibez/gfx/md"

// Place is where a line of the source is on the page. Lines count from 1.
type Place struct {
	Line int
	Y    float32
}

// place notes one. What is not in the order of the source is left out.
func (l *layouter) place(line int, y float32) {
	p := l.page.Places
	if k := len(p); line < 1 || l.noPlaces || k > 0 && (line < p[k-1].Line || y < p[k-1].Y) {
		return
	}
	l.page.Places = append(p, Place{line, y})
}

// block lays out a block, and notes where its lines are.
func (l *layouter) block(n *md.Node, x, y, w float32, depth int, tight bool) float32 {
	if n.Kind == md.Footnotes { // they are elsewhere in the source
		was := l.noPlaces
		l.noPlaces = true
		defer func() { l.noPlaces = was }()
	}
	l.place(n.Line, y)
	end := l.layBlock(n, x, y, w, depth, tight)
	if n.Line > 0 {
		l.place(n.EndLine+1, end)
	}
	return end
}
