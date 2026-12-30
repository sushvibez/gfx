// Package gantt shows a table of tasks as a Gantt chart, for ui/table:
//
//	table.Kinds{List: []table.Kind{gantt.Kind()}}
//
// It only reads. Dates are taken as they are written; an end is worked out
// from the duration where there is none. What does not fit, such as a circle of
// dependencies, is said and never put right.
package gantt

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/dates"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/table"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Ends are the ends of the names of files that say they are a plan.
var Ends = []string{".gantt.csv", ".gantt.tsv", ".gantt.xlsx"}

// Kind is the chart, for table.Kinds. Its ID is "gantt".
func Kind() table.Kind {
	return table.Kind{ID: "gantt", Name: "Gantt chart", Tip: "Shows the tasks along the calendar, or as a table", Ends: Ends, Lacks: lacks, Sure: sure,
		New: func(t *table.Table) table.List {
			return &chart{t: t, s: t.Shell(), chosen: -1, hover: -1, next: -1, folded: map[string]bool{}}
		}}
}

// today is another day in tests.
var today = func() day { return dayOf(time.Now()) }

// How many pixels a day has. In between the user zooms with Ctrl and the wheel.
const (
	byDay   = 28
	byWeek  = 11
	byMonth = 3.2
	least   = 0.004
	largest = 60
)

// line is a row of the chart: a group's heading or a task.
type line struct{ group, task int } // one of them is -1

type chart struct {
	t *table.Table
	s *workbench.Workbench

	turn int
	p    *plan
	said order // the user's word on dates

	lines  []line
	at     []int   // the line of each task, -1 for one that does not show
	rows   []int32 // the filter that they were made with
	on     bool
	keep   map[int]bool // the rows that the filter leaves
	shown  []int        // tasks of each group that it leaves
	late   bool         // only what is overdue
	made   bool
	folded map[string]bool // groups, by their names

	chosen int // a task, -1 for none
	hover  int // the task whose bar is under the pointer, -1 for none
	next   int // the check that a click went to last

	px     float64 // of a day, 0 until there is a size
	x, y   float64 // what is scrolled away
	rect   ui.Rect
	left   float32 // the width of the names
	bring  bool    // the chosen task into view, once there is a size
	scroll ui.ScrollState
	pointer

	listing bool // what does not fit, in place of the chosen task
	list    ui.ScrollState
}

func (g *chart) Close() { g.turn++ }

func (g *chart) Note(int) string  { return "" }
func (g *chart) Chosen(int, bool) {}

// Read works the plan out. The last one stays until then, with the task that
// is chosen in it.
func (g *chart) Read() {
	g.turn++
	turn, said := g.turn, g.said
	d, first, titles, row := g.t.Data(), g.t.First(), g.t.Titles(), g.t.Row()
	g.s.Background(func() func() {
		p := planOf(d, first, titles, said)
		return func() {
			if g.turn != turn {
				return
			}
			was, old := g.chosen, g.p
			g.p, g.made, g.chosen, g.hover, g.next = p, false, -1, -1, -1
			for i, t := range p.tasks {
				if old == nil && t.row == row || old != nil && was >= 0 && t.id == old.tasks[was].id && t.name == old.tasks[was].name {
					g.chosen = i
					g.bring = old == nil
					break
				}
			}
			g.s.Redraw()
		}
	})
}

func (g *chart) read(o order) {
	g.said = o
	g.Read()
}

// layout has the lines follow the filter and the groups that are folded.
func (g *chart) layout() {
	rows, on := g.t.Filtered()
	same := on == g.on && len(rows) == len(g.rows) && (len(rows) == 0 || &rows[0] == &g.rows[0])
	if g.made && same {
		return
	}
	g.made, g.rows, g.on = true, rows, on
	keep := map[int]bool{}
	g.keep, g.shown = keep, make([]int, len(g.p.groups))
	for _, r := range rows {
		keep[int(r)] = true
	}
	p := g.p
	if g.late = g.late && g.countOverdue() > 0; g.late {
		g.keep = map[int]bool{}
		for i := range p.tasks {
			if t := &p.tasks[i]; t.overdue(today()) > 0 && (!on || keep[t.row]) {
				g.keep[t.row] = true
			}
		}
		keep, on = g.keep, true
	}
	g.lines, g.at = g.lines[:0], make([]int, len(p.tasks))
	for i := range g.at {
		g.at[i] = -1
	}
	for k, x := range p.groups {
		tasks := x.tasks
		if on {
			tasks = slices.DeleteFunc(slices.Clone(tasks), func(i int) bool { return !keep[p.tasks[i].row] })
		}
		if g.shown[k] = len(tasks); len(tasks) == 0 {
			continue
		}
		if len(p.groups) > 1 || x.name != "" {
			g.lines = append(g.lines, line{k, -1})
			if g.folded[x.name] {
				continue
			}
		}
		for _, i := range tasks {
			g.at[i] = len(g.lines)
			g.lines = append(g.lines, line{-1, i})
		}
	}
	g.clamp()
}

// hidden says that the filter leaves a task out.
func (g *chart) hidden(i int) bool { return (g.on || g.late) && !g.keep[g.p.tasks[i].row] }

func (g *chart) fold(k int) {
	n := g.p.groups[k].name
	g.folded[n] = !g.folded[n]
	g.made = false
	g.s.Redraw()
}

// choose has a task chosen, and in view.
func (g *chart) choose(i int, scroll bool) {
	g.chosen, g.scroll.Y, g.listing, g.next = i, 0, false, -1
	if i >= 0 {
		if n := g.p.groups[g.p.tasks[i].group].name; g.folded[n] {
			delete(g.folded, n)
			g.made = false
		}
	}
	g.bring = scroll && i >= 0
	g.s.Redraw()
}

// ---- the pane --------------------------------------------------------------------

func (g *chart) small(s string, c ui.RGBA) *ui.TextEl { return ui.Text(s, c).SizePx(12) }

func (g *chart) button(label, tip string, on, off bool, run func()) *ui.DivEl {
	c := g.s.Colors()
	b := ui.Div().Row().H(24).PadXY(8, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).Role(ui.RoleButton, label)
	ink := c.Text
	switch {
	case off:
		ink = c.Faint
	case on:
		b.Bg(c.RowFocus)
		fallthrough
	default:
		b.HoverBg(c.Hover).PressBg(c.Press).OnClick(run)
	}
	return g.s.Tip(b.Children(g.small(label, ink)), tip, "")
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func (g *chart) Head() ui.Element {
	p, c := g.p, g.s.Colors()
	if p == nil || p.ask != "" || len(p.tasks) == 0 {
		return nil
	}
	row := ui.Div().Row().CrossFill().H(34).PadXY(10, 0).Gap(8).ItemsCenter().BorderBottom(1, c.Line)
	says := count(len(p.tasks), "task")
	if p.cut {
		says = fmt.Sprintf("The first %d tasks", len(p.tasks))
	}
	if g.layout(); g.on || g.late {
		n := 0
		for _, k := range g.shown {
			n += k
		}
		says = fmt.Sprintf("%d of %s", n, count(len(p.tasks), "task"))
	}
	row.Children(g.small(says, c.Text))
	wide := g.s.PaneWidth() == 0 || g.s.PaneWidth() > 760
	if p.from <= p.to && wide {
		row.Children(g.small(fmt.Sprintf("%v to %v", p.from, p.to), c.Muted))
	}
	if n := len(p.checks); n > 0 {
		label := fmt.Sprintf("%d to check", n)
		b := g.button(label, "What does not fit together, with a click to its task", g.listing, false, func() { g.listing = !g.listing; g.s.Redraw() })
		row.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(workbench.Icon("warning", 14, c.Yellow), b))
	}
	if b := g.overdueButton(); b != nil {
		row.Children(b)
	}
	if p.made > 0 && wide {
		what := fmt.Sprintf("%d ends from the duration", p.made)
		if p.made == 1 {
			what = "1 end from the duration"
		}
		row.Children(g.s.Tip(ui.Div().Children(g.small(what, c.Muted)), "The file has no end for them. It is worked out in calendar days", ""))
	}
	if g.said != unsaid {
		label, now, other := "Day first", "the day", monthFirst
		if g.said == monthFirst {
			label, now, other = "Month first", "the month", dayFirst
		}
		row.Children(g.button(label, "Dates such as 03/04 begin with "+now+", as you have said. Click for the other way", true, false, func() { g.read(other) }))
	}
	row.Children(ui.Div().Grow())
	for _, z := range []struct {
		label string
		px    float64
		on    bool
	}{{"Days", byDay, g.px >= 20}, {"Weeks", byWeek, g.px >= 5.5 && g.px < 20}, {"Months", byMonth, g.px < 5.5}} {
		row.Children(g.button(z.label, "Ctrl and the wheel zoom in between", z.on, false, func() { g.zoom(z.px, g.middle()) }))
	}
	from, to := g.reach()
	now := today()
	return row.Children(g.button("All", "The whole plan at once", false, p.from > p.to, g.all),
		g.button("Today", "Goes to today", false, now < from || now > to, func() {
			g.x = float64(now-from)*g.px - float64(g.w())/3
			g.clamp()
			g.s.Redraw()
		}))
}

// checks lists what does not fit, below the chart. It stays while the user goes
// through it.
func (g *chart) checks(c workbench.Colors) ui.Element {
	const most = 200
	w := g.s.PaneWidth()
	head := ui.Div().Row().CrossFill().H(32).PadXY(10, 0).Gap(10).ItemsCenter().Children(
		ui.Text("What does not fit", c.Text).SizePx(13).Bold(), ui.Div().Grow(),
		g.close(c, func() { g.listing = false; g.s.Redraw() }))
	list := ui.Div().Col()
	for i, x := range g.p.checks[:min(len(g.p.checks), most)] {
		text := short(g.p.tasks[x.task].title()) + ": " + x.text
		row := ui.Div().Col().W(w).PadXY(10, 4).Role(ui.RoleButton, text).HoverBg(c.Hover).OnClick(func() {
			if g.hidden(x.task) {
				g.late, g.made = false, false
				g.t.Goto(g.p.tasks[x.task].row) // this ends the filter
			}
			g.choose(x.task, true)
			g.listing, g.next = true, i
		}).Children(ui.Wrapped(text, c.Text, max(w-30, 60)).SizePx(12).LineHeight(1.4))
		if i == g.next {
			row.Bg(c.RowFocus)
		}
		list.Children(row)
	}
	if n := len(g.p.checks) - most; n > 0 {
		list.Children(ui.Div().PadXY(10, 4).Children(g.small(fmt.Sprintf("and %d more, marked in the chart", n), c.Muted)))
	}
	return ui.Div().Col().CrossFill().BorderTop(1, c.Outline).Bg(c.Panel).Children(head,
		ui.Scroll(&g.list).W(w).H(min(float32(len(g.p.checks))*25+8, 150)).Children(list))
}

func (g *chart) close(c workbench.Colors, run func()) ui.Element {
	return g.s.Tip(ui.Div().W(24).H(24).Rounded(5).ItemsCenter().JustifyCenter().HoverBg(c.Hover).PressBg(c.Press).Role(ui.RoleButton, "Close").
		OnClick(run).Children(workbench.Icon("close", 12, c.Icon)), "Close", "Esc")
}

// title is a task's name, with its ID where that is all it has.
func (t *task) title() string {
	if t.name == "" {
		return t.id
	}
	return t.name
}

func (g *chart) Body() ui.Element {
	p, c := g.p, g.s.Colors()
	switch {
	case p == nil:
		return g.s.Empty("Reading the plan...", "", "", nil)
	case p.ask != "":
		r, _ := dates.Read(p.ask)
		return ui.Div().Col().Grow().CrossFill().ItemsCenter().JustifyCenter().Gap(10).Children(
			ui.Text("Which day is "+p.ask+"?", c.Text).SizePx(14),
			g.small("Nothing in the file says whether its dates begin with the day or the month.", c.Muted),
			ui.Div().Row().Gap(8).Children(
				g.button("The day first: "+r.DayFirst.String(), "", false, false, func() { g.read(dayFirst) }),
				g.button("The month first: "+r.MonthFirst.String(), "", false, false, func() { g.read(monthFirst) })))
	case len(p.tasks) == 0:
		return g.s.Empty("There are no tasks in it.", "", "", nil)
	}
	g.layout()
	at := ""
	if g.chosen >= 0 {
		at = p.tasks[g.chosen].title()
	}
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().
		Access(ui.Access{Role: ui.RoleTable, Name: "Gantt chart, " + count(len(p.tasks), "task"), Description: at, Checked: -1, Expanded: -1}).
		Children(ui.NewCanvasFont(0, 0, g.draw).Grow().CrossFill())
	if g.border || g.drag == dragBorder {
		box.Cursor(app.CursorEW)
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(box)
	if g.listing && len(p.checks) > 0 {
		col.Children(g.checks(c))
	} else if g.chosen >= 0 && !g.hidden(g.chosen) {
		col.Children(g.details(c, &p.tasks[g.chosen]))
	}
	return col
}

// details is all that the file has in a task's row.
func (g *chart) details(c workbench.Colors, t *task) ui.Element {
	w := g.s.PaneWidth()
	head := ui.Div().Row().CrossFill().H(32).PadXY(10, 0).Gap(10).ItemsCenter().Children(
		ui.Div().W(max(w-230, 60)).Children(ui.Text(t.title(), c.Text).SizePx(13).Bold().W(max(w-230, 60)).Truncate()), ui.Div().Grow(),
		g.button("Show in the table", "Goes back to the table, to this row", false, false, func() { g.t.ShowTable(t.row) }),
		g.close(c, func() { g.choose(-1, false) }))
	body := ui.Div().Col().Gap(4)
	for _, n := range t.notes {
		body.Children(ui.Div().Row().Gap(6).ItemsCenter().Children(workbench.Icon("warning", 14, c.Yellow), g.small(n, c.Text).W(max(w-50, 60)).Truncate()))
	}
	if n := t.overdue(today()); n > 0 {
		body.Children(g.small(late(n)+".", c.Text))
	}
	if t.made {
		body.Children(g.small(fmt.Sprintf("Its end, %v, is worked out from the duration.", t.end), c.Muted))
	}
	body.Children(ui.Wrapped(g.cells(t, " · "), c.Muted, max(w-30, 60)).SizePx(12).LineHeight(1.5))
	h := float32(76)
	return ui.Div().Col().CrossFill().BorderTop(1, c.Outline).Bg(c.Panel).Children(head,
		ui.Scroll(&g.scroll).W(w).H(h).Children(ui.Div().Col().PadXY(10, 0).Children(body)))
}

// cells are the titles and texts of a task's row. A column with a number for a
// title is left out: it is a week or a day of a chart that is drawn in cells.
func (g *chart) cells(t *task, between string) string {
	d := g.t.Data()
	if d == nil || t.row >= d.Rows() { // the file has changed, and is being read
		return ""
	}
	var out []string
	for i, n := range g.t.Titles() {
		if _, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			continue
		}
		if s := strings.Join(strings.Fields(d.Cell(t.row, i)), " "); s != "" {
			out = append(out, strings.Join(strings.Fields(n), " ")+": "+s)
		}
	}
	return strings.Join(out, between)
}

// Selection is the chosen task, for a note.
func (g *chart) Selection() string {
	if g.p == nil || g.chosen < 0 || g.t.Data() == nil {
		return ""
	}
	t := &g.p.tasks[g.chosen]
	where := fmt.Sprintf("Line %d", g.t.Data().Line(t.row))
	if s := g.t.Sheet(); s != "" {
		where = fmt.Sprintf("Sheet %s, row %d", s, g.t.Data().Line(t.row))
	}
	return where + "\n" + g.cells(t, "\n")
}
