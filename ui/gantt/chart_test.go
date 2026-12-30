//go:build linux || windows

package gantt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/dates"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/table"
	"github.com/sushvibez/gfx/ui/workbench"
)

func TestMain(m *testing.M) {
	x, _ := dates.Civil(2027, 4, 14)
	today = func() day { return x }
	release := workbench.ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}

type window struct {
	t    *testing.T
	s    *workbench.Workbench
	c    *workbench.Capture
	g    *chart
	file string
}

func open(t *testing.T, theme, name, data string) *window {
	t.Helper()
	dir := t.TempDir()
	w := &window{t: t, file: filepath.Join(dir, name)}
	w.put(data)
	k := Kind()
	make := k.New
	k.New = func(x *table.Table) table.List {
		l := make(x)
		w.g = l.(*chart)
		return l
	}
	kinds := func() table.Kinds { return table.Kinds{List: []table.Kind{k}} }
	w.s = workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: theme, Sync: true, Tools: []workbench.Tool{workbench.FilesTool(),
		workbench.FileTool(table.Viewer(kinds), table.Books(kinds))}})
	c, err := workbench.NewCapture(w.s, 1400, 800, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	w.c = c
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	w.s.OpenFile(w.file)
	w.draw()
	return w
}

func (w *window) put(data string) {
	w.t.Helper()
	if err := os.WriteFile(w.file, []byte(data), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *window) send(m []app.MouseEvent, k ...app.KeyEvent) {
	w.t.Helper()
	if err := w.c.Send(m, k); err != nil {
		w.t.Fatal(err)
	}
}

func (w *window) draw() {
	w.t.Helper()
	for range 4 {
		w.send(nil)
	}
}

func (w *window) key(k app.KeyEvent) {
	w.t.Helper()
	k.Down = true
	w.send(nil, k)
	w.draw()
}

func (w *window) drag(x0, y0, x1, y1 float32) {
	w.t.Helper()
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x0, Y: y0}})
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x0, Y: y0}})
	if x0 != x1 || y0 != y1 {
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x1, Y: y1}})
	}
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x1, Y: y1}})
	w.draw()
}

func (w *window) click(x, y float32) { w.t.Helper(); w.drag(x, y, x, y) }

func (w *window) node(name string) (hit *ui.AccessNode) {
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n == nil || hit != nil {
			return
		}
		if n.Name == name || strings.HasPrefix(n.Name, name) && strings.HasSuffix(name, ": ") {
			hit = n
			return
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(w.c.UI().AccessTree())
	return hit
}

func (w *window) press(name string) {
	w.t.Helper()
	n := w.node(name)
	if n == nil {
		w.t.Fatalf("nothing on screen is called %q", name)
	}
	w.click(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
}

func (w *window) shows(name string) {
	w.t.Helper()
	if w.node(name) == nil {
		w.t.Errorf("%q does not show", name)
	}
}

// bar is the middle of a task's bar, by its ID.
func (w *window) bar(id string) (x, y float32) {
	w.t.Helper()
	for i := range w.g.p.tasks {
		if t := &w.g.p.tasks[i]; t.id == id {
			a, b := w.g.extent(t)
			return (a + b) / 2, w.g.top(w.g.at[i]) + rowH/2
		}
	}
	w.t.Fatalf("there is no task %s", id)
	return 0, 0
}

func (w *window) chosen() string {
	if w.g.chosen < 0 {
		return ""
	}
	return w.g.p.tasks[w.g.chosen].id
}

// save keeps a picture if GANTT_SHOTS is a folder.
func (w *window) save(name string) {
	w.t.Helper()
	if out := os.Getenv("GANTT_SHOTS"); out != "" {
		if err := w.c.Save(filepath.Join(out, name+".png")); err != nil {
			w.t.Fatal(err)
		}
	}
}

const shed = `ID,Phase,Task,Owner,Start,End,Duration (days),Depends on,Progress,Status,Notes
1,Design,Measure the garden,Ada,2027-03-01,2027-03-05,5,,100%,done,With the neighbours
2,Design,Draw the shed,Ada,2027-03-08,2027-03-19,12,1,100%,done,Three variants
3,Design,Permit from the town,Town,2027-03-22,2027-04-16,26,2,60%,late,They ask for a second drawing
4,Design,Drawing is approved,Ada,2027-04-16,2027-04-16,0,3,,open,
5,Purchase,Order the timber,Ben,2027-03-22,2027-03-24,3,2,100%,done,
6,Purchase,Timber arrives,Sawmill,2027-03-25,2027-04-21,28,5,40%,in progress,Four weeks at the least
7,Purchase,"Screws, hinges and roofing felt",Ben,2027-04-05,2027-04-09,5,2,0%,open,
8,Building,Foundation,Cleo,2027-04-19,2027-04-30,12,4,0%,open,Dry weather only
9,Building,Frame and roof,Cleo,2027-05-03,,14,"6, 8",0%,open,
10,Building,Walls and door,Ben,2027-05-12,2027-05-21,10,"7, 9",0%,open,
11,Building,Paint,Ada,2027-05-24,2027-05-28,5,10,0%,open,Red
12,Building,The shed stands,,2027-05-28,2027-05-28,0,11,,open,
`

func TestChart(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w := open(t, theme, "shed.csv", shed)
		if w.g == nil {
			t.Fatal("a plan opens as a table")
		}
		w.shows("Gantt chart, 12 tasks")
		w.save("plan-" + theme)
		if got := len(w.g.p.checks); got != 1 {
			t.Errorf("%d to check: %v", got, w.g.p.checks)
		}

		// A click on a bar shows its row.
		w.click(w.bar("6"))
		if w.chosen() != "6" || !strings.Contains(w.g.Selection(), "Line 7\nID: 6\nPhase: Purchase") {
			t.Errorf("%q is chosen: %q", w.chosen(), w.g.Selection())
		}
		w.save("chosen-" + theme)
		x, y := w.bar("3")
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
		w.draw()
		w.save("tip-" + theme)
		w.key(app.KeyEvent{Key: app.KeyDown})
		if w.chosen() != "7" {
			t.Errorf("the key goes to %q", w.chosen())
		}
		w.key(app.KeyEvent{Key: app.KeyEscape})
		if w.chosen() != "" {
			t.Error("Escape leaves it chosen")
		}

		// Zoom keeps the middle where it is.
		mid := w.g.dayAt(w.g.middle())
		w.press("Weeks")
		if now := w.g.dayAt(w.g.middle()); w.g.px != byWeek || now-mid > 1 || mid-now > 1 {
			t.Errorf("%v pixels, from day %v to %v", w.g.px, mid, now)
		}
		w.save("weeks-" + theme)
		w.press("Days")
		w.press("Today")
		if x := w.g.xAt(today()); x < w.g.rect.X+w.g.left || x > w.g.middle() {
			t.Errorf("today is at %v", x)
		}
		w.save("days-" + theme)
		w.press("Months")
		w.save("months-" + theme)

		// What does not fit.
		w.press("1 to check")
		w.save("checks-" + theme)
		w.press("Walls and door: It starts on 12 May 2027, before “Frame and roof” (9) ends on 16 May 2027")
		if w.chosen() != "10" || !w.g.listing {
			t.Errorf("the check leads to %q, and the list stays: %v", w.chosen(), w.g.listing)
		}
		w.save("checks-chosen-" + theme)
		w.key(app.KeyEvent{Key: app.KeyEscape})
		if w.chosen() != "10" || w.g.listing {
			t.Error("Escape does more than close the list, or less")
		}

		// A group folds, and what is filtered away is not there.
		w.click(w.g.rect.X+60, w.g.top(0)+rowH/2)
		if w.g.at[0] != -1 || w.g.lines[0].group != 0 {
			t.Error("the first group does not fold")
		}
		w.save("folded-" + theme)
		w.click(w.g.rect.X+60, w.g.top(0)+rowH/2)
		w.key(app.KeyEvent{Ctrl: true, Rune: 'f'})
		for _, r := range "ada" {
			w.send(nil, app.KeyEvent{Down: true, Rune: r})
		}
		w.draw()
		if len(w.g.lines) != 6 {
			t.Errorf("%d lines for one owner", len(w.g.lines))
		}
		w.save("filtered-" + theme)
		if w.node("Show in the table") != nil {
			t.Error("a task that is filtered away shows below")
		}
		// A click on what does not fit there ends the filter.
		w.press("1 to check")
		w.press("Walls and door: It starts on 12 May 2027, before “Frame and roof” (9) ends on 16 May 2027")
		if len(w.g.lines) != 15 || w.chosen() != "10" {
			t.Errorf("%d lines, %q is chosen", len(w.g.lines), w.chosen())
		}

		// Back to the table, and here again.
		w.g.choose(8, true)
		w.draw()
		old := w.g
		w.press("Show in the table")
		w.shows("Table, 12 rows, 11 columns")
		if old.turn == 1 {
			t.Error("the chart goes on")
		}
		w.save("table-" + theme)
		w.press("Gantt chart")
		if w.g == old || w.chosen() != "9" {
			t.Errorf("%q is chosen in the chart again", w.chosen())
		}
	}
}

// TestTextAt: the text of a bar is whole wherever a part of the bar shows.
func TestTextAt(t *testing.T) {
	for _, x := range []struct {
		x0, x1, want float32
		ok           bool
	}{
		{200, 300, 313, true},  // behind it
		{-50, 120, 133, true},  // it begins out of view
		{-50, 90, 0, false},    // it ends before the chart begins
		{700, 760, 606, true},  // no room behind it
		{-50, 2000, 714, true}, // it goes through all of the view
		{110, 790, 704, true},  // no room on either side
		{900, 1000, 0, false},  // later than the view
		{-50, 101, 114, true},  // a last bit of it
		{799, 2000, 705, true}, // a first bit of it
	} {
		got, ok := textAt(x.x0, x.x1, 80, 100, 800)
		if got != x.want || ok != x.ok || ok && (got < 100 || got+80 > 800) {
			t.Errorf("%v to %v: %v %v", x.x0, x.x1, got, ok)
		}
	}
}

func TestDrag(t *testing.T) {
	w := open(t, "light", "shed.csv", shed)
	g := w.g
	w.press("Days")
	x := g.x
	w.drag(g.middle(), g.rect.Y+headH+5, g.middle()-100, g.rect.Y+headH+5)
	if g.x != x+100 || g.chosen != -1 {
		t.Errorf("scrolled from %v to %v, %d is chosen", x, g.x, g.chosen)
	}
	left := g.left
	w.drag(g.rect.X+g.left, g.rect.Y+200, g.rect.X+g.left+60, g.rect.Y+200)
	if g.left != left+60 {
		t.Errorf("the names are %v wide, not %v", g.left, left+60)
	}
	// The wheel with Ctrl keeps the day under the pointer.
	px, py := g.middle()+50, g.rect.Y+200
	was := g.dayAt(px)
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: px, Y: py}, {Kind: app.MouseScroll, X: px, Y: py, ScrollY: 120, Ctrl: true}})
	w.draw()
	if now := g.dayAt(px); g.px >= byDay || now-was > 0.1 || was-now > 0.1 {
		t.Errorf("%v pixels, day %v and then %v", g.px, was, now)
	}
}

// TestChanges: a file that is written again keeps the chosen task and the
// zoom.
func TestChanges(t *testing.T) {
	w := open(t, "light", "shed.csv", shed)
	w.click(w.bar("6"))
	w.press("Weeks")
	if err := os.Remove(w.file); err != nil {
		t.Fatal(err)
	}
	w.put(strings.Replace(shed, "1,Design,Measure the garden", "0,Design,Find a place,Ada,2027-02-20,2027-02-21,2,,,,\n1,Design,Measure the garden", 1))
	w.s.Refresh()
	w.draw()
	if w.chosen() != "6" || w.g.px != byWeek || len(w.g.p.tasks) != 13 {
		t.Errorf("%q is chosen, %v pixels, %d tasks", w.chosen(), w.g.px, len(w.g.p.tasks))
	}
}

// TestColumnFilter: what a column of the table is filtered by counts in the
// chart too, together with its own filter.
func TestColumnFilter(t *testing.T) {
	w := open(t, "dark", "shed.csv", strings.Replace(shed, "Timber arrives,Sawmill,2027-03-25,2027-04-21", "Timber arrives,Sawmill,2027-03-25,2027-04-12", 1))
	w.press("Gantt chart") // the table
	w.key(app.KeyEvent{Key: app.KeyDown, Alt: true})
	w.shows("Filter of ID")
	w.send(nil, app.KeyEvent{Down: true, Rune: '7'})
	w.draw()
	w.press("Not these")
	w.key(app.KeyEvent{Key: app.KeyEscape})
	w.press("Gantt chart")
	tasks := func() (n int) {
		for _, at := range w.g.at {
			if at >= 0 {
				n++
			}
		}
		return n
	}
	if n := tasks(); n != 11 || w.g.at[6] >= 0 {
		t.Errorf("%d tasks show, want 11", n)
	}
	w.save("plan-filtered")
	w.press("2 overdue")
	if n := tasks(); n != 1 {
		t.Errorf("%d overdue tasks of those show, want 1", n)
	}
	w.press("2 overdue")
	w.press("Clear the filters of the columns")
	if n := tasks(); n != 12 {
		t.Errorf("%d tasks show, want all", n)
	}
}

func TestOdd(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w := open(t, theme, "a.gantt.csv", "ID,Task,Start,End,After,Status\n1,Ends too early,2027-04-20,2027-04-10,,\n2,In a circle,2027-04-02,2027-04-08,3,\n3,In the same circle,2027-04-09,2027-04-15,2,\n"+
			"4,No end,2027-04-12,,,blocked\n5,No date,,,1,\n6,No such task before it,2027-04-22,2027-04-28,17,\n7,Starts together with 6,2027-04-22,2027-04-24,6SS,\n8,Ends together with 6,2027-04-18,2027-04-28,6FF,\n9,Given up,2027-04-11,2027-04-14,,cancelled\n")
		w.save("odd-" + theme)
		w.press("5 to check")
		w.save("odd-checks-" + theme)
		w.press("No such task before it: It depends on “17”, which is not there")
		w.save("odd-chosen-" + theme)

		w = open(t, theme, "b.csv", "Task,Start,End\nOne,03/04/2027,05/04/2027\nTwo,06/04/2027,08/04/2027\n")
		w.save("ask-" + theme)
		w.press("The month first: 4 Mar 2027")
		if got := w.g.p.tasks[1].start.String(); got != "4 Jun 2027" {
			t.Errorf("month first: %s", got)
		}
		w.press("Month first")
		if got := w.g.p.tasks[1].start.String(); got != "6 Apr 2027" {
			t.Errorf("day first: %s", got)
		}
	}
	// Nothing in it, and nothing with a date.
	w := open(t, "light", "a.csv", "Task,Start,End\nLater,,\n")
	w.save("nothing")
	if w.g == nil || w.g.p == nil || len(w.g.p.tasks) != 0 || w.node("Gantt chart, 0 tasks") != nil {
		t.Error("a file without a task shows a chart")
	}
	w = open(t, "light", "a.csv", "ID,Task,Start,End\n1,a,,\n2,b,soon,\n")
	w.shows("Gantt chart, 2 tasks")
	w.key(app.KeyEvent{Key: app.KeyDown})
	w.press("All")
	w.save("no-dates")
	// A slip of the pen in a year.
	w = open(t, "dark", "a.csv", "ID,Task,Start,End\n1,a,2027-03-01,2127-03-02\n2,b,2027-03-01,2027-03-05\n")
	w.save("century")
}
