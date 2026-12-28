//go:build linux || windows

package workbench

import (
	"errors"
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

func TestProjectDropdown(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	x.s.OpenProject(dirs[1])
	x.frame()
	x.press("Switch project")
	x.press("alpha")
	if x.s.Project() != dirs[0] {
		t.Fatalf("in %s", x.s.Project())
	}

	// Something is done in beta that nobody has looked at.
	rev := core.Revision()
	x.news[dirs[1]] = "Finished"
	x.win.Workbenches()[1].Post(func() {})
	x.send(nil)
	if core.Revision() == rev {
		t.Error("nobody drew the ring")
	}
	x.press("Switch project: another one has news")
	if !slices.ContainsFunc(x.s.menu.items, func(it MenuItem) bool {
		return it.Label == "beta" && it.Note == "Finished" && it.Sign == News
	}) {
		t.Errorf("the list has no news: %+v", x.s.menu.items)
	}
	x.key(0, app.KeyEscape, "")

	// beta begins to wait, which counts more: the button says so without
	// being asked.
	rev = core.Revision()
	x.waits[dirs[1]] = "Needs input"
	x.win.Workbenches()[1].Post(func() {})
	x.send(nil)
	if core.Revision() == rev {
		t.Error("nobody drew the dot")
	}
	x.find("Switch project: another one waits for you")
	// The project that shows needs no dot at its own button.
	x.s.OpenProject(dirs[1])
	x.frame()
	x.find("Switch project")
	x.press("Switch project")
	found := false
	for _, it := range x.s.menu.items {
		found = found || it.Label == "beta" && it.Note == "Needs input" && it.Checked
	}
	if !found {
		t.Errorf("the list does not say who waits: %+v", x.s.menu.items)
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

// TestWindowScreens draws the dropdown. WORKBENCH_SHOTS keeps the
// pictures.
func TestWindowScreens(t *testing.T) {
	dirs := folders(t, "firmware", "sensor-board", "website", "old-tests", "sketches", "notes")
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
		px, py := x.find("Switch project: another one waits for you")
		for _, k := range []app.MouseKind{app.MouseDown, app.MouseUp} {
			if err := c.Send([]app.MouseEvent{{Kind: k, Button: 1, X: px, Y: py}}, nil); err != nil {
				t.Fatal(err)
			}
		}
		if x.win.Current().menu == nil {
			t.Error("the dropdown is not open")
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
