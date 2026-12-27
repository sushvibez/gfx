//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/app"

	"github.com/sushvibez/gfx/ui/dock"
)

const deskID = "desk"

func deskTool() Tool {
	return Tool{ID: deskID, Title: "Desk", Icon: "info", Open: true, Fixed: true, Keys: "Alt+9",
		New: func(c Context) (Pane, error) { return &demoPane{id: c.ID, title: "Desk", s: c.Shell}, nil }}
}

func TestFixedTab(t *testing.T) {
	dir, config := t.TempDir(), t.TempDir()
	o := Options{Project: dir, ConfigDir: config}
	w := open(t, o)
	w.register(FileTool(), deskTool())
	ids := manyTabs(t, w.s, dir, 9)
	w.frame()
	stays := func(when string) {
		t.Helper()
		w.frame()
		if g := w.s.layout.GroupOf(deskID); g == nil || g.Tabs[0] != deskID {
			t.Fatalf("%s: %v", when, w.s.TabIDs())
		}
	}
	stays("opened")
	if w.named("Close Desk") {
		t.Error("it has an x")
	}
	for _, it := range w.s.paneMenu(deskID) {
		if it.Label == "Close" {
			t.Error("its menu closes it")
		}
	}

	// It is at the left while the others scroll by.
	g := w.s.arr.Groups[0]
	if f := w.s.fitTabs(g); !f.over || f.fixed != 1 {
		t.Fatalf("%+v", f)
	}
	at := w.s.tabRects[g.Node.ID][0]
	if last := w.s.tabRects[g.Node.ID][9]; last.X+last.W > g.Rect.X+g.Rect.W || last.W < 40 {
		t.Errorf("the active tab is at %+v in %+v", last, g.Rect)
	}
	w.wheel(g.Rect.X+200, g.Rect.Y+20, 0, -1e5)
	if got := w.s.tabRects[g.Node.ID][0]; got != at || got.X != g.Rect.X+tabsLeft {
		t.Errorf("it moved from %+v to %+v", at, got)
	}
	if first := w.s.tabRects[g.Node.ID][1]; first.X != at.X+at.W+tabGap+1+tabGap || slices.Contains(w.s.hiddenTabs(w.s.arr.Groups[0]), ids[0]) {
		t.Errorf("the first of the others is at %+v", first)
	}
	w.click(at.X+at.W/2, at.Y+at.H/2)
	if w.s.focus != deskID {
		t.Error("a press does not open it")
	}
	w.key('w', 0, "c")
	stays("after Ctrl+W")
	w.click3(at.X+at.W/2, at.Y+at.H/2)
	stays("after the middle button")

	// Nothing goes before it.
	w.s.layout.MoveToMain(ids[3], g.Node.ID, 0)
	w.s.layoutChanged()
	stays("after another was put first")

	// Close the others, then all.
	for _, it := range w.s.paneMenu(ids[3]) {
		if it.Label == "Close other tabs" {
			it.Run()
		}
	}
	if got := w.s.TabIDs(); !slices.Equal(got, []string{deskID, ids[3]}) {
		t.Errorf("the others closed: %v", got)
	}
	if !w.s.RunCommand("tab.closeAll") || len(w.s.TabIDs()) != 1 {
		t.Errorf("all closed: %v", w.s.TabIDs())
	}
	stays("after all were closed")
	if w.s.RunCommand("tab.closeAll") {
		t.Error("there is nothing to close")
	}

	// At a side it hides and comes back by its shortcut.
	w.s.MovePane(deskID, dock.Right)
	w.s.ToggleTool(deskID)
	if w.s.layout.PlaceOf(deskID) != "" {
		t.Error("it does not hide")
	}
	w.key('9', 0, "a")
	if w.s.layout.PlaceOf(deskID) != dock.Right {
		t.Error("it does not come back")
	}
	w.s.MovePane(deskID, dock.Main)
	stays("back among the tabs")

	// A layout that was saved without it has it again.
	l := dock.New()
	l.MoveToMain(ids[0], 0, -1)
	if err := layoutsIn(config).Save(dir, l); err != nil {
		t.Fatal(err)
	}
	w = open(t, o)
	w.register(FileTool(), deskTool())
	stays("in a layout without it")
	if got := w.s.TabIDs(); !slices.Equal(got, []string{deskID, ids[0]}) || w.s.layout.Groups()[0].Active != ids[0] {
		t.Errorf("the saved tabs: %v", got)
	}
}

func layoutsIn(dir string) dock.Store { return config{dir: dir}.layouts() }

func (w *window) click3(x, y float32) {
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 2, X: x, Y: y}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 2, X: x, Y: y}})
}

// TestCloseSeveral: each tab with work in it asks in its turn, and Cancel
// leaves the rest.
func TestCloseSeveral(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	made := addDemo(t, w.s, Tool{ID: "job", Title: "Job", Hidden: true})
	for _, a := range []string{"job:a", "job:b", "job:c"} {
		w.s.Open(a)
		w.frame()
	}
	made["job:a"].busy, made["job:b"].busy = "A runs.", "B runs."
	w.s.RunCommand("tab.closeAll")
	if w.s.dialog == nil || w.s.dialog.text[:1] != "A" {
		t.Fatalf("%+v", w.s.dialog)
	}
	w.s.acceptDialog()
	if w.s.dialog == nil || w.s.dialog.text[:1] != "B" {
		t.Fatalf("%+v", w.s.dialog)
	}
	w.s.closeDialog()
	if got := w.s.TabIDs(); !slices.Equal(got, []string{"job:b", "job:c"}) {
		t.Errorf("left: %v", got)
	}
}

// TestFixedScreen draws it. WORKBENCH_SHOTS keeps the picture.
func TestFixedScreen(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Project: dir, Sync: true, Tools: []Tool{FilesTool(), FileTool(), deskTool()}})
	defer s.Close()
	manyTabs(t, s, dir, 9)
	c, err := NewCapture(s, 1100, 500, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer c.Close()
	if _, err := c.Image(); err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
		if err := c.Save(filepath.Join(out, "fixed-dark.png")); err != nil {
			t.Fatal(err)
		}
	}
}
