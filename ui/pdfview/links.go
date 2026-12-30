package pdfview

// Links: a click on one goes to its place in the file and offers the way back,
// or asks before the browser opens an address. Nothing else is followed.

import (
	"fmt"
	"math"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render/pdf"
	"github.com/sushvibez/gfx/ui/workbench"
)

type linking struct {
	over  *pdf.Link // under the pointer
	down  *pdf.Link // that the button went down on
	downX float32
	downY float32
	back  []spot // the places left by links
}

// Replaced in tests.
var openURL = app.OpenURL

// linkAt is the link at a place of the view, nil if there is none. The later
// ones lie on top.
func (v *view) linkAt(x, y float32) *pdf.Link {
	if !v.has(x, y) || len(v.pages) == 0 || v.last == 0 {
		return nil
	}
	s := v.spotAt(float64(x-v.rect.X), float64(y-v.rect.Y))
	l := v.pages[s.page].links
	for i := len(l) - 1; i >= 0; i-- {
		if k := &l[i]; s.x >= float64(k.X0) && s.x <= float64(k.X1) && s.y >= float64(k.Y0) && s.y <= float64(k.Y1) {
			return k
		}
	}
	return nil
}

// leads is where a link goes, in words for the user.
func leads(l *pdf.Link) string {
	if l.URL != "" {
		if u := workbench.WebAddress(l.URL); u != "" {
			return u
		}
		return "A link that does not open from here"
	}
	return fmt.Sprintf("To page %d", l.Page+1)
}

// follow is for the click of the user.
func (v *view) follow(l *pdf.Link) {
	v.over = nil
	if l.URL == "" {
		if l.Page < 0 || l.Page >= len(v.pages) {
			return
		}
		here := v.spotAt(0, 0)
		if v.back = append(v.back, here); len(v.back) > 100 {
			v.back = v.back[1:]
		}
		if l.Y < 1 {
			v.goTo(l.Page)
			return
		}
		p := &v.pages[l.Page]
		v.y = p.top + p.strip() + float64(l.Y)*v.last - gap/2
		v.clamp()
		v.s.Redraw()
		return
	}
	u := workbench.WebAddress(l.URL)
	if u == "" {
		v.s.Say("Only links to web pages and mail addresses open from here. This one is " + fmt.Sprintf("%.200q", l.URL))
		return
	}
	v.s.Ask("Open this link?", u, "Open", func() {
		if err := openURL(u); err != nil {
			v.s.Say("The link can't be opened: " + err.Error())
		}
	})
}

// goBack returns to where the last link was followed.
func (v *view) goBack() {
	n := len(v.back) - 1
	if n < 0 {
		return
	}
	s := v.back[n]
	v.back = v.back[:n]
	p := &v.pages[s.page]
	v.x, v.y = v.left(s.page, v.last)+s.x*v.last, p.top+p.strip()+s.y*v.last
	v.clamp()
	v.s.Redraw()
}

// released is the button let go: a click, if the pointer has hardly moved.
func (v *view) released(m app.MouseEvent) {
	l := v.down
	v.down = nil
	if l != nil && v.drag == dragText && math.Hypot(float64(m.X-v.downX), float64(m.Y-v.downY)) < 4 {
		v.drag, v.held = noDrag, 0
		v.from = v.to
		v.follow(l)
	}
}
