//go:build linux || windows

package workbench

import (
	"slices"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/dock"
)

// sheet is a drawing with menus of its own.
type sheet struct {
	drawing
	ran string
}

func (p *sheet) Menus() (string, []Menu) {
	one := func(name string) func() []MenuItem {
		return func() []MenuItem { return []MenuItem{{Label: "Do " + name, Run: func() { p.ran = name }}} }
	}
	return "Page", []Menu{{"Shapes", one("shapes")}, {"Styles", one("styles")}}
}

func (w *window) titles() (list []string) {
	for _, m := range w.s.topMenus() {
		list = append(list, m.Title)
	}
	return list
}

func (p *sheet) Commands() []MenuItem {
	return []MenuItem{{Label: "Count the shapes", Detail: "Shapes", Run: func() { p.ran = "count" }}, {Label: "Not now", Disabled: true, Run: func() {}}}
}

// TestMenuLive: a menu shows what has been read since it opened, unless it is
// closed or another one is open by then.
func TestMenuLive(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	line := "Reading…"
	items := func() []MenuItem { return []MenuItem{{Label: line, Run: func() {}}} }
	again := w.s.OpenMenuLive(600, 300, items)
	w.frame()
	if !w.node("Reading…") {
		t.Fatal("it is not open")
	}
	line = "One"
	if !again() {
		t.Error("it is open, and says that it is not")
	}
	w.frame()
	if !w.node("One") || w.node("Reading…") {
		t.Error("it does not show what was read")
	}
	w.press("One")
	if again() {
		t.Error("it is closed, and says that it is open")
	}
	w.s.OpenMenu(600, 300, []MenuItem{{Label: "Another", Run: func() {}}})
	if again(); w.s.menu.items[0].Label != "Another" {
		t.Error("it takes another menu's place")
	}
}

// TestPaneCommands: the command search has what is in the menus of the tab in front, and
// its other commands.
func TestPaneCommands(t *testing.T) {
	p := &sheet{}
	w := open(t, Options{})
	w.register(Tool{ID: "drawing", Title: "Drawing", New: func(Context) (Pane, error) { return p, nil }})
	find := func(q string) []paletteItem {
		w.s.openPalette()
		w.s.palette.input.Text.Set(q)
		w.s.filterPalette()
		return slices.Clone(w.s.palette.hits)
	}
	if h := find("Do styles"); len(h) != 0 {
		t.Errorf("without the tab: %+v", h)
	}
	w.s.closePalette()
	w.s.Open("drawing")
	w.frame()
	for q, want := range map[string]string{"Do styles": "styles", "Count the": "count"} {
		h := find(q)
		if len(h) != 1 {
			t.Fatalf("%s: %+v", q, h)
		}
		if w.s.pickPalette(0); p.ran != want {
			t.Errorf("%s ran %q", q, p.ran)
		}
	}
	if h := find("Not now"); len(h) != 0 {
		t.Errorf("a disabled one: %+v", h)
	}
}

// TestLend: a tool window that is lent its side leaves it to the one before,
// unless the user has had a say meanwhile.
func TestLend(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	for _, id := range []string{"notices", "layers", "colours"} {
		w.register(Tool{ID: id, Title: id, Slot: dock.Right, New: func(Context) (Pane, error) { return &drawing{}, nil }})
	}
	s := w.s
	for name, x := range map[string]struct {
		before, between func()
		want            string
	}{
		"given back":        {func() { s.Open("notices") }, func() {}, "notices"},
		"nothing was there": {func() { s.hide("chat") }, func() {}, "layers"},
		"lent twice":        {func() { s.Open("notices") }, func() { s.Lend("layers") }, "notices"},
		"asked for":         {func() { s.Open("notices") }, func() { s.Open("layers") }, "layers"},
		"open before":       {func() { s.Open("layers") }, func() {}, "layers"},
		"closed":            {func() { s.Open("notices") }, func() { s.hide("layers") }, ""},
		"another":           {func() { s.Open("notices") }, func() { s.Open("colours") }, "colours"},
		"moved away":        {func() { s.Open("notices") }, func() { s.MovePane("notices", dock.Left); s.Lend("layers") }, "layers"},
		"at another side":   {func() { s.MovePane("notices", dock.Left); s.Open("notices") }, func() {}, "chat"}, // which is there at first
	} {
		s.ResetLayout()
		x.before()
		s.Lend("layers")
		w.frame()
		if !s.Showing("layers") {
			t.Fatalf("%s: it does not show", name)
		}
		x.between()
		s.GiveBack("layers")
		w.frame()
		if got := s.layout.Open[dock.Right]; got != x.want {
			t.Errorf("%s: %q is at the right, not %q", name, got, x.want)
		}
		if !slices.Contains(s.shownNow(), s.Focused()) && s.Focused() != "" {
			t.Errorf("%s: the keyboard is in %q, which does not show", name, s.Focused())
		}
	}
}

// A tab's own menus are in the main menu while it is in front, also when the
// keyboard is in a tool window.
func TestPaneMenus(t *testing.T) {
	p := &sheet{}
	w := open(t, Options{})
	w.register(Tool{ID: "drawing", Title: "Drawing", New: func(Context) (Pane, error) { return p, nil }},
		Tool{ID: "layers", Title: "Layers", Slot: dock.Right, New: func(Context) (Pane, error) { return &drawing{}, nil }})
	plain := []string{"File", "Edit", "Git", "Window", "Help"}
	if got := w.titles(); !slices.Equal(got, plain) {
		t.Fatalf("without the tab: %q", got)
	}
	w.s.Open("drawing")
	w.frame()
	all := []string{"File", "Edit", "Shapes", "Styles", "Git", "Window", "Help"}
	if got := w.titles(); !slices.Equal(got, all) {
		t.Fatalf("with the tab: %q", got)
	}

	// Show leaves the keyboard in the tab, Open takes it away.
	w.s.Show("layers")
	if w.frame(); w.s.Focused() != "drawing" || !w.s.Showing("layers") {
		t.Errorf("after Show the keyboard is in %q", w.s.Focused())
	}
	w.s.Open("layers")
	if got := w.titles(); !slices.Equal(got, all) {
		t.Errorf("with the keyboard in a tool window: %q", got)
	}

	// Two begin with S: the letter goes from one to the other.
	w.altTap()
	for _, at := range []int{2, 3, 2} {
		if w.key('s', 0, ""); w.s.bar.at != at || w.s.menu != nil {
			t.Fatalf("S goes to %d", w.s.bar.at)
		}
	}
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "")
	if p.ran != "shapes" {
		t.Errorf("ran %q", p.ran)
	}

	// In a narrow window they are one menu.
	w.s.w = 480
	if got := w.titles(); !slices.Equal(got, []string{"File", "Edit", "Page", "Git", "Window", "Help"}) {
		t.Errorf("narrow: %q", got)
	}
	if it := w.s.topMenus()[2].Items(); len(it) != 2 || it[1].Label != "Styles" || len(it[1].Items) != 1 {
		t.Errorf("narrow: %+v", it)
	}
}
