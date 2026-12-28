package workbench

import (
	"path/filepath"
	"slices"
	"time"

	"github.com/sushvibez/gfx/app"
)

// Activity is what a program knows of the life of a project, for the order in
// which open projects are listed. What the user does there the window knows.
type Activity struct {
	Runs  bool      // something of the project runs, though maybe with nothing to do
	Works bool      // it is at work now
	At    time.Time // when it last began or ended something; zero: not known
}

// The groups of open projects, in their order. Within one the project comes
// first in which something happened last.
const (
	needsUser = iota
	atWork
	somethingRuns
	nothingRuns
)

// saveUsed is how often at most the times are written while the user works;
// they are also with every change of what is open, and at the end.
const saveUsed = time.Minute

func (w *Window) activity(p *openProject) Activity {
	if w.o.Activity == nil || p.path == "" {
		return Activity{Runs: true}
	}
	return w.o.Activity(p.path)
}

func (w *Window) group(p *openProject) int {
	a := w.activity(p)
	switch _, x := w.sign(p.path); {
	case x == Waits:
		return needsUser
	case a.Works:
		return atWork
	case a.Runs:
		return somethingRuns
	}
	return nothingRuns
}

// lastUse is when something last happened in a project.
func (w *Window) lastUse(p *openProject) time.Time {
	if at := w.activity(p).At; at.After(p.used) {
		return at
	}
	return p.used
}

// use says that the user does something in a project now.
func (w *Window) use(p *openProject) {
	now := time.Now()
	if !now.After(w.used) {
		now = w.used.Add(1) // the clock is coarse on some systems
	}
	w.used, p.used = now, now
}

// input counts what the user does in the project that shows.
func (w *Window) input(mouse []app.MouseEvent, ks []app.KeyEvent) {
	if len(ks) == 0 && !slices.ContainsFunc(mouse, func(e app.MouseEvent) bool { return e.Kind == app.MouseDown }) {
		return
	}
	w.use(w.cur)
	if time.Since(w.saved) > saveUsed {
		w.save()
	}
}

// ordered sorts projects as they are listed.
func (w *Window) ordered(list []*openProject) []*openProject {
	group, at := map[*openProject]int{}, map[*openProject]time.Time{}
	for _, p := range list {
		group[p], at[p] = w.group(p), w.lastUse(p)
	}
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b *openProject) int {
		if group[a] != group[b] {
			return group[a] - group[b]
		}
		return at[b].Compare(at[a])
	})
	return out
}

// split divides an ordered list where the projects begin in which nothing
// runs.
func (w *Window) split(list []*openProject) (rest, idle []*openProject) {
	for _, p := range list {
		if w.group(p) == nothingRuns {
			idle = append(idle, p)
		} else {
			rest = append(rest, p)
		}
	}
	return rest, idle
}

// ByActivity is Projects in the order in which the window lists them: first
// what needs the user, then what is at work, then where something happened
// last, and at the end the projects in which nothing runs.
func (w *Window) ByActivity() []string {
	var out []string
	for _, p := range w.ordered(w.list) {
		if p.path != "" {
			out = append(out, p.path)
		}
	}
	return out
}

const idleHeading = "Open, nothing running"

// openItems are the open projects for a menu, in the order of list. again
// opens the menu anew after one has been closed there without a question.
func (w *Window) openItems(list []*openProject, again func()) []MenuItem {
	item := func(p *openProject) MenuItem {
		it := MenuItem{Label: nameOf(p.path), Avatar: nameOf(p.path), Checked: p == w.cur, Run: func() {
			if err := w.show(p); err != nil {
				w.cur.wb.Say(err.Error())
			}
		}}
		if p.path != "" {
			it.Detail = filepath.Dir(p.path)
		}
		it.Note, it.Sign = w.sign(p.path)
		return it
	}
	var items []MenuItem
	rest, idle := w.split(list)
	if len(rest) > 0 {
		items = append(items, MenuItem{}, MenuItem{Label: "Open projects"})
		for _, p := range rest {
			items = append(items, item(p))
		}
	}
	if len(idle) > 0 {
		items = append(items, MenuItem{}, MenuItem{Label: idleHeading})
		for _, p := range idle {
			it := item(p)
			it.Close = func() {
				w.cur.wb.closeMenu()
				done := false
				w.close([]*openProject{p}, func() { done = true })
				if done {
					again()
				}
			}
			items = append(items, it)
		}
		items = append(items, MenuItem{Label: closeIdle, Icon: "close", Run: func() { w.close(idle, nil) }})
	}
	return items
}

const closeIdle = "Close all of these"

// openRows are the open projects for the Projects tool.
func (p *projects) openRows() []Row {
	s, w := p.Shell, p.Shell.win
	// The order stays while the list is looked at. It is made anew when the
	// list or its project comes into sight again, and when the open projects,
	// or those of them in which nothing runs, are others than before.
	rest, idle := w.split(w.list)
	same := func(a, b []*openProject) bool {
		return len(a) == len(b) && !slices.ContainsFunc(a, func(x *openProject) bool { return !slices.Contains(b, x) })
	}
	if p.entered != s.entered || p.build+1 < s.build || !same(rest, p.rest) || !same(idle, p.idle) {
		p.entered = s.entered
		p.rest, p.idle = w.split(w.ordered(w.list))
	}
	p.build = s.build
	var out []Row
	add := func(x *openProject) {
		if x.path == "" {
			return
		}
		r := s.projectRow(x.path)
		r.Chip, r.Sign = w.sign(x.path)
		if x == w.cur && r.Chip == "" {
			r.Chip, r.Detail = "Shown", ""
		}
		open := r.Open
		r.Menu = func() []MenuItem {
			return []MenuItem{{Label: "Show", Icon: "projects", Run: open}, {Label: "Close", Icon: "close", Run: func() { w.CloseProject(x.path) }}}
		}
		out = append(out, r)
	}
	if len(p.rest) > 0 {
		out = append(out, Row{Heading: true, Label: "Open"})
		for _, x := range p.rest {
			add(x)
		}
	}
	if len(p.idle) > 0 {
		out = append(out, Row{Heading: true, Label: idleHeading})
		for _, x := range p.idle {
			add(x)
		}
		idle := slices.Clone(p.idle)
		out = append(out, Row{Key: "close idle", Icon: "close", Label: closeIdle, Button: true, Open: func() { w.close(idle, nil) }})
	}
	return out
}
