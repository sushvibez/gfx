//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// runScene opens a project with something to run, of which one runs.
func runScene(t *testing.T, s *Workbench) {
	dir := t.TempDir()
	for name, text := range runTexts {
		write(t, dir, map[string]string{name: text})
	}
	s.openProject(dir)
	if err := s.SetRuns(Runs{File: runFile, Start: func(Run) {}, Stop: func(string) {}, Running: func(id string) bool { return id == "=Server" }, Latest: func() string { return "=Server" }}); err != nil {
		t.Fatal(err)
	}
	s.chooseRun("=Server")
	s.lookForRuns()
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
		{"notes", []size{std, narrow}, func(s *Workbench) {
			if err := s.Register(NotesTool(NotesOptions{Send: "Send to the chat", Hint: "Write here"})); err != nil {
				t.Fatal(err)
			}
			s.Open(ToolNotes)
			n := s.pad()
			n.state.AppendText("The list should keep its place when it is refreshed.\n\n" + strings.Repeat("A longer remark that has to go over several lines in a narrow window. ", 5) + "\n\nlayout.go:12-14\n> func (l *Layout) Show(id string) {\n")
			n.notice, n.refused, n.sentOpen = "Not sent. The program there would take several lines one by one.", "x", true
			n.keep(sentNote{Time: time.Date(2026, 1, 2, 15, 4, 0, 0, time.Local), To: "Rounded corners", Text: "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight"})
			n.keep(sentNote{Time: time.Date(2026, 1, 3, 9, 30, 0, 0, time.Local), To: "Rounded corners", Text: "The corners are too round."})
		}},
		{"tabs", []size{std, big, narrow}, func(s *Workbench) {
			if err := s.Register(FileTool()); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			ids := manyTabs(t, s, dir, 14)
			write(t, dir, map[string]string{"film.mp4": "\x00\x00"})
			s.OpenFile(filepath.Join(dir, "film.mp4"))
			s.w, s.h = 1437, 851
			s.View()
			g := s.arrange().Groups[0]
			s.strip(g.Node.ID).hover.Set(true)
			s.tabsMenu(g.Node.ID, 1040, 84)
			s.menu.hl = slices.Index(ids, ids[2])
		}},
		{"tabsbar", []size{std}, func(s *Workbench) {
			if err := s.Register(FileTool()); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			manyTabs(t, s, dir, 14)
			write(t, dir, map[string]string{"film.mp4": "\x00\x00"})
			s.OpenFile(filepath.Join(dir, "film.mp4"))
			s.w, s.h = 1437, 851
			s.View()
			s.strips[s.arr.Groups[0].Node.ID].drag = true
			s.strips[s.arr.Groups[0].Node.ID].scroll.X -= 90
		}},
		{"palette", []size{std, narrow}, func(s *Workbench) { s.openPalette() }},
		{"menu", []size{std}, func(s *Workbench) { s.OpenMenuRight(1390, 90, s.paneMenu(chatID)) }},
		{"menubar", []size{std}, func(s *Workbench) { s.openBar(false) }},
		{"filemenu", []size{std, narrow}, func(s *Workbench) {
			s.recent = []string{filepath.Join(repo, "one"), filepath.Join(repo, "two")}
			s.openBar(true)
			s.menu.open(2)
		}},
		{"windowmenu", []size{std}, func(s *Workbench) { s.openBar(true); s.barTo(2, true) }},
		{"helpmenu", []size{std}, func(s *Workbench) { s.openBar(true); s.barTo(3, true) }},
		{"editmenu", []size{std, tiny}, func(s *Workbench) {
			for _, x := range []Tool{SearchTool(), FileTool()} {
				if err := s.Register(x); err != nil {
					t.Fatal(err)
				}
			}
			s.OpenFile(filepath.Join(repo, "layout.go"))
			s.openBar(true)
			s.barTo(1, true)
		}},
		{"settings", []size{std, tiny}, func(s *Workbench) {
			on := true
			s.AddSettings(SettingsPage{"Notices", []Setting{
				{Title: "Show notices", Why: "One when something waits, while the window is behind another.", On: func() bool { return on }, Set: func(v bool) { on = v }},
				{Title: "The folder to look in", Why: "New versions are looked for there.", Folder: func() string { return filepath.Join(repo, "new") }, SetFolder: func(string) {}},
				{Title: "Whether they show", Why: "The system can keep them back.", Text: func() string { return "website: its own\nfirmware: nothing yet" }, Button: "Send a test notice", Run: func() {}}}})
			s.OpenSettings("Notices")
		}},
		{"newfile", []size{std}, func(s *Workbench) {
			s.newFile()
			s.dialog.line.SetText("a/b")
			s.acceptDialog()
		}},
		{"properties", []size{std, tiny}, func(s *Workbench) { s.projectProperties() }},
		{"export", []size{std}, func(s *Workbench) {
			if err := s.Register(Tool{ID: "drawing", Title: "Drawing", New: func(Context) (Pane, error) { return &drawing{}, nil }}); err != nil {
				t.Fatal(err)
			}
			s.Open("drawing")
			s.w, s.h = 1437, 851
			s.View()
			s.export()
		}},
		{"runedit", []size{std, narrow, tiny}, func(s *Workbench) {
			runScene(t, s)
			s.editRuns("Server", "KEY has no value on this PC.")
		}},
		{"runask", []size{std, tiny}, func(s *Workbench) {
			runScene(t, s)
			s.StartRun("=Web")
		}},
		{"runasklong", []size{std, narrow, tiny}, func(s *Workbench) {
			runScene(t, s)
			write(t, s.Project(), map[string]string{"package.json": `{"scripts": {"dev": "` +
				strings.Repeat("vite build --mode production --outDir dist && ", 12) + strings.Repeat("x", 300) + `"}}`})
			s.StartRun("=Web")
		}},
		{"runmenu", []size{std}, func(s *Workbench) {
			runScene(t, s)
			s.openBar(true)
			s.barTo(2, true)
			s.menu.open(4)
		}},
		{"keys", []size{std}, func(s *Workbench) { s.showKeys() }},
		{"about", []size{std}, func(s *Workbench) { s.showAbout() }},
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
		{"paste", []size{std}, func(s *Workbench) {
			dir, from := t.TempDir(), t.TempDir()
			write(t, dir, map[string]string{"a.txt": "old", "b.txt": "old"})
			write(t, from, map[string]string{"a.txt": "new", "b.txt": "new"})
			bin(t)
			s.openProject(dir)
			s.copyInto(dir, []string{filepath.Join(from, "a.txt"), filepath.Join(from, "b.txt")}, false)
		}},
		{"pasting", []size{std}, func(s *Workbench) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"parts/one.txt": "1", "parts/two.txt": "2", "other/x.txt": "x", "z.txt": "z"})
			s.openProject(dir)
			s.w, s.h = 1437, 851
			s.View() // makes the pane
			f := s.panes[FilesID].pane.(*files)
			f.expand(f.node(filepath.Join(dir, "parts")))
			f.over = filepath.Join(dir, "parts")
			name := "gearbox/housing with a long name.step"
			s.copying = &copying{s: s, total: 100}
			s.copying.name.Store(&name)
			s.copying.done.Store(60)
		}},
	} {
		for _, theme := range []string{"dark", "light"} {
			if theme == "light" && sc.name != "paste" && sc.name != "pasting" && sc.name != "first" && sc.name != "full" && sc.name != "notes" && sc.name != "tabs" && sc.name != "tabsbar" && sc.name != "filemenu" && sc.name != "export" && sc.name != "newfile" && sc.name != "settings" && sc.name != "editmenu" && sc.name != "runedit" {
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
					if d := s.dialog; d != nil && d.ask != nil {
						if z == std && d.scroll.MaxY() > 0 {
							t.Errorf("the question is cut by %v", d.scroll.MaxY())
						}
						if high := d.scroll.ViewH(); high < 100 || high+112 > float32(z.h) {
							t.Errorf("%v of the question leave no room for the buttons", high)
						}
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
