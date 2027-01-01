//go:build linux || windows

package model

import (
	"context"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

func thin(q Point) [3]float32 { return [3]float32{float32(q.X), float32(q.Y), float32(q.Z)} }

// block is a box with its six faces and twelve edges.
func block(name string, lo, hi Point) Part {
	p := Part{Name: name}
	at := func(i int) Point {
		q := lo
		if i&1 != 0 {
			q.X = hi.X
		}
		if i&2 != 0 {
			q.Y = hi.Y
		}
		if i&4 != 0 {
			q.Z = hi.Z
		}
		return q
	}
	for _, f := range [6][4]int{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}} {
		n := at(f[1]).sub(at(f[0])).cross(at(f[2]).sub(at(f[0]))).unit()
		k := uint32(len(p.Points))
		for _, i := range f {
			p.Points, p.Normals = append(p.Points, thin(at(i))), append(p.Normals, thin(n))
		}
		p.Faces = append(p.Faces, Face{From: len(p.Triangles), To: len(p.Triangles) + 2, Form: Form{Kind: Flat, At: at(f[0]), Dir: n}})
		p.Triangles = append(p.Triangles, [3]uint32{k, k + 1, k + 2}, [3]uint32{k, k + 2, k + 3})
	}
	for i := range 8 {
		for _, bit := range []int{1, 2, 4} {
			if j := i | bit; j != i {
				p.Edges = append(p.Edges, Edge{Points: [][3]float32{thin(at(i)), thin(at(j))}, Form: Form{Kind: Straight, At: at(i), Dir: at(j).sub(at(i)).unit()}})
			}
		}
	}
	return p
}

// rod stands on z = 0.
func rod(name string, c Point, r, h float64) Part {
	p := Part{Name: name, Color: ui.RGB(0xc98a4b)}
	const n = 48
	var low, high [][3]float32
	for i := range n + 1 {
		s, co := math.Sincos(2 * math.Pi * float64(i) / n)
		for _, z := range []float64{0, h} {
			p.Points = append(p.Points, [3]float32{float32(c.X + r*co), float32(c.Y + r*s), float32(z)})
			p.Normals = append(p.Normals, [3]float32{float32(co), float32(s), 0})
		}
		low, high = append(low, p.Points[2*i]), append(high, p.Points[2*i+1])
		if k := uint32(2 * i); i < n {
			p.Triangles = append(p.Triangles, [3]uint32{k, k + 2, k + 3}, [3]uint32{k, k + 3, k + 1})
		}
	}
	z := Point{0, 0, 1}
	p.Faces = []Face{{To: len(p.Triangles), Form: Form{Kind: Cylinder, At: c, Dir: z, Radius: r}}}
	k := uint32(len(p.Points))
	for _, q := range high {
		p.Points, p.Normals = append(p.Points, q), append(p.Normals, [3]float32{0, 0, 1})
	}
	for i := uint32(1); i < n-1; i++ {
		p.Triangles = append(p.Triangles, [3]uint32{k, k + i, k + i + 1})
	}
	top := Point{c.X, c.Y, h}
	p.Faces = append(p.Faces, Face{From: 2 * n, To: len(p.Triangles), Form: Form{Kind: Flat, At: top, Dir: z}})
	p.Edges = []Edge{{Points: low, Form: Form{Kind: Round, At: c, Dir: z, Radius: r}}, {Points: high, Form: Form{Kind: Round, At: top, Dir: z, Radius: r}}}
	return p
}

func sample() *Model {
	// A bare mesh with colours: a pyramid.
	m := Part{Name: "scan", Points: [][3]float32{{60, 0, 0}, {80, 0, 0}, {80, 20, 0}, {60, 20, 0}, {70, 10, 15}},
		Colors:    [][3]uint8{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {255, 255, 0}, {255, 255, 255}},
		Triangles: [][3]uint32{{0, 1, 4}, {1, 2, 4}, {2, 3, 4}, {3, 0, 4}, {0, 2, 1}, {0, 3, 2}}}
	return &Model{Unit: "mm", Parts: []Part{block("block", Point{0, 0, 0}, Point{40, 30, 20}), rod("rod", Point{20, 50, 0}, 8, 25), m}, Missing: []string{"2 parts that are broken"}}
}

// window is a workbench with one model open.
type window struct {
	t *testing.T
	s *workbench.Workbench
	c *workbench.Capture
	v *view
	d string
}

func open(t *testing.T, theme string, read func(context.Context, string, []byte, func(string)) (*Model, error)) *window {
	t.Helper()
	return openWith(t, theme, true, read)
}

// openWith reads the file in the background unless sync is set.
func openWith(t *testing.T, theme string, sync bool, read func(context.Context, string, []byte, func(string)) (*Model, error)) *window {
	t.Helper()
	return openOptions(t, theme, sync, Options{Read: read})
}

func openOptions(t *testing.T, theme string, sync bool, o Options) *window {
	t.Helper()
	w := &window{t: t, d: t.TempDir()}
	if err := os.WriteFile(filepath.Join(w.d, "part.body"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.Name, o.Exts = "model", []string{".body"}
	viewer := Viewer(o)
	make := viewer.New
	viewer.New = func(d workbench.Document) (workbench.DocumentView, error) {
		x, err := make(d)
		w.v = x.(*view)
		return x, err
	}
	w.s = workbench.New(workbench.Options{Name: "tests", Project: w.d, Theme: theme, Sync: sync, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(viewer)}})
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
	w.s.OpenFile(filepath.Join(w.d, "part.body"))
	w.send(nil)
	return w
}

func (w *window) send(mouse []app.MouseEvent, ks ...app.KeyEvent) {
	w.t.Helper()
	if err := w.c.Send(mouse, ks); err != nil {
		w.t.Fatal(err)
	}
}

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

func (w *window) drag(p Point, dx, dy float32, shift bool) {
	x, y := w.at(p)
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, Button: 1, X: x, Y: y, Shift: shift}})
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x + dx, Y: y + dy}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x + dx, Y: y + dy}})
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

func (w *window) shows(names ...string) {
	w.t.Helper()
	for _, name := range names {
		if w.node(name) == nil {
			w.t.Errorf("%q does not show", name)
		}
	}
}

func (w *window) image() *image.RGBA {
	w.t.Helper()
	m, err := w.c.Image()
	if err != nil {
		w.t.Fatal(err)
	}
	return m
}

func (w *window) pixel(p Point) [3]int {
	w.t.Helper()
	x, y := w.at(p)
	c := w.image().RGBAAt(int(x), int(y))
	return [3]int{int(c.R), int(c.G), int(c.B)}
}

// save writes a picture if MODEL_SHOTS names a folder.
func (w *window) save(name string) {
	w.t.Helper()
	if out := os.Getenv("MODEL_SHOTS"); out != "" {
		w.send(nil)
		if err := w.c.Save(filepath.Join(out, name+".png")); err != nil {
			w.t.Fatal(err)
		}
	}
}

func give(m *Model) func(context.Context, string, []byte, func(string)) (*Model, error) {
	return func(context.Context, string, []byte, func(string)) (*Model, error) { return m, nil }
}

// onRod is on the upper edge of the sample's rod, away from its middle.
var onRod = Point{20 + 8*math.Cos(-math.Pi/4), 50 + 8*math.Sin(-math.Pi/4), 25}

// TestView is what a user does with a model.
func TestView(t *testing.T) {
	w := open(t, "dark", give(sample()))
	w.shows("Model", "Size 80 x 58 x 25 mm", "2 parts that are broken", "Hide block", "Hide rod", "Hide scan")
	c := w.image().RGBAAt(int(w.v.rect.X)+100, int(w.v.rect.Y)+20)
	ground := [3]int{int(c.R), int(c.G), int(c.B)}
	top := w.pixel(Point{20, 15, 20})
	if top == ground || top[0] < 60 {
		t.Errorf("the block's top is %v, the ground %v", top, ground)
	}
	if side := w.pixel(Point{40, 15, 10}); side == top {
		t.Errorf("all faces are as light as the other: %v", side)
	}
	if c := w.pixel(Point{20, 50, 25}); c[0] < c[2]+30 {
		t.Errorf("the rod's colour is %v", c)
	}
	w.save("model-dark")

	// A face, and a second one parallel to it.
	w.click(Point{20, 12, 20}, 1, false)
	w.shows("Flat face", "Area about 1200 mm²", "Name block")
	w.click(Point{20, 50, 25}, 1, true)
	w.shows("Distance 5 mm")
	w.save("model-two-dark")
	if s := w.v.Selection(); !strings.Contains(s, "Distance 5 mm") {
		t.Errorf("to a note goes %q", s)
	}
	// An edge, and the axis of the rod.
	w.click(Point{15, 0, 20}, 1, false)
	w.shows("Length 40 mm")
	w.click(Point{40, 0, 8}, 1, false)
	w.shows("Length 20 mm")
	w.click(onRod, 1, true)
	w.shows("Diameter 16 mm", "Centre 20, 50, 25", "Between the axes 53.852 mm")
	w.key(0, app.KeyEscape)
	if len(w.v.sel) != 0 {
		t.Error("Escape leaves the selection")
	}

	// From corner to corner of the block, and to the rod's centre.
	w.key('m', 0)
	w.click(Point{40, 0, 20}, 1, false)
	w.click(Point{0, 0, 20}, 1, false)
	if w.v.stage != 2 || math.Abs(w.v.from.dist(w.v.to)-40) > 1e-9 {
		t.Errorf("measured %v to %v", w.v.from, w.v.to)
	}
	w.save("model-measure-dark")
	w.click(Point{40, 0, 20}, 1, false)
	w.click(onRod, 1, false)
	if w.v.to.dist(Point{20, 50, 25}) > 1e-9 {
		t.Errorf("the rod's centre is %v", w.v.to)
	}
	w.click(Point{70, 10, 15}, 1, false) // the mesh's tip
	if w.v.from.dist(Point{70, 10, 15}) > 1e-9 || w.v.what != "corner" {
		t.Errorf("the tip is %v, %q", w.v.from, w.v.what)
	}
	w.key(0, app.KeyEscape)
	w.key(0, app.KeyEscape)

	// Turning and moving, about what was pressed on.
	was, p := w.v.cam, Point{20, 15, 20}
	x0, y0 := w.at(p)
	w.drag(p, 90, 40, false)
	if x, y := w.at(p); math.Hypot(float64(x-x0), float64(y-y0)) > 1 || w.v.cam.yaw == was.yaw || w.v.cam.pitch == was.pitch {
		t.Errorf("turned from %v to %v: the place went by %g, %g", was, w.v.cam, x-x0, y-y0)
	}
	w.drag(p, 50, 20, true)
	if x, y := w.at(p); math.Abs(float64(x-x0-50)) > 1 || math.Abs(float64(y-y0-20)) > 1 {
		t.Errorf("moved by %g, %g", x-x0, y-y0)
	}
	w.key('5', 0)
	x, y := w.at(Point{0, 0, 0})
	x2, y2 := w.at(Point{40, 0, 0})
	x3, y3 := w.at(Point{0, 30, 0})
	if x2 <= x || math.Abs(float64(y2-y)) > 0.01 || y3 >= y || math.Abs(float64(x3-x)) > 0.01 {
		t.Error("from the top x does not run right and y up")
	}
	w.save("model-top-dark")

	// Parts.
	w.press("Grid") // the pixels below are those of the bare surface
	w.press("Hide block")
	w.shows("Show block", "Shown 68 x 58 x 25 mm")
	if c := w.pixel(Point{20, 12, 20}); c != ground {
		t.Errorf("the block is still there: %v", c)
	}
	w.press("Show all parts")
	w.press("rod")
	w.shows("Size 16 x 16 x 25 mm", "Faces 2")
	w.key('0', 0)
	w.save("model-part-dark")

	w.key('w', 0)
	w.s.SetTheme("light")
	w.send(nil)
	w.save("model-triangles-light")
	w.key('w', 0)
	w.save("model-light")
	n := w.v.paint.draws
	for range 5 {
		w.send(nil)
	}
	if w.v.paint.draws != n {
		t.Error("it draws though nothing changes")
	}
}

// TestApart: parts without their places show one at a time, and nothing is
// said about the whole.
func TestApart(t *testing.T) {
	m := sample()
	m.Apart = "The parts are not in their places."
	w := open(t, "dark", give(m))
	w.shows("The parts are not in their places.", "Size 40 x 30 x 20 mm", "Name block", "Parts 3", "Look at rod")
	if w.node("Size 80 x 58 x 25 mm") != nil || w.node("Hide block") != nil {
		t.Error("it speaks of the whole")
	}
	w.save("model-apart-dark")
	w.click(Point{20, 12, 20}, 1, false)
	w.key('m', 0)
	w.click(Point{40, 0, 20}, 1, false)
	w.press("Look at rod")
	if !slices.Equal(w.v.shows, []bool{false, true, false}) || len(w.v.sel) != 0 || w.v.stage != 0 {
		t.Errorf("after the other part: shows %v, selected %v, measuring %d", w.v.shows, w.v.sel, w.v.stage)
	}
	w.shows("Size 16 x 16 x 25 mm")
	// It fills the view.
	x, y := w.at(Point{20, 50, 12.5})
	if math.Abs(float64(x-w.v.rect.X-w.v.w/2)) > 1 || math.Abs(float64(y-w.v.rect.Y-w.v.h/2)) > 1 {
		t.Error("the part is not in the middle")
	}
	w.key(0, app.KeyPageDown)
	w.key(0, app.KeyPageDown)
	if w.v.one != 2 {
		t.Errorf("PgDown: part %d", w.v.one)
	}
	w.key(0, app.KeyPageUp)
	w.s.SetTheme("light")
	w.send(nil)
	w.save("model-apart-light")

	// The file changed: the same part shows again.
	if err := w.v.Update(nil); err != nil {
		t.Fatal(err)
	}
	if w.v.one != 1 {
		t.Errorf("read again it shows part %d", w.v.one)
	}
}

// TestMemory: what is let go comes back as it was.
func TestMemory(t *testing.T) {
	w := open(t, "dark", give(sample()))
	w.click(Point{20, 12, 20}, 1, false)
	w.send(nil)
	before := w.image()
	for range 2 {
		w.v.LetGo()
		if w.v.paint != nil {
			t.Fatal("it keeps its buffers")
		}
		if err := w.v.MakeAgain(); err != nil {
			t.Fatal(err)
		}
		w.send(nil)
		if after := w.image(); !slices.Equal(before.Pix, after.Pix) {
			t.Error("the picture is another one")
		}
	}
}

// TestSides: for a file whose y points up the front looks along -z.
func TestSides(t *testing.T) {
	for _, up := range []bool{false, true} {
		c := camera{yUp: up, scale: 1}
		if !up {
			c.yaw = -math.Pi / 2
		}
		r, u, b := c.axes()
		want := [3]Point{{1, 0, 0}, {0, 0, 1}, {0, -1, 0}}
		if up {
			want = [3]Point{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
		}
		if r.dist(want[0])+u.dist(want[1])+b.dist(want[2]) > 1e-9 {
			t.Errorf("y up %v: right %v, up %v, back %v", up, r, u, b)
		}
	}
}

// TestCancel: the window goes on while a file is read slowly, and Cancel ends
// the reading.
func TestCancel(t *testing.T) {
	ended := make(chan struct{})
	w := openWith(t, "dark", false, func(ctx context.Context, _ string, _ []byte, say func(string)) (*Model, error) {
		defer close(ended)
		say("Part 1 of 9")
		<-ctx.Done()
		return nil, ctx.Err()
	})
	until := time.Now().Add(20 * time.Second)
	for w.node("Cancel") == nil || w.v == nil || w.v.says == "" {
		if time.Now().After(until) {
			t.Fatal("it does not say that it reads")
		}
		time.Sleep(5 * time.Millisecond)
		w.send(nil)
	}
	w.save("model-reading-dark")
	w.press("Cancel")
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Fatal("the reading goes on")
	}
	for range 5 { // what it answers now changes nothing
		time.Sleep(5 * time.Millisecond)
		w.send(nil)
	}
	w.shows("It was cancelled.")
}

func TestReasons(t *testing.T) {
	w := open(t, "dark", func(context.Context, string, []byte, func(string)) (*Model, error) {
		return nil, errors.New("It is broken.")
	})
	w.shows("The model can't be shown.", "It is broken.", "Open in another program")

	w = open(t, "dark", give(&Model{Units: []string{"mm", "in"}, YUp: true, Note: "It is used twice.", Parts: []Part{block("", Point{0, 0, 0}, Point{1, 2, 3})}}))
	w.shows("It is used twice.", "Hide Part 1", "Unit The file names no unit", "Size 1 x 2 x 3")
	w.press("The numbers are in")
	w.shows("Size 1 x 2 x 3 in")
	w.save("model-note-dark")
}

// TestBroken: what a reader gives is not trusted.
func TestBroken(t *testing.T) {
	good := func() *Model { return &Model{Parts: []Part{block("a", Point{}, Point{1, 1, 1})}} }
	if _, err := newScene(good()); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(p *Part){
		"a corner that is not there": func(p *Part) { p.Triangles[3][1] = 1000 },
		"too few normals":            func(p *Part) { p.Normals = p.Normals[:3] },
		"too few colours":            func(p *Part) { p.Colors = [][3]uint8{{1, 2, 3}} },
		"no number":                  func(p *Part) { p.Points[2][1] = float32(math.NaN()) },
		"faces with a gap":           func(p *Part) { p.Faces[1].From++ },
		"faces past the end":         func(p *Part) { p.Faces[5].To += 9 },
		"faces that leave some out":  func(p *Part) { p.Faces = p.Faces[:4] },
		"ends that are not its own":  func(p *Part) { p.Ends = [2]Point{{0, 0, 0}, {2, 1, 1}} },
		"ends that are no numbers":   func(p *Part) { p.Ends[1].X = math.NaN() },
		"an edge far away":           func(p *Part) { p.Edges[0].Points[1][0] = float32(math.Inf(1)) },
	} {
		m := good()
		spoil(&m.Parts[0])
		if _, err := newScene(m); err == nil {
			t.Errorf("%s: it is taken", name)
		}
	}
	m := good()
	m.Parts[0].Ends = [2]Point{{-0.001, 0, 0}, {1, 1, 1.001}}
	if s, err := newScene(m); err != nil || s.box != (box{m.Parts[0].Ends[0], m.Parts[0].Ends[1]}) {
		t.Errorf("exact ends: %v, %v", s, err)
	}
	m = good()
	m.Parts[0].Triangles = make([][3]uint32, maxTriangles+1)
	m.Parts[0].Faces = nil
	if _, err := newScene(m); !errors.Is(err, ErrMany) {
		t.Errorf("too many triangles: %v", err)
	}
	// Nothing at all, and an edge without a length, are no fault.
	for _, m := range []*Model{{}, {Apart: "Apart."}, {Parts: []Part{{Name: "empty"}, {Edges: []Edge{{Points: [][3]float32{{1, 1, 1}}}, {}}}}}} {
		w := open(t, "light", give(m))
		x, y := w.v.rect.X+w.v.w/2, w.v.rect.Y+w.v.h/2
		for range 2 {
			w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, Button: 1, X: x, Y: y}, {Kind: app.MouseUp, Button: 1, X: x, Y: y}})
			w.key('m', 0)
			w.key('5', 0)
			w.key(0, app.KeyPageDown)
		}
	}
}

// TestRelate: what two forms are to each other.
func TestRelate(t *testing.T) {
	z, x := Point{0, 0, 1}, Point{1, 0, 0}
	slant := Point{math.Sin(math.Pi / 6), 0, math.Cos(math.Pi / 6)}
	for _, c := range []struct {
		name  string
		a, b  Form
		of    string
		d     float64
		angle float64 // -1: none
	}{
		{"parallel faces", Form{Kind: Flat, Dir: z}, Form{Kind: Flat, At: Point{3, 4, -7}, Dir: z.mul(-1)}, "Distance", 7, -1},
		{"faces at 30°", Form{Kind: Flat, Dir: z}, Form{Kind: Flat, Dir: slant}, "", 0, math.Pi / 6},
		{"two holes", Form{Kind: Cylinder, Dir: z}, Form{Kind: Cylinder, At: Point{3, 4, 50}, Dir: z}, "Between the axes", 5, -1},
		{"crossing axes", Form{Kind: Cylinder, Dir: z}, Form{Kind: Cylinder, At: Point{1, 6, 2}, Dir: x}, "Between the axes", 6, math.Pi / 2},
		{"a hole and a side", Form{Kind: Cylinder, At: Point{5, 0, 0}, Dir: z}, Form{Kind: Flat, Dir: x}, "Axis to the plane", 5, -1},
		{"an edge and a face", Form{Kind: Straight, Dir: slant}, Form{Kind: Flat, Dir: z}, "", 0, math.Pi / 3},
		{"two circles", Form{Kind: Round, Dir: z}, Form{Kind: Round, At: Point{3, 4, 12}, Dir: z}, "Between the centres", 13, -1},
		{"a ball over a face", Form{Kind: Sphere, At: Point{9, 9, 4}}, Form{Kind: Flat, Dir: z}, "Centre to the plane", 4, -1},
		{"a free face", Form{}, Form{Kind: Flat, Dir: z}, "", 0, -1},
	} {
		for _, turned := range []bool{false, true} {
			if turned {
				c.a, c.b = c.b, c.a
			}
			r := relate(c.a, c.b)
			if r.of != c.of || math.Abs(r.distance-c.d) > 1e-9 || r.angled != (c.angle >= 0) || r.angled && math.Abs(r.angle-c.angle) > 1e-9 {
				t.Errorf("%s (turned: %v): %+v", c.name, turned, r)
			}
		}
	}
}
