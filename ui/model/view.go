package model

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Options are for a Viewer.
type Options struct {
	Name string   // what it shows, in a sentence: "model"
	Exts []string // ".ply"
	// Limit is how large a file may be; 0 is 64 MB.
	Limit int64
	// Read makes a model of a file. It is called on a goroutine of its own
	// and is to give up when ctx ends. say tells the user how far it is. An
	// error is shown as it is, so it is to be a sentence.
	Read func(ctx context.Context, path string, data []byte, say func(string)) (*Model, error)
	// Opened gets each tab as it opens, before its file was read. May be nil.
	Opened func(*Tab)
}

// Viewer shows such files in the tabs of workbench.FileTool.
func Viewer(o Options) workbench.Viewer {
	return workbench.Viewer{Name: o.Name, Exts: o.Exts, Own: true, Limit: o.Limit, Scene3D: true,
		New: func(d workbench.Document) (workbench.DocumentView, error) {
			v := &view{o: o, ctx: d.Context, s: d.Shell, path: d.Path, panel: true, edges: true, hidden: map[string]bool{}, closed: map[string]bool{}, step: -1, home: true}
			if v.tab = (&Tab{v: v}); o.Opened != nil {
				o.Opened(v.tab)
			}
			return v, v.Update(d.Data)
		}}
}

func init() {
	for name, body := range map[string]string{
		"model-fit":     `<path d="M3.500 7V3.500H7M13 3.500H16.500V7M16.500 13V16.500H13M7 16.500H3.500V13M10 6.500L13.500 8.500V12L10 14L6.500 12V8.500Z"/>`,
		"model-views":   `<path d="M10 3L16.500 6.500V13.500L10 17L3.500 13.500V6.500ZM3.500 6.500L10 10L16.500 6.500M10 10V17"/>`,
		"model-edges":   `<path d="M10 3L16.500 6.500V13.500L10 17L3.500 13.500V6.500Z"/>`,
		"model-grid":    `<path d="M6 5H14L17.500 15.500H2.500ZM8.700 5L7.500 15.500M11.300 5L12.500 15.500M5 8H15M3.900 11.500H16.100"/>`,
		"model-wire":    `<path d="M3 4L17 4L10 16ZM6.500 10L13.500 10L10 4Z"/>`,
		"model-section": `<path d="M3.500 6.500L8 4V13.500L3.500 16ZM8 4H12.500L16.500 6.500V13L12 16H3.500M8 13.500H16M3.500 9.500L8 7M3.500 13L8 10.500"/>`,
		"model-xray":    `<path d="M10 3L16.500 6.500V13.500L10 17L3.500 13.500V6.500ZM3.500 6.500L10 10L16.500 6.500M10 10V17M3.500 13.500L10 10.500L16.500 13.500"/>`,
		"model-measure": `<path d="M2.500 7H17.500V13H2.500ZM5.500 7V9.500M8.500 7V10.500M11.500 7V9.500M14.500 7V10.500"/>`,
		"model-panel":   `<path d="M3 4H17V16H3ZM12 4V16"/>`,
		"model-eye":     `<path d="M2.500 10C5 5.800 15 5.800 17.500 10C15 14.200 5 14.200 2.500 10Z"/><circle cx="10" cy="10" r="2"/>`,
		"model-hidden":  `<path d="M2.500 10C5 5.800 15 5.800 17.500 10C15 14.200 5 14.200 2.500 10ZM4 16L16 4"/>`,
	} {
		if err := workbench.RegisterIcon(name, body); err != nil {
			panic(err)
		}
	}
}

const (
	panelW  = 250
	rowH    = 24
	reach   = 6    // pixels to an edge under the pointer
	maxRows = 1000 // parts in the list
)

// view is a model in a tab.
type view struct {
	o    Options
	ctx  workbench.Context
	s    *workbench.Workbench
	path string
	of   *Picture // nil in a tab of its own
	tab  *Tab     // nil in a Picture

	stop    context.CancelFunc
	turn    int // of reading
	loading bool
	says    string // how far reading is
	err     string
	scene   *scene
	shows   []bool          // by part
	pale    []bool          // the same, nil for none
	hidden  map[string]bool // what the user has switched, by number and name
	unit    string          // that the user has chosen
	one     int             // the part that shows of a model whose parts are apart
	seen    box             // of the parts that show
	tree    []node
	closed  map[string]bool // groups that the user has opened or closed

	paint   *painter
	rest    *time.Timer // gives back what only drawing needs
	noGPU   string
	fresh   bool   // the scene is not on the GPU yet
	packing *scene // is made ready for it again
	dirty   bool   // the picture is not as it should be
	marked  bool   // what is drawn over it is
	colors  workbench.Colors

	cam  camera
	fits camera // the last that fitted the model
	home bool   // the first look at it is to come
	fit  bool   // it is to be made to fit
	w, h float32
	box  *ui.DivEl
	rect ui.Rect

	x, y   float32
	inside bool
	press  int
	px, py float32
	moved  bool
	add    bool // Ctrl was down
	pan    bool // Shift was
	pivot  Point

	hover   ref
	over    bool
	sel     []ref         // at most two, or the parts of a group
	places  map[ref]Point // where they were clicked
	step    int           // that is selected, -1 for none
	sect    sectioner
	capped  bool // the painter has what closes the cut
	xray    bool
	measure bool
	stage   int // 1: from is set; 2: to is, too
	from    Point
	to      Point
	what    string // that the pointer is on

	// Of a Picture: the colours over the model, the signs beside it, and the
	// view cube.
	coats   []Paint
	coated  bool // they are on the graphics card
	pins    []pin
	pinsFor camera // that they were looked up for
	pinsIn  [2]float32
	settled int // the pin to go on with
	cube    cube

	edges, wire bool
	grid        bool // the picture has the ground
	panel       bool
	scroll      ui.ScrollState
}

// Update reads the file's new contents. What is seen stays until they are
// there.
func (v *view) Update(data []byte) error {
	if v.stop != nil {
		v.stop()
	}
	ctx, stop := context.WithCancel(context.Background())
	v.stop, v.loading, v.err, v.says = stop, true, "", ""
	v.turn++
	turn, path := v.turn, v.path
	say := func(s string) {
		v.s.Post(func() {
			if v.turn == turn && v.loading {
				v.says = s
				v.s.Redraw()
			}
		})
	}
	v.s.Background(func() func() {
		m, err := v.o.Read(ctx, path, data, say)
		data = nil
		var sc *scene
		if err == nil {
			sc, err = newScene(m)
		}
		return func() {
			if v.turn == turn {
				v.loading = false
				v.show(sc, err)
				if v.tab != nil && v.tab.OnRead != nil {
					v.tab.OnRead()
				}
			}
			stop()
		}
	})
	return nil
}

func (v *view) cancel() {
	v.turn++
	v.stop()
	v.loading, v.err = false, "It was cancelled."
	v.s.Redraw()
}

// key names a part, also after the file was read again.
func (v *view) key(i int) string { return strconv.Itoa(i) + " " + v.scene.m.Parts[i].Name }

func (v *view) show(sc *scene, err error) {
	if err != nil {
		v.err = err.Error()
		v.s.Redraw()
		return
	}
	was := ""
	if v.scene != nil && v.apart() && v.one < len(v.scene.parts) {
		was = v.key(v.one)
	}
	v.scene, v.fresh = sc, true
	v.sel, v.places, v.step, v.over, v.stage, v.one = nil, nil, -1, false, 0, 0
	v.tree, sc.clear = sc.m.tree(), v.xray
	v.coats, v.coated, v.pins = nil, false, nil
	v.shows, v.pale = make([]bool, len(sc.m.Parts)), nil
	for i := range sc.m.Parts {
		hidden, set := v.hidden[v.key(i)]
		v.shows[i] = !hidden && (set || !sc.m.Parts[i].Hidden)
		if was != "" && v.key(i) == was {
			v.one = i
		}
	}
	if v.apart() {
		for i := range v.shows {
			v.shows[i] = i == v.one
		}
	}
	v.cam.yUp = sc.m.YUp
	v.seen = v.shownBox()
	v.section()
}

// apart reports whether the parts show one at a time.
func (v *view) apart() bool { return v.scene.m.Apart != "" && len(v.scene.parts) > 0 }

// turnPage shows another part of a model whose parts are apart.
func (v *view) turnPage(i int) {
	if i < 0 || i >= len(v.shows) || i == v.one {
		return
	}
	v.shows[v.one], v.shows[i], v.one = false, true, i
	v.sel, v.places, v.over, v.stage, v.what = nil, nil, false, 0, ""
	v.seen = v.shownBox()
	v.fitAll()
	v.section()
	v.picked()
}

func (v *view) Close() error {
	v.turn++
	v.stop()
	v.awake()
	v.dropCube()
	if v.paint != nil {
		v.paint.release()
		v.paint = nil
	}
	v.scene = nil
	if v.tab != nil && v.tab.OnClose != nil {
		v.tab.OnClose()
	}
	return nil
}

// LetGo gives back what is in graphics memory; the next frame that shows the
// model makes it again, so a model out of sight holds nothing.
func (v *view) LetGo() {
	v.awake()
	v.dropCube()
	if v.paint != nil {
		v.paint.release()
		v.paint = nil
	}
}

// still is how long the picture has to stay as it is before the view gives back
// what it was drawn in, which is several times as large.
const still = 3 * time.Second

func (v *view) rests() {
	v.awake()
	p := v.paint
	v.rest = time.AfterFunc(still, func() {
		v.s.Post(func() {
			if v.paint == p { // and was not released
				p.rest()
			}
		})
	})
}

func (v *view) awake() {
	if v.rest != nil {
		v.rest.Stop()
	}
}

func (v *view) MakeAgain() error {
	v.touch()
	return nil
}

// touch draws the picture again.
func (v *view) touch() {
	v.dirty, v.marked = true, false
	v.s.Redraw()
}

// ---- the camera -------------------------------------------------------------

func (v *view) shownBox() box {
	b := noBox
	for i := range v.scene.parts {
		if v.shows[i] {
			b = b.union(v.scene.parts[i].box)
		}
	}
	if b.empty() {
		b = v.scene.box
	}
	if b.empty() {
		b = box{}
	}
	return b
}

// room is the box that the view stays at: of the whole model, unless its
// parts are apart.
func (v *view) room() box {
	if v.apart() {
		return v.seen
	}
	return v.scene.box
}

func (v *view) limits() (lo, hi float64) {
	r := max(v.room().radius(), 1e-12)
	return 10 / r, 1e6 / r
}

func (v *view) look(c camera) {
	lo, hi := v.limits()
	c.scale = min(max(c.scale, lo), hi)
	if b := v.room(); !b.empty() { // it can't be lost
		d := c.center.sub(b.center())
		if l, most := d.len(), 1.5*b.radius(); l > most {
			c.center = b.center().add(d.mul(most / l))
		}
	}
	v.cam = c
	v.dirty = true
	if v.of != nil {
		v.of.follow(c)
	}
	v.s.Redraw()
}

// fitAll shows all that is not hidden, from where the viewer is.
func (v *view) fitAll() {
	if v.scene == nil || v.w < 2 || v.h < 2 {
		v.fit = true
		v.s.Redraw()
		return
	}
	v.fit = false
	b := v.shownBox()
	c := v.cam
	r, u, _ := c.axes()
	half := b.size().mul(0.5)
	across := func(d Point) float64 {
		return max(math.Abs(d.X)*half.X+math.Abs(d.Y)*half.Y+math.Abs(d.Z)*half.Z, 1e-12)
	}
	c.center = b.center()
	c.scale = min(float64(v.w)/2/across(r), float64(v.h)/2/across(u)) / 1.12
	v.look(c)
	v.fits = v.cam
}

// whole reports whether the model is seen as it was fitted: the user has not
// moved it since.
func (v *view) whole() bool { return v.home || v.fit || v.w >= 2 && v.cam == v.fits }

// turnTo looks from a side; both angles are in degrees, 0 is the front.
func (v *view) turnTo(yaw, pitch float64) {
	if !v.cam.yUp {
		yaw -= 90
	}
	v.cam.yaw, v.cam.pitch = yaw*math.Pi/180, pitch*math.Pi/180
	v.fitAll()
}

var sides = []struct {
	name, key  string
	yaw, pitch float64
}{{"Corner", "0", 35, 28}, {"Front", "1", 0, 0}, {"Back", "2", 180, 0}, {"Right", "3", 90, 0}, {"Left", "4", -90, 0}, {"Top", "5", 0, 90}, {"Bottom", "6", 0, -90}}

func (v *view) zoom(k float64, x, y float32) {
	v.cube.turns = false
	c := v.cam
	lo, hi := v.limits()
	r, u, _ := c.axes()
	dx, dy := float64(x-v.w/2), -float64(y-v.h/2)
	at := c.center.add(r.mul(dx / c.scale)).add(u.mul(dy / c.scale))
	c.scale = min(max(c.scale*k, lo), hi)
	c.center = at.sub(r.mul(dx / c.scale)).sub(u.mul(dy / c.scale))
	v.look(c)
}

func (v *view) slide(dx, dy float32) {
	c := v.cam
	r, u, _ := c.axes()
	c.center = c.center.sub(r.mul(float64(dx) / c.scale)).add(u.mul(float64(dy) / c.scale))
	v.look(c)
}

// turnBy turns about the pivot, which stays where it is on the screen.
func (v *view) turnBy(dx, dy float32) {
	c := v.cam
	r, u, _ := c.axes()
	d := v.pivot.sub(c.center)
	x, y := d.dot(r), d.dot(u)
	c.yaw = math.Remainder(c.yaw-float64(dx)*0.008, 2*math.Pi)
	c.pitch = min(max(c.pitch+float64(dy)*0.008, -math.Pi/2), math.Pi/2)
	r, u, _ = c.axes()
	c.center = v.pivot.sub(r.mul(x)).sub(u.mul(y))
	v.look(c)
}

// ---- drawing ----------------------------------------------------------------

// packed reports whether the scene is ready to be sent to the graphics card. One
// that has been there is packed again: a small one at once, so that its picture
// does not go for a moment, and a large one beside the window.
func (v *view) packed() bool {
	s := v.scene
	switch {
	case v.packing == s:
		return false
	case !s.sent:
		return true
	case s.triangles <= 100_000:
		s.build()
		s.sent = false
		return true
	}
	v.packing = s
	v.s.Background(func() func() {
		s.build()
		return func() {
			if s.sent = false; v.packing == s {
				v.packing = nil
			}
			v.s.Redraw()
		}
	})
	return false
}

// Encode3D draws the picture anew if something has changed.
func (v *view) Encode3D(enc *gpu.CommandEncoder) error {
	if v.scene == nil || v.box == nil || v.noGPU != "" || v.ctx.App == nil || v.ctx.App.Device == nil {
		return nil
	}
	rect := v.box.Rect()
	if rect.W < 1 || rect.H < 1 {
		return nil
	}
	fail := func(err error) error {
		v.noGPU = err.Error()
		v.s.Redraw()
		return nil
	}
	if v.paint == nil {
		p, err := newPainter(v.ctx.App.Device, v.ctx.App.R2)
		if err != nil {
			return fail(err)
		}
		v.paint, v.fresh = p, true
	}
	if v.rect = rect; rect.W != v.w || rect.H != v.h {
		v.fit = v.whole() // what was seen whole stays so
		v.w, v.h, v.dirty = rect.W, rect.H, true
	}
	if v.home {
		v.home = false
		v.turnTo(sides[0].yaw, sides[0].pitch)
	}
	if v.fit {
		v.fitAll()
	}
	v.ease()
	k := float64(v.ctx.App.R2.Scale())
	if fresh, err := v.paint.resize(int(math.Round(float64(rect.W)*k)), int(math.Round(float64(rect.H)*k))); err != nil {
		return fail(err)
	} else if fresh {
		v.dirty = true
	}
	c := v.s.Colors()
	if v.fresh {
		if !v.packed() {
			return nil
		}
		done, err := v.paint.send(v.scene)
		if err != nil {
			return fail(err)
		}
		if !done { // what was seen before stays until it is
			v.s.Redraw()
			return nil
		}
		v.fresh, v.dirty, v.marked, v.coated, v.capped = false, true, false, false, false
	}
	if c != v.colors {
		v.colors, v.dirty = c, true
	}
	if on := v.s.Switch(gridSwitch, true); on != v.grid { // perhaps in another tab
		v.grid, v.dirty = on, true
	}
	if !v.dirty {
		return nil
	}
	v.dirty = false
	v.drawCube(enc)
	if !v.coated {
		v.coated = true
		v.paint.setCoats(v.scene, v.coats, v.shows)
	}
	if !v.marked {
		v.marked = true
		v.paint.mark(&v.paint.sel, v.scene, viewSel, v.sel)
		var over []ref
		if v.over && !slices.Contains(v.sel, v.hover) && (v.hover.face >= 0 || v.hover.edge >= 0) {
			over = []ref{v.hover}
		}
		v.paint.mark(&v.paint.hover, v.scene, viewHover, over)
	}
	if !v.capped {
		v.capped = true
		v.paint.setCaps(v.scene)
	}
	accent := c.Accent
	if v.of != nil && v.of.Mark.A > 0 {
		accent = v.of.Mark
	}
	v.paint.draw(enc, v.scene, v.cam, k, v.shows, v.pale, look{ground: c.Panel, body: bodyColor, ink: ink(c), bare: c.Muted, accent: accent, edges: v.edges, wire: v.wire, xray: v.xray, cut: v.scene.cut.plane(), grid: v.ground(k)})
	v.rests()
	return nil
}

// bodyColor is that of a part without its own.
var bodyColor = ui.RGB(0xb4bac4)

// ink is the colour of edges: they have to be seen on the bodies.
func ink(c workbench.Colors) ui.RGBA {
	if c.Panel.R+c.Panel.G+c.Panel.B > 1.5 {
		return ui.RGB(0x23272e)
	}
	return ui.RGB(0x0c0e11)
}

func (v *view) draw(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if v.scene == nil || v.paint == nil || v.paint.img == nil {
		return
	}
	k := r.Scale() // the picture's pixels fall on the screen's
	x, y := float32(math.Round(float64(rect.X*k)))/k, float32(math.Round(float64(rect.Y*k)))/k
	r.DrawImagePremul(v.paint.img, x, y, float32(v.paint.w)/k, float32(v.paint.h)/k, ui.RGBA{R: 1, G: 1, B: 1, A: 1})
	if f == nil {
		return
	}
	r.PushClip(rect.X, rect.Y, rect.W, rect.H)
	defer r.PopClip()
	v.drawAxes(r, f, rect)
	v.drawGroundText(r, f, rect)
	v.showCube(r)
	v.drawPins(r, f, rect)
	switch {
	case v.stage > 0:
		what := v.what
		if v.stage == 2 {
			what = ""
		}
		x0, y0 := v.cam.toScreen(v.from, v.w, v.h)
		if v.stage == 1 && v.what == "" { // the pointer is beside the model
			v.drawEnd(r, rect.X+x0, rect.Y+y0)
			return
		}
		x1, y1 := v.cam.toScreen(v.to, v.w, v.h)
		var l render.Path
		l.MoveTo(rect.X+x0, rect.Y+y0)
		l.LineTo(rect.X+x1, rect.Y+y1)
		r.StrokePathAA(&l, 1.5, v.colors.Accent)
		v.drawEnd(r, rect.X+x0, rect.Y+y0)
		v.drawEnd(r, rect.X+x1, rect.Y+y1)
		v.note(r, f, rect, x1, y1, strings.TrimSpace(v.way(v.from, v.to)+"   "+what))
	case v.measure && v.inside && v.what != "":
		x, y := v.cam.toScreen(v.to, v.w, v.h)
		v.drawEnd(r, rect.X+x, rect.Y+y)
		v.note(r, f, rect, x, y, v.what)
	}
}

// drawAxes shows which way x, y and z point, in the corner.
func (v *view) drawAxes(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if v.w < 200 || v.h < 160 {
		return
	}
	right, up, back := v.cam.axes()
	type axis struct {
		d     Point
		name  string
		color ui.RGBA
	}
	l := []axis{{Point{1, 0, 0}, "x", v.colors.Red}, {Point{0, 1, 0}, "y", v.colors.Green}, {Point{0, 0, 1}, "z", v.colors.Accent}}
	slices.SortFunc(l, func(a, b axis) int { // the farthest first
		switch x, y := a.d.dot(back), b.d.dot(back); {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	ox, oy := rect.X+38, rect.Y+rect.H-38
	for _, a := range l {
		x, y := float32(a.d.dot(right)), -float32(a.d.dot(up))
		var p render.Path
		p.MoveTo(ox, oy)
		p.LineTo(ox+x*20, oy+y*20)
		r.StrokePathAA(&p, 1.6, a.color)
		w, h := r.MeasureTextSize(f, a.name, 11)
		r.DrawTextSize(f, ox+x*28-w/2, oy+y*28-h/2, a.name, v.colors.Muted, 11)
	}
}

func (v *view) drawEnd(r *render.Renderer2D, x, y float32) {
	r.Quad(x-3.5, y-3.5, 7, 7, v.colors.Panel, 3.5, 1.5, v.colors.Accent)
}

// note writes something beside a place of the picture.
func (v *view) note(r *render.Renderer2D, f *render.Font, rect ui.Rect, x, y float32, s string) {
	tw, th := r.MeasureTextSize(f, s, 13)
	x, y = rect.X+max(min(x+14, v.w-tw-16), 8), rect.Y+max(min(y+14, v.h-th-10), 8)
	c := v.colors
	r.Quad(x-6, y-4, tw+12, th+8, c.Popup, 5, 1, c.PopupLine)
	r.DrawTextSize(f, x, y, s, c.Text, 13)
}

// ---- the pointer ------------------------------------------------------------

func (v *view) has(x, y float32) bool {
	r := v.rect
	return x >= r.X && y >= r.Y && x < r.X+r.W && y < r.Y+r.H
}

// Frame gets the window's pointer.
func (v *view) Frame(_ float32, mouse []app.MouseEvent) {
	if v.scene == nil || v.box == nil {
		return
	}
	// Several moves in a frame are looked up once: a large model takes a while.
	looked := true
	for _, m := range mouse {
		switch m.Kind {
		case app.MouseMove:
			dx, dy := m.X-v.x, m.Y-v.y
			v.x, v.y = m.X, m.Y
			if v.press != 0 {
				v.drag(dx, dy)
			} else {
				looked = false
			}
		case app.MouseScroll:
			if v.has(v.x, v.y) {
				v.zoom(math.Exp(-float64(m.ScrollY)/500), v.x-v.rect.X, v.y-v.rect.Y)
			}
		case app.MouseDown:
			if v.has(m.X, m.Y) && v.press == 0 {
				v.x, v.y = m.X, m.Y
				v.press, v.px, v.py, v.moved, v.add, v.pan = m.Button, m.X, m.Y, false, m.Ctrl, m.Shift || m.Button == 2
				v.cube.down = m.Button == 1 && v.onCube(m.X, m.Y)
			}
		case app.MouseUp:
			if v.press == 0 || m.Button != v.press {
				continue
			}
			v.x, v.y, v.press = m.X, m.Y, 0
			switch {
			case v.moved:
			case v.cube.down:
				v.tapCube(m.X, m.Y)
			default:
				v.click(m.Button)
			}
		case app.MouseCancel:
			v.press = 0
		}
	}
	if !looked && v.press == 0 {
		v.move()
	}
}

// under is the ray under the pointer, and how near to it an edge counts.
func (v *view) under() (ray, float64) {
	return v.cam.ray(v.x-v.rect.X, v.y-v.rect.Y, v.w, v.h, v.scene.box), reach / v.cam.scale
}

func (v *view) drag(dx, dy float32) {
	if !v.moved {
		if math.Hypot(float64(v.x-v.px), float64(v.y-v.py)) <= 4 {
			return
		}
		v.moved = true
		dx, dy = v.x-v.px, v.y-v.py
		// It turns about what was pressed on, or about its middle.
		v.pivot = v.shownBox().center()
		v.cube.turns = false
		if v.cube.down { // the cube turns it where it is
			v.pivot, v.pan = v.cam.center, false
			v.turnBy(dx, dy)
			return
		}
		r := v.cam.ray(v.px-v.rect.X, v.py-v.rect.Y, v.w, v.h, v.scene.box)
		if h, ok := v.scene.surface(r, v.shows); ok {
			v.pivot = h.at
		}
	}
	if v.pan {
		v.slide(dx, dy)
	} else {
		v.turnBy(dx, dy)
	}
}

func (v *view) move() {
	was := v.inside
	v.hoverCube(v.x, v.y)
	if v.inside = v.has(v.x, v.y) && !v.onCube(v.x, v.y) && v.pinAt(v.x, v.y) == nil; !v.inside {
		if v.over || was {
			v.over = false
			if v.stage != 2 {
				v.what = ""
			}
			v.touch()
		}
		return
	}
	r, near := v.under()
	if v.measure {
		if v.stage != 2 {
			v.to, v.what, _ = v.scene.snap(r, near, v.shows)
		}
		v.s.Redraw()
		return
	}
	h, ok := v.scene.pick(r, near, v.shows)
	if ok != v.over || ok && h.ref != v.hover {
		v.hover, v.over = h.ref, ok
		v.touch()
	}
}

func (v *view) click(button int) {
	r, near := v.under()
	switch {
	case button == 3:
		v.menu()
	case button != 1:
	case v.measure:
		p, what, ok := v.scene.snap(r, near, v.shows)
		if !ok {
			return
		}
		if v.to, v.what = p, what; v.stage == 1 {
			v.stage = 2
		} else {
			v.from, v.stage = p, 1
		}
		v.s.Redraw()
	default:
		if v.of != nil { // the marks are not the user's to choose
			if p := v.pinAt(v.x, v.y); p != nil {
				if v.of.OnPin != nil {
					v.of.OnPin(p.ID)
				}
				return
			}
			if v.of.Take != nil && v.of.Take(v.x, v.y) {
				return
			}
			part, face := -1, -1
			if h, ok := v.scene.surface(r, v.shows); ok {
				part, face = int(h.part), int(h.face)
			}
			if v.of.OnPick != nil {
				v.of.OnPick(part, face)
			}
			return
		}
		h, ok := v.scene.pick(r, near, v.shows)
		if !ok {
			if !v.add {
				v.unselect()
			}
			return
		}
		if v.places == nil {
			v.places = map[ref]Point{}
		}
		v.places[h.ref] = h.at
		v.choose(h.ref, v.add)
	}
}

func (v *view) unselect() {
	if len(v.sel) > 0 || v.step >= 0 {
		v.sel, v.places, v.step = nil, nil, -1
		v.picked()
		v.touch()
	}
}

func (v *view) choose(r ref, add bool) {
	defer v.picked()
	v.step = -1
	i := slices.Index(v.sel, r)
	switch {
	case add && i >= 0:
		v.sel = slices.Delete(slices.Clone(v.sel), i, i+1)
	case add && len(v.sel) > 0:
		v.sel = []ref{v.sel[0], r}
	default:
		v.sel = []ref{r}
	}
	v.touch()
}

func (v *view) toggleMeasure() {
	v.unselect()
	v.measure, v.stage, v.over, v.what = !v.measure, 0, false, ""
	v.touch()
}

func (v *view) toggleEdges() { v.edges = !v.edges; v.touch() }
func (v *view) toggleWire()  { v.wire = !v.wire; v.touch() }

func (v *view) viewItems() (out []workbench.MenuItem) {
	for _, s := range sides {
		out = append(out, workbench.MenuItem{Label: s.name, Keys: s.key, Run: func() { v.turnTo(s.yaw, s.pitch) }})
	}
	return out
}

func (v *view) menu() {
	items := []workbench.MenuItem{{Label: "Fit", Keys: "F", Run: v.fitAll}, {Label: "Edges", Keys: "E", Checked: v.edges, Run: v.toggleEdges},
		{Label: "Triangles", Keys: "W", Checked: v.wire, Run: v.toggleWire}, {Label: "Grid", Keys: "G", Checked: v.s.Switch(gridSwitch, true), Run: v.toggleGrid}, {Label: "Measure", Keys: "M", Checked: v.measure, Run: v.toggleMeasure},
		{Label: "Section", Keys: "S", Checked: v.sect.on, Run: v.toggleSection}, {Label: "X-ray", Keys: "X", Checked: v.xray, Run: v.toggleXray}, {}}
	items = append(items, v.viewItems()...)
	if v.of != nil {
		items = slices.DeleteFunc(items, func(m workbench.MenuItem) bool {
			return m.Label == "Measure" || m.Label == "Section" || m.Label == "X-ray"
		})
		if v.of.Menu != nil {
			if own := v.of.Menu(); len(own) > 0 {
				items = append(append(own, workbench.MenuItem{}), items...)
			}
		}
		v.s.OpenMenu(v.x, v.y, items)
		return
	}
	r, near := v.under()
	if v.tab.Menu != nil {
		if own := v.tab.Menu(); len(own) > 0 {
			items = append(append(own, workbench.MenuItem{}), items...)
		}
	}
	if v.apart() {
		if len(v.shows) > 1 {
			items = append(items, workbench.MenuItem{}, workbench.MenuItem{Label: "Next part", Keys: "PgDown", Disabled: v.one+1 >= len(v.shows), Run: func() { v.turnPage(v.one + 1) }},
				workbench.MenuItem{Label: "Part before", Keys: "PgUp", Disabled: v.one == 0, Run: func() { v.turnPage(v.one - 1) }})
		}
		v.s.OpenMenu(v.x, v.y, items)
		return
	}
	if h, ok := v.scene.pick(r, near, v.shows); ok && len(v.scene.parts) > 1 {
		i := int(h.part)
		items = append(items, workbench.MenuItem{}, workbench.MenuItem{Label: "Show only " + v.name(i), Run: func() { v.only(i) }},
			workbench.MenuItem{Label: "Hide " + v.name(i), Run: func() { v.switchPart(i) }})
	}
	if slices.Contains(v.shows, false) {
		items = append(items, workbench.MenuItem{Label: "Show all parts", Run: v.all})
	}
	v.s.OpenMenu(v.x, v.y, items)
}

// HandleKey: F to fit, the digits to look from a side, M to measure, S to cut, E,
// W, G and X for edges, triangles, the grid and X-ray, + and -, the arrows to
// turn, Escape.
func (v *view) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down || ev.Ctrl || ev.Alt || v.scene == nil {
		return false
	}
	const step = 15 * math.Pi / 180 / 0.008
	turn := func(dx, dy float32) { v.pivot = v.shownBox().center(); v.turnBy(dx, dy) }
	switch ev.Key {
	case app.KeyLeft:
		turn(-step, 0)
	case app.KeyRight:
		turn(step, 0)
	case app.KeyUp:
		turn(0, -step)
	case app.KeyDown:
		turn(0, step)
	case app.KeyPageUp, app.KeyPageDown:
		if !v.apart() {
			return false
		}
		if ev.Key == app.KeyPageUp {
			v.turnPage(v.one - 1)
		} else {
			v.turnPage(v.one + 1)
		}
	case app.KeyHome:
		v.fitAll()
	case app.KeyEscape:
		switch {
		case v.stage > 0:
			v.stage = 0
			v.touch()
		case v.measure:
			v.toggleMeasure()
		case len(v.sel) > 0 || v.step >= 0:
			v.unselect()
		default:
			return false
		}
	case app.KeyNone:
		for _, s := range sides {
			if string(ev.Rune) == s.key {
				v.turnTo(s.yaw, s.pitch)
				return true
			}
		}
		switch ev.Rune {
		case 'f', 'F':
			v.fitAll()
		case 'm', 'M':
			v.toggleMeasure()
		case 'e', 'E':
			v.toggleEdges()
		case 'w', 'W':
			v.toggleWire()
		case 'g', 'G':
			v.toggleGrid()
		case 's', 'S':
			if v.of != nil {
				return false
			}
			v.toggleSection()
		case 'x', 'X':
			if v.of != nil {
				return false
			}
			v.toggleXray()
		case '+', '=':
			v.zoom(1.4, v.w/2, v.h/2)
		case '-', '_':
			v.zoom(1/1.4, v.w/2, v.h/2)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// ---- parts ------------------------------------------------------------------

func (v *view) name(i int) string {
	if n := v.scene.m.Parts[i].Name; n != "" {
		return n
	}
	return "Part " + strconv.Itoa(i+1)
}

func (v *view) set(i int, on bool) {
	v.shows[i] = on
	v.hidden[v.key(i)] = !on
}

func (v *view) changed() {
	n := len(v.sel)
	v.sel = slices.DeleteFunc(slices.Clone(v.sel), func(r ref) bool { return !v.shows[r.part] })
	v.seen = v.shownBox()
	v.section()
	if len(v.sel) != n {
		v.picked()
	}
}

func (v *view) switchPart(i int) { v.set(i, !v.shows[i]); v.changed() }

func (v *view) only(p int) {
	for i := range v.shows {
		v.set(i, i == p)
	}
	v.changed()
}

func (v *view) all() {
	for i := range v.shows {
		v.set(i, true)
	}
	v.changed()
}

// ---- words ------------------------------------------------------------------

// number writes a length: to a thousandth, or finer in a small model.
func (v *view) number(x float64) string {
	digits := 3
	if size := v.room().radius() * 2; size > 0 && size < 10 {
		digits = min(3+int(math.Ceil(-math.Log10(size/10))), 9)
	}
	return trimmed(x, digits)
}

func trimmed(x float64, digits int) string {
	s := strconv.FormatFloat(x, 'f', digits, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		return "0"
	}
	return s
}

func (v *view) unitName() string {
	if v.scene.m.Unit != "" {
		return v.scene.m.Unit
	}
	return v.unit
}

func (v *view) long(x float64) string { return strings.TrimSpace(v.number(x) + " " + v.unitName()) }

func (v *view) area(x float64) string {
	u := v.unitName()
	if u != "" {
		u += "²"
	}
	digits := 1
	if x < 10 {
		digits = 4
	}
	return "about " + strings.TrimSpace(trimmed(x, digits)+" "+u)
}

func (v *view) sizeOf(b box) string {
	if b.empty() {
		return "Nothing"
	}
	s := b.size()
	return strings.TrimSpace(v.number(s.X) + " x " + v.number(s.Y) + " x " + v.number(s.Z) + " " + v.unitName())
}

func (v *view) place(p Point) string {
	return v.number(p.X) + ", " + v.number(p.Y) + ", " + v.number(p.Z)
}

func degrees(a float64) string { return trimmed(a*180/math.Pi, 3) + "°" }

func (v *view) way(a, b Point) string {
	d := b.sub(a)
	return fmt.Sprintf("%s   x %s   y %s   z %s", v.long(d.len()), v.number(math.Abs(d.X)), v.number(math.Abs(d.Y)), v.number(math.Abs(d.Z)))
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// facts are what there is to say about a part, a face or an edge.
func (v *view) facts(r ref) (title string, out []Fact) {
	fact := func(name, value string) { out = append(out, Fact{name, value}) }
	p := &v.scene.m.Parts[r.part]
	f := v.scene.form(r)
	switch {
	case r.edge >= 0:
		switch f.Kind {
		case Straight:
			title = "Straight edge"
			fact("Length", v.long(v.scene.length(r)))
		case Round:
			title = "Round edge"
			fact("Diameter", v.long(2*f.Radius))
			fact("Radius", v.long(f.Radius))
			fact("Centre", v.place(f.At))
			fact("Length", "about "+v.long(v.scene.length(r)))
		default:
			title = "Curved edge"
			fact("Length", "about "+v.long(v.scene.length(r)))
		}
	case r.face >= 0:
		switch f.Kind {
		case Flat:
			title = "Flat face"
		case Cylinder:
			title = "Cylinder"
			fact("Diameter", v.long(2*f.Radius))
			fact("Radius", v.long(f.Radius))
		case Cone:
			title = "Cone"
			fact("Angle", degrees(2*f.Angle)+" from side to side")
		case Sphere:
			title = "Sphere"
			fact("Diameter", v.long(2*f.Radius))
			fact("Centre", v.place(f.At))
		case Torus:
			title = "Ring"
			fact("Radius", v.long(f.Radius))
			fact("Tube", "radius "+v.long(f.Tube))
		default:
			title = "Curved face"
		}
		fact("Area", v.area(v.scene.area(r)))
	default:
		title = "Part"
		fact("Size", v.sizeOf(v.scene.parts[r.part].box))
		if n := len(p.Faces); n > 0 {
			fact("Faces", thousands(n))
		}
		fact("Triangles", thousands(len(p.Triangles)))
		out = append(out, p.Facts...)
	}
	fact("Name", v.name(int(r.part)))
	return title, out
}

func (v *view) related(a, b ref) (out []Fact) {
	if a.face < 0 && a.edge < 0 || b.face < 0 && b.edge < 0 {
		return nil
	}
	x := relate(v.scene.form(a), v.scene.form(b))
	if x.of != "" {
		out = append(out, Fact{x.of, v.long(x.distance)})
	}
	if x.angled {
		out = append(out, Fact{"Angle", degrees(x.angle)})
	}
	if len(out) == 0 {
		out = append(out, Fact{"Distance", "Use Measure (M) for these two"})
	}
	return out
}

// status is the line below the picture.
func (v *view) status() string {
	switch {
	case v.stage == 2:
		return v.way(v.from, v.to)
	case v.measure && v.stage == 1:
		return "Click the second place"
	case v.measure:
		return "Measure: click the first place"
	case v.over && (v.hover.face >= 0 || v.hover.edge >= 0):
		title, l := v.facts(v.hover)
		return title + "   " + l[0].Name + " " + l[0].Value + "   " + v.name(int(v.hover.part))
	case v.over:
		return v.name(int(v.hover.part))
	case v.apart():
		return v.name(v.one) + "   " + v.sizeOf(v.seen)
	}
	return v.sizeOf(v.scene.box)
}

// Selection is what goes with the file into a note.
func (v *view) Selection() string {
	if v.scene == nil {
		return ""
	}
	var out []string
	if v.step >= 0 {
		s := v.scene.m.Steps[v.step]
		return strings.TrimSpace("Step " + strconv.Itoa(v.step+1) + ", " + s.Name + " " + s.What)
	}
	if n := len(v.sel); n > 2 {
		for _, r := range v.sel[:min(n, 20)] {
			out = append(out, "Part "+v.name(int(r.part)))
		}
		if n > 20 {
			out = append(out, thousands(n-20)+" more parts")
		}
		return strings.Join(out, "\n")
	}
	for _, r := range v.sel {
		title, l := v.facts(r)
		for _, f := range l {
			title += ", " + f.Name + " " + f.Value
		}
		out = append(out, title)
	}
	if len(v.sel) == 2 {
		for _, f := range v.related(v.sel[0], v.sel[1]) {
			out = append(out, f.Name+" "+f.Value)
		}
	}
	return strings.Join(out, "\n")
}

// ---- the pane ---------------------------------------------------------------

func (v *view) text(s string, c ui.RGBA) *ui.TextEl  { return ui.Text(s, c).SizePx(13) }
func (v *view) small(s string, c ui.RGBA) *ui.TextEl { return ui.Text(s, c).SizePx(12) }

func (v *view) View() ui.Element {
	c := v.s.Colors()
	name := filepath.Base(v.path)
	fail := func(why string) ui.Element {
		v.box = nil
		return v.s.Choices("The "+v.o.Name+" can't be shown.", why,
			workbench.MenuItem{Label: "Open in another program", Run: func() { v.s.OpenOutside(v.path) }},
			workbench.MenuItem{Label: "Show in its folder", Run: func() { v.s.ShowOutside(v.path) }})
	}
	switch {
	case v.noGPU != "":
		return fail(v.noGPU)
	case v.scene == nil && v.loading:
		return v.s.Empty("Reading "+name+"...", v.says, "Cancel", v.cancel)
	case v.scene == nil:
		return fail(v.err)
	}
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().Access(ui.Access{Role: ui.RoleImage, Name: "Model", Checked: -1, Expanded: -1}).
		Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	v.box = box
	body := ui.Div().Row().Grow().CrossFill().Shrink().Children(box)
	if v.panel && (v.s.PaneWidth() == 0 || v.s.PaneWidth() >= 480) {
		body.Children(v.side(c))
	}
	foot := ui.Div().Row().CrossFill().H(24).PadXY(10, 0).Gap(12).ItemsCenter().BorderTop(1, c.Line).Children(v.small(v.status(), c.Muted).Truncate())
	switch {
	case v.loading:
		foot.Children(v.small("Reading it again...", c.Muted))
	case v.err != "":
		foot.Children(v.small("Not read again: "+v.err, c.Red).Truncate())
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(v.bar(c))
	if v.tab != nil && v.tab.Above != nil {
		if e := v.tab.Above(); e != nil {
			col.Children(e)
		}
	}
	if v.sect.on {
		col.Children(v.strip(c))
	}
	for _, n := range []string{v.scene.m.Apart, v.scene.m.Note} {
		if n == "" {
			continue
		}
		w := float32(600)
		if p := v.s.PaneWidth(); p > 0 {
			w = max(p-48, 80)
		}
		col.Children(ui.Div().Row().CrossFill().PadXY(12, 5).Gap(8).BorderBottom(1, c.Line).Access(ui.Access{Role: ui.RoleStaticText, Name: n, Checked: -1, Expanded: -1}).
			Children(workbench.Icon("warning", 16, c.Yellow), ui.Wrapped(n, c.Text, w).SizePx(13)))
	}
	return col.Children(body, foot)
}

func (v *view) button(f workbench.Face, more string, on bool, run func()) *ui.DivEl {
	c := v.s.Colors()
	return v.s.Tip(v.s.IconHover(v.s.IconLook(f.Icon, on), on).PressBg(c.Press).OnClick(run).Role(ui.RoleButton, f.Name), f.Name, more)
}

// The buttons above a model, also for a picture of them (workbench.ButtonPicture).
var (
	LookButtons  = []workbench.Face{{Icon: "model-fit", Name: "Fit"}, {Icon: "model-views", Name: "Look from"}, {Icon: "model-edges", Name: "Edges"}, {Icon: "model-wire", Name: "Triangles"}, {Icon: "model-grid", Name: "Grid"}}
	CheckButtons = []workbench.Face{{Icon: "model-measure", Name: "Measure"}, {Icon: "model-section", Name: "Section"}, {Icon: "model-xray", Name: "X-ray"}}
	PanelButton  = workbench.Face{Icon: "model-panel", Name: "Side panel"}
)

// ButtonLook is how a button of the program's looks there (Tab.Buttons), without what it
// does.
func ButtonLook(s *workbench.Workbench, label string, off bool) *ui.DivEl {
	c := s.Colors()
	color := c.Text
	if off {
		color = c.Faint
	}
	return ui.Div().Row().H(24).PadXY(9, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).Children(ui.Text(label, color).SizePx(12))
}

// bar has the buttons above the picture. They are places of the window by the tab's ID
// (see workbench.Workbench.Place): model.look.ID, those for how it looks, model.check.ID,
// those to examine it, model.own.ID, the program's, and model.panel.ID.
func (v *view) bar(c workbench.Colors) ui.Element {
	spot := func(name string, b *ui.DivEl) ui.Element { return v.s.Spot("model."+name+"."+v.ctx.ID, b) }
	bar := ui.Div().Row().CrossFill().H(36).PadXY(6, 0).Gap(3).ItemsCenter().BorderBottom(1, c.Line).Children(
		spot("look", v.button(LookButtons[0], "F", false, v.fitAll)),
		spot("look", v.button(LookButtons[1], "0 to 6\nDrag to turn the model, with Shift or the middle button to move it", false, func() { v.s.OpenMenu(v.rect.X+30, v.rect.Y, v.viewItems()) })),
		spot("look", v.button(LookButtons[2], "E", v.edges, v.toggleEdges)),
		spot("look", v.button(LookButtons[3], "W: what the picture is made of", v.wire, v.toggleWire)),
		spot("look", v.button(LookButtons[4], "G: on the ground, under the lowest point of the model", v.s.Switch(gridSwitch, true), v.toggleGrid)),
		spot("check", v.button(CheckButtons[0], "M: from place to place\nWithout it: click a face or edge for its size, and a second one with Ctrl for the distance or angle", v.measure, v.toggleMeasure)),
		spot("check", v.button(CheckButtons[1], "S: cut the model open", v.sect.on, v.toggleSection)),
		spot("check", v.button(CheckButtons[2], "X: see through the surfaces", v.xray, v.toggleXray)),
		ui.Div().Grow())
	if v.tab.Buttons != nil {
		for _, b := range v.tab.Buttons() {
			e := ButtonLook(v.s, b.Label, b.Off)
			if b.Off {
				e.Access(ui.Access{Role: ui.RoleButton, Name: b.Label, Description: b.Tip, Disabled: true, Checked: -1, Expanded: -1})
			} else {
				e.HoverBg(c.Hover).PressBg(c.Press).OnClick(b.Run).Role(ui.RoleButton, b.Label)
			}
			bar.Children(spot("own", v.s.Tip(e, b.Label, b.Tip)))
		}
		bar.Children(ui.Div().W(4))
	}
	return bar.Children(
		spot("panel", v.button(PanelButton, "", v.panel, func() { v.panel = !v.panel; v.s.Redraw() })))
}

// side is the panel with what is selected, the model's size and its parts.
func (v *view) side(c workbench.Colors) ui.Element {
	m := v.scene.m
	list := ui.Scroll(&v.scroll).Grow().AutoHideBar()
	head := func(s string) {
		list.Children(ui.Div().Row().H(rowH+6).PadXY(12, 0).ItemsCenter().Children(v.small(s, c.Faint)))
	}
	fact := func(f Fact) {
		list.Children(ui.Div().Row().PadXY(12, 2).Gap(8).
			Access(ui.Access{Role: ui.RoleStaticText, Name: f.Name + " " + f.Value, Checked: -1, Expanded: -1}).
			Children(ui.Div().W(74).Children(ui.Wrapped(f.Name, c.Muted, 74).SizePx(12)), ui.Wrapped(f.Value, c.Text, panelW-108).SizePx(12)))
	}
	chip := func(label, tip string, run func()) ui.Element { return v.chip(c, label, tip, run) }
	if n := len(v.sel); n > 2 {
		head(thousands(n) + " parts")
		b := noBox
		for _, r := range v.sel {
			b = b.union(v.scene.parts[r.part].box)
		}
		fact(Fact{"Size", v.sizeOf(b)})
	} else {
		for _, r := range v.sel {
			title, l := v.facts(r)
			head(title)
			for _, f := range l {
				fact(f)
			}
		}
	}
	if len(v.sel) == 2 {
		if l := v.related(v.sel[0], v.sel[1]); len(l) > 0 {
			head("Between the two")
			for _, f := range l {
				fact(f)
			}
		}
	}
	hides := !v.apart() && slices.Contains(v.shows, false)
	if v.apart() {
		title, l := v.facts(ref{int32(v.one), -1, -1})
		head(title)
		for _, f := range l {
			fact(f)
		}
		head("File")
		fact(Fact{"Parts", thousands(len(m.Parts))})
	} else {
		head("Model")
		fact(Fact{"Size", v.sizeOf(v.scene.box)})
	}
	if hides {
		b := noBox
		for i := range v.scene.parts {
			if v.shows[i] {
				b = b.union(v.scene.parts[i].box)
			}
		}
		fact(Fact{"Shown", v.sizeOf(b)})
	}
	if m.Unit == "" && len(m.Units) > 0 {
		says := "The file names no unit"
		if v.unit != "" {
			says += ". Read as " + v.unit
		}
		fact(Fact{"Unit", says})
		row := ui.Div().Row().Padding(4, 12, 4, 12).Gap(4)
		for _, u := range m.Units {
			if u != v.unit {
				row.Children(chip("It is "+u, "The numbers are "+u, func() { v.unit = u; v.s.Redraw() }))
			}
		}
		list.Children(row)
	}
	fact(Fact{"Triangles", thousands(v.scene.triangles)})
	for _, f := range m.Facts {
		fact(f)
	}
	if len(m.Missing) > 0 {
		head("Not as in the file")
		for _, s := range m.Missing {
			list.Children(ui.Div().Row().PadXY(12, 2).Gap(6).Access(ui.Access{Role: ui.RoleStaticText, Name: s, Checked: -1, Expanded: -1}).
				Children(workbench.Icon("warning", 14, c.Yellow), ui.Wrapped(s, c.Text, panelW-48).SizePx(12)))
		}
	}
	head("Parts")
	// Of very many some are listed, those around the one that shows.
	rows := v.openRows()
	if v.apart() {
		rows = make([]int, len(m.Parts))
	}
	from := max(min(v.one-maxRows/2, len(rows)-maxRows), 0)
	to := min(from+maxRows, len(rows))
	more := func(n int, where string) {
		if n > 0 {
			list.Children(ui.Div().Row().H(rowH).PadXY(12, 0).ItemsCenter().Children(v.small(thousands(n)+" more "+where, c.Muted)))
		}
	}
	more(from, "before")
	for i := from; i < to; i++ {
		if v.apart() {
			list.Children(v.partRow(c, i, 0))
		} else if n := v.tree[rows[i]]; n.group {
			list.Children(v.groupRow(c, rows[i]))
		} else {
			list.Children(v.partRow(c, n.i, n.depth))
		}
	}
	more(len(rows)-to, "after")
	if hides {
		list.Children(ui.Div().Row().Padding(6, 12, 8, 12).Children(chip("Show all", "Show all parts", v.all)))
	}
	if n := len(m.Steps); n > 0 {
		head("Steps")
		for i := range min(n, maxRows) {
			list.Children(v.stepRow(c, i))
		}
		more(n-maxRows, "after")
	}
	return ui.Div().Col().W(panelW).CrossFill().BorderLeft(1, c.Line).Children(list)
}

func (v *view) partRow(c workbench.Colors, i, depth int) ui.Element {
	icon, color, eye, verb := "model-eye", c.Text, c.Icon, "Hide "
	if !v.shows[i] {
		icon, color, eye, verb = "model-hidden", c.Faint, c.Faint, "Show "
	}
	swatch := bodyColor
	if p := v.scene.m.Parts[i].Color; p.A > 0 {
		swatch = p
		swatch.A = 1
	}
	if v.apart() {
		row := ui.Div().Row().H(rowH).PadXY(8, 0).Gap(6).Rounded(5).ItemsCenter().Clip().HoverBg(c.Hover).
			OnClick(func() { v.turnPage(i) }).Role(ui.RoleButton, "Look at "+v.name(i))
		if i == v.one {
			row.Bg(c.RowFocus)
		}
		return row.Children(ui.Div().Size(10, 10).Rounded(3).Bg(swatch), v.text(v.name(i), c.Text).Grow().Truncate())
	}
	whole := ref{int32(i), -1, -1}
	left := 8 + indent*float32(min(depth, 8))
	if len(v.scene.m.Groups) > 0 {
		left += 20 // below the groups' names
	}
	row := ui.Div().Row().H(rowH).Padding(0, 8, 0, left).Gap(6).Rounded(5).ItemsCenter().Clip().HoverBg(c.Hover).
		OnClick(func() {
			if v.shows[i] {
				v.choose(whole, false)
			}
		}).
		OnDoubleClick(func() { v.only(i) }).
		OnSecondaryClick(func() {
			v.s.OpenMenu(v.x, v.y, []workbench.MenuItem{{Label: strings.TrimSpace(verb), Run: func() { v.switchPart(i) }},
				{Label: "Show only this part", Run: func() { v.only(i) }}, {Label: "Show all parts", Run: v.all}})
		}).
		Role(ui.RoleButton, v.name(i))
	if slices.Contains(v.sel, whole) {
		row.Bg(c.RowFocus)
	}
	return row.Children(
		v.s.IconHover(ui.Div().Size(20, 20).Rounded(4).JustifyCenter().ItemsCenter(), false).OnClick(func() { v.switchPart(i) }).Role(ui.RoleButton, verb+v.name(i)).Children(workbench.Icon(icon, 16, eye)),
		ui.Div().Size(10, 10).Rounded(3).Bg(swatch), v.text(v.name(i), color).Grow().Truncate())
}
