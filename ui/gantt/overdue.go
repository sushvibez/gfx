package gantt

import (
	"fmt"

	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// overdue is for how many days a task should have been finished: its last day
// is before now, and neither its status nor its progress says that it is
// finished or given up. It is 0 for all others, also for one without an end or
// with an end before its start.
func (t *task) overdue(now day) int {
	if !t.dated || t.open || t.backwards || t.state == done || t.state == dropped || t.progress >= 1 {
		return 0
	}
	return max(int(now-t.end), 0)
}

func (g *chart) countOverdue() (n int) {
	now := today()
	for i := range g.p.tasks {
		if g.p.tasks[i].overdue(now) > 0 {
			n++
		}
	}
	return n
}

// showOverdue has the chart show only the tasks that are overdue, or all again.
func (g *chart) showOverdue(on bool) {
	g.late, g.made, g.listing = on, false, false
	if on {
		now := today()
		for i := range g.p.tasks {
			if t := &g.p.tasks[i]; t.overdue(now) > 0 {
				delete(g.folded, g.p.groups[t.group].name)
			}
		}
		from, _ := g.reach()
		g.y, g.x = 0, float64(now-from)*g.px-float64(g.w())*0.7
	}
	g.layout()
	g.clamp()
	g.s.Redraw()
}

// overdueMark is a clock at a task's name; the word stands beside its bar.
func overdueMark(r *render.Renderer2D, x, y float32, c ui.RGBA) {
	const d = 11
	r.Quad(x-d/2.0, y-d/2.0, d, d, ui.RGBA{}, d/2.0, 1.3, c)
	var p render.Path
	p.MoveTo(x, y-3.5)
	p.LineTo(x, y+0.5)
	p.LineTo(x+2.8, y+0.5)
	r.StrokePath(&p, 1.2, c)
}

func late(days int) string { return "Overdue by " + count(days, "day") }

// overdueButton counts them, with a click that shows them alone.
func (g *chart) overdueButton() ui.Element {
	n := g.countOverdue()
	if n == 0 {
		return nil
	}
	tip := "Their last day is over, and nothing says that they are finished. Click to see only them"
	if g.late {
		tip = "Click to see all tasks again"
	}
	return g.button(fmt.Sprintf("%d overdue", n), tip, g.late, false, func() { g.showOverdue(!g.late) })
}
