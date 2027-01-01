//go:build linux || windows

package workbench

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// overlap reports whether two places have something in common.
func overlap(a, b dock.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// sits fails unless the card is in the window and beside what it points at.
func sits(t *testing.T, s *Workbench, when string) {
	t.Helper()
	x := s.tour
	if x == nil {
		t.Fatalf("%s: there is no tour", when)
	}
	r := x.rect
	if r.X < 0 || r.Y < 0 || r.X+r.W > s.w || r.Y+r.H > s.h {
		t.Errorf("%s: the card at %v is not in a window of %v by %v", when, r, s.w, s.h)
	}
	if drawn := dock.Rect(x.box.Rect()); drawn != r {
		t.Errorf("%s: the card is drawn at %v and meant to be at %v", when, drawn, r)
	}
	if x.placed && overlap(r, x.target) {
		t.Errorf("%s: the card at %v covers %v", when, r, x.target)
	}
}

func named(u *ui.UI, name string) bool {
	var visit func(n *ui.AccessNode) bool
	visit = func(n *ui.AccessNode) bool {
		if n.Name == name {
			return true
		}
		for _, c := range n.Children {
			if visit(c) {
				return true
			}
		}
		return false
	}
	return visit(u.AccessTree())
}

func step(title string, at ...string) TourStep {
	return TourStep{Title: title, Text: "What " + title + " is for.", At: at}
}

func (w *window) settle() {
	for range 3 {
		w.send(nil)
	}
}

func TestTour(t *testing.T) {
	w := open(t, Options{})
	p := &pointed{}
	w.register(Tool{ID: deskID, Title: "Desk", Icon: "info", Open: true, New: func(c Context) (Pane, error) {
		p.demoPane = demoPane{id: c.ID, title: "Desk", s: c.Shell}
		return p, nil
	}})
	w.s.Open(deskID)
	w.frame()
	ran, ready, ends := 0, true, []bool{}
	if err := w.s.AddCommand(Command{ID: "test.do", Title: "Do it...", Run: func() { ran++ }}); err != nil {
		t.Fatal(err)
	}
	tour := Tour{Name: "Tour", Offer: &TourOffer{"Welcome", "Shall we?", "Show me round", "No, thanks"}, Steps: []TourStep{
		step("menu", "menu"), step("files", "pane."+FilesID, "tool."+FilesID),
		{Title: "sometimes", Text: "x", At: []string{"projects"}, Ready: func(*Workbench) bool { return ready }},
		{Title: "do", Words: func(*Workbench) string { return "These are other words." }, At: []string{"settings"}, Do: "test.do", Mark: "New"},
		step("desk", "pane."+deskID, "tab."+deskID),
	}, Ended: func(whole bool) { ends = append(ends, whole) }}

	if !w.s.StartTour(tour) {
		t.Fatal("it does not begin")
	}
	w.settle()
	sits(t, w.s, "the offer")
	w.press("Show me round")
	w.settle()
	at := func(title string) {
		t.Helper()
		w.settle()
		if got, _ := w.s.Touring(); got != title {
			t.Fatalf("it is at %q, not %q", got, title)
		}
		sits(t, w.s, title)
		if !w.s.tour.placed {
			t.Errorf("%s: it points at nothing", title)
		}
	}
	at("menu")
	if w.s.tour.side != 2 || !named(w.u, "Tour, 1 of 5: menu") {
		t.Errorf("the card of the title bar is at side %d", w.s.tour.side)
	}
	// By the keyboard, which the pane does not see.
	w.key(0, app.KeyRight, "")
	at("files")
	w.key(0, app.KeyLeft, "")
	at("menu")
	w.key(0, app.KeyEnter, "")
	w.key(0, app.KeyEnter, "")
	at("sometimes")
	ready = false
	at("do") // it makes no sense any more
	w.key(0, app.KeyLeft, "")
	at("files") // and is passed over
	w.key(0, app.KeyRight, "")
	at("do")
	if !named(w.u, "These are other words.") || !named(w.u, "New") || !named(w.u, "Tour, 3 of 4: do") {
		t.Error("its words, its mark or its number are missing")
	}
	w.press("Do it...")
	w.key(0, app.KeyTab, "")
	w.key(0, app.KeyTab, "")
	w.key(0, app.KeyTab, "") // Next, the command, Skip, Back
	w.key(0, app.KeyEnter, "")
	at("files")
	w.key(0, app.KeyRight, "")
	w.key(0, app.KeyTab, "s")
	w.key(0, app.KeyTab, "s")
	w.key(0, app.KeyTab, "s")
	w.key(0, app.KeyEnter, "")
	at("do")
	if ran != 2 || len(p.keys) != 0 || p.escape != 0 {
		t.Errorf("the command ran %d times, the pane got %v", ran, p.keys)
	}
	w.key(0, app.KeyRight, "")
	at("desk")
	w.key(0, app.KeyRight, "")
	at("desk") // the last one ends with its button
	if !named(w.u, "Done") || named(w.u, "Skip") {
		t.Error("the last card has the wrong buttons")
	}

	// A click on the card stays there; one beside it gives the keyboard away, and
	// Escape is the pane's then.
	p.got, p.clicks = nil, 0
	r := w.s.tour.rect
	w.click(r.X+20, r.Y+8)
	if p.clicks != 0 || len(p.got) != 0 || !w.s.tour.keys {
		t.Errorf("the pane got %d clicks and %v through the card", p.clicks, p.got)
	}
	g := w.s.arr.Groups[0].Rect
	w.click(g.X+20, g.Y+g.H-20)
	w.key(0, app.KeyEscape, "")
	if p.clicks != 1 || p.escape != 1 || w.s.tour == nil {
		t.Errorf("the pane got %d clicks and %d Escapes, the tour goes on: %v", p.clicks, p.escape, w.s.tour != nil)
	}
	w.click(r.X+20, r.Y+8)
	w.key(0, app.KeyEnter, "")
	if w.s.tour != nil || len(ends) != 1 || !ends[0] {
		t.Errorf("after the last card: %v", ends)
	}

	// Escape and Skip end it; a menu above it has the keys.
	w.s.StartTour(tour)
	w.settle()
	w.key(0, app.KeyEscape, "")
	tour.Offer = nil
	w.s.StartTour(tour)
	at("menu")
	w.press("Main menu") // it can be used meanwhile
	w.settle()
	if w.s.bar == nil {
		t.Error("the button that it points at does not work")
	}
	w.key(0, app.KeyEscape, "")
	at("menu")
	w.press("Skip")
	if w.s.tour != nil || len(ends) != 3 || ends[1] || ends[2] {
		t.Errorf("ended early: %v", ends)
	}
	// Typing gives the keyboard back.
	w.s.StartTour(tour)
	w.settle()
	w.key('a', 0, "")
	if w.s.tour == nil || w.s.tour.keys {
		t.Error("the card keeps the keyboard")
	}
	w.s.endTour(false)

	tour.Steps = tour.Steps[2:3]
	if w.s.StartTour(tour) {
		t.Error("a tour with no step that makes sense begins")
	}
}

// TestTourShows: a step shows its tool window, and puts it away again unless the
// user has gone into it.
func TestTourShows(t *testing.T) {
	w := open(t, Options{})
	w.s.hide(FilesID)
	tour := Tour{Name: "Tour", Steps: []TourStep{step("one", "menu"), {Title: "two", Text: "x", At: []string{"pane." + FilesID}, Show: FilesID}, step("three", "menu")}}
	w.s.StartTour(tour)
	w.settle()
	w.key(0, app.KeyRight, "")
	w.settle()
	w.place(FilesID, dock.Left)
	sits(t, w.s, "files")
	w.key(0, app.KeyRight, "")
	w.place(FilesID, "")
	w.s.Open(ProjectsID)
	w.key(0, app.KeyLeft, "")
	w.place(FilesID, dock.Left)
	w.key(0, app.KeyLeft, "")
	w.place(ProjectsID, dock.Left) // whose place it had
	w.key(0, app.KeyRight, "")
	w.settle()
	r := w.s.arr.Panels[0].Rect
	w.click(r.X+r.W/2, r.Y+r.H-10)
	w.press("Next")
	w.place(FilesID, dock.Left)
}

// TestTourChapters: a card says its chapter and how far one is in that, and the rest of
// a chapter can be skipped. What makes no sense now does not count.
func TestTourChapters(t *testing.T) {
	w := open(t, Options{})
	in := func(chapter, title string) TourStep {
		x := step(title, "menu")
		x.Chapter = chapter
		return x
	}
	never := in("None of it", "never")
	never.Ready = func(*Workbench) bool { return false }
	ends := []bool{}
	all := []TourStep{in("The window", "a"), in("The window", "b"), in("The window", "c"), never, in("Files", "d"), in("Files", "e")}
	w.s.StartTour(Tour{Name: "Tour", Steps: all, Ended: func(whole bool) { ends = append(ends, whole) }})
	at := func(name string) {
		t.Helper()
		w.settle()
		sits(t, w.s, name)
		if !named(w.u, name) {
			title, _ := w.s.Touring()
			t.Fatalf("there is no card %q, but %q", name, title)
		}
	}
	at("Tour, The window, chapter 1 of 2, 1 of 3: a")
	w.key(0, app.KeyRight, "")
	at("Tour, The window, chapter 1 of 2, 2 of 3: b")
	w.press("Skip chapter")
	at("Tour, Files, chapter 2 of 2, 1 of 2: d")
	if named(w.u, "Skip chapter") || named(w.u, "Leave") || !named(w.u, "Skip") {
		t.Error("the last chapter has the wrong buttons")
	}
	w.key(0, app.KeyLeft, "")
	at("Tour, The window, chapter 1 of 2, 3 of 3: c")
	w.press("Leave")
	w.s.StartTour(Tour{Name: "Tour", Steps: all[4:], Ended: func(whole bool) { ends = append(ends, whole) }})
	at("Tour, Files, 1 of 2: d") // one by itself
	w.key(0, app.KeyEnter, "")
	w.key(0, app.KeyEnter, "")
	if w.s.tour != nil || len(ends) != 2 || ends[0] || !ends[1] {
		t.Errorf("it ended with %v", ends)
	}
}

// TestTourTab: a step brings a tab to the front, and the one before comes back, unless
// the user has begun to use it.
func TestTourTab(t *testing.T) {
	w := open(t, Options{})
	addDemo(t, w.s, Tool{ID: "page", Title: "Page"})
	addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas"})
	w.s.Open("page")
	w.s.Open(canvasID)
	w.frame()
	front := func(when, want string) {
		t.Helper()
		w.settle()
		if got := w.s.layout.Current().Active; got != want || w.s.Focused() != want {
			t.Errorf("%s: %q is in front and %q has the keyboard", when, got, w.s.Focused())
		}
	}
	show := func(title string) TourStep {
		x := step(title, "foot.page", "tab.page")
		x.Show = "page"
		return x
	}
	w.s.StartTour(Tour{Name: "Tour", Steps: []TourStep{step("one", "menu"), show("two"), show("three"), step("four", "menu")}})
	front("before", canvasID)
	w.key(0, app.KeyRight, "")
	front("shown", "page")
	w.key(0, app.KeyRight, "")
	front("shown again", "page")
	w.key(0, app.KeyRight, "")
	front("after", canvasID)
	w.key(0, app.KeyLeft, "")
	front("back", "page")
	g := w.s.arr.Groups[0].Rect
	w.click(g.X+20, g.Y+headerH+20)
	w.press("Next")
	front("used", "page")
}

// TestCommandItems: a command can open a menu of its own in the main menu.
func TestCommandItems(t *testing.T) {
	w := open(t, Options{Menu: []string{"test.more"}})
	ran := ""
	if err := w.s.AddCommand(Command{ID: "test.more", Title: "More", Run: func() { ran = "all" }, Items: func() []MenuItem {
		return []MenuItem{{Label: "One of them", Run: func() { ran = "one" }}}
	}}); err != nil {
		t.Fatal(err)
	}
	it := w.s.commandItem("test.more")
	if len(it.Items) != 1 {
		t.Fatalf("it has %d entries", len(it.Items))
	}
	it.Items[0].Run()
	if ran != "one" {
		t.Errorf("it ran %q", ran)
	}
	if w.s.RunCommand("test.more"); ran != "all" {
		t.Errorf("the command itself ran %q", ran)
	}
}

// TestSpot: what a pane draws is a place while it is drawn, several of one name
// together, and what the program works out is for the time without them.
// TestTourButtons: a card's picture of buttons is no more than that: a click on it does
// nothing, and a screen reader has one name for it. It has room in the smallest window.
func TestTourButtons(t *testing.T) {
	w := open(t, Options{})
	pale := func(l []Look) []Look { l[0].Pale = true; return l }
	x := step("The list", "menu")
	x.Picture = func(s *Workbench) *ui.DivEl {
		return s.ButtonPicture("The buttons above it", append(pale(s.Faces(FilesButtons...)), Look{El: s.BranchLook("dimmer")})...)
	}
	none := step("Nothing to show", "menu")
	none.Picture = func(*Workbench) *ui.DivEl { return nil }
	w.s.StartTour(Tour{Name: "Tour", Steps: []TourStep{x, none}})
	w.settle()
	sits(t, w.s, "with a picture")
	var n *ui.AccessNode
	var find func(*ui.AccessNode)
	find = func(x *ui.AccessNode) {
		if x.Name == "The buttons above it" {
			n = x
		}
		for _, c := range x.Children {
			find(c)
		}
	}
	find(w.u.AccessTree())
	if n == nil || n.Role != ui.RoleImage || len(n.Children) != 0 || n.Focusable || n.Bounds.H < 40 {
		t.Fatalf("the picture is %+v", n)
	}
	high := w.s.tour.rect.H
	w.press("The buttons above it")
	if title, _ := w.s.Touring(); title != "The list" {
		t.Errorf("a click on it leads to %q", title)
	}
	w.s.tourNext()
	w.settle()
	if h := w.s.tour.rect.H; h > high-40 {
		t.Errorf("without a picture the card is %v high, with one %v", h, high)
	}
}

func TestSpot(t *testing.T) {
	w := open(t, Options{})
	a, b := ui.Div().Size(30, 10), ui.Div().Size(20, 10)
	shown := true
	w.register(Tool{ID: deskID, Title: "Desk", Open: true, New: func(c Context) (Pane, error) {
		return &spotted{demoPane{id: c.ID, title: "Desk", s: c.Shell}, func() ui.Element {
			if !shown {
				return ui.Div()
			}
			return ui.Div().Row().Gap(5).Children(c.Shell.Spot("keys", a), c.Shell.Spot("keys", b))
		}}, nil
	}})
	w.s.Open(deskID)
	w.settle()
	if r, ok := w.s.Place("keys"); !ok || r.W != 55 || r.H != 10 || !w.s.HasPlace("keys") {
		t.Errorf("both are at %v, %v", r, ok)
	}
	w.s.SetPlace("keys", func() (dock.Rect, bool) { return dock.Rect{W: 1, H: 1}, true })
	if r, _ := w.s.Place("keys"); r.W != 55 {
		t.Errorf("drawn they are at %v", r)
	}
	shown = false
	w.s.Redraw()
	w.settle()
	if r, _ := w.s.Place("keys"); r.W != 1 {
		t.Errorf("not drawn they are at %v", r)
	}
}

type spotted struct {
	demoPane
	view func() ui.Element
}

func (p *spotted) View() ui.Element { return p.view() }

// TestTourFollows: the card goes along with what it points at, and to another project.
func TestTourFollows(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	ended := 0
	x.s.StartTour(Tour{Name: "Tour", Steps: []TourStep{step("canvas", "tab."+canvasID), step("menu", "menu")}, Ended: func(bool) { ended++ }})
	x.settle()
	sits(t, x.s, "alpha")
	was := x.s.tour.rect
	x.s.layout.HideTools()
	x.s.layoutChanged()
	x.settle()
	sits(t, x.s, "without tool windows")
	if x.s.tour.rect == was {
		t.Error("the card stays where it was")
	}
	x.s.OpenProject(dirs[1])
	x.settle()
	if x.s.Project() != dirs[1] || x.s.tour == nil || !x.s.tour.placed || ended != 0 {
		t.Fatal("it does not go along to another project")
	}
	sits(t, x.s, "beta")
	x.win.CloseProject(dirs[0])
	x.settle()
	sits(t, x.s, "alpha closed")
	x.key(0, app.KeyEscape, "")
	if x.s.tour != nil || ended != 1 {
		t.Error("Escape does not end it there")
	}
}

// TestTourPlaces: wherever a step points, in any size of window, the card covers
// nothing of it.
func TestTourPlaces(t *testing.T) {
	w := open(t, Options{})
	addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas", Icon: "image"})
	w.s.Open(canvasID)
	for _, size := range [][2]float32{{1437, 851}, {2560, 1400}, {960, 540}, {640, 360}, {480, 320}} {
		w.s.w, w.s.h = size[0], size[1]
		w.frame()
		for _, name := range []string{"menu", "projects", "search", "settings", "tools", "tool." + FilesID, "tool." + ProblemsID, "tool." + chatID, "tab." + canvasID,
			"pane." + FilesID, "pane." + canvasID, "pane." + chatID,
			"rail.left", "rail.right", "status", "buttons." + canvasID, "head." + canvasID, "foot." + canvasID} {
			if !w.s.HasPlace(name) {
				t.Errorf("there is no place %q", name)
			}
			kind, id, _ := strings.Cut(name, ".")
			at := []string{name}
			if kind == "pane" {
				at = append(at, "tool."+id, "tab."+id)
			}
			if !w.s.StartTour(Tour{Name: "Tour", Steps: []TourStep{{Title: name, Text: strings.Repeat("Some words on it. ", 11), At: at, Do: "palette"}}}) {
				t.Fatal("no tour")
			}
			w.settle()
			when := name + fmt.Sprintf(" in %vx%v", size[0], size[1])
			sits(t, w.s, when)
			if !w.s.tour.placed {
				t.Errorf("%s: it points at nothing", when)
			}
			w.s.endTour(false)
		}
	}
	for _, name := range []string{"", "tool.none", "pane.none", "elsewhere"} {
		if w.s.HasPlace(name) {
			t.Errorf("there is a place %q", name)
		}
		if _, ok := w.s.Place(name); ok {
			t.Errorf("%q is in sight", name)
		}
	}
	w.s.SetPlace("elsewhere", func() (dock.Rect, bool) { return dock.Rect{X: 100, Y: 100, W: 50, H: 20}, true })
	if r, ok := w.s.Place("elsewhere"); !ok || r.X != 100 || !w.s.HasPlace("elsewhere") {
		t.Errorf("the program's own place is at %v", r)
	}
}

func TestTitleNote(t *testing.T) {
	dirs := folders(t, "alpha", "beta")
	x := newSite(t, dirs[0])
	ran, closed := 0, 0
	x.win.SetTitleNote(&TitleNote{Label: "What's new", Run: func() { ran++ }, Close: func() { closed++; x.win.SetTitleNote(nil) }})
	x.frame()
	x.press("What's new")
	x.s.OpenProject(dirs[1])
	x.frame()
	x.press("What's new")
	x.press("Close What's new")
	if ran != 2 || closed != 1 {
		t.Errorf("pressed %d times, closed %d times", ran, closed)
	}
	x.frame()
	if x.named("What's new") {
		t.Error("it is still there")
	}
}

// TestTourPictures draws cards; with WORKBENCH_SHOTS set to a folder it writes the
// pictures there.
func TestTourPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	for _, theme := range []string{"dark", "light"} {
		for _, z := range []struct {
			name  string
			w, h  int
			scale float32
		}{{"wide", 1437, 851, 1}, {"large", 1920, 1080, 2}, {"middle", 1200, 800, 1.5}, {"tiny", 480, 320, 1}} {
			s := New(withTools(Options{Project: t.TempDir(), Theme: theme, Sync: true}))
			c, err := NewCapture(s, z.w, z.h, z.scale)
			if err != nil {
				t.Skip("no GPU to draw with: ", err)
			}
			s.StartTour(Tour{Name: "Tour", Steps: []TourStep{
				step("The main menu", "menu"),
				{Title: "Files and search", Mark: "New", Text: "Files has what is in the project. Another sentence says how to find something in it, with the keys for that.", At: []string{"pane." + FilesID, "tool." + FilesID}, Show: FilesID, Do: "palette"},
				step("The chat", "pane."+chatID, "tool."+chatID)}})
			for i := range 3 {
				if err := c.Frame(); err != nil {
					t.Fatal(err)
				}
				sits(t, s, theme+" "+z.name)
				if !s.tour.placed {
					t.Errorf("%s %s: step %d points at nothing", theme, z.name, i)
				}
				if out != "" {
					if err := c.Save(filepath.Join(out, "tour-"+theme+"-"+z.name+"-"+string(rune('1'+i))+".png")); err != nil {
						t.Fatal(err)
					}
				}
				if i < 2 {
					s.tourNext()
				}
			}
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		}
	}
}
