//go:build linux || windows

package workbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"

	"github.com/sushvibez/gfx/ui/dock"
)

// site is a window with several projects, and what the test knows of each.
type site struct {
	*window
	cfg    string
	panes  map[string]map[string]*demoPane // by folder, then id
	views  map[string]int                  // how often each project's canvas was built
	closed []string
	waits  map[string]string
	news   map[string]string
	config WindowConfig
}

// countPane counts how often it is built.
type countPane struct {
	*demoPane
	n func()
}

func (p countPane) View() ui.Element { p.n(); return p.demoPane.View() }

func newSite(t *testing.T, first string) *site {
	t.Helper()
	x := &site{cfg: t.TempDir(), panes: map[string]map[string]*demoPane{}, views: map[string]int{}, waits: map[string]string{}, news: map[string]string{}}
	x.config = WindowConfig{ConfigDir: x.cfg, Project: first,
		New: func(project string) (*Workbench, error) {
			if strings.HasSuffix(project, "broken") {
				return nil, errors.New("its engine does not start")
			}
			s := New(withTools(Options{ConfigDir: x.cfg, Project: project, Sync: true}))
			made := map[string]*demoPane{}
			x.panes[project] = made
			tool := Tool{ID: canvasID, Title: "Canvas", Open: true, New: func(c Context) (Pane, error) {
				p := &demoPane{id: c.ID, title: "Canvas", s: c.Shell}
				made[c.ID] = p
				return countPane{p, func() { x.views[project]++ }}, nil
			}}
			if err := s.Register(tool); err != nil {
				return nil, err
			}
			s.OnClose(func() { x.closed = append(x.closed, project) })
			return s, nil
		},
		Attention: func(p string) (string, bool) { text := x.waits[p]; return text, text != "" },
		News:      func(p string) (string, bool) { text := x.news[p]; return text, text != "" }}
	x.start(t)
	return x
}

func (x *site) start(t *testing.T) {
	t.Helper()
	win, err := NewWindow(x.config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { win.Close() })
	x.window = &window{t: t, u: ui.New(nil, nil, win.View), win: win}
	win.app = &uishell.App{UI: x.u}
	for _, wb := range win.Workbenches() {
		wb.app = win.app
	}
	x.frame()
}

func folders(t *testing.T, names ...string) (out []string) {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		p := filepath.Join(root, n)
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func TestSeveralProjects(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma")
	x := newSite(t, dirs[0])
	// Each has its own arrangement and its own things open.
	x.s.MovePane(chatID, dock.Bottom)
	x.s.Problems().Set("test", []Problem{{Severity: Error, Text: "only in alpha"}})
	x.s.Open(canvasID)
	for _, d := range dirs[1:] {
		x.s.OpenProject(d)
		x.frame()
	}
	x.place(chatID, dock.Right)
	alpha := x.panes[dirs[0]][canvasID]
	if alpha == nil || alpha.closed != 0 || alpha.focused {
		t.Fatalf("the first project's canvas: %+v", alpha)
	}
	if e, _ := x.s.Problems().Counts(); e != 0 {
		t.Error("another project's problems show here")
	}

	// Round and round: nothing is closed, made again or asked.
	for i := range 9 {
		x.s.OpenProject(dirs[i%3])
		x.frame()
		if x.s.dialog != nil || !SamePath(x.s.Project(), dirs[i%3]) {
			t.Fatalf("switch %d: in %s, dialog %v", i, x.s.Project(), x.s.dialog)
		}
	}
	x.s.OpenProject(dirs[0])
	x.frame()
	x.place(chatID, dock.Bottom)
	if x.panes[dirs[0]][canvasID] != alpha || !alpha.focused {
		t.Error("the canvas is not the one that was there, or has lost the keyboard")
	}
	for d, m := range x.panes {
		for id, p := range m {
			if p.closed != 0 {
				t.Errorf("%s of %s was closed", id, d)
			}
		}
	}
	if len(x.closed) != 0 || len(x.win.Projects()) != 3 {
		t.Errorf("closed %v, open %v", x.closed, x.win.Projects())
	}
	// By the keyboard.
	x.key(0, app.KeyPageDown, "ca")
	if x.s.Project() != dirs[1] {
		t.Errorf("Ctrl+Alt+PgDown leads to %s", x.s.Project())
	}
	x.key(0, app.KeyPageUp, "ca")
	x.key(0, app.KeyPageUp, "ca")
	if x.s.Project() != dirs[2] {
		t.Errorf("Ctrl+Alt+PgUp twice leads to %s", x.s.Project())
	}
}

// A project out of sight goes on with its work, and costs no drawing.
func TestHiddenProjectWorksAndDrawsNothing(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	alpha := x.s
	alpha.Open(canvasID)
	var shown []bool
	alpha.OnShow(func(on bool) { shown = append(shown, on) })
	defer func() {
		if !slices.Equal(shown, []bool{false, true}) {
			t.Errorf("OnShow said %v", shown)
		}
	}()
	x.frame()
	x.s.OpenProject(dirs[1])
	x.frame()
	built := x.views[dirs[0]]
	x.send(nil)
	rev := core.Revision()
	ran := false
	alpha.Post(func() { ran = true; alpha.Say("Built."); alpha.Redraw() })
	x.win.frame(1.0/60, nil, nil)
	if !ran {
		t.Error("the posted work did not run")
	}
	if core.Revision() != rev {
		t.Error("a hidden project had the window drawn")
	}
	alpha.Open(ProblemsID) // what an agent may ask for: it must not come to the front
	x.frame()
	if x.s.Project() != dirs[1] || x.views[dirs[0]] != built {
		t.Error("the hidden project came to the front or was built")
	}
	if p := x.panes[dirs[0]][canvasID]; p.focused {
		t.Error("a pane out of sight has the keyboard")
	}
	x.s.OpenProject(dirs[0])
	x.frame()
	if x.s.message != "Built." {
		t.Errorf("what it said is lost: %q", x.s.message)
	}
	x.place(ProblemsID, dock.Bottom)
}

// tab is the title bar's tab of a project, nil without one.
func (x *site) tab(name string) (hit *ui.AccessNode) {
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n.Role == ui.RoleTab && n.Name == "Project "+name {
			hit = n
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(x.u.AccessTree())
	return hit
}

func TestProjectTabs(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma")
	x := newSite(t, dirs[0])
	x.config.Activity = func(string) Activity { return Activity{Runs: true} }
	works := ""
	x.win.o.Activity = func(p string) Activity { return Activity{Runs: true, Works: p == works} }
	x.s.OpenProject(dirs[1])
	x.s.OpenProject(dirs[2])
	x.frame()
	x.press("Project alpha")
	if x.s.Project() != dirs[0] || !x.tab("alpha").Selected || x.tab("beta").Selected {
		t.Fatalf("in %s", x.s.Project())
	}

	// What there is to say about beta is on its tab, without being asked.
	says := func(what string) {
		t.Helper()
		rev := core.Revision()
		x.win.Workbenches()[1].Post(func() {})
		x.send(nil)
		if core.Revision() == rev {
			t.Errorf("nobody drew %q", what)
		}
		if got := x.tab("beta").Description; got != what {
			t.Errorf("the tab says %q, not %q", got, what)
		}
	}
	works = dirs[1]
	says("At work")
	x.news[dirs[1]] = "Finished"
	says("Finished")
	x.waits[dirs[1]] = "Needs input"
	says("Needs input")

	// Tabs stay where they are, whatever happens, and go where they are put.
	order := func(want ...string) {
		t.Helper()
		var names []string
		for _, b := range x.win.boxes {
			names = append(names, filepath.Base(b.p.path))
		}
		var open []string
		for _, p := range x.win.Projects() {
			open = append(open, filepath.Base(p))
		}
		if !slices.Equal(names, want) || !slices.Equal(open, want) {
			t.Errorf("tabs %v, projects %v, want %v", names, open, want)
		}
	}
	order("alpha", "beta", "gamma")
	ax, ay := x.find("Project alpha")
	gx, _ := x.find("Project gamma")
	x.drag(ax, ay, gx+20, ay, true)
	order("beta", "gamma", "alpha")
	if x.s.Project() != dirs[0] {
		t.Error("carrying a tab has switched")
	}
	ax, _ = x.find("Project alpha")
	x.drag(ax, ay, 60, ay, false)
	order("alpha", "beta", "gamma")
	x.key(0, app.KeyEscape, "")
	order("beta", "gamma", "alpha")
	x.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: 60, Y: ay}})
	order("beta", "gamma", "alpha")

	// The order is there again after a restart.
	x.win.Close()
	x.start(t)
	order("beta", "gamma", "alpha")

	// A project that gets another name keeps its place.
	x.s.OpenProject(dirs[1])
	x.frame()
	to := filepath.Join(filepath.Dir(dirs[1]), "bravo")
	x.win.CloseProjectThen(dirs[1], "Rename", func() {
		if err := os.Rename(dirs[1], to); err != nil {
			t.Fatal(err)
		}
		if err := x.win.ProjectMoved(dirs[1], to); err != nil {
			t.Fatal(err)
		}
		x.win.OpenProject(to)
	})
	x.frame()
	order("bravo", "gamma", "alpha")

	// The middle button closes, and asks as every way does.
	x.s.Open(canvasID)
	x.panes[to][canvasID].busy = "An export is running."
	middle := func(name string) {
		mx, my := x.find("Project " + name)
		x.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 2, X: mx, Y: my}})
		x.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 2, X: mx, Y: my}})
		x.send(nil)
	}
	middle("bravo")
	if !x.win.Asking() {
		t.Fatal("no question")
	}
	x.key(0, app.KeyEscape, "")
	order("bravo", "gamma", "alpha")
	middle("gamma")
	order("bravo", "alpha")

	// The x of the one that shows, and of the one under the pointer.
	x.find("Close project bravo")
	ax, ay = x.find("Project alpha")
	x.send([]app.MouseEvent{{Kind: app.MouseMove, X: ax, Y: ay}})
	x.frame()
	x.press("Close project alpha")
	order("bravo")

	// Its menu.
	x.s.OpenProject(dirs[0])
	x.frame()
	x.secondary(x.find("Project bravo"))
	for _, want := range []string{"Close", "Close others", "Project properties...", showLabel()} {
		if !x.menuItem(want).can() {
			t.Errorf("%q can't be done", want)
		}
	}
	x.menuItem("Project properties...").Run()
	x.frame()
	if x.s.Project() != to || x.s.dialog == nil {
		t.Errorf("properties: in %s, %v", x.s.Project(), x.s.dialog)
	}
	x.key(0, app.KeyEscape, "")
	x.secondary(x.find("Project alpha"))
	x.panes[to][canvasID].busy = ""
	x.menuItem("Close others").Run()
	x.frame()
	order("alpha")

	// Another one, from the last button.
	x.press("Open another project")
	if got := x.menuLabels(); !slices.Contains(got, "Open project...") || !slices.Contains(got, "New project...") || !slices.Contains(got, "bravo") || slices.Contains(got, "alpha") {
		t.Errorf("the menu has %q", got)
	}
}

// TestProjectRoom: names are shortened first, then only pictures stay, and
// what has no place is in a menu. The rest of the title bar keeps its own.
func TestProjectRoom(t *testing.T) {
	var names []string
	for i := range 14 {
		names = append(names, fmt.Sprintf("a project with number %d", i))
	}
	dirs := folders(t, names...)
	x := newSite(t, dirs[0])
	for _, d := range dirs[1:] {
		x.s.OpenProject(d)
	}
	x.win.SetTitleButton(&TitleButton{Label: "Update to 1.2.3", Icon: "up", Run: func() {}})
	had := map[string]bool{}
	at := func(width float32) {
		x.s = x.win.Current()
		x.win.app.W, x.win.app.H = int(width), 700
		x.u.Layout(width, 700)
		x.u.Layout(width, 700)
	}
	for width := float32(3600); width >= 420; width -= 20 {
		at(width)
		l, r := x.s.titleL.Rect(), x.s.titleR.Rect()
		if free := r.X - (l.X + l.W); free < titleFree-12 && width >= 500 {
			t.Errorf("at %v only %v is free to move the window by", width, free)
		}
		small, front := 0, false
		for _, b := range x.win.boxes {
			front = front || b.p == x.win.cur
			if b.w == ptabSmall {
				small++
			}
			if n := x.tab(filepath.Base(b.p.path)); n == nil || n.Bounds.X != b.x || n.Bounds.W != b.w {
				t.Fatalf("at %v a tab is at %+v, not %+v", width, n, b)
			}
		}
		if !front {
			t.Errorf("at %v the one that shows has no tab", width)
		}
		switch {
		case len(x.win.boxes) < len(dirs):
			had["menu"] = true
		case small > 0:
			had["pictures"] = true
		default:
			had["names"] = true
		}
	}
	if len(had) != 3 {
		t.Errorf("seen: %v", had)
	}

	// One in the menu waits: the arrow says so and leads there.
	x.waits[dirs[12]] = "Needs input"
	x.win.OpenProject(dirs[0])
	at(700)
	i := slices.IndexFunc(x.win.boxes, func(b projectBox) bool { return b.p.path == dirs[12] })
	if i >= 0 {
		t.Fatal("it has a tab")
	}
	mx, my := x.find("More projects: one waits for you")
	x.u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: mx, Y: my}, {Kind: app.MouseUp, Button: 1, X: mx, Y: my}})
	it := x.menuItem(filepath.Base(dirs[12]))
	if it.Sign != Waits || it.Note != "Needs input" {
		t.Errorf("the menu says %+v", it)
	}
	it.Run()
	if x.win.Current().Project() != dirs[12] {
		t.Error("the menu leads elsewhere")
	}
}

// Open projects come back with the next start, loaded only when shown, and
// a folder that has gone does no harm.
func TestOpenProjectsAreRemembered(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma", "broken")
	x := newSite(t, "")
	if x.s.Project() != "" {
		t.Fatal("something is open")
	}
	for _, d := range dirs[:3] {
		x.s.OpenProject(d)
		x.frame()
	}
	if len(x.win.list) != 3 || len(x.closed) != 1 {
		t.Errorf("the empty start is still there: %d in the list, closed %v", len(x.win.list), x.closed)
	}
	x.s.OpenProject(dirs[1])
	x.win.Close()
	if len(x.closed) != 4 {
		t.Errorf("closing the window closed %v", x.closed)
	}
	if err := os.Remove(dirs[2]); err != nil {
		t.Fatal(err)
	}

	clear(x.panes)
	x.start(t)
	if x.s.Project() != dirs[1] || len(x.win.Projects()) != 3 || len(x.panes) != 1 {
		t.Fatalf("in %s, open %v, loaded %d", x.s.Project(), x.win.Projects(), len(x.panes))
	}
	for _, bad := range []string{dirs[2], dirs[3]} {
		x.s.message = ""
		x.s.OpenProject(bad)
		x.frame()
		if x.s.Project() != dirs[1] || x.s.message == "" {
			t.Errorf("%s: in %s, says %q", bad, x.s.Project(), x.s.message)
		}
	}
	// The folder given at the start shows, beside the others.
	x.config.Project = dirs[0]
	x.win.Close()
	x.start(t)
	if x.s.Project() != dirs[0] || len(x.win.Projects()) != 3 {
		t.Errorf("in %s, open %v", x.s.Project(), x.win.Projects())
	}
}

func TestClosingProjects(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma")
	x := newSite(t, dirs[0])
	for _, d := range dirs[1:] {
		x.s.OpenProject(d)
		x.frame()
	}
	x.panes[dirs[0]][canvasID].busy = "An export is running."

	// Quitting counts the hidden ones, and says which.
	if x.win.mayClose() {
		t.Fatal("the window closes over running work")
	}
	x.frame()
	if d := x.s.dialog; d == nil || !strings.Contains(d.text, "alpha: An export is running.") {
		t.Fatalf("the question: %+v", d)
	}
	x.press("Cancel")

	// Another project's work does not stand in this one's way.
	x.s.RunCommand("project.close")
	x.frame()
	if !slices.Equal(x.closed, dirs[2:]) || x.s.Project() != dirs[1] {
		t.Fatalf("closed %v, in %s", x.closed, x.s.Project())
	}
	// One that does not show is asked about in the window as it is.
	x.win.CloseProject(dirs[0])
	x.frame()
	if x.s.dialog == nil {
		t.Fatal("no question")
	}
	x.press("Close alpha")
	if len(x.closed) != 2 || x.s.Project() != dirs[1] || x.panes[dirs[0]][canvasID].closed != 1 {
		t.Errorf("closed %v, in %s", x.closed, x.s.Project())
	}
	// The last leaves an empty window.
	x.s.RunCommand("project.close")
	x.frame()
	if x.s.Project() != "" || len(x.win.Projects()) != 0 {
		t.Errorf("open: %v", x.win.Projects())
	}
	if !x.win.mayClose() {
		t.Error("an empty window does not close")
	}
}

// The program's own question comes first, and holds everything until it is
// answered.
func TestLeaveIsAsked(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	var asked []string
	var quit bool
	var goOn func(func())
	x.win.o.Leave = func(p []string, q bool, then func(func())) { asked, quit, goOn = p, q, then }
	x.s.OpenProject(dirs[1])
	x.frame()
	x.win.Current().Open(canvasID)
	x.frame()
	x.panes[dirs[1]][canvasID].busy = "An export is running."
	x.s = x.win.Current()
	x.s.RunCommand("project.close")
	if !slices.Equal(asked, dirs[1:]) || quit || len(x.closed) != 0 {
		t.Fatalf("asked %v %v, closed %v", asked, quit, x.closed)
	}
	last := 0
	goOn(func() { last++ })
	if !x.win.Asking() || last != 0 {
		t.Fatal("what cannot be undone is done before the last question")
	}
	x.s.cancelDialog()
	if x.win.Asking() || last != 0 || len(x.closed) != 0 {
		t.Error("cancelled, and it goes on")
	}
	x.panes[dirs[1]][canvasID].busy = ""
	goOn(func() { last++ })
	if len(x.closed) != 1 || last != 1 {
		t.Error("it did not close")
	}
	if x.win.mayClose() || !quit {
		t.Error("the window closed without its question")
	}
	goOn(nil)
	if !x.win.mayClose() {
		t.Error("the answer does not count")
	}
}

// TestTitleButton: a program's button is there in every project until it is
// taken away, and quits without the program's own question but not without
// the one about work in a pane.
func TestTitleButton(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	pressed := 0
	x.win.SetTitleButton(&TitleButton{Label: "Update to 2.0", Icon: "refresh", Tip: "Version 2.0 is here", Run: func() { pressed++ }})
	x.frame()
	x.press("Version 2.0 is here")
	x.s.OpenProject(dirs[1])
	x.frame()
	x.press("Version 2.0 is here")
	if pressed != 2 {
		t.Errorf("pressed %d times", pressed)
	}

	x.win.o.Leave = func([]string, bool, func(func())) { t.Error("Leave was asked") }
	s := x.win.Current()
	s.Open(canvasID)
	x.frame()
	x.panes[dirs[1]][canvasID].busy = "An export is running."
	then := 0
	x.win.QuitThen("Update", func() { then++ })
	x.frame()
	if s.dialog == nil || then != 0 || x.win.closing {
		t.Fatal("it does not ask about the export")
	}
	s.closeDialog()
	x.panes[dirs[1]][canvasID].busy = ""
	x.win.QuitThen("Update", func() { then++ })
	if then != 1 || !x.win.closing {
		t.Error("it does not close")
	}

	x.win.SetTitleButton(nil)
	x.frame()
	if x.named("Version 2.0 is here") {
		t.Error("the button is still there")
	}
}

// TestHide: a program may hide its window where the user closes it. All goes
// on in it but the drawing, and a question brings it back.
func TestHide(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	hide, frames := true, 0
	x.win.o.Closing = func() bool {
		if hide {
			x.win.Hide()
		}
		return hide
	}
	x.win.o.Frame = func() { frames++ }
	x.press("Close")
	if !x.win.Hidden() || x.win.closing || x.win.InFront() || x.s.Shown() {
		t.Fatal("it is not hidden")
	}
	posted := false
	x.win.Current().Post(func() { posted = true })
	before := frames
	x.win.frame(0.1, nil, nil)
	if !posted || frames != before+1 {
		t.Error("the work stands still")
	}
	if len(x.closed) != 0 {
		t.Error("something was closed")
	}
	if x.win.Hooks().Paused(nil) != true {
		t.Error("it is drawn")
	}
	x.win.Show()
	if x.win.Hidden() || !x.win.Current().Shown() || x.win.Hooks().Paused(nil) {
		t.Fatal("it does not come back")
	}

	// Another project can be asked for while it is hidden.
	x.win.Hide()
	x.win.OpenProject(dirs[1])
	if x.win.Hidden() || x.win.Current().Project() != dirs[1] || x.win.find(dirs[0]).wb.Shown() {
		t.Error("the project does not show")
	}

	// To exit is another thing, and what it asks has to be seen.
	x.s = x.win.Current()
	x.s.Open(canvasID)
	x.frame()
	if x.win.Busy() {
		t.Error("busy with nothing")
	}
	x.panes[dirs[1]][canvasID].busy = "An export is running."
	if !x.win.Busy() {
		t.Error("not busy with an export")
	}
	x.win.Hide()
	x.win.Quit()
	if x.win.Hidden() || x.win.Current().dialog == nil || x.win.closing {
		t.Error("the question is not there")
	}
	x.win.Current().closeDialog()
	x.panes[dirs[1]][canvasID].busy = ""
	hide = false
	if !x.win.mayClose() {
		t.Error("the program does not hide it, and it does not close")
	}
}

// TestChooseAmongThree: every answer runs its own.
// TestLoad: a project of the last time can be made ready without showing it.
func TestLoad(t *testing.T) {
	dirs := folders(t, "alpha", "beta", "gamma")
	x := newSite(t, dirs[0])
	x.s.OpenProject(dirs[1])
	x.frame()
	x.win.Close()
	x.config.Project = ""
	x.panes = map[string]map[string]*demoPane{}
	x.start(t)
	cur := x.win.Current()
	if n := len(x.win.Workbenches()); n != 1 {
		t.Fatalf("%d are loaded at the start", n)
	}
	for _, d := range append(dirs, dirs[0]) { // the third is not open
		if err := x.win.Load(d); err != nil {
			t.Error(err)
		}
	}
	all := x.win.Workbenches()
	if len(all) != 2 || x.win.Current() != cur || !cur.Shown() || len(x.win.Projects()) != 2 {
		t.Errorf("%d workbenches, %q open", len(all), x.win.Projects())
	}
	x.win.OpenProject(dirs[0])
	x.frame()
	if !slices.Contains(all, x.win.Current()) || x.win.Current().Project() != dirs[0] || !x.win.Current().Shown() {
		t.Error("the loaded one is not what shows")
	}
}

func TestChooseAmongThree(t *testing.T) {
	w := open(t, Options{})
	got := ""
	ask := func() {
		w.s.Choose("Update?", "Two are at work.", Choice{"One", func() { got += "1" }}, Choice{"Two", func() { got += "2" }}, Choice{"Three", func() { got += "3" }})
		w.frame()
	}
	for _, name := range []string{"Three", "Two", "One", "Cancel"} {
		ask()
		w.press(name)
	}
	if got != "321" || w.s.dialog != nil {
		t.Errorf("ran %q", got)
	}
	// Many answers stay in the box, and in the window.
	long := func(s string) Choice { return Choice{s + " and nothing else of all this", func() { got += s }} }
	w.s.Choose("Which?", "", long("A"), long("B"), long("C"), long("D"), long("E"), long("F"))
	w.frame()
	for _, x := range "ABCDEF" {
		if px, py := w.find(string(x) + " and nothing else of all this"); px < 0 || px > w.s.w || py < 0 || py > w.s.h {
			t.Errorf("%c is at %v, %v", x, px, py)
		}
	}
	w.press("F and nothing else of all this")
	if got != "321F" {
		t.Errorf("ran %q", got)
	}
}

func TestChooseFolder(t *testing.T) {
	dir, got := t.TempDir(), ""
	w := open(t, Options{})
	was := w.s.Project()
	w.s.ChooseFolder("Look here", "Use it", dir, func(p string) { got = p })
	w.frame()
	w.press("Use it")
	if got != dir || w.s.Project() != was {
		t.Errorf("got %q, the project is %q", got, w.s.Project())
	}
}

func TestPrompt(t *testing.T) {
	w := open(t, Options{})
	got := ""
	ask := func() {
		w.s.Prompt("Name the chat", "Shown on its tab.", "old name", "Rename", func(s string) { got = s })
		w.frame()
		w.frame()
	}
	ask()
	w.typed("new") // over what is there, which is selected
	w.key(0, app.KeyEnter, "")
	if got != "new" || w.s.dialog != nil {
		t.Errorf("got %q, dialog %v", got, w.s.dialog != nil)
	}
	got = ""
	ask()
	w.key(0, app.KeyEscape, "")
	if got != "" || w.s.dialog != nil {
		t.Error("Escape gave an answer")
	}
	ask()
	w.press("Rename")
	if got != "old name" {
		t.Errorf("the button gives %q", got)
	}
}

func TestThemeIsTheWindows(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	x.s.OpenProject(dirs[1])
	x.s.OpenProject(dirs[0])
	x.frame()
	x.s.SetTheme("light")
	for _, wb := range x.win.Workbenches() {
		if wb.Colors().Dark {
			t.Errorf("%s is still dark", wb.Project())
		}
	}
}

// TestWindowScreens draws the tabs of two projects, and of eight in little
// room. WORKBENCH_SHOTS keeps the pictures.
func TestWindowScreens(t *testing.T) {
	dirs := folders(t, "firmware", "sensor-board", "website", "old-tests", "sketches", "notes", "gearbox", "enclosure", "bench")
	for _, theme := range []string{"dark", "light"} {
		for _, n := range []int{2, 8} {
			x := newSite(t, dirs[0])
			x.s.SetTheme(theme)
			for _, d := range dirs[1:n] {
				x.win.OpenProject(d)
			}
			x.win.OpenProject(dirs[1])
			x.waits[dirs[0]], x.news[dirs[2]] = "Needs input", "Finished"
			x.win.o.Activity = func(p string) Activity { return Activity{Runs: true, Works: p == dirs[1] || p == dirs[4]} }
			x.win.Current().OpenFile("none")
			width := 1200
			if n == 8 {
				width = 1000
			}
			c, err := NewWindowCapture(x.win, width, 500, 1)
			if err != nil {
				t.Skip("no GPU to draw with: ", err)
			}
			if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
				if err := c.Save(filepath.Join(out, fmt.Sprintf("tabs-%d-%s.png", n, theme))); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		}
	}
	for _, theme := range []string{"dark", "light"} {
		x := newSite(t, dirs[1])
		x.waits[dirs[0]], x.news[dirs[1]] = "Needs input", "Finished"
		x.win.o.Activity = func(p string) Activity { return Activity{Runs: slices.Contains(dirs[:3], p)} }
		x.s.SetTheme(theme)
		for _, d := range dirs[3:5] {
			x.win.OpenProject(d)
		}
		x.win.shared.recent = append(x.win.shared.recent, dirs[5])
		c, err := NewWindowCapture(x.win, 1200, 700, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		x.win.OpenProject(dirs[0])
		x.win.OpenProject(dirs[2])
		x.win.Current().Open(ProjectsID)
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
			if err := c.Save(filepath.Join(out, "projects-tool-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		x.u = c.UI()
		px, py := x.find("Open another project")
		for _, k := range []app.MouseKind{app.MouseDown, app.MouseUp} {
			if err := c.Send([]app.MouseEvent{{Kind: k, Button: 1, X: px, Y: py}}, nil); err != nil {
				t.Fatal(err)
			}
		}
		if x.win.Current().menu == nil {
			t.Error("the menu is not open")
		}
		if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
			if err := c.Save(filepath.Join(out, "projects-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
}
