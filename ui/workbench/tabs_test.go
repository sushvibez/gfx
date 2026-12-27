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
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"

	"github.com/sushvibez/gfx/ui/dock"
)

// named reports whether something on screen has the accessible name.
func (w *window) named(name string) bool {
	var visit func(n *ui.AccessNode) bool
	visit = func(n *ui.AccessNode) bool {
		return n != nil && (n.Name == name || slices.ContainsFunc(n.Children, visit))
	}
	return visit(w.u.AccessTree())
}

func (w *window) wheel(x, y, dx, dy float32) {
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseScroll, X: x, Y: y, ScrollX: dx, ScrollY: dy}})
	w.frame()
}

// manyTabs opens files with long names in one group.
func manyTabs(t *testing.T, s *Workbench, dir string, n int) (ids []string) {
	t.Helper()
	files := map[string]string{}
	for i := range n {
		files[fmt.Sprintf("src/a-long-file-name-%02d.go", i)] = "package src\n"
	}
	write(t, dir, files)
	for i := range n {
		name := fmt.Sprintf("src/a-long-file-name-%02d.go", i)
		s.OpenFile(filepath.Join(dir, filepath.FromSlash(name)))
		ids = append(ids, FileID+":"+name)
	}
	return ids
}

func TestTabStrip(t *testing.T) {
	dir := t.TempDir()
	w := open(t, Options{Project: dir})
	if err := w.s.Register(FileTool()); err != nil {
		t.Fatal(err)
	}
	ids := manyTabs(t, w.s, dir, 12)
	w.frame()
	group := func() dock.GroupBox { return w.s.arr.Groups[0] }
	strip := func() *tabStrip { return w.s.strips[group().Node.ID] }
	inView := func(id string) bool { return !slices.Contains(w.s.hiddenTabs(group()), id) }
	g := group()
	if f := w.s.fitTabs(g); !f.over || f.widths[0] < w.s.textWidth("a-long-file-name-00.go") {
		t.Fatalf("the tabs: %+v", f)
	}
	if !inView(ids[11]) || inView(ids[0]) {
		t.Fatalf("the last tab is to be in view: %v", w.s.hiddenTabs(g))
	}

	// The wheel, either way, moves the strip and not the active tab.
	x, y := g.Rect.X+100, g.Rect.Y+20
	before := strip().scroll.X
	w.wheel(x, y, 0, -120)
	if got := strip().scroll.X; got != before-120 {
		t.Errorf("the wheel moved the strip from %v to %v", before, got)
	}
	w.wheel(x, y, -90, 0)
	if got := strip().scroll.X; got != before-210 {
		t.Errorf("a sideways wheel: %v, want %v", got, before-210)
	}
	w.wheel(x, y, 0, -1e5)
	if strip().scroll.X != 0 || !inView(ids[0]) || group().Active != ids[11] || inView(ids[11]) {
		t.Errorf("at the start: offset %v, active %s", strip().scroll.X, group().Active)
	}

	// The bar shows under the pointer, and can be dragged to the end.
	w.frame()
	bx, by := w.find("Scroll the tabs")
	w.drag(bx, 1+by, bx+2000, by, true)
	f := w.s.fitTabs(group())
	if got := strip().scroll.X; got != f.total-f.room {
		t.Errorf("dragged to %v of %v", got, f.total-f.room)
	}
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y + 300}})
	w.frame()
	if w.named("Scroll the tabs") {
		t.Error("the bar stays when the pointer has left")
	}

	// A press on a tab opens it, wherever the strip stands.
	at := func(id string) (float32, float32) {
		r := w.s.tabRects[group().Node.ID][slices.Index(group().Tabs, id)]
		return r.X + r.W/2, r.Y + r.H/2
	}
	w.click(at(ids[10]))
	if group().Active != ids[10] {
		t.Errorf("%s is active", group().Active)
	}
	// Opened from elsewhere, also when it is active already, it comes into view.
	w.wheel(x, y, 0, -1e5)
	w.s.Open(ids[10])
	w.frame()
	if !inView(ids[10]) {
		t.Error("the active tab stays out of view")
	}
	w.s.Open(ids[0])
	w.frame()
	if !inView(ids[0]) {
		t.Error("another active tab stays out of view")
	}

	// The arrow lists what is out of view, each with an x.
	hidden := w.s.hiddenTabs(group())
	w.press("Tabs out of view")
	if w.s.menu == nil || len(w.s.menu.items) != len(hidden) || w.s.menu.items[0].Detail != "src/"+w.s.menu.items[0].Label {
		t.Fatalf("the list for %v: %+v", hidden, w.s.menu)
	}
	last := w.s.title(ids[11])
	w.press("Close " + last)
	if w.s.layout.PlaceOf(ids[11]) != "" || w.s.menu == nil || len(w.s.menu.items) != len(hidden)-1 {
		t.Errorf("closing %s from the list: %+v", last, w.s.menu)
	}
	if group().Active != ids[0] {
		t.Errorf("%s is active after closing another", group().Active)
	}
	w.press(w.s.title(ids[9]))
	if group().Active != ids[9] || !inView(ids[9]) || w.s.menu != nil {
		t.Error("the list does not open its tab")
	}

	// Closing a tab that is not the active one leaves the strip where it is.
	w.wheel(x, y, 0, -1e5)
	w.s.ClosePane(ids[1])
	w.frame()
	if strip().scroll.X != 0 {
		t.Error("closing a tab scrolled the strip")
	}

	// A drop goes among all tabs, not only those in view.
	w.wheel(x, y, 0, 1e5)
	fx, fy := at(ids[10])
	tx, _ := at(ids[9])
	w.drag(fx, fy, tx-20, fy, true)
	if tabs := group().Tabs; slices.Index(tabs, ids[10]) != slices.Index(tabs, ids[9])-1 {
		t.Errorf("dropped before %s: %v", ids[9], tabs)
	}

	// With room for all there is neither a bar nor an arrow.
	for _, id := range group().Tabs[2:] {
		w.s.ClosePane(id)
	}
	w.frame()
	if w.named("Tabs out of view") || strip().scroll.X != 0 {
		t.Error("two tabs are said not to fit")
	}
}

// TestTabTip: a tab says its whole name, and where the file is.
func TestTabTip(t *testing.T) {
	dir := t.TempDir()
	w := open(t, Options{Project: dir})
	if err := w.s.Register(FileTool()); err != nil {
		t.Fatal(err)
	}
	long := "docs/" + strings.Repeat("a-very-long-name-", 5) + ".txt"
	write(t, dir, map[string]string{long: "x", "top.txt": "y"})
	w.s.OpenFile(filepath.Join(dir, "top.txt"))
	w.s.OpenFile(filepath.Join(dir, filepath.FromSlash(long)))
	w.frame()
	id := FileID + ":" + long
	if got := w.s.placeOf(id); got != long {
		t.Errorf("it is at %q", got)
	}
	if got := w.s.placeOf(FileID + ":top.txt"); got != "" {
		t.Errorf("a file at the top is at %q", got)
	}
	found := false
	for k := range w.s.tips {
		found = found || k.text == filepath.Base(long)+"\n"+long
	}
	if !found {
		t.Error("the tab has no tip with the whole name")
	}
}

// TestLongMenu: a menu taller than the window scrolls, also by the keys.
func TestLongMenu(t *testing.T) {
	w := open(t, Options{})
	var items []MenuItem
	picked := ""
	for i := range 60 {
		name := fmt.Sprintf("Item %d", i)
		items = append(items, MenuItem{Label: name, Run: func() { picked = name }})
	}
	w.s.OpenMenu(100, 100, items)
	w.frame()
	if _, y := w.find("Item 59"); y < w.s.h {
		t.Fatalf("the last item is at %v", y)
	}
	w.key(0, app.KeyUp, "") // from the first round to the last
	w.frame()
	if _, y := w.find("Item 59"); y > w.s.h {
		t.Errorf("the keys are on an item out of view, at %v", y)
	}
	w.press("Item 59")
	if picked != "Item 59" {
		t.Errorf("picked %q", picked)
	}
}

// TestOutside: what can't be shown is offered to the system's program first,
// and a program or script is never opened.
func TestOutside(t *testing.T) {
	var opened, shown []string
	openOutside = func(p string) error { opened = append(opened, filepath.Base(p)); return nil }
	showOutside = func(p string) error { shown = append(shown, filepath.Base(p)); return errors.New("no file manager") }
	defer func() { openOutside, showOutside = app.OpenFile, app.ShowFile }()
	dir := t.TempDir()
	film := "\x00\x00\x00\x18ftypmp42" + strings.Repeat("x", 100<<10)
	write(t, dir, map[string]string{"film.mp4": film, "tool.exe": "MZ\x00", "run.bat": "@echo off\r\n", "data": "\x00\x01"})
	w := open(t, Options{Project: dir})
	if err := w.s.Register(FileTool()); err != nil {
		t.Fatal(err)
	}
	const byDefault = "Open in the default program"

	w.s.OpenFile(filepath.Join(dir, "film.mp4"))
	w.frame()
	if f := w.document("file:film.mp4"); !f.binary || len(f.data) != 0 || f.info.size != int64(len(film)) {
		t.Errorf("the film: binary %v, %d bytes read, size %d", f.binary, len(f.data), f.info.size)
	}
	w.press(byDefault)
	if !slices.Equal(opened, []string{"film.mp4"}) {
		t.Errorf("opened %v", opened)
	}
	w.press("Open as text")
	if f := w.document("file:film.mp4"); f.binary || f.text == nil {
		t.Error("the film's bytes cannot be read")
	}

	w.s.OpenFile(filepath.Join(dir, "tool.exe"))
	w.frame()
	if w.named(byDefault) {
		t.Error("a program is offered to be opened")
	}
	w.press(showLabel())
	if !slices.Equal(shown, []string{"tool.exe"}) || !strings.Contains(w.s.message, "no file manager") {
		t.Errorf("shown %v, said %q", shown, w.s.message)
	}
	w.s.OpenOutside(filepath.Join(dir, "run.bat"))
	if len(opened) != 1 || len(shown) != 2 {
		t.Errorf("a script: opened %v, shown %v", opened, shown)
	}

	// The tree's menu has the same.
	for _, r := range w.s.panes[FilesID].pane.(*files).list() {
		if r.Menu == nil || r.Expandable {
			continue
		}
		var labels []string
		for _, it := range r.Menu() {
			labels = append(labels, it.Label)
		}
		if runs := app.RunsCode(r.Label); slices.Contains(labels, byDefault) == runs || !slices.Contains(labels, showLabel()) {
			t.Errorf("%s: %v", r.Label, labels)
		}
	}
	for path, want := range map[string]string{"a.mp4": "Video (mp4)", "a.XYZ": "XYZ file", "a": "File without a known kind"} {
		if got := kindName(path); got != want {
			t.Errorf("%s is a %q", path, got)
		}
	}
}

// TestTabTipPicture draws the tip and the strip's bar as the pointer brings
// them up; with WORKBENCH_SHOTS set it writes the pictures there.
func TestTabTipPicture(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		dir := t.TempDir()
		o := withTools(Options{Project: dir, Theme: theme, Sync: true})
		o.Tools = append(o.Tools, FileTool())
		s := New(o)
		s.layout.Hide(chatID)
		manyTabs(t, s, dir, 14)
		c, err := NewCapture(s, 1000, 420, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		r := s.tabRects[s.arr.Groups[0].Node.ID][12]
		var tip *tipState
		for range 40 { // the tip comes after a rest
			if err := c.Send([]app.MouseEvent{{Kind: app.MouseMove, X: r.X + 60, Y: r.Y + 12}}, nil); err != nil {
				t.Fatal(err)
			}
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
			if tip = s.tips[tipKey{"group 1", "a-long-file-name-12.go\nsrc/a-long-file-name-12.go"}]; tip == nil {
				t.Fatalf("no tip among %v", s.tips)
			}
			if show, _ := tip.Due(tip.Hovered(), tipOpts); show {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if show, _ := tip.Due(tip.Hovered(), tipOpts); !show || !s.strips[1].hover.Get() {
			t.Error("neither tip nor bar under the pointer")
		}
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
			if err := c.Save(filepath.Join(out, "tabtip-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
