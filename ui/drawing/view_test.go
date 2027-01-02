//go:build linux || windows

package drawing

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

func TestMain(m *testing.M) {
	release := workbench.ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}

// window is a workbench with one drawing open.
type window struct {
	t *testing.T
	s *workbench.Workbench
	c *workbench.Capture
	v *view
	d string
}

func open(t *testing.T, theme string, read func(context.Context, string, []byte) (*Drawing, error)) *window {
	t.Helper()
	w := &window{t: t, d: t.TempDir()}
	if err := os.WriteFile(filepath.Join(w.d, "part.draw"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	viewer := Viewer(Options{Name: "drawing", Exts: []string{".draw"}, Read: read})
	make := viewer.New
	viewer.New = func(d workbench.Document) (workbench.DocumentView, error) {
		x, err := make(d)
		w.v = x.(*view)
		return x, err
	}
	w.s = workbench.New(workbench.Options{Name: "tests", Project: w.d, Theme: theme, Sync: true, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(viewer)}})
	c, err := workbench.NewCapture(w.s, 1300, 800, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	w.c = c
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	w.s.OpenFile(filepath.Join(w.d, "part.draw"))
	w.send(nil)
	return w
}

func (w *window) send(mouse []app.MouseEvent, ks ...app.KeyEvent) {
	w.t.Helper()
	if err := w.c.Send(mouse, ks); err != nil {
		w.t.Fatal(err)
	}
}

// at is where a place of the drawing is on screen.
func (w *window) at(p Point) (x, y float32) {
	x, y = w.v.cam.toScreen(p, w.v.w, w.v.h)
	return x + w.v.rect.X, y + w.v.rect.Y
}

func (w *window) move(p Point) {
	x, y := w.at(p)
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
}

func (w *window) click(p Point, button int, ctrl bool) {
	w.move(p)
	x, y := w.at(p)
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: button, X: x, Y: y, Ctrl: ctrl}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: button, X: x, Y: y, Ctrl: ctrl}})
}

func (w *window) key(r rune, k app.Key) {
	w.send(nil, app.KeyEvent{Down: true, Rune: r, Key: k})
	w.send(nil, app.KeyEvent{Rune: r, Key: k})
}

func (w *window) node(name string) *ui.AccessNode {
	var hit *ui.AccessNode
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n == nil {
			return
		}
		if n.Name == name && hit == nil {
			hit = n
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
	x, y := n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, Button: 1, X: x, Y: y}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x, Y: y}})
}

func (w *window) shows(name string) {
	w.t.Helper()
	if w.node(name) == nil {
		w.t.Errorf("%q does not show", name)
	}
}

// pixel is the colour at a place of the drawing.
func (w *window) pixel(p Point) [3]int {
	w.t.Helper()
	m, err := w.c.Image()
	if err != nil {
		w.t.Fatal(err)
	}
	x, y := w.at(p)
	c := m.RGBAAt(int(x), int(y))
	return [3]int{int(c.R), int(c.G), int(c.B)}
}

// save writes a picture if DRAWING_SHOTS names a folder.
func (w *window) save(name string) {
	w.t.Helper()
	if out := os.Getenv("DRAWING_SHOTS"); out != "" {
		if err := w.c.Save(filepath.Join(out, name+".png")); err != nil {
			w.t.Fatal(err)
		}
	}
}

func give(d *Drawing) func(context.Context, string, []byte) (*Drawing, error) {
	return func(context.Context, string, []byte) (*Drawing, error) { return d, nil }
}

// TestView is what a user does with a drawing.
func TestView(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, give(sample()))
		w.shows("Size 200 x 60 mm")
		w.shows("Shown 100 x 60 mm")
		w.shows("2 hatches")
		w.shows("Show OLD") // it begins hidden
		// The left edge and the circle are drawn, the hidden layer is not.
		ground := w.pixel(Point{70, 20})
		if w.pixel(Point{0, 20}) == ground {
			t.Error("the outline is not drawn")
		}
		if c := w.pixel(Point{20, 35}); c == ground || c[0] < c[1]+60 {
			t.Errorf("the circle is %v", c)
		}
		if w.pixel(Point{120, 0}) != ground {
			t.Error("a hidden layer is drawn")
		}
		w.save("drawing-" + theme)

		w.click(Point{25, 30}, 1, false)
		w.shows("Diameter 10 mm")
		w.shows("Centre 20, 30")
		w.click(Point{75, 30}, 1, true)
		w.shows("Distance 50 mm")
		w.shows("Centres 60 mm")
		if s := w.v.Selection(); !strings.Contains(s, "Distance 50 mm") {
			t.Errorf("the note has %q", s)
		}
		w.save("drawing-distance-" + theme)
		w.click(Point{100, 20}, 1, false)
		w.shows("Length 60 mm")
		w.shows("Angle 90°")
		w.shows("Part of a closed line of 4 pieces, 320 mm")
		w.click(Point{70, 20}, 1, false)
		if len(w.v.sel) != 0 {
			t.Error("a click beside everything leaves the selection")
		}

		// From an end to a centre.
		w.key('m', 0)
		near := 3 / w.v.cam.scale
		w.click(Point{near, near}, 1, false)
		w.click(Point{20 + near, 30}, 1, false)
		if got := w.v.way(w.v.from, w.v.to); got != "36.056 mm   x 20   y 30" {
			t.Errorf("measured %s", got)
		}
		w.save("drawing-measure-" + theme)
		w.key(0, app.KeyEscape)
		w.key(0, app.KeyEscape)
		if w.v.measure {
			t.Error("Escape does not end measuring")
		}

		// Layers.
		w.press("Hide CUT")
		if w.pixel(Point{20, 35}) != ground {
			t.Error("a layer that was switched off is drawn")
		}
		w.press("Hide OUTLINE")
		w.shows("Shown 0 x 60 mm")
		w.press("Show all layers")
		w.key('f', 0)
		w.shows("Size 200 x 60 mm")
		if w.pixel(Point{120, 0}) == ground {
			t.Error("the layer is not drawn")
		}
	}
}

// TestCamera: the wheel keeps what is under the pointer, dragging takes it
// along, and nobody gets lost.
func TestCamera(t *testing.T) {
	w := open(t, "dark", give(sample()))
	p := Point{20, 30}
	w.move(p)
	x, y := w.at(p)
	was := w.v.cam.scale
	w.send([]app.MouseEvent{{Kind: app.MouseScroll, X: x, Y: y, ScrollY: -300}})
	if x1, y1 := w.at(p); math.Hypot(float64(x1-x), float64(y1-y)) > 0.01 || w.v.cam.scale <= was {
		t.Errorf("the wheel: %v %v is at %v %v, scale %v to %v", x, y, x1, y1, was, w.v.cam.scale)
	}
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x, Y: y}})
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x + 30, Y: y + 20}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x + 30, Y: y + 20}})
	if x1, y1 := w.at(p); math.Hypot(float64(x1-x-30), float64(y1-y-20)) > 0.01 {
		t.Errorf("dragged to %v %v, not by 30, 20 from %v %v", x1, y1, x, y)
	}
	if len(w.v.sel) != 0 {
		t.Error("dragging selects")
	}
	for range 60 {
		w.v.zoom(2, 5, 5)
		w.v.pan(-9000, -9000)
	}
	w.send(nil)
	for range 90 {
		w.v.zoom(0.5, 5, 5)
	}
	w.send(nil)
	w.key('f', 0)
	if math.Abs(w.v.cam.scale-was) > 1e-9 {
		t.Errorf("it fits at %v, and before at %v", w.v.cam.scale, was)
	}
}

// TestReload: a changed file is read again; a broken one leaves what was
// there, and says so.
func TestReload(t *testing.T) {
	var fail error
	d := sample()
	d.Unit, d.Units = "", []string{"mm", "in"}
	w := open(t, "dark", func(_ context.Context, _ string, data []byte) (*Drawing, error) { return d, fail })
	w.shows("Shown 100 x 60")
	w.press("The numbers are in")
	w.shows("Shown 100 x 60 in")
	w.press("Hide CUT")
	w.v.zoom(3, 100, 100)
	cam := w.v.cam
	fail = errors.New("It ends in the middle.")
	if err := w.v.Update(nil); err != nil {
		t.Fatal(err)
	}
	w.send(nil)
	if w.v.scene == nil || w.v.err == "" {
		t.Fatal("what was there is gone")
	}
	fail = nil
	e := sample()
	e.Unit, e.Layers = "", append([]Layer{{Name: "NEW"}}, e.Layers...)
	for i := range e.Shapes {
		e.Shapes[i].Layer++
	}
	d = e
	if err := w.v.Update(nil); err != nil {
		t.Fatal(err)
	}
	w.send(nil)
	if w.v.cam != cam || w.v.shows[2] || !w.v.shows[1] || w.v.shows[4] || w.v.err != "" {
		t.Errorf("after the change: %+v, shows %v, %q", w.v.cam, w.v.shows, w.v.err)
	}
	w.shows("Size 200 x 60 in")
}

// TestMemory: a window that gives graphics memory back takes the drawing's
// too, and shows it as it was.
func TestMemory(t *testing.T) {
	w := open(t, "dark", func(context.Context, string, []byte) (*Drawing, error) { return sample(), nil })
	picture := func() []byte {
		w.send(nil)
		m, err := w.c.Image()
		if err != nil {
			t.Fatal(err)
		}
		return m.Pix
	}
	before := picture()
	for range 2 {
		w.v.LetGo()
		if w.v.paint != nil {
			t.Fatal("it keeps its buffers")
		}
		if err := w.v.MakeAgain(); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, picture()) {
			t.Error("the picture is another one")
		}
	}
}

// TestFails: a file that can't be read, and one with nothing in it.
func TestFails(t *testing.T) {
	w := open(t, "dark", func(context.Context, string, []byte) (*Drawing, error) { return nil, errors.New("It is no drawing.") })
	w.shows("Open in another program")
	w = open(t, "dark", give(&Drawing{}))
	w.shows("Size It has no lines")
	w.key('f', 0)
	w.move(Point{})
	w.click(Point{}, 1, false)
}

// TestCancel: reading is told to stop, and what it returns is not shown.
func TestCancel(t *testing.T) {
	var ctx context.Context
	w := open(t, "dark", func(c context.Context, _ string, _ []byte) (*Drawing, error) { ctx = c; return sample(), nil })
	if err := w.v.Close(); err != nil || ctx.Err() == nil {
		t.Error("closing does not stop the reading")
	}
	w.v.scene, w.v.loading = nil, true
	w.send(nil)
	w.press("Cancel")
	if w.v.loading || w.v.err == "" {
		t.Error("it was not cancelled")
	}
}

// TestLarge draws more forms than one buffer takes.
func TestLarge(t *testing.T) {
	d := &Drawing{Layers: []Layer{{Name: "0"}}}
	const n = 1100
	for i := range n {
		var pts []Point
		for j := range 1000 {
			pts = append(pts, Point{float64(j), float64(i) + 0.3*float64(j%2)})
		}
		d.Shapes = append(d.Shapes, Shape{Curves: []Curve{Chain(pts)}})
	}
	w := open(t, "dark", give(d))
	if len(w.v.paint.bufs) != 2 {
		t.Fatalf("%d buffers", len(w.v.paint.bufs))
	}
	w.v.look(camera{Point{500, n - 5}, 50})
	w.send(nil)
	a := w.pixel(Point{500, n - 1})
	if b := w.pixel(Point{500, n - 1.5}); a == b {
		t.Error("the last lines are not drawn")
	}
}

// TestDashes: a dash is where the pattern has it, and a gap shows the ground.
func TestDashes(t *testing.T) {
	d := &Drawing{Layers: []Layer{{Name: "0"}}, Dashes: [][]float64{nil, {6, -3}},
		Shapes: []Shape{{Dash: 1, Curves: []Curve{Line(Point{0, 0}, Point{60, 0})}}, {Dash: 1, Curves: []Curve{Arc(Point{30, 20}, 90/math.Pi/2, 0, 2*math.Pi)}}}}
	w := open(t, "dark", give(d))
	ground := w.pixel(Point{30, 20})
	round := func(s float64) Point { // s along the circle
		r := 90 / math.Pi / 2
		return Point{30 + r*math.Cos(s/r), 20 + r*math.Sin(s/r)}
	}
	for i := range 6 {
		on, off := 9*float64(i)+3, 9*float64(i)+7.5
		if w.pixel(Point{on, 0}) == ground || w.pixel(Point{off, 0}) != ground {
			t.Errorf("dash %d of the line", i)
		}
		if w.pixel(round(on)) == ground || w.pixel(round(off)) != ground {
			t.Errorf("dash %d of the circle", i)
		}
	}
}

// TestFilled: fills show in their place only, under the lines, and go with
// their layer; the panel says what is not as the file has it.
func TestFilled(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, give(fills()))
		w.save("fills-" + theme)
		ground := w.pixel(Point{95, 15})
		for _, x := range []struct {
			p      Point
			filled bool
		}{{Point{5, 15}, true}, {Point{20, 15}, false}, {Point{70, 15}, false}, {Point{170, 15}, true}, {Point{184, 40.5}, true}, {Point{182, 42.6}, false}} {
			if got := w.pixel(x.p) != ground; got != x.filled {
				t.Errorf("%s: at %v it is filled: %v", theme, x.p, got)
			}
		}
		// The dashes of the third one: rows 3 apart, each one further on.
		for row := 1.0; row < 9; row++ {
			for i := range 8 {
				x := 100.0
				for x+1 < 100 || math.Mod(x-row+900, 4.5) > 1e-9 {
					x += 0.5
				}
				x += 4.5 * float64(i)
				if x+4 < 140 && (w.pixel(Point{x + 1.5, 3 * row}) == ground || w.pixel(Point{x + 3.75, 3 * row}) != ground) {
					t.Errorf("%s: row %v, dash %d", theme, row, i)
				}
			}
		}
		w.shows("1 hatch of too many lines: it is filled instead")
		w.press("Hide HATCH")
		if w.pixel(Point{5, 15}) != ground || w.pixel(Point{184, 40.5}) == ground {
			t.Errorf("%s: the layer is hidden, its fills are not", theme)
		}
	}
}

func TestWrapped(t *testing.T) {
	got := wrapped([]string{"one two three", "a"}, 7, func(s string) float32 { return float32(len(s)) })
	if strings.Join(got, "|") != "one two|three|a" {
		t.Errorf("%q", got)
	}
	var b bytes.Buffer
	for range 3 {
		b.WriteString("x")
	}
	if got := wrapped([]string{b.String()}, 1, func(s string) float32 { return float32(len(s)) }); len(got) != 1 {
		t.Errorf("a long word: %q", got)
	}
}
