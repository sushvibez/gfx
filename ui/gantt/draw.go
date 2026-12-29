package gantt

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
	"github.com/sushvibez/gfx/ui/workbench"
)

const (
	rowH    = 26
	headH   = 40
	barH    = 14
	barRoom = 12 // for the scrollbars
	textPx  = 13
	smallPx = 11.5
	margin  = 24 // pixels before the first day and after the last
	half    = 7  // of a milestone's width
	gap     = 7  // from a bar to where its lines turn
)

// ---- where things are ------------------------------------------------------------

func (g *chart) w() float32 { return max(g.rect.W-g.left, 1) }
func (g *chart) h() float32 { return max(g.rect.H-headH, 1) }

// reach are the first and the last day that can be scrolled to: the plan's, and
// today if that is not far.
func (g *chart) reach() (from, to day) {
	from, to = g.p.from, g.p.to
	now := today()
	if from > to {
		return now - 30, now + 60
	}
	if now < from && from-now < 400 {
		from = now
	}
	if now > to && now-to < 400 {
		to = now
	}
	return from, to
}

// xAt is where a day begins in the window. Day 0 of the scale is the first one
// in reach.
func (g *chart) xAt(d day) float32 {
	from, _ := g.reach()
	return float32(float64(g.rect.X+g.left+margin) + float64(d-from)*g.px - g.x)
}

// dayAt is the day at a place, with its fraction.
func (g *chart) dayAt(x float32) float64 {
	from, _ := g.reach()
	return float64(from) + (float64(x-g.rect.X-g.left-margin)+g.x)/g.px
}

func (g *chart) contentW() float64 {
	from, to := g.reach()
	return float64(to-from+1)*g.px + 2*margin + beyond
}

// beyond is the room for the texts beside the last bars.
const beyond = 150

func (g *chart) contentH() float64 { return float64(len(g.lines)) * rowH }

func (g *chart) clamp() {
	if g.px == 0 {
		return
	}
	g.x = max(0, min(g.x, g.contentW()-float64(g.w())+barRoom))
	g.y = max(0, min(g.y, g.contentH()-float64(g.h())+barRoom))
}

func (g *chart) middle() float32 { return g.rect.X + g.left + g.w()/2 }

// zoom has the day at x stay where it is.
func (g *chart) zoom(px float64, x float32) {
	d := g.dayAt(x)
	g.px = max(least, min(px, largest))
	from, _ := g.reach()
	g.x = (d-float64(from))*g.px - float64(x-g.rect.X-g.left-margin)
	g.clamp()
	g.s.Redraw()
}

// all has the whole plan in view.
func (g *chart) all() {
	days := float64(max(g.p.to-g.p.from+1, 1))
	from, _ := g.reach()
	room := float64(g.w()) - 2*margin - barRoom
	if w := room - beyond; w > 200 {
		room = w
	}
	g.px = max(least, min(room/days, byDay))
	g.x = float64(g.p.from-from) * g.px
	g.clamp()
	g.s.Redraw()
}

func (g *chart) top(line int) float32 {
	return g.rect.Y + headH + float32(float64(line)*rowH-g.y)
}

// extent is where a task's bar begins and ends.
func (g *chart) extent(t *task) (x0, x1 float32) {
	if t.milestone {
		x := g.xAt(t.start) + float32(g.px/2)
		return x - half, x + half
	}
	x0, x1 = g.xAt(min(t.start, t.end)), g.xAt(max(t.start, t.end)+1)
	return x0, max(x1, x0+3)
}

// lineAt is the line at a height, -1 for none.
func (g *chart) lineAt(y float32) int {
	if y < g.rect.Y+headH || y >= g.rect.Y+g.rect.H {
		return -1
	}
	if i := int((float64(y-g.rect.Y-headH) + g.y) / rowH); i < len(g.lines) {
		return i
	}
	return -1
}

// barAt is the task whose bar is at a place, -1 for none.
func (g *chart) barAt(x, y float32) int {
	i := g.lineAt(y)
	if i < 0 || x < g.rect.X+g.left || x >= g.rect.X+g.rect.W || g.lines[i].task < 0 {
		return -1
	}
	t := &g.p.tasks[g.lines[i].task]
	if !t.dated {
		return -1
	}
	if x0, x1 := g.extent(t); x < x0-4 || x > x1+4 {
		return -1
	}
	return g.lines[i].task
}

// reveal brings the chosen task into view.
func (g *chart) reveal() {
	if g.chosen >= 0 && g.at[g.chosen] < 0 {
		return // once the filter is gone
	}
	if g.bring = false; g.chosen < 0 {
		return
	}
	y := float64(g.at[g.chosen]) * rowH
	g.y = max(min(g.y, y), y+rowH+barRoom-float64(g.h()))
	if t := &g.p.tasks[g.chosen]; t.dated {
		x0, x1 := g.extent(t)
		if l, r := g.rect.X+g.left, g.rect.X+g.rect.W-barRoom; x0 < l || x0 > r-40 || x1 > r && x1-x0 < r-l {
			g.x += float64(x0 - l - min(g.w()/4, 120))
		}
	}
	g.clamp()
}

// ---- drawing ---------------------------------------------------------------------

func fit(r *render.Renderer2D, f *render.Font, s string, px, room float32) (string, float32) {
	w, _ := r.MeasureTextSize(f, s, px)
	if w <= room {
		return s, w
	}
	all := []rune(s[:min(len(s), 1000)])
	lo, hi := 0, len(all)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if w, _ := r.MeasureTextSize(f, string(all[:mid])+"…", px); w <= room {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return "", 0
	}
	s = string(all[:lo]) + "…"
	w, _ = r.MeasureTextSize(f, s, px)
	return s, w
}

func (g *chart) draw(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if g.p == nil || f == nil || len(g.p.tasks) == 0 {
		return
	}
	fresh := rect != g.rect
	g.rect = rect
	if g.left == 0 {
		g.left = 300
	}
	g.left = max(120, min(g.left, rect.W*0.6))
	if g.px == 0 {
		g.all()
	}
	if fresh {
		g.clamp()
	}
	if g.bring {
		g.reveal()
	}
	c := g.s.Colors()
	r.PushClip(rect.X, rect.Y, rect.W, rect.H)
	defer r.PopClip()
	r.FillRect(rect.X, rect.Y, rect.W, rect.H, c.Panel)
	from := int(g.y / rowH)
	to := min(from+int(g.h()/rowH)+2, len(g.lines))

	x0 := rect.X + g.left
	r.PushClip(x0, rect.Y, g.w(), rect.H)
	g.calendar(r, f, c)
	r.PopClip()
	r.PushClip(x0, rect.Y+headH, g.w(), g.h())
	for i := from; i < to; i++ {
		switch l := g.lines[i]; {
		case l.group >= 0:
			r.FillRect(x0, g.top(i), g.w(), rowH, theme.Mix(c.Panel, c.Text, 0.04))
		case l.task == g.chosen:
			back := c.RowFocus
			back.A = 0.5
			r.FillRect(x0, g.top(i), g.w(), rowH, back)
		}
		r.FillRect(x0, g.top(i)+rowH-1, g.w(), 1, c.Line)
	}
	g.links(r, c, from, to)
	for i := from; i < to; i++ {
		if l := g.lines[i]; l.group >= 0 {
			g.groupBar(r, c, &g.p.groups[l.group], g.top(i))
		} else {
			g.bar(r, c, &g.p.tasks[l.task], g.top(i))
		}
	}
	r.FillRect(float32(math.Round(float64(g.xAt(today()))+g.px/2))-1, rect.Y+headH, 2, g.h(), c.Accent)
	for i := from; i < to; i++ { // over all lines
		if k := g.lines[i].task; k >= 0 {
			back := c.Panel
			if k == g.chosen {
				back = theme.Mix(c.Panel, c.RowFocus, 0.5)
			}
			g.barText(r, f, c, &g.p.tasks[k], g.top(i), back)
		}
	}
	r.PopClip()
	r.FillRect(rect.X, rect.Y+headH-1, rect.W, 1, c.Outline)
	if x := g.xAt(today()) + float32(g.px/2); x > x0 && g.px < 20 { // today's line has a head on the scale, or a coloured day
		var p render.Path
		p.MoveTo(x-5, rect.Y+headH-6)
		p.LineTo(x+5, rect.Y+headH-6)
		p.LineTo(x, rect.Y+headH)
		p.Close()
		r.FillPath(&p, c.Accent)
	}
	g.names(r, f, c, from, to)
	r.FillRect(rect.X, rect.Y+headH-1, g.left, 1, c.Outline)
	r.FillRect(x0-1, rect.Y, 1, rect.H, c.Outline)
	g.drawBars(r)
	g.tip(r, f, c)
}

// names are the groups and tasks at the left.
func (g *chart) names(r *render.Renderer2D, f *render.Font, c workbench.Colors, from, to int) {
	x, y := g.rect.X, g.rect.Y
	r.PushClip(x, y, g.left-1, g.rect.H)
	defer r.PopClip()
	r.FillRect(x, y, g.left, headH, c.Back)
	now := today()
	_, th := r.MeasureTextSize(f, "Ag", textPx)
	r.DrawTextSize(f, x+10, y+headH-th-6, "Task", c.Muted, textPx)
	ids := float32(0)
	for i := from; i < to; i++ {
		if k := g.lines[i].task; k >= 0 && g.p.tasks[k].name != "" {
			w, _ := r.MeasureTextSize(f, short(g.p.tasks[k].id), smallPx)
			ids = max(ids, min(w, 70))
		}
	}
	if ids > 0 {
		ids += 8
	}
	r.PushClip(x, y+headH, g.left-1, g.h())
	defer r.PopClip()
	for i := from; i < to; i++ {
		l, top := g.lines[i], g.top(i)
		ty := top + (rowH-th)/2
		if l.group >= 0 {
			q := &g.p.groups[l.group]
			r.FillRect(x, top, g.left, rowH, theme.Mix(c.Panel, c.Text, 0.04))
			fold(r, x+13, top+rowH/2, g.folded[q.name], c.Icon)
			name := q.name
			if name == "" {
				name = "Without a group"
			}
			n := fmt.Sprint(g.shown[l.group])
			nw, nh := r.MeasureTextSize(f, n, smallPx)
			s, _ := fit(r, f, name, textPx, g.left-24-nw-22)
			r.DrawTextSize(f, x+24, ty, s, c.Text, textPx)
			r.DrawTextSize(f, x+g.left-nw-10, top+(rowH-nh)/2, n, c.Muted, smallPx)
		} else {
			t := &g.p.tasks[l.task]
			if l.task == g.chosen {
				r.FillRect(x, top, g.left, rowH, c.RowFocus)
			}
			if len(t.notes) > 0 {
				r.FillRect(x, top, 3, rowH, c.Yellow)
			}
			at := x + 10
			if len(g.p.groups) > 1 || g.p.groups[0].name != "" {
				at = x + 24
			}
			if t.name != "" && t.id != "" {
				s, w := fit(r, f, short(t.id), smallPx, 70)
				_, h := r.MeasureTextSize(f, s, smallPx)
				ink := c.Muted
				r.DrawTextSize(f, at+ids-8-w, top+(rowH-h)/2, s, ink, smallPx)
			}
			room := x + g.left - at - ids - 10
			if t.overdue(now) > 0 {
				room -= 18
				overdueMark(r, x+g.left-14, top+rowH/2-0.5, c.Red)
			}
			s, _ := fit(r, f, t.title(), textPx, room)
			r.DrawTextSize(f, at+ids, ty, s, c.Text, textPx)
		}
		r.FillRect(x, top+rowH-1, g.left, 1, c.Line)
	}
}

// fold is the mark of a group that is open or not.
func fold(r *render.Renderer2D, x, y float32, shut bool, c ui.RGBA) {
	var p render.Path
	if shut {
		p.MoveTo(x-2, y-4)
		p.LineTo(x+3, y)
		p.LineTo(x-2, y+4)
	} else {
		p.MoveTo(x-4, y-2)
		p.LineTo(x, y+3)
		p.LineTo(x+4, y-2)
	}
	r.StrokePath(&p, 1.5, c)
}

// calendar draws the scale above the chart and the lines below it.
func (g *chart) calendar(r *render.Renderer2D, f *render.Font, c workbench.Colors) {
	x0, y0, w := g.rect.X+g.left, g.rect.Y, g.w()
	r.FillRect(x0, y0, w, headH, c.Back)
	first, last := day(math.Floor(g.dayAt(x0))), day(math.Ceil(g.dayAt(x0+w)))
	date := func(y int, m time.Month, d int) day { return dayOf(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)) }
	at := first.time()

	if g.px >= 5.5 {
		for d := first; d <= last; d++ {
			if wd := d.time().Weekday(); wd == time.Saturday || wd == time.Sunday {
				r.FillRect(g.xAt(d), y0+headH, float32(g.px), g.h(), theme.Mix(c.Panel, c.Text, 0.03))
			}
		}
	}
	// A stretch of the calendar with its name, which stays in view as long as
	// a part of it does.
	stretch := func(from, to day, name string, top float32, line bool) {
		a, b := g.xAt(from), g.xAt(to)
		if line {
			r.FillRect(a, y0+headH, 1, g.h(), c.Line)
		}
		r.FillRect(a, y0+top, 1, 20, c.Outline)
		tw, th := r.MeasureTextSize(f, name, smallPx)
		if x := max(a, x0); b-x >= tw+8 {
			r.DrawTextSize(f, x+5, y0+top+(20-th)/2, name, c.Muted, smallPx)
		}
	}
	months := func(top float32, full, line bool) {
		for m := date(at.Year(), at.Month(), 1); m <= last; {
			t := m.time()
			next := date(t.Year(), t.Month()+1, 1)
			name := t.Format("Jan")
			if full {
				if name = t.Format("January 2006"); float64(next-m)*g.px < 110 {
					name = t.Format("Jan 2006")
				}
			}
			stretch(m, next, name, top, line)
			m = next
		}
	}
	years := func(top float32, step int, line bool) {
		for y := at.Year() / step * step; date(y, 1, 1) <= last; y += step {
			stretch(date(y, 1, 1), date(y+step, 1, 1), fmt.Sprint(y), top, line)
		}
	}
	switch {
	case g.px >= 20:
		months(0, true, false)
		for d := first; d <= last; d++ {
			x := g.xAt(d)
			r.FillRect(x, y0+headH, 1, g.h(), c.Line)
			s := fmt.Sprint(d.time().Day())
			w, h := r.MeasureTextSize(f, s, smallPx)
			ink := c.Muted
			if d == today() {
				ink = c.Accent
			}
			r.DrawTextSize(f, x+(float32(g.px)-w)/2, y0+20+(20-h)/2, s, ink, smallPx)
		}
	case g.px >= 5.5:
		months(0, true, false)
		d := first
		for d.time().Weekday() != time.Monday {
			d--
		}
		for ; d <= last; d += 7 {
			name := d.time().Format("2 Jan")
			if g.px < 8 {
				name = d.time().Format("2")
			}
			stretch(d, d+7, name, 20, true)
		}
	case g.px >= 1:
		years(0, 1, false)
		months(20, false, true)
	default:
		step := 1
		for float64(step)*365*g.px < 45 {
			step *= 10
		}
		years(20, step, true)
	}
}

// hue is a task's colour. It says no more than the text beside the bar.
func hue(c workbench.Colors, s state) ui.RGBA {
	switch s {
	case done:
		return c.Green
	case stuck:
		return c.Red
	case dropped:
		return c.Faint
	}
	return c.Blue
}

func (g *chart) bar(r *render.Renderer2D, c workbench.Colors, t *task, top float32) {
	if !t.dated {
		return
	}
	x0, x1 := g.extent(t)
	if x1 < g.rect.X+g.left-12 || x0 > g.rect.X+g.rect.W {
		return
	}
	y := top + (rowH-barH)/2 - 0.5
	col := hue(c, t.state)
	strong, weak := theme.Mix(c.Panel, col, 0.72), theme.Mix(c.Panel, col, 0.3)
	switch {
	case t.milestone:
		m := top + rowH/2 - 0.5
		var p render.Path
		p.MoveTo(x0, m)
		p.LineTo((x0+x1)/2, m-half)
		p.LineTo(x1, m)
		p.LineTo((x0+x1)/2, m+half)
		p.Close()
		r.FillPath(&p, theme.Mix(c.Panel, col, 0.9))
	case t.backwards:
		r.DashedQuad(x0, y, x1-x0, barH, ui.RGBA{}, 3, 1.5, c.Red)
	case t.open:
		r.DashedQuad(x0, y, max(x1-x0, 12), barH, weak, 3, 1, strong)
	case t.progress >= 0:
		r.FillRoundRect(x0, y, x1-x0, barH, 3, weak)
		if w := (x1 - x0) * float32(t.progress); w > 0 {
			r.PushClip(x0, y, w, barH)
			r.FillRoundRect(x0, y, x1-x0, barH, 3, strong)
			r.PopClip()
		}
	default:
		r.FillRoundRect(x0, y, x1-x0, barH, 3, theme.Mix(c.Panel, col, 0.6))
	}
}

// barText is the text at a bar's end: behind it, before it where there is no
// room, else on it. It shows whenever a part of the bar does, as the colour
// alone would not say enough.
func (g *chart) barText(r *render.Renderer2D, f *render.Font, c workbench.Colors, t *task, top float32, back ui.RGBA) {
	s, ink := beside(t), c.Muted
	if t.overdue(today()) > 0 && plain(t.status) != "overdue" {
		if ink = c.Text; s != "" {
			s = ", " + s
		}
		s = "overdue" + s
	}
	if !t.dated || s == "" {
		return
	}
	x0, x1 := g.extent(t)
	if t.open {
		x1 = max(x1, x0+12)
	}
	left, right := g.rect.X+g.left, g.rect.X+g.rect.W-barRoom
	_, h := r.MeasureTextSize(f, s, smallPx)
	s, w := fit(r, f, s, smallPx, min(240, g.w()-2*barRoom))
	x, ok := textAt(x0, x1, w, left, right)
	if !ok {
		return
	}
	r.FillRoundRect(x-2, top+4, w+4, rowH-9, 2, back) // no line runs through it
	r.DrawTextSize(f, x, top+(rowH-h)/2, s, ink, smallPx)
}

// textAt is where a text of width w goes that belongs to a bar from x0 to x1,
// whole within the chart from left to right. There is none for a bar out of
// view.
func textAt(x0, x1, w, left, right float32) (x float32, ok bool) {
	if x1 <= left || x0 >= right {
		return 0, false
	}
	if x = x1 + gap + 6; x+w <= right { // clear of where its lines turn
		return x, true
	}
	if x = x0 - 2*gap - w; x >= left+4 {
		return x, true
	}
	return max(min(x1, right)-w-6, left+4), true
}

// beside is the text at a bar's end, the status first: that is never cut for
// the owner's name.
func beside(t *task) string {
	var out []string
	status := t.status
	if status == "" && t.state == done { // the column of the progress says so
		status = "done"
	}
	for _, s := range []string{status, t.owner} {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, ", ")
}

func (g *chart) groupBar(r *render.Renderer2D, c workbench.Colors, q *group, top float32) {
	if q.from > q.to {
		return
	}
	x0, x1, y := g.xAt(q.from), g.xAt(q.to+1), top+rowH/2-3
	col := theme.Mix(c.Panel, c.Text, 0.45)
	r.FillRect(x0, y, x1-x0, 4, col)
	r.FillRect(x0, y, 2, 9, col)
	r.FillRect(x1-2, y, 2, 9, col)
}

// links draws what depends on what, those of the chosen task last.
func (g *chart) links(r *render.Renderer2D, c workbench.Colors, from, to int) {
	usual := theme.Mix(c.Panel, c.Text, 0.32)
	for _, chosen := range []bool{false, true} {
		for i := range g.p.tasks {
			t := &g.p.tasks[i]
			if g.at[i] < 0 || !t.dated {
				continue
			}
			for _, l := range t.after {
				b := &g.p.tasks[l.task]
				if g.at[l.task] < 0 || !b.dated || (i == g.chosen || l.task == g.chosen) != chosen {
					continue
				}
				if min(g.at[i], g.at[l.task]) >= to || max(g.at[i], g.at[l.task]) < from {
					continue
				}
				col := usual
				if chosen {
					col = c.Accent
				}
				g.link(r, col, g.at[l.task], g.at[i], b, t, l.ends)
			}
		}
	}
}

// link goes from one bar to another in straight lines, with an arrow.
func (g *chart) link(r *render.Renderer2D, c ui.RGBA, la, lb int, a, b *task, ends string) {
	a0, a1 := g.extent(a)
	b0, b1 := g.extent(b)
	y1, y2 := g.top(la)+rowH/2-0.5, g.top(lb)+rowH/2-0.5
	x1, out := a1, float32(gap)
	if ends[0] == 'S' {
		x1, out = a0, -gap
	}
	x2, in := b0, float32(gap)
	if ends[1] == 'F' {
		x2, in = b1, -gap
	}
	l, w := g.rect.X+g.left, g.w()
	if max(x1, x2)+gap < l || min(x1, x2)-gap > l+w {
		return
	}
	var p render.Path
	p.MoveTo(x1, y1)
	switch {
	case out > 0 && in > 0 && x2-in < x1+out: // back to a bar that begins earlier: between the rows
		mid := y2 - rowH/2
		if y2 < y1 {
			mid = y2 + rowH/2
		}
		p.LineTo(x1+out, y1)
		p.LineTo(x1+out, mid)
		p.LineTo(x2-in, mid)
		p.LineTo(x2-in, y2)
	case out > 0 && in > 0:
		p.LineTo(x2-in, y1)
		p.LineTo(x2-in, y2)
	case out < 0 && in > 0:
		x := min(x1, x2) - gap
		p.LineTo(x, y1)
		p.LineTo(x, y2)
	case out > 0:
		x := max(x1, x2) + gap
		p.LineTo(x, y1)
		p.LineTo(x, y2)
	default:
		mid := y2 - rowH/2
		if y2 < y1 {
			mid = y2 + rowH/2
		}
		p.LineTo(x1+out, y1)
		p.LineTo(x1+out, mid)
		p.LineTo(x2-in, mid)
		p.LineTo(x2-in, y2)
	}
	dir := float32(1)
	if in < 0 {
		dir = -1
	}
	p.LineTo(x2-4*dir, y2)
	r.StrokePath(&p, 1, c)
	var head render.Path
	head.MoveTo(x2, y2)
	head.LineTo(x2-5*dir, y2-3.5)
	head.LineTo(x2-5*dir, y2+3.5)
	head.Close()
	r.FillPath(&head, c)
}

// lasts says when a task is.
func (t *task) lasts() string {
	switch {
	case !t.dated:
		return ""
	case t.milestone:
		return t.start.String()
	case t.open:
		return "From " + t.start.String()
	case t.backwards:
		return fmt.Sprintf("From %v to %v", t.start, t.end)
	}
	return fmt.Sprintf("%v to %v, %s", t.start, t.end, count(int(t.end-t.start)+1, "day"))
}

// tip says what the bar under the pointer is.
func (g *chart) tip(r *render.Renderer2D, f *render.Font, c workbench.Colors) {
	if g.hover < 0 || g.drag != noDrag {
		return
	}
	t := &g.p.tasks[g.hover]
	lines := []string{t.title(), t.lasts()}
	if n := t.overdue(today()); n > 0 {
		lines = append(lines, late(n))
	}
	if s := beside(t); s != "" {
		lines = append(lines, s)
	}
	if t.progress >= 0 {
		lines = append(lines, fmt.Sprintf("%.0f%% done", 100*t.progress))
	}
	lines = append(lines, t.notes[:min(len(t.notes), 3)]...)
	room := min(g.rect.W-20, 460)
	w, h := float32(0), float32(12)
	for i, s := range lines {
		px := float32(smallPx + 0.5)
		if i == 0 {
			px = textPx
		}
		var n float32
		lines[i], n = fit(r, f, s, px, room-20)
		w = max(w, n)
		h += 18
	}
	w += 20
	x := min(g.mx+14, g.rect.X+g.rect.W-w-4)
	y := g.my + 18
	if y+h > g.rect.Y+g.rect.H-4 {
		y = g.my - h - 8
	}
	r.Quad(x, y, w, h, c.Tip, 6, 0, ui.RGBA{})
	for i, s := range lines {
		px, ink := float32(smallPx+0.5), theme.Mix(c.TipText, c.Tip, 0.2)
		if i == 0 {
			px, ink = textPx, c.TipText
		}
		r.DrawTextSize(f, x+10, y+7+float32(i)*18, s, ink, px)
	}
}

// ---- the pointer and the keys ----------------------------------------------------

type dragging uint8

const (
	noDrag     dragging = iota
	dragChart           // or a click, as long as it has not moved
	dragBorder          // between the names and the chart
	dragDown            // the scrollbars
	dragAcross
)

type pointer struct {
	mx, my       float32
	drag         dragging
	held         int // the button
	fromX, fromY float32
	moved        bool
	grab         float64
	border       bool // the pointer is on it
}

func (g *chart) inside(x, y float32) bool {
	r := g.rect
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// bars are the thumbs of the scrollbars, of no width where all fits.
func (g *chart) bars() (down, across ui.Rect) {
	r := g.rect
	if all, h := g.contentH()+barRoom, float64(g.h()); all > h+1 {
		long := max(h*h/all, 28)
		down = ui.Rect{X: r.X + r.W - 9, Y: r.Y + headH + float32(g.y/(all-h)*(h-long)), W: 7, H: float32(long)}
	}
	if all, w := g.contentW()+barRoom, float64(g.w()); all > w+1 {
		room := w - barRoom
		long := max(room*w/all, 28)
		across = ui.Rect{X: r.X + g.left + float32(g.x/(all-w)*(room-long)), Y: r.Y + r.H - 9, W: float32(long), H: 7}
	}
	return down, across
}

func (g *chart) drawBars(r *render.Renderer2D) {
	down, across := g.bars()
	for _, b := range []ui.Rect{down, across} {
		if b.W > 0 {
			r.FillRoundRect(b.X, b.Y, b.W, b.H, 3.5, ui.RGBA{R: 0.5, G: 0.5, B: 0.5, A: 0.6})
		}
	}
}

func (g *chart) Frame(_ float32, mouse []app.MouseEvent) {
	if g.p == nil || g.px == 0 || len(g.p.tasks) == 0 || !g.made {
		return
	}
	for _, m := range mouse {
		switch m.Kind {
		case app.MouseMove:
			dx, dy := m.X-g.mx, m.Y-g.my
			g.mx, g.my = m.X, m.Y
			g.moves(dx, dy)
		case app.MouseScroll:
			switch {
			case !g.inside(g.mx, g.my):
			case m.Ctrl:
				g.zoom(g.px*math.Exp(-float64(m.ScrollY)/500), max(g.mx, g.rect.X+g.left))
			case m.Shift:
				g.move(float64(m.ScrollY+m.ScrollX), 0)
			default:
				g.move(float64(m.ScrollX), float64(m.ScrollY))
			}
		case app.MouseDown:
			g.mx, g.my = m.X, m.Y
			if g.inside(m.X, m.Y) && g.drag == noDrag {
				g.press(m)
			}
		case app.MouseUp:
			if g.drag != noDrag && m.Button == g.held {
				if g.drag == dragChart && !g.moved && m.Button == 1 {
					g.click(m.X, m.Y)
				}
				g.drag, g.held = noDrag, 0
				g.s.Redraw()
			}
		case app.MouseCancel:
			g.drag, g.held = noDrag, 0
		}
	}
}

func (g *chart) move(dx, dy float64) {
	g.x, g.y = g.x+dx, g.y+dy
	g.clamp()
	g.look()
	g.s.Redraw()
}

// look sees what is under the pointer.
func (g *chart) look() {
	hover, border := -1, false
	if g.inside(g.mx, g.my) {
		border = math.Abs(float64(g.mx-g.rect.X-g.left)) <= 4
		if !border {
			hover = g.barAt(g.mx, g.my)
		}
	}
	if hover != g.hover || border != g.border || hover >= 0 {
		g.hover, g.border = hover, border
		g.s.Redraw()
	}
}

func (g *chart) press(m app.MouseEvent) {
	down, across := g.bars()
	r := g.rect
	inBar := func(b ui.Rect) bool { return m.X >= b.X && m.Y >= b.Y && m.X < b.X+b.W && m.Y < b.Y+b.H }
	if m.Button == 3 {
		return
	}
	g.held, g.moved, g.fromX, g.fromY = m.Button, false, m.X, m.Y
	switch {
	case m.Button == 1 && g.border:
		g.drag, g.grab = dragBorder, float64(m.X-g.left)
	case m.Button == 1 && down.W > 0 && m.X >= r.X+r.W-barRoom && m.Y >= r.Y+headH:
		if g.drag, g.grab = dragDown, float64(down.H/2); inBar(down) {
			g.grab = float64(m.Y - down.Y)
		}
		g.moves(0, 0)
	case m.Button == 1 && across.W > 0 && m.Y >= r.Y+r.H-barRoom && m.X >= r.X+g.left:
		if g.drag, g.grab = dragAcross, float64(across.W/2); inBar(across) {
			g.grab = float64(m.X - across.X)
		}
		g.moves(0, 0)
	default:
		g.drag = dragChart
	}
}

func (g *chart) moves(dx, dy float32) {
	down, across := g.bars()
	switch g.drag {
	case noDrag:
		g.look()
	case dragChart:
		if !g.moved && math.Hypot(float64(g.mx-g.fromX), float64(g.my-g.fromY)) < 4 {
			return
		}
		if !g.moved { // all of the way so far
			g.moved = true
			dx, dy = g.mx-g.fromX, g.my-g.fromY
		}
		g.move(float64(-dx), float64(-dy))
	case dragBorder:
		g.left = max(120, min(float32(float64(g.mx)-g.grab), g.rect.W*0.6))
		g.move(0, 0)
	case dragDown:
		g.y = (float64(g.my-g.rect.Y-headH) - g.grab) / max(float64(g.h()-down.H), 1) * (g.contentH() + barRoom - float64(g.h()))
		g.move(0, 0)
	case dragAcross:
		g.x = (float64(g.mx-g.rect.X-g.left) - g.grab) / max(float64(g.w()-barRoom-across.W), 1) * (g.contentW() + barRoom - float64(g.w()))
		g.move(0, 0)
	}
}

func (g *chart) click(x, y float32) {
	i := g.lineAt(y)
	switch {
	case y < g.rect.Y+headH:
	case i < 0:
		g.choose(-1, false)
	case g.lines[i].group >= 0:
		g.fold(g.lines[i].group)
	default: // from the names, to a bar that may be out of view
		g.choose(g.lines[i].task, x < g.rect.X+g.left)
	}
}

func (g *chart) HandleKey(ev app.KeyEvent) bool {
	if g.p == nil || g.px == 0 || len(g.lines) == 0 || ev.Ctrl {
		return false
	}
	if ev.Rune == '+' || ev.Rune == '=' {
		g.zoom(g.px*1.25, g.middle())
		return true
	}
	if ev.Rune == '-' {
		g.zoom(g.px/1.25, g.middle())
		return true
	}
	step := 0
	switch ev.Key {
	case app.KeyUp:
		step = -1
	case app.KeyDown:
		step = 1
	case app.KeyPageUp:
		g.move(0, -float64(g.h()-rowH))
	case app.KeyPageDown:
		g.move(0, float64(g.h()-rowH))
	case app.KeyLeft:
		g.move(-float64(g.w())/6, 0)
	case app.KeyRight:
		g.move(float64(g.w())/6, 0)
	case app.KeyHome:
		g.x, g.y = 0, 0
		g.move(0, 0)
	case app.KeyEnd:
		g.move(g.contentW(), g.contentH())
	case app.KeyEscape:
		if g.listing {
			g.listing = false
			g.s.Redraw()
			return true
		}
		if g.chosen < 0 {
			return false
		}
		g.choose(-1, false)
	case app.KeyEnter:
		if g.chosen < 0 {
			return false
		}
		g.t.ShowTable(g.p.tasks[g.chosen].row)
	default:
		return false
	}
	if step == 0 {
		return true
	}
	at := -1
	if g.chosen >= 0 {
		at = g.at[g.chosen]
	}
	if at < 0 && step < 0 {
		return true
	}
	for i := at + step; i >= 0 && i < len(g.lines); i += step {
		if k := g.lines[i].task; k >= 0 {
			g.choose(k, true)
			break
		}
	}
	return true
}
