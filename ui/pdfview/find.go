package pdfview

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/render/pdf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// finding is the search for a text. Pages are read for it one after the other.
type finding struct {
	open  bool
	q     *ui.InputState
	query string // as pdf.FoldQuery has it

	now   place // the match that is gone to: at is its number on the page
	has1  bool  // there is one
	jump  bool  // it is still to be brought into view
	seek  *seek
	begin int // the page to look from
}

// seek is the way to the next match, page by page.
type seek struct{ page, dir, tried int }

// fields says what the two fields of the pane do.
func (v *view) fields() {
	v.num.OnSubmit(func(s string) {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			v.goTo(n - 1)
		}
		v.leave()
	})
	v.num.OnCancel(v.leave)
	v.q.OnEdit(func(s string) { v.setQuery(s) })
	v.q.OnSubmit(func(string) { v.step(1) })
	v.q.OnCancel(v.closeFind)
}

// leave gives the keyboard back to the pages.
func (v *view) leave() {
	if a := v.ctx.App; a != nil && a.UI != nil {
		a.UI.Focus(nil)
	}
	v.s.Redraw()
}

func (v *view) openFind() {
	if !v.open {
		v.open, v.begin, v.has1 = true, v.current(), false
	}
	if a, b := v.selection(); a.page == b.page && v.hasSel() {
		if from, to := v.selIn(a.page); to-from < 100 {
			if s := pdf.Join(v.pages[a.page].chars[from:to]); !strings.Contains(s, "\n") && !strings.Contains(s, pdf.Unknown) {
				v.q.SetText(s)
				v.begin = a.page
			}
		}
	}
	v.setQuery(v.q.Text.Get())
	v.q.SelectAll()
	v.q.RequestFocus()
	v.s.Redraw()
}

func (v *view) closeFind() {
	v.open, v.seek, v.jump, v.has1 = false, nil, false, false
	v.leave()
}

func (v *view) setQuery(s string) {
	q := pdf.FoldQuery(s)
	if q == v.query && v.has1 {
		return
	}
	v.query = q
	if v.has1 {
		v.begin = v.now.page
	}
	v.again()
}

// again looks for the query from the beginning, in the pages as they are now.
func (v *view) again() {
	v.has1, v.jump, v.seek = false, false, nil
	for i := range v.pages {
		p := &v.pages[i]
		switch {
		case p.failed || v.query == "":
			p.found = 0
		case p.kept:
			p.found = count(p.folded, v.query)
		default:
			p.found = -1
		}
	}
	if v.open && v.query != "" && len(v.pages) > 0 {
		v.seek = &seek{page: min(v.begin, len(v.pages)-1), dir: 1}
	}
	v.s.Redraw()
}

// step goes to the next match, or to the one before.
func (v *view) step(dir int) {
	if v.query == "" || len(v.pages) == 0 {
		return
	}
	from := v.begin
	if v.has1 {
		if n := v.now.at + dir; n >= 0 && n < v.pages[v.now.page].found {
			v.now.at, v.jump = n, true
			v.s.Redraw()
			return
		}
		from = v.now.page + dir
	}
	n := len(v.pages)
	v.seek = &seek{page: ((from % n) + n) % n, dir: dir}
	v.s.Redraw()
}

// findOn goes on with the search, and returns the page whose text it needs,
// or -1.
func (v *view) findOn() int {
	if !v.open || v.query == "" {
		return -1
	}
	n := len(v.pages)
	for v.seek != nil {
		s := v.seek
		p := &v.pages[s.page]
		if p.found < 0 {
			return s.page
		}
		if p.found > 0 {
			v.now, v.has1, v.jump, v.seek = place{s.page, 0}, true, true, nil
			if s.dir < 0 {
				v.now.at = p.found - 1
			}
			break
		}
		if s.tried++; s.tried >= n {
			v.seek = nil
			break
		}
		s.page = (s.page + s.dir + n) % n
	}
	if v.jump && v.lacksText(v.now.page) {
		return v.now.page
	}
	for i := range v.pages { // and how many there are
		if v.pages[i].found < 0 {
			return i
		}
	}
	return -1
}

// hitsOf are the matches on a page whose characters are there.
func (v *view) hitsOf(i int) [][2]int {
	p := &v.pages[i]
	if p.hitOf != v.query {
		p.hits, p.hitOf = pdf.Find(p.chars, v.query), v.query
	}
	return p.hits
}

func (v *view) isNow(page, n int) bool { return v.has1 && v.now == place{page, n} }

// toHit brings the match into view that was gone to.
func (v *view) toHit() {
	if !v.jump || !v.pages[v.now.page].has {
		return
	}
	v.jump = false
	p := &v.pages[v.now.page]
	hits := v.hitsOf(v.now.page)
	if v.now.at >= len(hits) {
		return
	}
	c := p.chars[hits[v.now.at][0]]
	x := v.left(v.now.page, v.last) + float64(c.X)*v.last
	y := p.top + p.strip() + float64(c.Y)*v.last
	w, h := float64(v.w), float64(v.h)
	if y < v.y+40 || y > v.y+h-40 {
		v.y = y - h/3
	}
	if x < v.x+20 || x > v.x+w-80 {
		v.x = x - w/3
	}
	v.clamp()
}

// result says how the search stands, and what it could not look at.
func (v *view) result() (says, lacks string) {
	if v.query == "" {
		return "", ""
	}
	sum, before, left := 0, 0, 0
	var blank, unknown, failed, unseen int
	for i := range v.pages {
		p := &v.pages[i]
		if v.has1 && i == v.now.page {
			before = sum
		}
		if p.found < 0 {
			left++
			continue
		}
		sum += p.found
		if p.unseen {
			unseen++
		}
		switch {
		case p.failed:
			failed++
		case p.blank && p.read:
			blank++
		case p.unknown:
			unknown++
		}
	}
	switch {
	case left > 0:
		says = fmt.Sprintf("%d so far, %d pages to go", sum, left)
	case sum == 0:
		says = "Not found"
	case v.has1:
		says = fmt.Sprintf("%d of %d", before+v.now.at+1, sum)
	default:
		says = fmt.Sprintf("%d found", sum)
	}
	var l []string
	add := func(n int, one, more string) {
		if n == 1 {
			l = append(l, "1 page "+one)
		} else if n > 1 {
			l = append(l, fmt.Sprintf("%d pages %s", n, more))
		}
	}
	// The first is what matters most: it is there to be read when the pane is narrow.
	add(unseen, "has text that can differ from what is seen", "have text that can differ from what is seen")
	add(blank, "has no text", "have no text")
	add(unknown, "has characters that can't be told", "have characters that can't be told")
	add(failed, "can't be read", "can't be read")
	return says, strings.Join(l, ", ")
}

func (v *view) findBar(c workbench.Colors) ui.Element {
	says, lacks := v.result()
	row := ui.Div().Row().CrossFill().H(36).PadXY(6, 0).Gap(4).ItemsCenter().BorderBottom(1, c.Line).Children(
		ui.Input(v.q, 220).SizePx(13).Border(1, c.Outline).Bg(c.Panel).TextColor(c.Text).Placeholder("Find in the PDF", c.Faint),
		v.button("prev", "Match before", "Shift+F3", false, func() { v.step(-1) }),
		v.button("down", "Next match", "Enter or F3", false, func() { v.step(1) }),
		v.small(says, c.Muted))
	if lacks != "" {
		row.Children(workbench.Icon("warning", 14, c.Yellow), v.small(lacks, c.Muted).Truncate())
	}
	return row.Children(ui.Div().Grow(), v.button("close", "Close", "Esc", false, v.closeFind))
}
