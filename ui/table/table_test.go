//go:build linux || windows

package table

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

func TestMain(m *testing.M) {
	release := workbench.ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}

type window struct {
	t    *testing.T
	s    *workbench.Workbench
	c    *workbench.Capture
	v    *view
	file string
}

func open(t *testing.T, theme, name, data string, sync bool) *window {
	t.Helper()
	return openWith(t, theme, name, data, sync, nil)
}

func openWith(t *testing.T, theme, name, data string, sync bool, kinds func() Kinds) *window {
	t.Helper()
	dir := t.TempDir()
	w := &window{t: t, file: filepath.Join(dir, name)}
	w.put(data)
	viewer := Viewer(kinds)
	make := viewer.New
	viewer.New = func(d workbench.Document) (workbench.DocumentView, error) {
		x, err := make(d)
		w.v = x.(*view)
		return x, err
	}
	w.s = workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: theme, Sync: sync, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(viewer)}})
	c, err := workbench.NewCapture(w.s, 1200, 700, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	w.c = c
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	w.s.OpenFile(w.file)
	w.draw()
	return w
}

func (w *window) put(data string) {
	w.t.Helper()
	if err := os.WriteFile(w.file, []byte(data), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *window) send(m []app.MouseEvent, ks ...app.KeyEvent) {
	w.t.Helper()
	if err := w.c.Send(m, ks); err != nil {
		w.t.Fatal(err)
	}
}

func (w *window) draw() {
	w.t.Helper()
	for range 4 {
		w.send(nil)
	}
}

func (w *window) key(k app.KeyEvent) {
	w.t.Helper()
	k.Down = true
	w.send(nil, k)
	w.draw()
}

func (w *window) write(s string) {
	w.t.Helper()
	for _, r := range s {
		w.send(nil, app.KeyEvent{Down: true, Rune: r})
	}
	w.draw()
}

func (w *window) drag(x0, y0, x1, y1 float32, button int) {
	w.t.Helper()
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x0, Y: y0}})
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: button, X: x0, Y: y0}})
	if x0 != x1 || y0 != y1 {
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x1, Y: y1}})
	}
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: button, X: x1, Y: y1}})
	w.draw()
}

func (w *window) click(x, y float32) { w.t.Helper(); w.drag(x, y, x, y, 1) }

func (w *window) node(name string) (hit *ui.AccessNode) {
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n == nil || hit != nil {
			return
		}
		if n.Name == name {
			hit = n
			return
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(w.c.UI().AccessTree())
	return hit
}

func (w *window) press(name string) {
	w.t.Helper()
	n := w.node(name)
	if n == nil {
		w.t.Fatalf("nothing on screen is called %q", name)
	}
	w.click(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
}

func (w *window) shows(name string) {
	w.t.Helper()
	if w.node(name) == nil {
		w.t.Errorf("%q does not show", name)
	}
}

// at is the middle of a cell that shows; row -1 are the titles.
func (w *window) at(row, col int) (x, y float32) {
	v := w.v
	y = v.rect.Y + headH + (float32(row)+0.5)*rowH - float32(v.y)
	if row < 0 {
		y = v.rect.Y + headH/2
	}
	return v.colAt(col) + v.widths[col]/2, y
}

// column is what a column shows from top to bottom.
func (w *window) column(c int) string {
	var out []string
	for _, r := range w.v.order {
		out = append(out, w.v.data.Cell(int(r), c))
	}
	return strings.Join(out, " ")
}

func (w *window) is(what, got, want string) {
	w.t.Helper()
	if got != want {
		w.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func copied() string {
	in := ui.NewInput("").Multiline()
	if paste := in.EditAction(ui.EditPaste); paste != nil {
		paste()
	}
	return in.Text.Get()
}

// save keeps a picture if TABLE_SHOTS is a folder.
func (w *window) save(name string) {
	w.t.Helper()
	if out := os.Getenv("TABLE_SHOTS"); out != "" {
		if err := w.c.Save(filepath.Join(out, name+".png")); err != nil {
			w.t.Fatal(err)
		}
	}
}

const parts = "Refs,Value,Footprint,Qty,Price\n" +
	"\"R1,R2,R10\",10k,Resistor_0402,3,0.01\n" +
	"\"C1,C2\",100nF,Capacitor_0402,2,0.02\n" +
	"U1,\"MCU, 32 bit\",\"QFN-48\nwith pad\",1,2.5\n" +
	"J1,USB-C,Connector,1\n" +
	"D1,,LED_0603,12,0.05\n"

func TestTable(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, "parts.csv", parts, true)
		v := w.v
		w.shows("Table, 5 rows, 5 columns")
		w.is("the file's order", w.column(0), "R1,R2,R10 C1,C2 U1 J1 D1")
		w.click(w.at(2, 1))
		w.save("table-" + theme)

		// A click on a title sorts, one more turns it, a third undoes it.
		w.click(w.at(-1, 3))
		w.is("by number", w.column(3), "1 1 2 3 12")
		w.is("the same cell", v.current(), "MCU, 32 bit")
		w.click(w.at(-1, 3))
		w.is("largest first", w.column(3), "12 3 2 1 1")
		w.save("table-sorted-" + theme)
		w.click(w.at(-1, 3))
		w.is("the file's order again", w.column(3), "3 2 1 1 12")

		// Only rows with a text.
		w.key(app.KeyEvent{Ctrl: true, Rune: 'f'})
		w.write("0402")
		w.is("filtered", w.column(3), "3 2")
		w.save("table-filtered-" + theme)
		w.key(app.KeyEvent{Key: app.KeyEscape})
		w.is("all again", w.column(3), "3 2 1 1 12")
		if v.q.HasFocus() {
			t.Error("Escape leaves the keyboard in the field")
		}
	}
}

func TestChooseAndCopy(t *testing.T) {
	w := open(t, "dark", "parts.csv", parts, true)
	v := w.v
	x0, y0 := w.at(0, 0)
	x1, y1 := w.at(1, 1)
	w.drag(x0, y0, x1, y1, 1)
	w.key(app.KeyEvent{Ctrl: true, Rune: 'c'})
	w.is("a block", copied(), "R1,R2,R10\t10k\nC1,C2\t100nF")
	w.click(w.at(2, 2))
	w.key(app.KeyEvent{Ctrl: true, Rune: 'c'})
	w.is("one cell as it is", copied(), "QFN-48\nwith pad")
	w.key(app.KeyEvent{Key: app.KeyLeft, Shift: true})
	w.key(app.KeyEvent{Ctrl: true, Rune: 'c'})
	w.is("quoted where it must be", copied(), "MCU, 32 bit\t\"QFN-48\nwith pad\"")
	w.is("for a note", v.Selection(), "Line 4\nMCU, 32 bit\t\"QFN-48\nwith pad\"")

	// The number of a row takes the row, and the keys go on from there.
	_, y := w.at(3, 0)
	w.click(v.rect.X+5, y)
	w.is("a row", v.Selection(), "Line 6\nJ1\tUSB-C\tConnector\t1\t")
	w.key(app.KeyEvent{Key: app.KeyHome, Ctrl: true})
	w.is("the first cell", v.current(), "R1,R2,R10")
	w.key(app.KeyEvent{Key: app.KeyEnd, Ctrl: true})
	w.is("the last cell", v.current(), "0.05")
	w.key(app.KeyEvent{Ctrl: true, Rune: 'a'})
	if a, b := v.block(); a != (cell{}) || b != (cell{4, 4}) {
		t.Errorf("all is %v to %v", a, b)
	}

	// The menu on a cell.
	mx, my := w.at(1, 1)
	w.key(app.KeyEvent{Key: app.KeyEscape})
	w.drag(mx, my, mx, my, 3)
	w.press("Only rows with this text")
	w.is("rows with it", w.column(1), "100nF")
}

// TestSum: the line below says what the chosen numbers come to.
func TestSum(t *testing.T) {
	w := open(t, "dark", "parts.csv", parts, true)
	choose := func(r0, c0, r1, c1 int) string {
		x0, y0 := w.at(r0, c0)
		x1, y1 := w.at(r1, c1)
		w.drag(x0, y0, x1, y1, 1)
		return w.v.sum()
	}
	w.is("a column", choose(0, 3, 4, 3), "5 numbers, sum 19")
	w.shows("5 numbers, sum 19")
	w.save("table-sum")
	w.is("with parts of one, and an empty cell", choose(0, 4, 4, 4), "4 numbers, sum 2.58")
	w.is("with words", choose(0, 2, 1, 3), "2 numbers, sum 5. Not counted: 2 cells with something else")
	w.is("words only", choose(0, 0, 3, 1), "")
	w.is("one cell", choose(2, 3, 2, 3), "")
	w.is("a row", choose(0, 0, 0, 4), "")
	choose(0, 3, 4, 3)
	w.v.sortBy(3, true)
	w.draw()
	w.is("in another order", choose(0, 3, 1, 3), "2 numbers, sum 15")
}

func TestWidthsAndScrolling(t *testing.T) {
	var b strings.Builder
	for c := range 40 {
		fmt.Fprintf(&b, "Column %d,", c)
	}
	b.WriteString("End\n")
	for r := range 3000 {
		b.WriteString(strings.Repeat(fmt.Sprintf("cell %d,", r), 40) + "x\n")
	}
	w := open(t, "dark", "large.csv", b.String(), true)
	v := w.v
	was := v.widths[1]
	edge := v.colAt(1) + was
	w.drag(edge, v.rect.Y+10, edge+60, v.rect.Y+10, 1)
	if v.widths[1] != was+60 || v.by != -1 {
		t.Errorf("%g wide, was %g; sorted by %d", v.widths[1], was, v.by)
	}
	w.click(w.at(0, 0))
	w.key(app.KeyEvent{Key: app.KeyEnd, Ctrl: true})
	w.is("the last", v.current(), "x")
	x, y := w.at(2999, 40)
	if x < v.rect.X || x > v.rect.X+v.rect.W || y < v.rect.Y || y > v.rect.Y+v.rect.H {
		t.Errorf("the last cell is at %g, %g, out of sight", x, y)
	}
	w.save("table-scrolled")
	down, _ := v.bars()
	w.drag(down.X+3, down.Y+5, down.X+3, v.rect.Y+headH, 1)
	if v.y != 0 {
		t.Errorf("the bar scrolls to %g", v.y)
	}
	mx, my := w.at(1, 40)
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: mx, Y: my}, {Kind: app.MouseScroll, ScrollY: 100}, {Kind: app.MouseScroll, ScrollY: -300, Shift: true}})
	if v.y != 100 || v.x >= v.contentW()-float64(v.w) {
		t.Errorf("the wheel scrolls to %g, %g", v.x, v.y)
	}
}

func TestOdd(t *testing.T) {
	w := open(t, "light", "odd.csv", "Name;Size\nA;1\nB;2;3\nC;4\nD\n", true)
	w.shows("2 rows have more or fewer than the usual 2 cells. Their numbers are marked.")
	w.save("table-odd")
	// Another separator than the one that it looks like.
	w.press("Cells by semicolons")
	w.press("Cells by commas")
	w.is("one column", w.column(0), "A;1 B;2;3 C;4 D")
	w.press("Titles")
	w.is("no titles", w.column(0), "Name;Size A;1 B;2;3 C;4 D")
	w.is("a letter", w.v.name(0), "A")

	w = open(t, "dark", "none.csv", "", true)
	w.save("table-empty")
	if w.v.data.Rows() != 0 || w.node("Table, 0 rows, 0 columns") != nil {
		t.Error("an empty file has a table")
	}
	w = open(t, "dark", "titles.csv", "A,B\n", true)
	w.is("a single row is no title", w.column(0), "A")

	// Most of a file in one cell.
	w = open(t, "dark", "quote.csv", "a,b\n1,\""+strings.Repeat("some text, and more of it\n", 100_000), true)
	w.shows("A quote in line 2 is never closed: all that follows is in one cell.")
	w.click(w.at(0, 1))
	if n := len(w.v.data.line(1, 1)); n > 4*most {
		t.Errorf("%d bytes of it are drawn", n)
	}
	for c, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 701: "ZZ", 702: "AAA"} {
		w.is("letters", xlsx.Letters(c), want)
	}
}

// TestCut: a file that is larger than what is read of it.
func TestCut(t *testing.T) {
	w := open(t, "light", "a.csv", "a,b\n", true)
	w.file += "large.csv"
	w.put("Part,Number\n" + strings.Repeat("a part,1\n", 20_000))
	if err := os.Truncate(w.file, maxFile+1<<20); err != nil {
		t.Fatal(err)
	}
	w.s.OpenFile(w.file)
	w.draw()
	w.shows("This file has 65.0 MB, and only the first 64.0 MB are read: its end is missing here.")
	w.shows("The file is larger than what shows here: 20001 rows of it do.")
	w.is("the last whole row", w.v.data.Cell(w.v.data.Rows()-1, 0), "a part")
	w.save("table-cut")
}

// TestText: the same file as text and back. What is typed there shows in the
// table before it is saved, and saving keeps the file's encoding.
func TestText(t *testing.T) {
	for name, enc := range map[string]string{"Windows-1252": "Part;Price\r\nM\xfcller;1,50\r\n", "UTF-16": wide("Part;Price\r\nMüller;1,50\r\n"), "UTF-8": "Part;Price\r\nMüller;1,50\r\n"} {
		w := open(t, "dark", "parts.csv", enc, true)
		v := w.v
		w.shows(name)
		w.is(name, w.column(0), "Müller")
		v.sortBy(1, true)
		w.press("Show the text")
		if w.node("Titles") != nil {
			t.Error("the table still shows")
		}
		w.key(app.KeyEvent{Key: app.KeyEnd, Ctrl: true})
		w.write("Öl;2,25")
		w.press("Show the table")
		if w.v != v {
			t.Error("it is another table")
		}
		w.is(name+", typed", w.column(0), "Öl Müller") // sorted as before
		w.shows(name)
		if !w.s.RunCommand("file.save") {
			t.Fatal("it can't be saved")
		}
		w.draw()
		data, err := os.ReadFile(w.file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(data), enc) || len(data) == len(enc) {
			t.Errorf("%s: saved as %q", name, data)
		}
	}
}

// TestEncoding: another one can be chosen, and the first again.
func TestEncoding(t *testing.T) {
	w := open(t, "light", "parts.csv", "Part,Price\n\xe8\xb5p,1\n\xf8,2\n", true)
	w.is("as it looks", w.column(0), "èµp ø")
	w.press("Windows-1252")
	w.save("table-encodings")
	w.press("Windows-1250 (Central Europe)")
	w.is("chosen", w.column(0), "čµp ř")
	w.press("Windows-1250")
	w.press("As the file looks")
	w.is("as it looks again", w.column(0), "èµp ø")
}

// TestInTheBackground: as in a real window, the file is read and sorted beside
// the drawing; it is read again when it changes, and closing ends it.
func TestInTheBackground(t *testing.T) {
	big := func(n int) string {
		var b strings.Builder
		b.WriteString("Part,Number\n")
		for i := range n {
			fmt.Fprintf(&b, "P%d,%d\n", i, i*7919%n)
		}
		return b.String()
	}
	w := open(t, "dark", "big.csv", big(60_000), false)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for until := time.Now().Add(40 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatal("not in time: " + what)
			}
			w.send(nil)
		}
	}
	rest := func() bool { return !w.v.loading && !w.v.busy }
	wait("the file", func() bool { return w.v != nil && rest() && w.v.widths != nil })
	v := w.v
	for i := range 6 { // the last wish counts
		v.sortBy(i%2, i%3 == 0)
		w.send(nil)
	}
	v.sortBy(1, false)
	wait("the order", rest)
	if n := v.data.Cell(int(v.order[5]), 1); n != "5" || v.done.by != 1 {
		t.Errorf("%s is the sixth", n)
	}
	v.on, v.from, v.to = true, cell{5, 0}, cell{5, 0}
	v.choose(Options{Sep: ';'})
	v.choose(Options{Sep: ',', Encoding: "Windows-1250"})
	v.choose(Options{Sep: ','})
	wait("the separators", rest)
	if v.data.Sep != ',' || v.data.Cols != 2 {
		t.Errorf("%q, %d columns", v.data.Sep, v.data.Cols)
	}
	// Read anew: sorted as before, and the same cell is chosen.
	v.sortBy(1, false)
	wait("the order again", rest)
	v.on, v.from, v.to = true, cell{5, 0}, cell{5, 0}
	part := v.current()
	if part == "" {
		t.Fatal("nothing is chosen")
	}
	if err := v.Update([]byte(big(60_000) + "New,-1\n")); err != nil {
		t.Fatal(err)
	}
	wait("the new contents", rest)
	if v.data.Cell(int(v.order[0]), 0) != "New" || v.current() != part || v.to.row != 6 {
		t.Errorf("%q first, %q chosen in row %d, was %q", v.data.Cell(int(v.order[0]), 0), v.current(), v.to.row, part)
	}
	v.sortBy(0, true)
	w.s.ClosePane(workbench.FileID + ":big.csv")
	for range 100 {
		w.send(nil)
		time.Sleep(time.Millisecond)
	}
	if v.data != nil || v.busy || v.order != nil {
		t.Error("it goes on after it is closed")
	}
}
