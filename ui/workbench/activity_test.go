//go:build linux || windows

package workbench

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// rowLines are those of the Projects tool, up to what was opened before.
func (x *site) rowLines() string {
	var out []string
	for _, r := range x.s.panes[ProjectsID].pane.(*projects).list() {
		out = append(out, r.Label)
	}
	text, _, _ := strings.Cut(strings.Join(out, " "), " Recent")
	return text
}

// listed opens the tool anew.
func (x *site) listed() string {
	x.s.Open(ProjectsID)
	x.frame()
	x.s.panes[ProjectsID].pane.(*projects).entered = -1
	return x.rowLines()
}

// TestProjectOrder: open projects are listed by what happened in them last,
// what needs the user first, and those in which nothing runs apart.
func TestProjectOrder(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma", "delta", "omega")
	does := map[string]Activity{}
	x := newSite(t, dirs[0])
	x.config.Activity = func(p string) Activity { return does[p] }
	x.win.o.Activity = x.config.Activity
	for _, d := range dirs[1:] {
		x.s.OpenProject(d)
		x.frame()
	}
	now := time.Now()
	hour := now.Add(-time.Hour)
	for _, p := range x.win.list {
		p.used = hour
	}
	x.win.saved = now
	does[dirs[0]] = Activity{Runs: true, At: hour.Add(time.Minute)}
	does[dirs[2]] = Activity{Runs: true, At: hour.Add(2 * time.Minute)}
	check := func(what, want string) {
		t.Helper()
		if got := x.listed(); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
		}
	}
	const idle = " Open, nothing running omega beta delta Close all of these"
	x.win.use(x.win.find(dirs[4])) // delta and beta: as they were opened
	check("by the program's times", "Open gamma alpha"+idle)

	// A key or a click counts where it goes.
	x.s.OpenProject(dirs[0])
	x.frame()
	x.win.find(dirs[2]).used = time.Now()
	x.key('a', 0, "")
	check("typed", "Open alpha gamma"+idle)
	does[dirs[2]] = Activity{Runs: true, At: time.Now().Add(time.Second)}
	check("a turn that ended", "Open gamma alpha"+idle)
	does[dirs[0]] = Activity{Runs: true, Works: true, At: hour}
	check("at work", "Open alpha gamma"+idle)
	x.waits[dirs[1]] = "Needs input" // though nothing runs any more
	check("needs the user", "Open beta alpha gamma Open, nothing running omega delta Close all of these")
	if got := x.win.ByActivity(); !slices.Equal(got, []string{dirs[1], dirs[0], dirs[2], dirs[4], dirs[3]}) {
		t.Errorf("ByActivity: %v", got)
	}

	// While it is open it stays as it is.
	x.frame()
	rows := x.rowLines()
	delete(x.waits, dirs[1])
	does[dirs[1]] = Activity{Runs: true}
	does[dirs[2]] = Activity{Runs: true, Works: true, At: time.Now()}
	x.send(nil)
	x.frame()
	if x.rowLines() != rows {
		t.Errorf("the order changed under the pointer: %s", x.rowLines())
	}

	// The times are there again after a restart.
	x.win.Close()
	clear(does)
	for _, d := range dirs {
		does[d] = Activity{Runs: true}
	}
	x.config.Project = dirs[3]
	x.start(t)
	check("after a restart", "Open delta gamma alpha omega beta") // gamma did something after the key in alpha
}

// TestCloseIdle closes projects in which nothing runs, one and all.
func TestCloseIdle(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma", "delta")
	does := map[string]Activity{dirs[1]: {Runs: true}}
	x := newSite(t, dirs[0])
	x.win.o.Activity = func(p string) Activity { return does[p] }
	for _, d := range dirs[1:] {
		x.s.OpenProject(d)
		x.frame()
	}
	x.win.CloseProject(dirs[2])
	x.frame()
	if got := x.listed(); got != "Open beta Open, nothing running delta alpha Close all of these" {
		t.Errorf("after closing gamma: %s", got)
	}
	// The one that shows goes too. What is unsaved is asked about.
	x.panes[dirs[0]][canvasID].busy = "An export is running."
	x.press("Close all of these")
	if !x.win.Asking() {
		t.Fatal("no question")
	}
	x.press("Cancel")
	if len(x.win.Projects()) != 3 {
		t.Fatal("cancelled, and it closed")
	}
	x.panes[dirs[0]][canvasID].busy = ""
	x.frame()
	x.press("Close all of these")
	x.s = x.win.Current()
	x.frame()
	if x.win.Asking() || !slices.Equal(x.win.Projects(), dirs[1:2]) || x.s.Project() != dirs[1] {
		t.Errorf("open: %v, in %s", x.win.Projects(), filepath.Base(x.s.Project()))
	}
	// The recent ones have those that were closed, and no open one.
	if got := x.listed(); got != "Open beta" {
		t.Errorf("then: %s", got)
	}
	recent := 0
	x.s.projectMenu(10, 40)
	for _, it := range x.s.menu.items {
		if it.Run != nil && it.Label != "beta" && slices.Contains([]string{"alpha", "gamma", "delta"}, it.Label) {
			recent++
		}
	}
	if recent != 3 {
		t.Errorf("%d of 3 among the recent ones", recent)
	}
}
