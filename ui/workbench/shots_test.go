//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// demoPane stands in for a provider's pane in tests.
type demoPane struct {
	id, title string
	s         *Workbench
	keys      []app.KeyEvent
	focused   bool
	closed    int
	busy      string
	pass      func(app.KeyEvent) bool // keys it leaves
}

func (p *demoPane) ID() string        { return p.id }
func (p *demoPane) Title() string     { return p.title }
func (p *demoPane) SetFocused(f bool) { p.focused = f }
func (p *demoPane) Close() error      { p.closed++; return nil }
func (p *demoPane) Busy() string      { return p.busy }
func (p *demoPane) HandleKey(ev app.KeyEvent) bool {
	if p.pass != nil && p.pass(ev) {
		return false
	}
	p.keys = append(p.keys, ev)
	return true
}

func (p *demoPane) View() ui.Element {
	c := p.s.Colors()
	return ui.Div().Col().Grow().P(14).Gap(4).Children(
		ui.Text("test pane "+p.id, c.Text).SizePx(13).FontFamily(FamilyCode),
		ui.Text("provided by shots_test.go", c.Faint).SizePx(13).FontFamily(FamilyCode))
}

// addDemo registers a tool backed by demoPanes and returns those it made.
func addDemo(t *testing.T, s *Workbench, tool Tool) map[string]*demoPane {
	t.Helper()
	made := map[string]*demoPane{}
	tool.New = func(c Context) (Pane, error) {
		p := &demoPane{id: c.ID, title: tool.Title, s: c.Shell}
		if c.Arg != "" {
			p.title = filepath.Base(c.Arg)
		}
		made[c.ID] = p
		return p, nil
	}
	if err := s.Register(tool); err != nil {
		t.Fatal(err)
	}
	return made
}

// TestScreens draws the window in several layouts, sizes and both themes.
// It always checks that each one draws; with WORKBENCH_SHOTS set to a folder
// it writes the pictures there, to be looked at.
func TestScreens(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	repo, err := filepath.Abs("../dock") // a small folder
	if err != nil {
		t.Fatal(err)
	}
	type size struct {
		name  string
		w, h  int
		scale float32
	}
	std, big := size{"1437x851", 1437, 851, 1}, size{"2486x1484", 2486, 1484, 1.73}
	narrow, tiny := size{"620x700", 620, 700, 1}, size{"480x320", 480, 320, 1}
	tabs := func(s *Workbench) {
		addDemo(t, s, Tool{ID: canvasID, Title: "Canvas", Icon: "image"})
		addDemo(t, s, Tool{ID: boardID, Title: "Board", Icon: "projects"})
		addDemo(t, s, Tool{ID: "text", Title: "Text", Icon: "code", Hidden: true})
		s.Open("text:main.go")
		s.Open(boardID)
		s.Open(canvasID)
	}
	for _, sc := range []struct {
		name  string
		sizes []size
		setup func(s *Workbench)
	}{
		{"first", []size{std, big, narrow}, func(s *Workbench) {}},
		// A list at the left and one tab.
		{"onetab", []size{std, big}, func(s *Workbench) {
			s.layout.Hide(chatID)
			s.Open(ProjectsID)
			addDemo(t, s, Tool{ID: canvasID, Title: "Canvas", Icon: "image"})
			s.Open(canvasID)
		}},
		{"full", []size{std, big, narrow, tiny}, func(s *Workbench) {
			tabs(s)
			s.layout.Split(boardID, 1, dock.EdgeRight)
			s.Problems().Set("Test source", []Problem{{Error, "An error made by the test", "somewhere", nil}, {Warning, "A warning made by the test", "", nil}})
			s.Open(outlineID)
			s.Open(GitID)
			s.layout.MoveTool(ProblemsID, dock.BottomRight, -1)
			s.Open(canvasID)
		}},
		{"stacked", []size{std}, func(s *Workbench) {
			tabs(s)
			s.layout.Split(boardID, 1, dock.EdgeBottom)
			s.MovePane(chatID, dock.Bottom)
			s.Open(ProjectsID)
		}},
		{"palette", []size{std, narrow}, func(s *Workbench) { s.openPalette() }},
		{"menu", []size{std}, func(s *Workbench) { s.OpenMenuRight(1390, 90, s.paneMenu(chatID)) }},
		{"mainmenu", []size{std}, func(s *Workbench) { s.OpenMenu(40, 40, s.mainMenu()) }},
		{"folder", []size{std}, func(s *Workbench) { s.pickFolder() }},
		{"ask", []size{std}, func(s *Workbench) { s.Ask("Close Canvas?", "Work in it is not saved.", "Close", func() {}) }},
		{"drag", []size{std}, func(s *Workbench) {
			tabs(s)
			s.w, s.h = 1437, 851
			s.arr = s.arrange()
			s.drag = paneDrag{id: chatID, x0: 1, y0: 1}
			s.dragTo(860, 500)
		}},
		{"noproject", []size{std}, func(s *Workbench) { s.openProject("") }},
	} {
		for _, theme := range []string{"dark", "light"} {
			if theme == "light" && sc.name != "first" && sc.name != "full" {
				continue // the same shapes in the same colours as those
			}
			for _, z := range sc.sizes {
				name := sc.name + "-" + theme + "-" + z.name
				t.Run(name, func(t *testing.T) {
					s := New(withTools(Options{Project: repo, Theme: theme, Sync: true}))
					sc.setup(s)
					c, err := NewCapture(s, z.w, z.h, z.scale)
					if err != nil {
						t.Skip("no GPU to draw with: ", err)
					}
					defer c.Close()
					img, err := c.Image()
					if err != nil {
						t.Fatal(err)
					}
					// The corner of the window is the frame's own colour, and
					// something is drawn on it.
					colors := map[uint32]bool{}
					for i := 0; i+3 < len(img.Pix); i += 4 * 7 {
						colors[uint32(img.Pix[i])<<16|uint32(img.Pix[i+1])<<8|uint32(img.Pix[i+2])] = true
					}
					if len(colors) < 40 {
						t.Errorf("only %d colours: nothing drawn", len(colors))
					}
					if out != "" {
						if err := c.Save(filepath.Join(out, name+".png")); err != nil {
							t.Fatal(err)
						}
					}
				})
			}
		}
	}
}
