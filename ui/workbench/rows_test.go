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
)

// manyFiles makes a folder with n short names and, if wide, a long one.
func manyFiles(t *testing.T, n int, wide bool) (dir, long string) {
	t.Helper()
	dir = t.TempDir()
	names := []string{}
	for i := range n {
		names = append(names, fmt.Sprintf("file%03d.txt", i))
	}
	if wide {
		long = "a name that is far longer than the pane is wide, " + strings.Repeat("and longer ", 6) + "end.txt"
		names = append(names, long)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, long
}

// TestRowLines: rows with lines below their label are as much higher, and with
// Fit the longest label does not make the list scroll sideways.
func TestRowLines(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	w.frame()
	l := &w.s.panes[FilesID].pane.(*files).Rows
	long := strings.Repeat("a long label ", 20)
	rows := []Row{{Key: "a", Label: "first"}, {Key: "b", Label: long, Detail: "today", More: []string{"one", long}}, {Key: "c", Label: "third"}}
	l.Fit, l.Build = true, func() []Row { return rows }
	w.frame()
	w.frame()
	if sc := l.list.Scroll(); sc.MaxX() != 0 {
		t.Errorf("it scrolls %v sideways", sc.MaxX())
	}
	a, _, _ := l.list.RowTop(0)
	b, bh, _ := l.list.RowTop(1)
	c, _, _ := l.list.RowTop(2)
	if b-a != l.h || bh != l.h+2*moreH || c-b != bh {
		t.Errorf("rows at %v, %v, %v, the second %v high", a, b, c, bh)
	}
	_, y := w.find("third")
	w.click(w.s.arrange().Panels[0].Rect.X+60, y)
	if l.Selected != "c" {
		t.Errorf("the row below the high one is %v", l.Selected)
	}
	if d := rows[1].describe(); d != "today, one, "+long {
		t.Errorf("it says %q", d)
	}
}

// TestRowColumns: figures stand below their titles at the right end, and the
// label gives way to them.
func TestRowColumns(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	w.frame()
	l := &w.s.panes[FilesID].pane.(*files).Rows
	rows := []Row{{Key: "a", Label: strings.Repeat("a long label ", 20), Cells: []string{"5 %", "1.2 GB"}}, {Key: "b", Label: "second", Detail: "dim", Cells: []string{"7 %"}}}
	l.Fit, l.Columns, l.Build = true, []Column{{"Processor", 60}, {"Memory", 60}}, func() []Row { return rows }
	w.frame()
	w.frame()
	if sc := l.list.Scroll(); sc.MaxX() != 0 {
		t.Errorf("it scrolls %v sideways", sc.MaxX())
	}
	if got, most := w.s.textWidth(w.s.elide(rows[0].Label, l.labelRoom(rows[0]))), l.list.Scroll().ViewW()-2*60; got > most || got < 30 {
		t.Errorf("the long label is %v wide, and %v are free", got, most)
	}
	if d := l.describe(&rows[0]); d != "Processor 5 %, Memory 1.2 GB" {
		t.Errorf("it says %q", d)
	}
	if d := l.describe(&rows[1]); d != "dim, Processor 7 %" {
		t.Errorf("it says %q", d)
	}
}

// TestTreeBars:the file tree shows a scrollbar for as long as it overflows,
// each way by itself and both.
func TestTreeBars(t *testing.T) {
	for _, c := range []struct {
		name       string
		n          int
		down, wide bool
	}{
		{"neither", 3, false, false}, {"down", 90, true, false}, {"across", 3, false, true}, {"both", 90, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, long := manyFiles(t, c.n, c.wide)
			w := open(t, Options{Project: dir})
			w.frame()
			l := &w.s.panes[FilesID].pane.(*files).Rows
			sc := l.list.Scroll()
			if down, wide := sc.MaxY() > 0, sc.MaxX() > 0; down != c.down || wide != c.wide {
				t.Fatalf("overflows down %v, across %v", down, wide)
			}
			// A wide row's middle is out of sight.
			p := w.s.arrange().Panels[0].Rect
			_, first := w.find(filepath.Base(dir))
			x, y := p.X+60, first
			wheel := func(dx, dy float32) {
				w.send([]app.MouseEvent{{Kind: app.MouseScroll, X: x, Y: y, ScrollX: dx, ScrollY: dy}})
			}
			wheel(1e4, 0)
			if sc.X != sc.MaxX() {
				t.Errorf("scrolled sideways to %v of %v", sc.X, sc.MaxX())
			}
			if c.wide {
				// All of the longest name is in sight at the end.
				if need := l.width(Row{Label: long, Depth: 1, Icon: "file"}); sc.ContentW() < need || sc.ContentW() > need+20 {
					t.Errorf("%v wide for a row of %v", sc.ContentW(), need)
				}
				// A key brings the row's beginning back.
				w.s.setFocus(FilesID)
				w.key(0, app.KeyHome, "")
				w.key(0, app.KeyDown, "")
				if sc.X > indent(Row{Depth: 1}) {
					t.Errorf("the selected row begins out of sight: %v", sc.X)
				}
				wheel(-1e4, 0)
			}
			if c.down {
				w.s.setFocus(FilesID)
				w.key(0, app.KeyEnd, "")
				if sc.Y != sc.MaxY() {
					t.Errorf("the last row is not in view: %v of %v", sc.Y, sc.MaxY())
				}
				wheel(0, -1e4)
			}

			// The thumbs are dragged. The bars are at the panel's edges.
			top := first - l.h/2
			right, bottom := p.X+p.W-barRoom/2, top+sc.ViewH()+barRoom/2
			was := l.Selected
			if c.down {
				w.drag(right, top+4, right, top+4+sc.ViewH(), true)
				if sc.Y != sc.MaxY() {
					t.Errorf("dragged down to %v of %v", sc.Y, sc.MaxY())
				}
				w.click(right, top+2) // beside the thumb
				if sc.Y > 1 {
					t.Errorf("a press at the top goes to %v", sc.Y)
				}
			}
			if c.wide {
				w.drag(p.X+12, bottom, p.X+12+sc.ViewW(), bottom, true)
				if sc.X != sc.MaxX() {
					t.Errorf("dragged across to %v of %v", sc.X, sc.MaxX())
				}
			}
			if l.Selected != was {
				t.Error("a press on a bar selects a row")
			}
		})
	}
}

// TestTreeBarsLook draws them, at the scale of a laptop's screen.
func TestTreeBarsLook(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		for _, c := range []struct {
			name string
			n    int
			wide bool
		}{{"neither", 3, false}, {"down", 90, false}, {"across", 3, true}, {"both", 90, true}} {
			dir, _ := manyFiles(t, c.n, c.wide)
			s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
			cap, err := NewCapture(s, 1440, 900, 2)
			if err != nil {
				s.Close()
				t.Skip("no GPU: ", err)
			}
			if err := cap.Frame(); err != nil {
				t.Fatal(err)
			}
			l := &s.panes[FilesID].pane.(*files).Rows
			l.Selected = l.rows[2].Key
			if c.wide && c.n > 10 {
				l.list.Scroll().X = 60
			}
			s.Redraw()
			if err := cap.Frame(); err != nil {
				t.Error(err)
			}
			if out := os.Getenv("WORKBENCH_SHOTS"); out != "" {
				if err := cap.Save(filepath.Join(out, "bars-"+theme+"-"+c.name+".png")); err != nil {
					t.Error(err)
				}
			}
			cap.Close()
			s.Close()
		}
	}
}

// TestRowInline: a long label is cut, and the dim text, the sign and the chip
// after it stay in sight; what is short stays whole.
func TestRowInline(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	w.frame()
	l := &w.s.panes[FilesID].pane.(*files).Rows
	long := "Write the texts of the handbook for the lamp and check its figures"
	rows := []Row{
		{Key: "a", Icon: "file", Label: "Lamp", Detail: "today", Chip: "Idle"},
		{Key: "b", Icon: "file", Label: long, Detail: "today", Chip: "Needs input", Sign: Waits},
		{Key: "c", Icon: "file", Label: long, Detail: long, Chip: "Idle"},
		{Key: "d", Icon: "file", Label: "Lamp", Detail: long},
		{Key: "e", Icon: "file", Label: long},
	}
	l.Fit, l.Inline, l.Build = true, true, func() []Row { return rows }
	w.frame()
	w.frame()
	if sc := l.list.Scroll(); sc.MaxX() != 0 {
		t.Errorf("it scrolls %v sideways", sc.MaxX())
	}
	view := l.list.Scroll().ViewW()
	for i, want := range [][2]bool{{true, true}, {false, true}, {false, false}, {true, false}, {false, true}} { // whole
		r := rows[i]
		label, detail := l.inline(r)
		if (label == r.Label) != want[0] || (detail == r.Detail) != want[1] || len(label) < 4 || r.Detail != "" && detail == "" {
			t.Errorf("row %d shows %q and %q", i, label, detail)
		}
		r.Label = label
		if need := l.width(r) + rowGap + w.s.textWidth(detail); need > view+1 {
			t.Errorf("row %d needs %v of %v", i, need, view)
		}
	}
}

// TestRowTip: the whole of a label that was cut is in a tip.
func TestRowTip(t *testing.T) {
	s := New(withTools(Options{Project: t.TempDir(), Sync: true}))
	c, err := NewCapture(s, 1000, 700, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer c.Close()
	long := "Write the texts of the handbook for the lamp and check its figures"
	l := &s.panes[FilesID].pane.(*files).Rows
	l.Fit, l.Inline, l.Build = true, true, func() []Row { return []Row{{Key: "a", Icon: "file", Label: long, Chip: "Idle"}} }
	s.Redraw()
	if err := c.Frame(); err != nil {
		t.Fatal(err)
	}
	named := func(name string) (hit ui.Rect, ok bool) {
		var visit func(n *ui.AccessNode)
		visit = func(n *ui.AccessNode) {
			if n.Name == name {
				hit, ok = n.Bounds, true
			}
			for _, x := range n.Children {
				visit(x)
			}
		}
		visit(c.UI().AccessTree())
		return hit, ok
	}
	r, _ := named(long)
	if err := c.Send([]app.MouseEvent{{Kind: app.MouseMove, X: r.X + 50, Y: r.Y + 8}}, nil); err != nil {
		t.Fatal(err)
	}
	for range 60 {
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := named(long + ", Idle"); !ok {
		t.Error("there is no tip")
	}
}
