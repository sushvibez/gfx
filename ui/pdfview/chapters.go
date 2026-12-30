package pdfview

// The chapters that a file lists: a button in the toolbar opens them, and one
// that is chosen is gone to like a link.

import (
	"fmt"

	"github.com/sushvibez/gfx/ui/workbench"
)

func (v *view) openChapters() {
	if len(v.chapters) == 0 {
		return
	}
	rows := make([]workbench.PickRow, len(v.chapters))
	for i, c := range v.chapters {
		rows[i] = workbench.PickRow{Title: c.Title, Detail: fmt.Sprint(c.Page + 1), Level: c.Level,
			Run: func() { v.leap(c.Page, c.Y) }}
	}
	v.s.Pick("Go to a chapter", v.chapterNow(), rows)
}

// chapterNow is the chapter at the upper edge of the view, 0 before the first.
func (v *view) chapterNow() int {
	if len(v.pages) == 0 || v.last == 0 {
		return 0
	}
	here := v.spotAt(0, gap)
	now, page, y := 0, -1, float32(0)
	for i, c := range v.chapters { // they need not be in the order of the pages
		if c.Page > here.page || c.Page == here.page && float64(c.Y) > here.y+1 {
			continue
		}
		if c.Page > page || c.Page == page && c.Y >= y {
			now, page, y = i, c.Page, c.Y
		}
	}
	return now
}

// leap goes to a height on a page, and offers the way back.
func (v *view) leap(page int, y float32) {
	if page < 0 || page >= len(v.pages) || v.last == 0 {
		return
	}
	if v.back = append(v.back, v.spotAt(0, 0)); len(v.back) > 100 {
		v.back = v.back[1:]
	}
	if y < 1 {
		v.goTo(page)
		return
	}
	p := &v.pages[page]
	v.y = p.top + p.strip() + float64(y)*v.last - gap/2
	v.clamp()
	v.s.Redraw()
}
