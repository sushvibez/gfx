package gantt

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/sushvibez/gfx/core/dates"
	"github.com/sushvibez/gfx/ui/table"
)

// maxTasks is how many tasks a chart shows.
const maxTasks = 20_000

// What the columns of a plan are called, without signs, spaces and what stands
// in brackets. The first that is there counts.
var (
	idTitles        = []string{"id", "taskid", "no", "nr", "number", "wbs", "key"}
	taskTitles      = []string{"task", "taskname", "tasks", "activity", "name", "title", "workitem", "item", "description"}
	groupTitles     = []string{"group", "workstream", "phase", "stream", "stage", "section", "workpackage", "category", "area", "project"}
	startTitles     = []string{"startdate", "start", "plannedstart", "startson", "begin", "begins", "from"}
	endTitles       = []string{"enddate", "end", "plannedend", "endson", "finish", "finishdate", "ends", "until", "to", "due", "duedate", "deadline"}
	durationTitles  = []string{"duration", "dur", "length"}
	afterTitles     = []string{"dependson", "depends", "dependencies", "dependency", "predecessors", "predecessor", "after", "blockedby"}
	progressTitles  = []string{"progress", "percentcomplete", "complete", "completion", "percentdone", "done"}
	ownerTitles     = []string{"owner", "assignee", "assignedto", "responsible", "who", "resource", "resources", "lead"}
	statusTitles    = []string{"status", "state"}
	milestoneTitles = []string{"milestone", "ismilestone", "type"}
)

// columns are where the cells of a plan are, -1 for one that isn't there.
type columns struct {
	id, task, group, start, end, duration, after, progress, owner, status, milestone int
	unit                                                                             span // of a duration without one
}

func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

var bracket = regexp.MustCompile(`[(\[]([^)\]]*)[)\]]?`)

func columnsOf(titles []string) columns {
	names, inside := make([]string, len(titles)), make([]string, len(titles))
	for i, t := range titles {
		if names[i] = plain(bracket.ReplaceAllString(t, " ")); strings.TrimSpace(t) == "#" {
			names[i] = "no"
		}
		if m := bracket.FindStringSubmatch(t); m != nil {
			inside[i] = strings.ToLower(strings.TrimSpace(m[1]))
		}
	}
	at := func(list []string) int {
		for _, n := range list {
			if i := slices.Index(names, n); i >= 0 {
				return i
			}
		}
		return -1
	}
	c := columns{id: at(idTitles), task: at(taskTitles), group: at(groupTitles), start: at(startTitles), end: at(endTitles), duration: at(durationTitles), after: at(afterTitles),
		progress: at(progressTitles), owner: at(ownerTitles), status: at(statusTitles), milestone: at(milestoneTitles), unit: units["day"]}
	if c.duration >= 0 {
		if u, ok := units[inside[c.duration]]; ok {
			c.unit = u
		}
		return c
	}
	// "Duration weeks", "Dur wk", "Days"
	for i, n := range names {
		rest, ok := strings.CutPrefix(n, "duration")
		if !ok {
			rest, ok = strings.CutPrefix(n, "dur")
		}
		if u, known := units[rest]; known && (ok || rest == "days" || rest == "weeks") {
			c.duration, c.unit = i, u
			break
		}
	}
	return c
}

func lacks(titles []string) string {
	c := columnsOf(titles)
	switch {
	case len(titles) == 0:
		return "Shown as a table: a Gantt chart needs titles above its columns."
	case c.task < 0 && c.id < 0:
		return "Shown as a table: a Gantt chart needs a column for the task."
	case c.start < 0 && c.end < 0:
		return "Shown as a table: a Gantt chart needs a column for the start or the end."
	}
	return ""
}

// sure: a day alone may be anything's, such as when something was bought.
func sure(titles []string) bool {
	c := columnsOf(titles)
	return lacks(titles) == "" && c.task >= 0 && c.start >= 0 && (c.end >= 0 || c.duration >= 0)
}

// state is what is known of a status by its word.
type state uint8

const (
	other state = iota
	active
	done
	stuck
	dropped
)

var states = map[string]state{
	"inprogress": active, "started": active, "ongoing": active, "active": active, "running": active, "wip": active, "underway": active, "doing": active,
	"done": done, "complete": done, "completed": done, "finished": done, "closed": done, "delivered": done,
	"blocked": stuck, "stuck": stuck, "late": stuck, "delayed": stuck, "overdue": stuck, "onhold": stuck, "waiting": stuck, "atrisk": stuck,
	"received": done, "shipped": done, "installed": done,
	"cancelled": dropped, "canceled": dropped, "dropped": dropped, "abandoned": dropped, "givenup": dropped, "skipped": dropped, "obsolete": dropped,
}

// link is what a task depends on. The two letters are which ends meet: "FS" is
// the usual one, from the finish to the start.
type link struct {
	task int
	ends string
	lag  string // "+2d" as it is written, "" for none
}

// wait is how many days the lag is, less than none where it is a lead. ok is
// false for one that can't be told, such as months or a share of the task.
func (l link) wait() (days int, ok bool) {
	if l.lag == "" {
		return 0, true
	}
	x, ok := readSpan(l.lag[1:], span{days: 1})
	if ok = ok && x.months == 0; l.lag[0] == '-' {
		x.days = -x.days
	}
	return x.days, ok
}

type task struct {
	row                     int
	id, name, owner, status string
	group                   int
	state                   state

	start, end day
	dated      bool // it has a place in the chart
	backwards  bool // its end is before its start
	milestone  bool
	made       bool    // the end comes from the duration
	open       bool    // there is no end
	progress   float64 // from 0 to 1, -1 for none

	after []link
	notes []string
}

type group struct {
	name     string
	tasks    []int
	from, to day // to < from: none has a date
}

// check is something that does not fit.
type check struct {
	task int
	text string
}

type plan struct {
	tasks    []task
	groups   []group // one without a name, if there are none
	from, to day
	checks   []check
	made     int    // ends from durations
	ask      string // a date that can be read in two ways, as nothing says which
	cut      bool
}

// order is how dates such as 03/04/2027 are read.
type order uint8

const (
	unsaid order = iota
	dayFirst
	monthFirst
)

// planOf reads a table. said is the user's word on dates.
func planOf(d *table.Data, first int, titles []string, said order) *plan {
	c := columnsOf(titles)
	p := &plan{from: lastDay, to: firstDay}
	cell := func(r, col int) string {
		if col < 0 {
			return ""
		}
		return strings.Join(strings.Fields(d.Cell(r, col)), " ")
	}

	// The tasks. Without a column for groups, a text alone in its row is the
	// heading of those below it.
	of := map[string]int{}
	into := func(name string) int {
		i, ok := of[name]
		if !ok {
			i = len(p.groups)
			of[name] = i
			p.groups = append(p.groups, group{name: name, from: lastDay, to: firstDay})
		}
		return i
	}
	heading := ""
	for r := first; r < d.Rows(); r++ {
		full, text := 0, ""
		for col := range d.Width(r) {
			if s := cell(r, col); s != "" && !d.Again(r, col) {
				full++
				text = s
			}
		}
		if full < 2 {
			if full == 1 && c.group < 0 {
				heading = text
			}
			continue
		}
		t := task{row: r, id: cell(r, c.id), name: cell(r, c.task), owner: cell(r, c.owner), status: cell(r, c.status), progress: -1}
		if t.id == "" && t.name == "" {
			continue
		}
		if len(p.tasks) == maxTasks {
			p.cut = true
			break
		}
		t.state = states[plain(t.status)]
		name := heading
		if c.group >= 0 {
			name = cell(r, c.group)
		}
		t.group = into(name)
		p.groups[t.group].tasks = append(p.groups[t.group].tasks, len(p.tasks))
		p.tasks = append(p.tasks, t)
	}

	p.dates(d, c, cell, said)
	p.progress(d, c, cell)
	p.links(c, cell)
	for i := range p.tasks {
		t := &p.tasks[i]
		if t.dated {
			from, to := min(t.start, t.end), max(t.start, t.end)
			p.from, p.to = min(p.from, from), max(p.to, to)
			g := &p.groups[t.group]
			g.from, g.to = min(g.from, from), max(g.to, to)
		}
		for _, n := range t.notes {
			p.checks = append(p.checks, check{i, n})
		}
	}
	return p
}

// note says something of a task that does not fit.
func (t *task) note(format string, args ...any) {
	t.notes = append(t.notes, fmt.Sprintf(format, args...))
}

func (p *plan) dates(d *table.Data, c columns, cell func(r, c int) string, said order) {
	type pair struct{ start, end reading }
	read := func(r, col int) reading {
		if t, ok := d.Date(r, col); ok {
			x := dayOf(t)
			ok = x >= firstDay && x <= lastDay
			return reading{DayFirst: x, MonthFirst: x, OkDay: ok, OkMonth: ok}
		}
		x, _ := dates.Read(cell(r, col))
		return x
	}
	all := make([]pair, len(p.tasks))
	days, months, two := false, false, ""
	for i, t := range p.tasks {
		all[i] = pair{read(t.row, c.start), read(t.row, c.end)}
		for k, x := range []reading{all[i].start, all[i].end} {
			days, months = days || x.OkDay && !x.OkMonth, months || x.OkMonth && !x.OkDay
			if x.Both() && two == "" {
				two = cell(t.row, []int{c.start, c.end}[k])
			}
		}
	}
	// One 25/03 says how all the others are meant, unless another says the
	// contrary.
	if said == unsaid && two != "" {
		switch {
		case days && !months:
			said = dayFirst
		case months && !days:
			said = monthFirst
		default:
			p.ask = two
		}
	}
	pick := func(x reading) (day, bool) {
		switch {
		case !x.Both() && said == unsaid:
			if x.OkDay {
				return x.DayFirst, true
			}
			return x.MonthFirst, x.OkMonth
		case said == monthFirst:
			return x.MonthFirst, x.OkMonth
		case said == dayFirst:
			return x.DayFirst, x.OkDay
		}
		return 0, false
	}
	for i := range p.tasks {
		t := &p.tasks[i]
		start, hasStart := pick(all[i].start)
		end, hasEnd := pick(all[i].end)
		from, to := cell(t.row, c.start), cell(t.row, c.end)
		for _, x := range []struct {
			what, text string
			ok, both   bool
		}{{"start", from, hasStart, all[i].start.Both()}, {"end", to, hasEnd, all[i].end.Both()}} {
			switch {
			case x.text == "" || x.ok:
			case x.both:
				t.note("The %s %s can be read in two ways", x.what, x.text)
			default:
				t.note("The %s “%s” can't be read as a date", x.what, short(x.text))
			}
		}
		kind := plain(cell(t.row, c.milestone))
		t.milestone = slices.Contains([]string{"milestone", "yes", "y", "x", "true", "1"}, kind)
		length, lasts := span{}, false
		if c.duration >= 0 {
			if v, ok := d.Number(t.row, c.duration); ok {
				length, lasts = spanOf(v, c.unit)
			} else {
				length, lasts = readSpan(cell(t.row, c.duration), c.unit)
			}
			t.milestone = t.milestone || lasts && length == (span{}) && (!hasEnd || start == end)
			if s := cell(t.row, c.duration); s != "" && !lasts && hasStart && !hasEnd {
				t.note("The duration “%s” can't be read", short(s))
			}
		}
		if hasStart && !hasEnd && to == "" && lasts && !t.milestone {
			if e := length.last(start); e <= lastDay {
				end, hasEnd, t.made = e, true, true
				p.made++
			}
		}
		switch {
		case hasStart && hasEnd:
			t.start, t.end, t.dated = start, end, true
			if t.backwards = end < start; t.backwards {
				t.note("It ends on %v, before it starts on %v", end, start)
			}
		case hasStart:
			t.start, t.end, t.dated = start, start, true
			if t.open = !t.milestone; t.open && to == "" {
				t.note("It has no end")
			}
		case hasEnd:
			// What is only due on a day is a point in time.
			t.start, t.end, t.dated, t.milestone = end, end, true, true
			if c.start >= 0 && from == "" {
				t.note("It has no start")
			}
		case from == "" && to == "":
			t.note("It has no date")
		}
	}
}

func short(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[:40]) + "…"
	}
	return s
}

// progress: 0.5 and 50% are the same, and so is 50 where a number over 1 shows
// that they are percent.
func (p *plan) progress(d *table.Data, c columns, cell func(r, c int) string) {
	if c.progress < 0 {
		return
	}
	percent := false
	for i := range p.tasks {
		t := &p.tasks[i]
		s := cell(t.row, c.progress)
		if s == "" {
			continue
		}
		v, ok := d.Number(t.row, c.progress)
		if !ok {
			var err error
			v, err = strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "%")), 64)
			if ok = err == nil; ok && strings.HasSuffix(s, "%") {
				v /= 100
			}
		}
		switch {
		case ok && v >= 0 && !math.IsInf(v, 0) && v == v:
			t.progress = v
			percent = percent || v > 1 && !strings.HasSuffix(s, "%")
		case slices.Contains([]string{"yes", "x", "done", "true"}, plain(s)):
			t.progress = 1
			t.state = cmp.Or(t.state, done)
		case slices.Contains([]string{"no", "false"}, plain(s)):
			t.progress = 0
		default:
			t.note("The progress “%s” can't be read", short(s))
		}
	}
	for i := range p.tasks {
		t := &p.tasks[i]
		if t.progress < 0 {
			continue
		}
		if percent && !strings.HasSuffix(cell(t.row, c.progress), "%") && !slices.Contains([]string{"yes", "x", "done", "true"}, plain(cell(t.row, c.progress))) {
			t.progress /= 100
		}
		if t.progress > 1.0001 {
			t.note("The progress %s is more than all of it", cell(t.row, c.progress))
		}
		t.progress = min(t.progress, 1)
	}
}

// linked reads "12FS+3d", as project programs write it.
var linked = regexp.MustCompile(`(?i)^(.+?)\s*(FS|SS|FF|SF)\s*([+-].*)?$`)

func (p *plan) links(c columns, cell func(r, c int) string) {
	ids, names := map[string]int{}, map[string]int{} // -1: there are several
	for i := range p.tasks {
		t := &p.tasks[i]
		for _, x := range []struct {
			in map[string]int
			s  string
		}{{ids, t.id}, {names, t.name}} {
			s := strings.ToLower(x.s)
			if _, twice := x.in[s]; twice {
				x.in[s] = -1
			} else if s != "" {
				x.in[s] = i
			}
		}
	}
	for i := range p.tasks {
		if t := &p.tasks[i]; t.id != "" && ids[strings.ToLower(t.id)] < 0 {
			t.note("The ID %s stands more than once", short(t.id))
		}
	}
	if c.after < 0 {
		return
	}
	find := func(s string) (l link, ok bool) {
		s = strings.ToLower(strings.TrimSpace(s))
		if i, ok := ids[s]; ok {
			return link{task: i, ends: "FS"}, true
		}
		if i, ok := names[s]; ok {
			return link{task: i, ends: "FS"}, true
		}
		if m := linked.FindStringSubmatch(s); m != nil {
			if i, ok := ids[strings.TrimSpace(m[1])]; ok {
				return link{i, strings.ToUpper(m[2]), strings.TrimSpace(m[3])}, true
			}
		}
		return l, false
	}
	for i := range p.tasks {
		t := &p.tasks[i]
		s := cell(t.row, c.after)
		if s == "" || slices.Contains([]string{"-", "–", "—", "none", "n/a"}, strings.ToLower(s)) {
			continue
		}
		parts := []string{s}
		if _, ok := find(s); !ok {
			parts = strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '&' || r == '+' && !linked.MatchString(s) })
			if len(parts) == 1 { // "3 4 7"
				words, all := strings.Fields(s), true
				for _, w := range words {
					_, ok := find(w)
					all = all && ok
				}
				if all {
					parts = words
				}
			}
		}
		for _, one := range parts {
			if one = strings.TrimSpace(one); one == "" {
				continue
			}
			l, ok := find(one)
			switch {
			case !ok:
				t.note("It depends on “%s”, which is not there", short(one))
			case l.task < 0:
				t.note("It depends on %s, which stands more than once", short(one))
			case l.task == i:
				t.note("It depends on itself")
			case !slices.Contains(t.after, l):
				t.after = append(t.after, l)
			}
		}
	}
	round := p.circles()
	for i := range p.tasks {
		t := &p.tasks[i]
		for _, l := range t.after {
			b := &p.tasks[l.task]
			wait, ok := l.wait()
			if l.ends != "FS" || !ok || !t.dated || !b.dated || b.backwards || round[[2]int{i, l.task}] || t.start >= b.end+day(wait) {
				continue
			}
			switch {
			case wait > 0:
				t.note("It starts on %v, less than %s after %s ends on %v", t.start, count(wait, "day"), b.full(), b.end)
			case wait < 0:
				t.note("It starts on %v, more than %s before %s ends on %v", t.start, count(-wait, "day"), b.full(), b.end)
			default:
				t.note("It starts on %v, before %s ends on %v", t.start, b.full(), b.end)
			}
		}
	}
}

// label is what a task is called where there is little room.
func (t *task) label() string {
	if t.id != "" {
		return short(t.id)
	}
	return "“" + short(t.name) + "”"
}

// full is a task's name, with its ID.
func (t *task) full() string {
	if t.name == "" || t.id == "" {
		return t.label()
	}
	return "“" + short(t.name) + "” (" + short(t.id) + ")"
}

// circles finds tasks that depend on each other all around, and says so at the
// first of each circle. What comes back are the links in them.
func (p *plan) circles() map[[2]int]bool {
	n := len(p.tasks)
	in := make([]int, n) // the circle of each, from 1 on; 0 for none
	// Tarjan's way to find them, with a stack of its own, as a chain may be long.
	index, low, on := make([]int, n), make([]int, n), make([]bool, n)
	var stack []int
	count, circles := 0, 0
	type frame struct{ at, next int }
	for root := range n {
		if index[root] > 0 {
			continue
		}
		work := []frame{{root, 0}}
		for len(work) > 0 {
			f := &work[len(work)-1]
			v := f.at
			if f.next == 0 {
				count++
				index[v], low[v], on[v] = count, count, true
				stack = append(stack, v)
			}
			if f.next < len(p.tasks[v].after) {
				w := p.tasks[v].after[f.next].task
				f.next++
				if index[w] == 0 {
					work = append(work, frame{w, 0})
				} else if on[w] {
					low[v] = min(low[v], index[w])
				}
				continue
			}
			work = work[:len(work)-1]
			if len(work) > 0 {
				u := work[len(work)-1].at
				low[u] = min(low[u], low[v])
			}
			if low[v] == index[v] {
				at := len(stack) - 1
				for stack[at] != v {
					at--
				}
				if len(stack)-at > 1 {
					circles++
					for _, w := range stack[at:] {
						in[w] = circles
					}
				}
				for _, w := range stack[at:] {
					on[w] = false
				}
				stack = stack[:at]
			}
		}
	}
	links := map[[2]int]bool{}
	said := make([]bool, circles+1)
	for i := range n {
		if in[i] == 0 {
			continue
		}
		for _, l := range p.tasks[i].after {
			if in[l.task] == in[i] {
				links[[2]int{i, l.task}] = true
			}
		}
		if !said[in[i]] {
			said[in[i]] = true
			p.tasks[i].note("It depends on itself through others: %s", p.around(i, in))
		}
	}
	return links
}

// around is the shortest way from a task back to itself: 3, 5, 3, with
// their names.
func (p *plan) around(from int, in []int) string {
	came := map[int]int{}
	queue := []int{from}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, l := range p.tasks[v].after {
			w := l.task
			if in[w] != in[from] {
				continue
			}
			if w == from {
				way := []string{p.tasks[from].full()}
				for ; v != from; v = came[v] {
					way = append(way, p.tasks[v].full())
				}
				slices.Reverse(way)
				way = append([]string{p.tasks[from].full()}, way...)
				if len(way) > 8 {
					way = append(append(way[:4:4], "…"), way[len(way)-3:]...)
				}
				return strings.Join(way, ", ")
			}
			if _, ok := came[w]; !ok {
				came[w] = v
				queue = append(queue, w)
			}
		}
	}
	return ""
}
