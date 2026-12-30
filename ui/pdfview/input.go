package pdfview

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/pdf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

const textCursor = app.CursorText

type dragging uint8

const (
	noDrag dragging = iota
	dragText
	dragDown   // the bar at the right
	dragAcross // the bar at the bottom
	dragPages  // with the middle button
)

// pointer is what the mouse does.
type pointer struct {
	last   float64 // the scale of the pages as they are laid out
	mx, my float32
	drag   dragging
	held   int     // the button
	grab   float64 // where in the bar's thumb it was taken
	onText bool
}

// place is a place between two characters: before the one at.
type place struct{ page, at int }

func (a place) before(b place) bool { return a.page < b.page || a.page == b.page && a.at < b.at }

// end is after the last character of a page.
const end = 1 << 30

// picked is the selected text and the copying of it.
type picked struct {
	from, to place // to is where the pointer is
	copying  *copying
}

// maxCopy is how much text is copied.
const maxCopy = 20 << 20

type copying struct {
	to       place
	next     int
	at       int
	b        strings.Builder
	unknown  int
	hidden   bool
	unread   []int
	too      bool
	anything bool
}

func (v *view) selection() (a, b place) {
	if v.to.before(v.from) {
		return v.to, v.from
	}
	return v.from, v.to
}

func (v *view) hasSel() bool { return v.from != v.to }

// selIn is what is selected of a page's characters.
func (v *view) selIn(i int) (from, to int) {
	a, b := v.selection()
	if i < a.page || i > b.page || a == b {
		return 0, 0
	}
	n := len(v.pages[i].chars)
	if to = n; i == b.page {
		to = min(b.at, n)
	}
	if i == a.page {
		from = min(a.at, n)
	}
	return from, to
}

// ---- the pointer -----------------------------------------------------------------

func (v *view) has(x, y float32) bool {
	r := v.rect
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// near is the character nearest to a place of the view, how far that is in
// points, and whether the place is in its latter half. at is -1 where the page
// has none.
func (v *view) near(x, y float32) (page, at int, far float64, after bool) {
	s := v.spotAt(float64(x-v.rect.X), float64(y-v.rect.Y))
	chars := v.pages[s.page].chars
	at, far = -1, math.Inf(1)
	for i := range chars {
		c := &chars[i]
		px, py := s.x-float64(c.X), s.y-float64(c.Y)
		dx, dy, ux, uy := float64(c.DX), float64(c.DY), float64(c.UX), float64(c.UY)
		long, high := math.Hypot(dx, dy), math.Hypot(ux, uy)
		if high == 0 {
			continue
		}
		t := 0.0
		if long > 0 {
			t = (px*dx + py*dy) / (long * long)
		}
		u := (px*ux + py*uy) / (high * high)
		off := max(-t, t-1, 0)*long + 4*max(-0.22-u, u-0.85, 0)*high
		if off < far {
			at, far, after = i, off, t > 0.5
		}
	}
	return s.page, at, far, after
}

func (v *view) placeAt(x, y float32) place {
	page, at, _, after := v.near(x, y)
	switch {
	case at < 0:
		return place{page, 0}
	case after:
		at++
	}
	return place{page, at}
}

// Frame gets the window's pointer.
func (v *view) Frame(dt float32, mouse []app.MouseEvent) {
	if v.book == nil || v.last == 0 {
		return
	}
	for _, m := range mouse {
		switch m.Kind {
		case app.MouseMove:
			dx, dy := m.X-v.mx, m.Y-v.my
			v.mx, v.my = m.X, m.Y
			v.moved(dx, dy)
		case app.MouseScroll:
			if !v.has(v.mx, v.my) {
				continue
			}
			switch {
			case m.Ctrl:
				v.zoomTo(v.last/perPoint*math.Exp(-float64(m.ScrollY)/500), float64(v.mx-v.rect.X), float64(v.my-v.rect.Y))
			case m.Shift:
				v.scroll(float64(m.ScrollY+m.ScrollX), 0)
			default:
				v.scroll(float64(m.ScrollX), float64(m.ScrollY))
			}
		case app.MouseDown:
			v.mx, v.my = m.X, m.Y
			if v.has(m.X, m.Y) && v.drag == noDrag {
				v.pressed(m)
			}
		case app.MouseUp:
			if m.Button == v.held {
				v.released(m)
				v.drag, v.held = noDrag, 0
			}
		case app.MouseCancel:
			v.drag, v.held, v.down = noDrag, 0, nil
		}
	}
	if v.pulls() != 0 { // selecting beyond the edge scrolls
		v.scroll(0, v.pulls()*float64(dt)*12)
		v.to = v.placeAt(v.mx, min(max(v.my, v.rect.Y+1), v.rect.Y+v.h-1))
	}
}

// pulls is how far beyond the upper or lower edge a selection is drawn.
func (v *view) pulls() float64 {
	if v.drag != dragText {
		return 0
	}
	return float64(min(v.my-v.rect.Y, 0) + max(v.my-v.rect.Y-v.h, 0))
}

// Animating: frames without input are for that only.
func (v *view) Animating() bool { return v.pulls() != 0 }

func (v *view) scroll(dx, dy float64) {
	v.x, v.y = v.x+dx, v.y+dy
	v.clamp()
	v.s.Redraw()
}

func (v *view) pressed(m app.MouseEvent) {
	down, across := v.bars()
	in := func(r ui.Rect) bool { return r.W > 0 && m.X >= r.X && m.Y >= r.Y && m.X < r.X+r.W && m.Y < r.Y+r.H }
	v.held = m.Button
	switch {
	case m.Button == 3:
		v.held = 0
		v.menu()
	case m.Button == 2:
		v.drag = dragPages
	case m.Button != 1:
		v.held = 0
	case down.W > 0 && m.X >= v.rect.X+v.w-barRoom:
		v.drag, v.grab = dragDown, float64(down.H/2)
		if in(down) {
			v.grab = float64(m.Y - down.Y)
		}
		v.moved(0, 0)
	case across.W > 0 && m.Y >= v.rect.Y+v.h-barRoom:
		v.drag, v.grab = dragAcross, float64(across.W/2)
		if in(across) {
			v.grab = float64(m.X - across.X)
		}
		v.moved(0, 0)
	default:
		v.drag, v.down = dragText, nil
		if v.to = v.placeAt(m.X, m.Y); !m.Shift {
			v.from = v.to
			v.down, v.downX, v.downY = v.linkAt(m.X, m.Y), m.X, m.Y
		}
		v.s.Redraw()
	}
}

func (v *view) moved(dx, dy float32) {
	down, across := v.bars()
	switch v.drag {
	case noDrag:
		on := false
		if v.has(v.mx, v.my) {
			_, at, far, _ := v.near(v.mx, v.my)
			on = at >= 0 && far == 0
		}
		over := v.linkAt(v.mx, v.my)
		if on != v.onText || over != v.over {
			v.onText, v.over = on, over
			v.s.Redraw()
		}
	case dragText:
		if v.pulls() == 0 {
			v.to = v.placeAt(v.mx, v.my)
		}
		v.s.Redraw()
	case dragPages:
		v.scroll(float64(-dx), float64(-dy))
	case dragDown:
		v.y = (float64(v.my-v.rect.Y) - v.grab) / max(float64(v.h-down.H), 1) * (v.high - float64(v.h))
		v.scroll(0, 0)
	case dragAcross:
		w := v.w - barRoom
		v.x = (float64(v.mx-v.rect.X) - v.grab) / max(float64(w-across.W), 1) * (v.wide - float64(w))
		v.scroll(0, 0)
	}
}

// bars are the thumbs of the scrollbars, of no width where all fits.
func (v *view) bars() (down, across ui.Rect) {
	if h := float64(v.h); v.high > h {
		long := max(h*h/v.high, 28)
		down = ui.Rect{X: v.rect.X + v.w - 9, Y: v.rect.Y + float32(v.y/(v.high-h)*(h-long)), W: 7, H: float32(long)}
	}
	if w := float64(v.w) - barRoom; v.wide > w+1 {
		long := max(w*w/v.wide, 28)
		across = ui.Rect{X: v.rect.X + float32(v.x/(v.wide-w)*(w-long)), Y: v.rect.Y + v.h - 9, W: float32(long), H: 7}
	}
	return down, across
}

func (v *view) drawBars(r *render.Renderer2D, c workbench.Colors) {
	down, across := v.bars()
	for _, b := range []ui.Rect{down, across} {
		if b.W > 0 {
			r.FillRoundRect(b.X, b.Y, b.W, b.H, 3.5, ui.RGBA{R: 0.5, G: 0.5, B: 0.5, A: 0.6})
		}
	}
}

func (v *view) menu() {
	items := []workbench.MenuItem{
		{Label: "Copy", Keys: "Ctrl+C", Disabled: !v.hasSel(), Run: v.copy},
		{Label: "Select all", Keys: "Ctrl+A", Run: v.selectAll}, {},
		{Label: "Find...", Icon: "search", Keys: "Ctrl+F", Run: v.openFind}, {},
		{Label: "Fit the width", Keys: "0", Checked: v.fit == fitWidth, Run: func() { v.setFit(fitWidth) }},
		{Label: "Fit the page", Keys: "F", Checked: v.fit == fitPage, Run: func() { v.setFit(fitPage) }}, {},
		{Label: "Open in another program", Run: v.outside}}
	v.s.OpenMenu(v.mx, v.my, items)
}

// ---- selecting and copying -------------------------------------------------------

func (v *view) selectAll() {
	v.from, v.to = place{0, 0}, place{len(v.pages) - 1, end}
	v.s.Redraw()
}

// pickWord selects the word under the pointer.
func (v *view) pickWord() {
	i, at, far, _ := v.near(v.mx, v.my)
	if at < 0 || far > 0 {
		return
	}
	chars := v.pages[i].chars
	word := func(n int) bool {
		r, _ := utf8.DecodeRuneInString(chars[n].Text)
		return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_'
	}
	a, b := at, at+1
	if word(at) {
		for a > 0 && chars[a].Break == 0 && word(a-1) {
			a--
		}
		for b < len(chars) && chars[b].Break == 0 && word(b) {
			b++
		}
	}
	v.drag, v.held = noDrag, 0
	v.from, v.to = place{i, a}, place{i, b}
	v.s.Redraw()
}

// copy puts the selected text on the clipboard, once all of it is read.
func (v *view) copy() {
	if !v.hasSel() {
		return
	}
	a, b := v.selection()
	v.copying = &copying{to: b, next: a.page, at: a.at}
	v.s.Redraw()
}

// copyOn goes on with it, and returns the page whose text it needs, or -1.
func (v *view) copyOn() int {
	c := v.copying
	if c == nil {
		return -1
	}
	for ; c.next <= c.to.page && c.next < len(v.pages); c.next++ {
		p := &v.pages[c.next]
		if v.lacksText(c.next) {
			return c.next
		}
		if p.failed {
			c.unread = append(c.unread, c.next+1)
			c.at = 0
			continue
		}
		from, to := min(c.at, len(p.chars)), len(p.chars)
		if c.next == c.to.page {
			to = min(c.to.at, to)
		}
		c.at = 0
		if from >= to {
			continue
		}
		if c.b.Len() > 0 {
			c.b.WriteByte('\n')
		}
		for i := range p.chars[from:to] {
			x := &p.chars[from+i]
			if x.Text == pdf.Unknown {
				c.unknown++
			}
			c.hidden = c.hidden || x.Hidden
		}
		c.b.WriteString(pdf.Join(p.chars[from:to]))
		if c.b.Len() > maxCopy {
			c.too = true
			break
		}
	}
	v.copying = nil
	v.copied(c)
	return -1
}

func (v *view) copied(c *copying) {
	if c.b.Len() == 0 {
		if len(c.unread) > 0 {
			v.s.Say("Nothing was copied: the text can't be read.")
		} else {
			v.s.Say("Nothing was copied: there is no text in it.")
		}
		return
	}
	ui.CopyText(c.b.String())
	say := []string{"Copied."}
	if c.unknown == 1 {
		say = append(say, "The file does not say what 1 character is; "+pdf.Unknown+" stands for it.")
	} else if c.unknown > 1 {
		say = append(say, fmt.Sprintf("The file does not say what %d characters are; %s stands for them.", c.unknown, pdf.Unknown))
	}
	if len(c.unread) > 0 {
		say = append(say, "The text of "+pagesOf(c.unread)+" can't be read and is missing.")
	}
	if c.hidden {
		say = append(say, "Some of it is text that the page does not show, as behind a scan, and can differ from what you see.")
	}
	if c.too {
		say = append(say, fmt.Sprintf("It ends at page %d: more is too much for the clipboard.", c.next+1))
	}
	v.s.Say(strings.Join(say, " "))
}

func pagesOf(l []int) string {
	if len(l) == 1 {
		return fmt.Sprintf("page %d", l[0])
	}
	var out []string
	for i, n := range l {
		if i == 5 {
			return "pages " + strings.Join(out, ", ") + fmt.Sprintf(" and %d more", len(l)-i)
		}
		out = append(out, strconv.Itoa(n))
	}
	return "pages " + strings.Join(out, ", ")
}

// Selection is what goes with the file into a note: the page, and the text as
// far as it is in view.
func (v *view) Selection() string {
	if !v.hasSel() {
		return ""
	}
	a, b := v.selection()
	var out strings.Builder
	fmt.Fprintf(&out, "Page %d", a.page+1)
	for i := a.page; i <= b.page && i < len(v.pages) && out.Len() < 4000; i++ {
		if from, to := v.selIn(i); to > from {
			out.WriteByte('\n')
			out.WriteString(pdf.Join(v.pages[i].chars[from:min(to, from+4000)]))
		}
	}
	return out.String()
}

// ---- keys ------------------------------------------------------------------------

// HandleKey: the arrows and pages, + and -, 0 and F to fit, C for the chapters, and the usual
// ones for copying and finding.
func (v *view) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && ev.Alt && !ev.Ctrl && !ev.Shift && ev.Key == app.KeyLeft && len(v.back) > 0 {
		v.goBack()
		return true
	}
	if !ev.Down || ev.Alt || v.book == nil {
		return false
	}
	typing := v.num.HasFocus() || v.q.HasFocus()
	if ev.Key == app.KeyF3 {
		if !v.open || v.query == "" {
			v.openFind()
		} else if ev.Shift {
			v.step(-1)
		} else {
			v.step(1)
		}
		return true
	}
	if ev.Ctrl {
		switch ev.Rune {
		case 'f':
			v.openFind()
		case 'g':
			v.num.SelectAll()
			v.num.RequestFocus()
			v.s.Redraw()
		case 'c':
			if typing || !v.hasSel() {
				return false
			}
			v.copy()
		case 'a':
			if typing {
				return false
			}
			v.selectAll()
		default:
			switch {
			case ev.Key == app.KeyHome && !typing:
				v.goTo(0)
			case ev.Key == app.KeyEnd && !typing:
				v.goTo(len(v.pages) - 1)
			default:
				return false
			}
		}
		return true
	}
	if typing {
		return false
	}
	line, leaf := 60.0, float64(v.h)*0.9
	switch ev.Key {
	case app.KeyUp:
		v.scroll(0, -line)
	case app.KeyDown:
		v.scroll(0, line)
	case app.KeyLeft:
		v.scroll(-line, 0)
	case app.KeyRight:
		v.scroll(line, 0)
	case app.KeyPageUp:
		v.scroll(0, -leaf)
	case app.KeyPageDown:
		v.scroll(0, leaf)
	case app.KeyHome:
		v.goTo(0)
	case app.KeyEnd:
		v.scroll(0, v.high)
	case app.KeyEscape:
		switch {
		case v.hasSel():
			v.from = v.to
			v.s.Redraw()
		case v.open:
			v.closeFind()
		default:
			return false
		}
	case app.KeyNone:
		switch ev.Rune {
		case '+', '=':
			v.zoomBy(1.25)
		case '-', '_':
			v.zoomBy(0.8)
		case '0':
			v.setFit(fitWidth)
		case '1':
			v.zoomTo(1, float64(v.w)/2, 0)
		case 'f', 'F':
			v.setFit(fitPage)
		case 'c', 'C':
			if len(v.chapters) == 0 {
				return false
			}
			v.openChapters()
		case ' ':
			if ev.Shift {
				leaf = -leaf
			}
			v.scroll(0, leaf)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// EditAction is for the Edit menu.
func (v *view) EditAction(a ui.EditAction) func() {
	if v.book == nil {
		return nil
	}
	switch a {
	case ui.EditCopy:
		if v.hasSel() {
			return v.copy
		}
	case ui.EditSelectAll:
		return v.selectAll
	case ui.EditFind:
		return v.openFind
	}
	return nil
}
