//go:build linux || windows

package workbench

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"

	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/git"
)

// window drives a shell through the toolkit with no renderer.
type window struct {
	t *testing.T
	s *Workbench
	u *ui.UI
	// win, when there is one, is driven, and s is the workbench it shows.
	win *Window
}

// Tools the tests add to the ready-made ones. The first two are placeholders
// until a test registers something over them.
const (
	outlineID = "outline"
	chatID    = "chat"
	canvasID  = "canvas"
	boardID   = "board"
)

// withTools adds the tools of a full program to the options.
func withTools(o Options) Options {
	at := func(t Tool, keys string) Tool { t.Keys = keys; return t }
	o.Name = "tests"
	o.Tools = []Tool{at(FilesTool(), "Alt+1"), at(ProjectsTool(), "Alt+2"),
		{ID: outlineID, Title: "Outline", Icon: "text", Slot: dock.Left, Keys: "Alt+3", Notice: "Nothing to outline."},
		at(ProblemsTool(), "Alt+4"), at(GitTool(), "Alt+5"),
		{ID: chatID, Title: "Chat", Icon: "info", Slot: dock.Right, Open: true, Keys: "Alt+F12", Reserved: true, Notice: "The chat is not connected."}}
	o.Commands = []Command{{ID: "chat.open", Title: "Open chat", Icon: "info", Runner: true, Run: func() {}}}
	o.Welcome = []string{"tool." + chatID}
	return o
}

func open(t *testing.T, o Options) *window {
	t.Helper()
	o.Sync = true
	if o.Project == "" {
		o.Project = t.TempDir()
	}
	s := New(withTools(o))
	t.Cleanup(func() { s.Close() })
	s.w, s.h = 1437, 851
	w := &window{t: t, s: s, u: ui.New(nil, nil, s.View)}
	s.app = &uishell.App{UI: w.u}
	w.frame()
	return w
}

func (w *window) frame() {
	if w.win != nil {
		w.s = w.win.Current()
		w.s.w, w.s.h = 1437, 851
	}
	w.u.Layout(w.s.w, w.s.h)
}

func (w *window) send(mouse []app.MouseEvent, ks ...app.KeyEvent) {
	if w.win != nil {
		w.win.frame(1.0/60, mouse, ks)
	} else {
		w.s.frame(1.0/60, mouse, ks)
	}
	w.u.Mouse(mouse)
	for _, k := range ks {
		w.u.Key(k)
	}
	w.frame()
}

func (w *window) click(x, y float32) {
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, Button: 1, X: x, Y: y}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x, Y: y}})
}

func (w *window) drag(x0, y0, x1, y1 float32, release bool) {
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x0, Y: y0}})
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: (x0 + x1) / 2, Y: (y0 + y1) / 2}})
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x1, Y: y1}})
	if release {
		w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x1, Y: y1}})
	}
}

func (w *window) key(r rune, k app.Key, mods string) {
	ev := app.KeyEvent{Down: true, Rune: r, Key: k, Ctrl: strings.Contains(mods, "c"), Shift: strings.Contains(mods, "s"), Alt: strings.Contains(mods, "a")}
	w.send(nil, ev)
	ev.Down = false
	w.send(nil, ev)
}

func (w *window) typed(text string) {
	for _, r := range text {
		w.key(r, 0, "")
	}
}

// find is the centre of the element with an accessible name.
func (w *window) find(name string) (x, y float32) {
	w.t.Helper()
	var hit *ui.AccessNode
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n == nil {
			return
		}
		if n.Name == name {
			hit = n
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(w.u.AccessTree())
	if hit == nil {
		w.t.Fatalf("nothing on screen is called %q", name)
	}
	r := hit.Bounds
	return r.X + r.W/2, r.Y + r.H/2
}

func (w *window) press(name string) { w.t.Helper(); w.click(w.find(name)) }

func (w *window) place(id string, want dock.Slot) {
	w.t.Helper()
	if got := w.s.layout.PlaceOf(id); got != want {
		w.t.Fatalf("%s is at %q, want %q", id, got, want)
	}
}

func TestRailClicks(t *testing.T) {
	w := open(t, Options{})
	w.place(FilesID, dock.Left)
	w.place(chatID, dock.Right) // the chat starts at the right
	w.press("Outline")
	w.place(outlineID, dock.Left)
	w.place(FilesID, "")
	if w.s.Focused() != outlineID {
		t.Fatalf("focus is on %q", w.s.Focused())
	}
	w.press("Problems")
	w.place(ProblemsID, dock.Bottom)
	x, y := w.s.rails[0].Icons[2].X+10, w.s.rails[0].Icons[2].Y+10
	w.click(x, y) // in sight: hides, though the keyboard is elsewhere, and leaves that there
	w.place(outlineID, "")
	if w.s.Focused() != ProblemsID {
		t.Errorf("focus is on %q", w.s.Focused())
	}
	w.click(x, y)
	w.place(outlineID, dock.Left)
	if w.s.Focused() != outlineID {
		t.Errorf("focus is on %q", w.s.Focused())
	}
	w.click(x, y) // and gives the keyboard back
	w.place(outlineID, "")
	if w.s.Focused() != ProblemsID {
		t.Errorf("after hiding focus is on %q", w.s.Focused())
	}

	// The key goes there first and hides then.
	w.click(x, y)
	w.s.setFocus(ProblemsID)
	w.frame()
	w.key('3', 0, "a")
	if w.place(outlineID, dock.Left); w.s.Focused() != outlineID {
		t.Errorf("focus is on %q", w.s.Focused())
	}
	w.key('3', 0, "a")
	w.place(outlineID, "")

	// Behind another at its side it comes to the front.
	w.click(x, y)
	fx, fy := w.s.rails[0].Icons[0].X+10, w.s.rails[0].Icons[0].Y+10
	w.click(fx, fy)
	w.place(FilesID, dock.Left)
	w.click(x, y)
	w.place(outlineID, dock.Left)
	w.place(FilesID, "")
}

func TestOnlyRegisteredTabs(t *testing.T) {
	w := open(t, Options{})
	for _, id := range []string{canvasID, boardID} {
		if w.s.known(id) {
			t.Errorf("%s is offered with no provider", id)
		}
		w.s.Open(id)
		w.place(id, "")
	}
	made := addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas", Icon: "image"})
	w.s.Open(canvasID)
	w.frame()
	w.place(canvasID, dock.Main)
	if p := made[canvasID]; p == nil || !p.focused {
		t.Fatal("the canvas was not made and focused")
	}
}

func TestPlaceholderIsReplaced(t *testing.T) {
	w := open(t, Options{})
	made := addDemo(t, w.s, Tool{ID: chatID, Title: "Chat", Icon: "text", Slot: dock.Right, Open: true, Keys: "Alt+F12", Reserved: true})
	w.frame()
	w.place(chatID, dock.Right)
	if made[chatID] == nil {
		t.Fatal("the real chat did not take the placeholder's place")
	}
	if got := w.s.keymap.Text("tool.chat"); got != "Alt+F12" {
		t.Fatalf("its shortcut is %q", got)
	}
}

func TestDragging(t *testing.T) {
	w := open(t, Options{})
	made := addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas"})
	addDemo(t, w.s, Tool{ID: boardID, Title: "Board"})
	w.s.Open(canvasID)
	w.s.Open(boardID)
	w.frame()

	// A tab to the other side of its neighbour.
	tabs := w.s.tabRects[1]
	w.drag(tabs[1].X+20, tabs[1].Y+10, tabs[0].X+3, tabs[0].Y+12, true)
	if g := w.s.layout.GroupOf(boardID); !slices.Equal(g.Tabs, []string{boardID, canvasID}) {
		t.Fatalf("tabs after the drag: %v", g.Tabs)
	}
	// A tab to the right part of the group: a split.
	g := w.s.arr.Groups[0].Rect
	tabs = w.s.tabRects[1]
	w.drag(tabs[1].X+20, tabs[1].Y+10, g.X+g.W-40, g.Y+300, true)
	if len(w.s.layout.Groups()) != 2 || !w.s.layout.Main.Row {
		t.Fatal("no split")
	}
	// The chat by its rail icon into the tabs, and Files by its header to
	// the right.
	r := w.s.rails[2].Icons[0]
	g = w.s.arr.Groups[0].Rect
	w.drag(r.X+10, r.Y+10, g.X+g.W/2, g.Y+g.H/2, true)
	w.place(chatID, dock.Main)
	p := w.s.arr.Panels[0].Rect
	w.drag(p.X+100, p.Y+20, 1437-20, 200, true)
	w.place(FilesID, dock.Right)
	// Escape calls a drag off, and its release drops nothing.
	r = w.s.rails[2].Icons[0]
	w.drag(r.X+10, r.Y+10, 60, 400, false)
	if !w.s.drag.on {
		t.Fatal("no drag")
	}
	w.key(0, app.KeyEscape, "")
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: 60, Y: 400}})
	w.place(FilesID, dock.Right)
	if n := made[canvasID].closed; n != 0 {
		t.Fatalf("moving panes closed the canvas %d times", n)
	}
}

func TestSplitterDrag(t *testing.T) {
	dir := t.TempDir()
	o := Options{ConfigDir: dir, Project: t.TempDir()}
	w := open(t, o)
	b := w.s.arr.Splitters[0].Rect
	w.drag(b.X+2, 400, b.X+62, 400, true)
	if got := w.s.layout.LeftW; got != 380 {
		t.Fatalf("width %v, want 380", got)
	}
	if again := open(t, o); again.s.layout.LeftW != 380 {
		t.Fatalf("not saved: %v", again.s.layout.LeftW)
	}
}

func TestMenuMovesPane(t *testing.T) {
	w := open(t, Options{})
	made := addDemo(t, w.s, Tool{ID: chatID, Title: "Chat", Slot: dock.Right})
	w.s.Open(chatID)
	w.s.OpenMenu(600, 300, w.s.paneMenu(chatID))
	w.frame()
	w.press("Bottom right")
	w.place(chatID, dock.BottomRight)
	w.s.OpenMenu(600, 300, w.s.paneMenu(chatID))
	w.key(0, app.KeyUp, "")
	w.key(0, app.KeyEnter, "") // the last line: Hide
	w.place(chatID, "")
	if n := made[chatID].closed; n != 0 {
		t.Fatal("hiding a tool window must not close it")
	}
	if len(made[chatID].keys) != 0 {
		t.Fatalf("the menu's keys reached the pane: %v", made[chatID].keys)
	}
}

func TestLayoutIsPerProject(t *testing.T) {
	cfg, one, two := t.TempDir(), t.TempDir(), t.TempDir()
	reg := func(w *window) map[string]*demoPane {
		return addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas"})
	}
	w := open(t, Options{ConfigDir: cfg, Project: one})
	made := reg(w)
	w.s.Open(canvasID)
	w.s.MovePane(chatID, dock.Bottom)
	w.frame()
	first := made[canvasID]
	w.s.OpenProject(two)
	w.frame()
	if first.closed != 1 {
		t.Fatalf("switching closed the canvas %d times", first.closed)
	}
	w.place(chatID, dock.Right)
	w.place(canvasID, "")
	if len(w.s.recent) != 2 || !SamePath(w.s.recent[0], two) {
		t.Fatalf("recent: %v", w.s.recent)
	}
	// Back in the first, in a build without the canvas: the chat is where
	// it was, and the canvas's tab returns with its provider.
	w = open(t, Options{ConfigDir: cfg, Project: one})
	w.place(chatID, dock.Bottom)
	if g := w.s.arrange().Groups; len(g) != 1 || len(g[0].Tabs) != 0 {
		t.Fatalf("a tab shows with no provider: %+v", g)
	}
	w.s.Open(ProblemsID) // saves the layout again
	w = open(t, Options{ConfigDir: cfg, Project: one})
	reg(w)
	w.frame()
	w.place(canvasID, dock.Main)
	if g := w.s.arrange().Groups; len(g[0].Tabs) != 1 {
		t.Fatalf("the canvas's tab did not come back: %+v", g)
	}
}

func TestBadConfigStillOpens(t *testing.T) {
	cfg, project := t.TempDir(), t.TempDir()
	store := config{dir: cfg}.layouts()
	for path, content := range map[string]string{
		filepath.Join(cfg, "settings.json"): "{", filepath.Join(cfg, "projects.json"): `{"a":1}`,
		filepath.Join(cfg, "keymap.json"): `{"palette":["Ctrl+Bogus"],"tab.close":["Ctrl+Tab"]}`, store.Path(project): "nonsense",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w := open(t, Options{ConfigDir: cfg, Project: project})
	w.place(FilesID, dock.Left)
	if !strings.Contains(w.s.message, "layout") {
		t.Errorf("the status bar says %q", w.s.message)
	}
	if _, n := w.s.problems.Counts(); n != 4 {
		t.Errorf("%d warnings: %+v", n, w.s.problems.by)
	}
}

func TestUserKeymap(t *testing.T) {
	cfg := t.TempDir()
	if err := (config{dir: cfg}).write("keymap.json", map[string][]string{"tab.close": {"Ctrl+F4"}, "tool.canvas": {"F8"}}); err != nil {
		t.Fatal(err)
	}
	w := open(t, Options{ConfigDir: cfg})
	addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas", Keys: "Ctrl+9"})
	if a, b := w.s.keymap.Text("tab.close"), w.s.keymap.Text("tool.canvas"); a != "Ctrl+F4" || b != "F8" {
		t.Fatalf("close is %q and the canvas %q", a, b)
	}
}

func TestKeysReachThePane(t *testing.T) {
	w := open(t, Options{})
	made := addDemo(t, w.s, Tool{ID: chatID, Title: "Chat", Slot: dock.Right, Open: true, Keys: "Alt+F12", Reserved: true})
	w.frame()
	w.press("Chat")
	w.s.setFocus(chatID)
	p := made[chatID]
	w.key('c', 0, "c")
	w.key(0, app.KeyTab, "s")
	w.key(0, app.KeyEscape, "")
	w.key('w', 0, "c")
	if len(p.keys) != 8 { // each with its release
		t.Fatalf("the chat saw %d events: %v", len(p.keys), p.keys)
	}
	if w.u.FocusIndex() >= 0 {
		t.Error("Tab moved the toolkit's focus as well")
	}
	p.keys = nil
	w.key('p', 0, "cs")
	if w.s.palette == nil || len(p.keys) != 0 {
		t.Fatalf("Ctrl+Shift+P: palette %v, chat saw %v", w.s.palette != nil, p.keys)
	}
	w.typed("reset lay")
	if h := w.s.palette.hits; len(h) == 0 || h[0].title != "Reset layout" {
		t.Fatalf("found %+v", h)
	}
	if len(p.keys) != 0 {
		t.Fatalf("typing in the palette reached the chat: %v", p.keys)
	}
	w.key(0, app.KeyEscape, "")
	if w.s.palette != nil {
		t.Fatal("Escape did not close the palette")
	}
	w.key('x', 0, "")
	if len(p.keys) != 2 {
		t.Fatalf("after the palette the chat saw %v", p.keys)
	}
	w.key(0, app.KeyF12, "a") // reserved: hides the chat from inside it
	w.place(chatID, "")
	if p.focused {
		t.Error("a hidden pane keeps focus")
	}
}

func TestReservedSetIsSmall(t *testing.T) {
	s := New(withTools(Options{EmbedsWindows: true}))
	got := s.ReservedKeys()
	slices.Sort(got)
	if !s.WindowOptions().EmbedsWindows || New(withTools(Options{})).WindowOptions().EmbedsWindows {
		t.Error("EmbedsWindows does not reach the window")
	}
	if want := []string{"Alt+F12", "Ctrl+Alt+PgDown", "Ctrl+Alt+PgUp", "Ctrl+Shift+F12", "Ctrl+Shift+P", "Ctrl+Shift+Tab", "Ctrl+Tab", "Shift+F12"}; !slices.Equal(got, want) {
		t.Errorf("reserved: %v", got)
	}
}

func TestPaletteRuns(t *testing.T) {
	w := open(t, Options{})
	w.key('p', 0, "cs")
	w.frame()
	w.typed("themes")
	w.key(0, app.KeyEnter, "")
	if w.s.dialog == nil || w.s.palette != nil {
		t.Fatal("the chooser of themes did not open")
	}
	w.key(0, app.KeyEscape, "")
	if _, ok := match("xyz", "Reset layout"); ok {
		t.Error("matched letters that are not there")
	}
	a, _ := match("sr", "Split right")
	b, _ := match("sr", "Search commands")
	if a <= b {
		t.Errorf("word starts should win: %d, %d", a, b)
	}
}

func TestBusyPaneAsks(t *testing.T) {
	w := open(t, Options{})
	made := addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas"})
	w.s.Open(canvasID)
	w.frame()
	p := made[canvasID]
	p.busy = "An export is running."
	w.press("Close Canvas")
	if w.s.dialog == nil || p.closed != 0 {
		t.Fatal("closed without asking")
	}
	w.key(0, app.KeyEscape, "")
	w.place(canvasID, dock.Main)
	other := t.TempDir()
	w.s.OpenProject(other)
	if w.s.dialog == nil || SamePath(w.s.Project(), other) {
		t.Fatal("switched without asking")
	}
	w.frame()
	w.press("Switch project")
	if !SamePath(w.s.Project(), other) || p.closed != 1 {
		t.Fatalf("project %q, closed %d", w.s.Project(), p.closed)
	}
}

func TestPaneThatFails(t *testing.T) {
	w := open(t, Options{})
	fail := true
	err := w.s.Register(Tool{ID: "x", Title: "Thing", New: func(c Context) (Pane, error) {
		if fail {
			return nil, errors.New("no device")
		}
		return &demoPane{id: c.ID, s: c.Shell}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	w.s.Open("x")
	w.frame()
	fail = false
	w.press("Try again")
	if h := w.s.panes["x"]; h == nil || h.pane == nil {
		t.Fatal("not made on the second try")
	}
}

// The Files tree reads a folder when it is expanded, and nothing before.
func TestFilesReadOnlyWhatIsExpanded(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a/deep/er", "b", ".git"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "z.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var read []string
	readDir = func(p string) ([]fs.DirEntry, error) {
		rel, _ := filepath.Rel(root, p)
		read = append(read, filepath.ToSlash(rel))
		return os.ReadDir(p)
	}
	defer func() { readDir = os.ReadDir }()
	w := open(t, Options{Project: root})
	if !slices.Equal(read, []string{"."}) {
		t.Fatalf("opening the project read %v", read)
	}
	f := w.s.panes[FilesID].pane.(*files)
	labels := func() string {
		var out []string
		for _, r := range f.list() {
			out = append(out, r.Label)
		}
		return strings.Join(out[1:], " ")
	}
	if got := labels(); got != "a b z.txt" {
		t.Fatalf("rows: %s", got)
	}
	w.s.setFocus(FilesID)
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyDown, "") // on a
	w.key(0, app.KeyRight, "")
	if !slices.Equal(read, []string{".", "a"}) || labels() != "a deep b z.txt" {
		t.Fatalf("expanding a read %v and shows %s", read, labels())
	}
	read = nil
	w.s.FilesChanged()
	slices.Sort(read)
	if !slices.Equal(read, []string{".", "a"}) || labels() != "a deep b z.txt" {
		t.Fatalf("refreshing read %v and shows %s", read, labels())
	}
	w.key(0, app.KeyLeft, "")
	if labels() != "a b z.txt" {
		t.Fatalf("collapsed: %s", labels())
	}
	opened := ""
	w.s.SetOpener(".txt", func(p string) { opened = p })
	w.key(0, app.KeyEnd, "")
	w.key(0, app.KeyEnter, "")
	if filepath.Base(opened) != "z.txt" {
		t.Fatalf("opened %q", opened)
	}
}

func TestCloudFolders(t *testing.T) {
	roots := []string{filepath.FromSlash("/sync/work")}
	for p, want := range map[string]bool{
		"": false, "/sync/work": true, "/sync/work/a/b": true, "/sync/workshop": false, "/home/me/code": false,
		"/home/me/OneDrive - Firm/a": true, "/mnt/Google Drive/x": true, "/g/My Drive/x": true,
	} {
		if got := cloudSynced(filepath.FromSlash(p), roots); got != want {
			t.Errorf("%q: %v", p, got)
		}
	}
	// Git is not run there by itself.
	ran := 0
	old := runGit
	runGit = func(string, bool) ([]byte, error) { ran++; return nil, nil }
	defer func() { runGit = old }()
	dir := filepath.Join(t.TempDir(), "OneDrive", "p")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	w := open(t, Options{Project: dir})
	w.s.Open(GitID)
	w.frame()
	if ran != 0 {
		t.Fatal("git ran unasked")
	}
	w.press("Read status")
	if ran != 1 {
		t.Fatal("git did not run when asked")
	}
}

func TestParseStatus(t *testing.T) {
	out := strings.Join([]string{"# branch.oid abc", "# branch.head main", "# branch.upstream origin/main", "# branch.ab +2 -1",
		"1 .M N... 100644 100644 100644 aaa bbb a file.go", "1 A. N... 000000 100644 100644 000 bbb new.go",
		"2 R. N... 100644 100644 100644 aaa aaa R100 to.go", "from.go", "u UU N... 1 2 3 4 a b c both.go", "? un tracked/", ""}, "\x00")
	g := parseStatus([]byte(out))
	if g.branch != "main" || g.upstream != "origin/main" || g.ahead != 2 || g.behind != 1 {
		t.Errorf("%+v", g)
	}
	want := []gitFile{{"a file.go", "", '.', 'M'}, {"new.go", "", 'A', '.'}, {"to.go", "from.go", 'R', '.'},
		{"both.go", "", 'U', 'U'}, {"un tracked/", "", '?', '?'}}
	if !slices.Equal(g.files, want) {
		t.Errorf("files %+v", g.files)
	}
	if g := parseStatus([]byte("garbage\x001 x\x002 \x00")); len(g.files) != 0 {
		t.Errorf("made up %v", g.files)
	}
}

func TestGitWords(t *testing.T) {
	old := runGit
	defer func() { runGit = old }()
	for name, c := range map[string]struct {
		err  error
		none bool
	}{
		"no repository": {git.ErrNone, true},
		"other failure": {errors.New("fatal: detected dubious ownership"), false},
	} {
		runGit = func(string, bool) ([]byte, error) { return nil, c.err }
		w := open(t, Options{})
		w.s.Open(GitID)
		w.frame()
		if g := w.s.git; g.none != c.none || (g.err == "") != c.none {
			t.Errorf("%s: %+v", name, g)
		}
	}
}

// Nothing is drawn while nothing changes, and posted work ends the wait.
func TestIdle(t *testing.T) {
	w := open(t, Options{})
	w.send(nil)
	last := core.Revision()
	idle := func() bool {
		return uishell.IdleFrame(uishell.FrameInputs{Rendered: 1, LastRevision: last, TimeDriven: w.u.WantsFrame()})
	}
	for range 20 {
		w.s.frame(1.0/60, nil, nil)
		if !idle() {
			t.Fatal("a frame is drawn with nothing changed")
		}
	}
	woken := 0
	w.s.wake = func() { woken++ }
	done := make(chan bool)
	go func() { w.s.Post(func() { w.s.Say("from another goroutine") }); close(done) }()
	<-done
	w.s.frame(1.0/60, nil, nil)
	if idle() || woken != 1 || w.s.message == "" {
		t.Fatalf("posted work: idle %v, woken %d, message %q", idle(), woken, w.s.message)
	}
	w.frame()
	last = core.Revision()
	w.s.messageAt = time.Now().Add(-time.Minute)
	w.s.frame(1.0/60, nil, nil)
	if idle() || w.s.message != "" {
		t.Fatal("an old message stays")
	}
}

// A tip waits for its delay with frames, and then without. When its element
// goes away in between, the frames stop too.
func TestTipsLetTheWindowIdle(t *testing.T) {
	w := open(t, Options{})
	rest := func() {
		core.TickAnimations(time.Second)
		w.send(nil)
	}
	x, y := w.find("Settings")
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
	w.send(nil) // hover is known after a frame
	if !core.ExternalAnimating() {
		t.Fatal("no tip is on its way")
	}
	rest()
	if core.ExternalAnimating() {
		t.Error("a tip that shows needs no frames")
	}
	x, y = w.find("Hide  Alt+1")
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
	w.send(nil)
	if !core.ExternalAnimating() {
		t.Fatal("no tip for Hide")
	}
	w.click(x, y)
	w.place(FilesID, "")
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: 700, Y: 600}})
	if core.ExternalAnimating() {
		t.Error("the tip of a button that is gone still asks for frames")
	}
}

func TestTitleBarDrag(t *testing.T) {
	w := open(t, Options{})
	if !w.s.dragRegion(600, 20) || w.s.dragRegion(600, 60) {
		t.Error("the empty title bar moves the window, a panel does not")
	}
	for _, name := range []string{"Main menu", "Project " + filepath.Base(w.s.Project()), "Open another project", "Settings", "Close"} {
		if x, y := w.find(name); w.s.dragRegion(x, y) {
			t.Errorf("%q moves the window", name)
		}
	}
	w.s.openPalette()
	if w.s.dragRegion(600, 20) {
		t.Error("a popup is open: a press closes it")
	}
}

func TestFolderPicker(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w := open(t, Options{Project: filepath.Join(root, "one")})
	w.key('o', 0, "cs")
	w.frame()
	d := w.s.dialog
	if d == nil || !slices.Equal(d.folder.names, []string{"one", "two"}) {
		t.Fatalf("picker: %+v", d)
	}
	w.typed(string(filepath.Separator) + "two")
	w.key(0, app.KeyEnter, "")
	if want := filepath.Join(root, "two"); !SamePath(w.s.Project(), want) {
		t.Fatalf("opened %q, want %q", w.s.Project(), want)
	}
	w.s.OpenProject(filepath.Join(root, "missing"))
	if !strings.HasSuffix(w.s.Project(), "two") || w.s.message == "" {
		t.Fatal("a folder that is not there should change nothing and say so")
	}
}

func TestRecent(t *testing.T) {
	var l []string
	for i := range 30 {
		l = addRecent(l, filepath.Join("/p", string(rune('a'+i))))
	}
	if len(l) != maxRecent {
		t.Fatalf("%d kept", len(l))
	}
	l = addRecent(l, l[5])
	if len(l) != maxRecent || l[0] == l[6] {
		t.Fatalf("a folder listed twice: %v", l)
	}
	if runtime.GOOS == "windows" && !SamePath(`C:\A`, `c:\a\`) {
		t.Error("Windows paths ignore case")
	}
}

func TestIconsParse(t *testing.T) {
	for name := range iconBodies {
		Icon(name, 16, ui.RGB(0)) // panics on a bad one
	}
	if err := RegisterIcon("bad", "<nothing/>"); err == nil {
		t.Error("an icon with no shapes was taken")
	}
}
