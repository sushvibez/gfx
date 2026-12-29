package table

import (
	"slices"

	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
	"github.com/sushvibez/gfx/ui/workbench"
)

// ---- the colours of a workbook ---------------------------------------------------

func (x *sheet) findColors(cols int) {
	none := func(s xlsx.Span) bool { return s.Look == (xlsx.Look{}) || int(s.From) >= cols }
	if slices.ContainsFunc(x.cols, func(s xlsx.Span) bool { return !none(s) }) {
		x.colored = len(x.paint) - 1
		return
	}
	for r, p := range x.paint {
		if p.Rest != (xlsx.Look{}) || slices.ContainsFunc(p.Spans, func(s xlsx.Span) bool { return !none(s) }) {
			x.colored = r
		}
	}
}

// look is how the file colours a cell.
func (d *Data) look(r, c int) xlsx.Look {
	x := d.sheet
	if x == nil || r > x.colored {
		return xlsx.Look{}
	}
	if top, ok := x.tops[place{int32(r), int32(c)}]; ok {
		r = int(top)
	}
	l, ok := x.paint[r].At(c)
	if !ok {
		l, _ = xlsx.Paint{Spans: x.cols}.At(c)
	}
	return l
}

// colored is whether the file has colours for the rows that show.
func (v *view) colored() bool {
	return v.data != nil && v.data.sheet != nil && v.data.sheet.colored >= v.first()
}

// shades are a look's colours in the window's theme.
type shades struct{ back, ink ui.RGBA }

// shade is how a cell shows.
func (v *view) shade(l xlsx.Look, chosen bool) shades {
	c := v.s.Colors()
	if l == (xlsx.Look{}) || v.white {
		if chosen {
			return shades{c.RowFocus, c.Text}
		}
		return shades{c.Panel, c.Text}
	}
	if v.shadeOf != c || v.shades == nil {
		v.shades, v.shadeOf = map[shadeKey]shades{}, c
	}
	k := shadeKey{l, chosen}
	s, ok := v.shades[k]
	if !ok {
		s.back, s.ink = c.FromPage(rgba(l.Fill), rgba(l.Ink))
		if chosen {
			if l.Fill == 0 {
				s.back = c.RowFocus
			} else {
				s.back = theme.Mix(s.back, c.RowFocus, 0.5)
			}
			s.ink = theme.ReadableOn(s.back, s.ink)
		}
		v.shades[k] = s
	}
	return s
}

type shadeKey struct {
	xlsx.Look
	chosen bool
}

func rgba(c xlsx.Color) ui.RGBA {
	if c == 0 {
		return ui.RGBA{}
	}
	return ui.RGB(uint32(c) & 0xFFFFFF)
}

func (v *view) switchColors() {
	v.white = !v.white
	v.s.Redraw()
}

// ---- columns that stay in view ---------------------------------------------------

// part are columns that are drawn together: those that stay in view, or those
// that scroll.
type part struct {
	from, to int
	x, w     float32 // where they show
	off      float64 // how far they are scrolled
}

// parts are what the cells are drawn in, the ones that stay last.
func (v *view) parts() []part {
	at := v.rect.X + v.left
	n, w := v.holds()
	if n == 0 || v.x == 0 {
		return []part{{0, len(v.widths), at, v.w, v.x}}
	}
	return []part{{n, len(v.widths), at + w, v.w - w, v.x}, {0, n, at, w, 0}}
}

// start is where a column begins in a part.
func (v *view) start(p part, c int) float32 {
	x := float64(v.rect.X+v.left) - p.off
	for _, w := range v.widths[:c] {
		x += float64(w)
	}
	return float32(x)
}

// wanted is how many columns shall stay in view: what the user has said, or
// the file.
func (v *view) wanted() int {
	n := v.hold - 1
	if v.hold == 0 && v.data != nil && v.data.sheet != nil {
		n = v.data.sheet.hold
	}
	return max(min(n, len(v.widths)), 0)
}

// holds is how many do, and their width. They leave a part of the pane to the
// others; in a narrow one there are fewer of them.
func (v *view) holds() (n int, w float32) {
	for _, one := range v.widths[:v.wanted()] {
		if w+one > v.w*0.75 {
			break
		}
		n++
		w += one
	}
	return n, w
}

// keepTo has the first n columns stay in view.
func (v *view) keepTo(n int) {
	v.hold = n + 1
	if got, _ := v.holds(); got < v.wanted() {
		if got == 0 {
			v.s.Say("There is no room to keep that column in view. It will stay once the window is wider or the column narrower.")
		} else {
			v.s.Say("There is only room to keep " + count(got, "column") + " in view. The others stay once there is more.")
		}
	}
	v.clamp()
	v.s.Redraw()
}

func (v *view) holdMenu(c int) []workbench.MenuItem {
	n := v.wanted()
	return []workbench.MenuItem{{},
		{Label: "Keep in view up to this column", Checked: n == c+1, Run: func() { v.keepTo(c + 1) }},
		{Label: "Let all columns scroll", Disabled: n == 0, Run: func() { v.keepTo(0) }}}
}
