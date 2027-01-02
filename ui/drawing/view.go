package drawing

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

// Options are for a Viewer.
type Options struct {
	Name string   // what it shows, in a sentence: "drawing"
	Exts []string // ".dxf"
	// Limit is how large a file may be; 0 is 64 MB.
	Limit int64
	// Read makes a drawing of a file. It is called on a goroutine of its own
	// and is to give up when ctx ends. An error is shown as it is, so it is
	// to be a sentence.
	Read func(ctx context.Context, path string, data []byte) (*Drawing, error)
}

// Viewer shows such files in the tabs of workbench.FileTool.
func Viewer(o Options) workbench.Viewer {
	return workbench.Viewer{Name: o.Name, Exts: o.Exts, Own: true, Limit: o.Limit, Scene3D: true,
		New: func(d workbench.Document) (workbench.DocumentView, error) {
			v := &view{o: o, ctx: d.Context, s: d.Shell, path: d.Path, panel: true, hidden: map[string]bool{}, fit: true}
			return v, v.Update(d.Data)
		}}
}

func init() {
	for name, body := range map[string]string{
		"drawing-fit":     `<path d="M3.500 7V3.500H7M13 3.500H16.500V7M16.500 13V16.500H13M7 16.500H3.500V13M7 7.500H13V12.500H7Z"/>`,
		"drawing-measure": `<path d="M2.500 7H17.500V13H2.500ZM5.500 7V9.500M8.500 7V10.500M11.500 7V9.500M14.500 7V10.500"/>`,
		"drawing-panel":   `<path d="M3 4H17V16H3ZM12 4V16"/>`,
		"drawing-eye":     `<path d="M2.500 10C5 5.800 15 5.800 17.500 10C15 14.200 5 14.200 2.500 10Z"/><circle cx="10" cy="10" r="2"/>`,
		"drawing-hidden":  `<path d="M2.500 10C5 5.800 15 5.800 17.500 10C15 14.200 5 14.200 2.500 10ZM4 16L16 4"/>`,
	} {
		if err := workbench.RegisterIcon(name, body); err != nil {
			panic(err)
		}
	}
}

const (
	panelW = 250
	rowH   = 24
	reach  = 7 // pixels to a line under the pointer
)

// view is a drawing in a tab.
type view struct {
	o    Options
	ctx  workbench.Context
	s    *workbench.Workbench
	path string

	stop    context.CancelFunc
	turn    int // of reading
	loading bool
	err     string
	scene   *scene
	shows   []bool          // by layer
	hidden  map[string]bool // what the user has switched, by name
	unit    string          // that the user has chosen

	paint  *painter
	noGPU  string
	fresh  bool // the scene is not on the GPU yet
	dirty  bool // the picture is not as it should be
	colors workbench.Colors

	cam  camera
	fit  bool // it is to be made to fit
	w, h float32
	box  *ui.DivEl
	rect ui.Rect

	x, y   float32
	inside bool
	press  int
	px, py float32
	moved  bool
	add    bool // Ctrl or Shift was down

	hover   ref
	over    bool
	sel     []ref // at most two
	measure bool
	stage   int // 1: from is set; 2: to is, too
	from    Point
	to      Point
	what    string // that the pointer is on

	panel  bool
	scroll ui.ScrollState
}

// FileMoved keeps what is seen: see workbench.FileMover.
func (v *view) FileMoved(path string) { v.path = path }

// Update reads the file's new contents. What is seen stays until they are
// there.
func (v *view) Update(data []byte) error {
	if v.stop != nil {
		v.stop()
	}
	ctx, stop := context.WithCancel(context.Background())
	v.stop, v.loading, v.err = stop, true, ""
	v.turn++
	turn, path := v.turn, v.path
	v.s.Background(func() func() {
		d, err := v.o.Read(ctx, path, data)
		var sc *scene
		if err == nil {
			sc, err = newScene(d)
		}
		return func() {
			if v.turn == turn {
				v.loading = false
				v.show(sc, err)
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

func (v *view) show(sc *scene, err error) {
	if err != nil {
		v.err = err.Error()
		v.s.Redraw()
		return
	}
	v.scene, v.fresh = sc, true
	v.sel, v.over, v.stage = nil, false, 0
	v.shows = make([]bool, len(sc.d.Layers))
	for i, l := range sc.d.Layers {
		hidden, set := v.hidden[l.Name]
		v.shows[i] = !hidden && (set || !l.Hidden)
	}
	v.touch()
}

func (v *view) Close() error {
	v.turn++
	v.stop()
	if v.paint != nil {
		v.paint.release()
		v.paint = nil
	}
	v.scene = nil
	return nil
}

// LetGo gives back what is in graphics memory; the next frame that shows the
// drawing makes it again, so a drawing out of sight holds nothing.
func (v *view) LetGo() {
	if v.paint != nil {
		v.paint.release()
		v.paint = nil
	}
}

func (v *view) MakeAgain() error {
	v.touch()
	return nil
}

// touch draws the picture again.
func (v *view) touch() {
	v.dirty = true
	v.s.Redraw()
}

// ---- the camera -------------------------------------------------------------

// limits are the least and the largest scale: the whole at 20 pixels, and as
// near as the numbers of the graphics card are good for.
func (v *view) limits() (lo, hi float64) {
	b := v.scene.fitBox(v.shows).Union(v.scene.box)
	size := max(b.W(), b.H(), 1e-9)
	return 20 / size, 1e6 / size
}

func (v *view) look(c camera) {
	lo, hi := v.limits()
	c.scale = min(max(c.scale, lo), hi)
	b := v.scene.fitBox(v.shows).Union(v.scene.box)
	c.center = Point{min(max(c.center.X, b.X0), b.X1), min(max(c.center.Y, b.Y0), b.Y1)}
	v.cam, v.fit = c, false
	v.touch()
}

func (v *view) fitAll() {
	if v.scene == nil || v.w < 2 || v.h < 2 {
		v.fit = true
		v.s.Redraw()
		return
	}
	b := v.scene.fitBox(v.shows)
	v.look(camera{b.center(), min(float64(v.w)/max(b.W(), 1e-12), float64(v.h)/max(b.H(), 1e-12)) / 1.12})
}

func (v *view) zoom(k float64, x, y float32) {
	c := v.cam
	at := c.toWorld(x, y, v.w, v.h)
	lo, hi := v.limits()
	c.scale = min(max(c.scale*k, lo), hi)
	c.center = Point{at.X - float64(x-v.w/2)/c.scale, at.Y + float64(y-v.h/2)/c.scale}
	v.look(c)
}

func (v *view) pan(dx, dy float32) {
	c := v.cam
	c.center = Point{c.center.X - float64(dx)/c.scale, c.center.Y + float64(dy)/c.scale}
	v.look(c)
}

// ---- drawing ----------------------------------------------------------------

// Encode3D draws the picture anew if something has changed.
func (v *view) Encode3D(enc *gpu.CommandEncoder) error {
	if v.scene == nil || v.box == nil || v.noGPU != "" || v.ctx.App == nil || v.ctx.App.Device == nil {
		return nil
	}
	rect := v.box.Rect()
	if rect.W < 1 || rect.H < 1 {
		return nil
	}
	if v.paint == nil {
		p, err := newPainter(v.ctx.App.Device, v.ctx.App.R2)
		if err != nil {
			v.noGPU = err.Error()
			v.s.Redraw()
			return nil
		}
		v.paint, v.fresh = p, true
	}
	if v.rect = rect; rect.W != v.w || rect.H != v.h {
		v.w, v.h, v.dirty = rect.W, rect.H, true
	}
	if v.fit {
		v.fitAll()
	}
	k := float64(v.ctx.App.R2.Scale())
	if v.paint.resize(int(math.Round(float64(rect.W)*k)), int(math.Round(float64(rect.H)*k))) {
		v.dirty = true
	}
	c := v.s.Colors()
	if v.fresh {
		if v.scene.sent { // its forms went to graphics memory, and from there
			again, err := newScene(v.scene.d)
			if err != nil {
				v.noGPU = err.Error()
				v.s.Redraw()
				return nil
			}
			v.scene.prims = again.prims
		}
		v.scene.sent = true
		v.paint.setScene(v.scene)
	}
	if v.fresh || c != v.colors {
		v.colors, v.dirty = c, true
		v.paint.setColors(v.scene.palette(c))
	}
	v.fresh = false
	if v.dirty {
		v.dirty = false
		v.paint.setExtra(v.marked())
		v.paint.draw(enc, v.scene, v.cam, k, v.shows, c.Panel)
	}
	return nil
}

// palette is the scene's colours, such that each can be told from the ground.
func (s *scene) palette(c workbench.Colors) []ui.RGBA {
	out := slices.Clone(s.styles)
	for i := range out[styleFree:] {
		out[styleFree+i] = readable(out[styleFree+i], c.Panel, c.Text)
	}
	out[styleSelect], out[styleHover], out[styleText] = c.Accent, c.Accent, c.Text
	out[styleHover].A = 0.55
	return out
}

// readable moves a colour towards the text's until it stands out from the
// ground.
func readable(c, ground, text ui.RGBA) ui.RGBA {
	c.A = 1
	light := func(c ui.RGBA) float64 {
		f := func(v float32) float64 { return math.Pow(float64(v), 2.2) }
		return 0.2126*f(c.R) + 0.7152*f(c.G) + 0.0722*f(c.B)
	}
	g := light(ground)
	from := c
	for i := 1; i <= 10; i++ {
		if l := light(c); (max(l, g)+0.05)/(min(l, g)+0.05) >= 2.6 {
			break
		}
		k := float32(i) / 10
		c = ui.RGBA{R: from.R + (text.R-from.R)*k, G: from.G + (text.G-from.G)*k, B: from.B + (text.B-from.B)*k, A: 1}
	}
	return c
}

// marked are the forms of what is selected and what is under the pointer.
func (v *view) marked() []prim {
	t := &scene{d: v.scene.d, origin: v.scene.origin, box: v.scene.box} // no dashes: solid
	along := 0.0
	if v.over && !slices.Contains(v.sel, v.hover) {
		t.add(v.scene.curve(v.hover), styleHover, 0, &along)
	}
	for _, r := range v.sel {
		t.add(v.scene.curve(r), styleSelect, 0, &along)
	}
	return t.prims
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
	v.drawTexts(r, f, rect)
	switch {
	case v.stage > 0:
		what := v.what
		if v.stage == 2 {
			what = ""
		}
		v.drawWay(r, f, rect, v.from, v.to, v.way(v.from, v.to), what)
	case v.measure && v.inside && v.what != "":
		x, y := v.cam.toScreen(v.to, v.w, v.h)
		v.drawEnd(r, rect.X+x, rect.Y+y)
		v.note(r, f, rect, x, y, v.what)
	case len(v.sel) == 2:
		p, q := between(v.scene.curve(v.sel[0]), v.scene.curve(v.sel[1]))
		v.drawWay(r, f, rect, p, q, v.distance(p, q, v.sel...), "")
	}
}

func (v *view) drawEnd(r *render.Renderer2D, x, y float32) {
	r.Quad(x-3.5, y-3.5, 7, 7, v.colors.Panel, 3.5, 1.5, v.colors.Accent)
}

func (v *view) drawWay(r *render.Renderer2D, f *render.Font, rect ui.Rect, a, b Point, says, what string) {
	x0, y0 := v.cam.toScreen(a, v.w, v.h)
	x1, y1 := v.cam.toScreen(b, v.w, v.h)
	var l render.Path
	l.MoveTo(rect.X+x0, rect.Y+y0)
	l.LineTo(rect.X+x1, rect.Y+y1)
	r.StrokePathAA(&l, 1.5, v.colors.Accent)
	v.drawEnd(r, rect.X+x0, rect.Y+y0)
	v.drawEnd(r, rect.X+x1, rect.Y+y1)
	if what != "" {
		says += "   " + what
	}
	v.note(r, f, rect, x1, y1, says)
}

// note writes something beside a place of the picture.
func (v *view) note(r *render.Renderer2D, f *render.Font, rect ui.Rect, x, y float32, s string) {
	tw, th := r.MeasureTextSize(f, s, 13)
	x, y = rect.X+max(min(x+14, v.w-tw-16), 8), rect.Y+max(min(y+14, v.h-th-10), 8)
	c := v.colors
	r.Quad(x-6, y-4, tw+12, th+8, c.Popup, 5, 1, c.PopupLine)
	r.DrawTextSize(f, x, y, s, c.Text, 13)
}

// maxTexts is how many texts are written at a time. More than that cannot be
// read; the rest shows as lines.
const maxTexts = 3000

func (v *view) drawTexts(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	seen := v.cam.seen(v.w, v.h)
	capital := f.CapHeight() / float32(f.Size())
	r.PushClip(rect.X, rect.Y, rect.W, rect.H)
	defer r.PopClip()
	left, strokes := maxTexts, 20000
	for i := range v.scene.d.Texts {
		t := &v.scene.d.Texts[i]
		if !v.shows[t.Layer] {
			continue
		}
		high := t.Height * v.cam.scale // of a capital, in pixels
		if high < 1 {
			continue
		}
		// It cannot reach farther than this.
		size := t.Height * float64(len(t.S)+2) * 2 * max(t.Width, 1)
		if seen.away(t.At) > max(size, t.Fit) {
			continue
		}
		color := v.colors.Text
		if t.Color.A > 0 {
			color = readable(t.Color, v.colors.Panel, v.colors.Text)
		}
		x, y := v.cam.toScreen(t.At, v.w, v.h)
		if high < 3 || left == 0 {
			if strokes--; strokes >= 0 && !strings.Contains(t.S, "\n") {
				sin, cos := math.Sincos(t.Angle)
				n := float32(high * float64(len(t.S)) * 0.8)
				var l render.Path
				l.MoveTo(rect.X+x-n*float32(cos)*float32(t.H)/2, rect.Y+y+n*float32(sin)*float32(t.H)/2)
				l.LineTo(rect.X+x+n*float32(cos)*float32(2-t.H)/2, rect.Y+y-n*float32(sin)*float32(2-t.H)/2)
				color.A = 0.4
				r.StrokePathAA(&l, 1, color)
			}
			continue
		}
		left--
		// Letters are made in a few sizes only, and stretched to the one asked
		// for, so that zooming does not make them anew each time.
		em := float32(high) / capital
		px := float32(8)
		for px < 96 && px*1.3 < em {
			px *= 1.3
		}
		k := em / px
		lines := strings.Split(t.S, "\n")
		wide := float32(1)
		if t.Width > 0 {
			wide = float32(t.Width)
		}
		if t.Wrap > 0 {
			lines = wrapped(lines, float32(t.Wrap*v.cam.scale)/(k*wide), func(s string) float32 { w, _ := r.MeasureTextSize(f, s, px); return w })
		}
		if t.Fit > 0 {
			if w, _ := r.MeasureTextSize(f, t.S, px); w > 0 {
				wide = float32(t.Fit*v.cam.scale) / (w * k)
			}
		}
		step := px * capital * 5 / 3 // as drawing programs space them
		sized := f.AtSize(float64(px))
		// From the top of the text to its first line, and what is above At.
		up := float32(0)
		block := px*capital + step*float32(len(lines)-1)
		switch t.V {
		case 1:
			up = block - px*capital
		case 2:
			up = block/2 - px*capital
		case 3:
			up = -px * capital
		}
		m := render.Translate2(rect.X+x, rect.Y+y).Mul(render.Rotate2(float32(-t.Angle), 0, 0)).Mul(render.Scale2(k*wide, k, 0, 0))
		r.PushTransform(m)
		for j, s := range lines {
			w, _ := r.MeasureTextSize(f, s, px)
			r.DrawTextSize(f, -w*float32(t.H)/2, step*float32(j)-up-sized.Ascent(), s, color, px)
		}
		r.PopTransform()
	}
}

// wrapped breaks lines at spaces so that none is wider than w.
func wrapped(lines []string, w float32, wide func(string) float32) (out []string) {
	for _, l := range lines {
		now := ""
		for i, word := range strings.Split(l, " ") {
			if i > 0 && now != "" && wide(now+" "+word) > w*1.02 {
				out, now = append(out, now), word
				continue
			}
			if i > 0 {
				now += " "
			}
			now += word
		}
		out = append(out, now)
	}
	return out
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
	for _, m := range mouse {
		switch m.Kind {
		case app.MouseMove:
			dx, dy := m.X-v.x, m.Y-v.y
			v.x, v.y = m.X, m.Y
			v.move(dx, dy)
		case app.MouseScroll:
			if !v.has(v.x, v.y) {
				continue
			}
			switch {
			case m.Shift:
				v.pan(-m.ScrollY-m.ScrollX, 0)
			case m.ScrollX != 0:
				v.pan(-m.ScrollX, 0)
			default:
				v.zoom(math.Exp(-float64(m.ScrollY)/500), v.x-v.rect.X, v.y-v.rect.Y)
			}
		case app.MouseDown:
			if v.has(m.X, m.Y) && v.press == 0 {
				v.x, v.y = m.X, m.Y
				v.press, v.px, v.py, v.moved, v.add = m.Button, m.X, m.Y, false, m.Shift || m.Ctrl
			}
		case app.MouseUp:
			if v.press == 0 || m.Button != v.press {
				continue
			}
			v.x, v.y, v.press = m.X, m.Y, 0
			if !v.moved {
				v.click(m.Button)
			}
		case app.MouseCancel:
			v.press = 0
		}
	}
}

// under is the place in the drawing under the pointer, and the reach there.
func (v *view) under() (Point, float64) {
	return v.cam.toWorld(v.x-v.rect.X, v.y-v.rect.Y, v.w, v.h), reach / v.cam.scale
}

func (v *view) move(dx, dy float32) {
	if v.press != 0 {
		if !v.moved && math.Hypot(float64(v.x-v.px), float64(v.y-v.py)) > 4 {
			v.moved = true
			dx, dy = v.x-v.px, v.y-v.py
		}
		if v.moved {
			v.pan(dx, dy)
		}
		return
	}
	was := v.inside
	if v.inside = v.has(v.x, v.y); !v.inside {
		if v.over || was {
			v.over = false
			v.touch()
		}
		return
	}
	at, near := v.under()
	if v.measure {
		if v.stage != 2 {
			v.to, v.what = v.scene.snap(at, near, v.shows)
		}
		v.s.Redraw()
		return
	}
	r, ok := v.scene.hit(at, near, v.shows)
	if ok != v.over || ok && r != v.hover {
		v.hover, v.over = r, ok
		v.dirty = true
	}
	v.s.Redraw() // the place is in the line below
}

func (v *view) click(button int) {
	at, near := v.under()
	switch {
	case button == 3:
		v.menu()
	case button != 1:
	case v.measure:
		p, what := v.scene.snap(at, near, v.shows)
		if v.to, v.what = p, what; v.stage == 1 {
			v.stage = 2
		} else {
			v.from, v.stage = p, 1
		}
		v.s.Redraw()
	default:
		r, ok := v.scene.hit(at, near, v.shows)
		i := slices.Index(v.sel, r)
		switch {
		case !ok && v.add:
			return
		case !ok:
			v.sel = nil
		case v.add && i >= 0:
			v.sel = slices.Delete(slices.Clone(v.sel), i, i+1)
		case v.add && len(v.sel) > 0:
			v.sel = []ref{v.sel[0], r}
		default:
			v.sel = []ref{r}
		}
		v.touch()
	}
}

func (v *view) toggleMeasure() {
	v.measure, v.stage, v.over, v.sel, v.what = !v.measure, 0, false, nil, ""
	v.touch()
}

func (v *view) menu() {
	items := []workbench.MenuItem{{Label: "Fit", Keys: "F", Run: v.fitAll}, {Label: "Measure", Keys: "M", Checked: v.measure, Run: v.toggleMeasure}}
	at, near := v.under()
	if r, ok := v.scene.hit(at, near, v.shows); ok {
		l := v.scene.d.Shapes[r.shape].Layer
		name := v.scene.d.Layers[l].Name
		items = append(items, workbench.MenuItem{}, workbench.MenuItem{Label: "Show only " + name, Run: func() { v.only(l) }},
			workbench.MenuItem{Label: "Hide " + name, Run: func() { v.switchLayer(l) }})
	}
	if slices.Contains(v.shows, false) {
		items = append(items, workbench.MenuItem{Label: "Show all layers", Run: v.all})
	}
	v.s.OpenMenu(v.x, v.y, items)
}

// HandleKey: F to fit, M to measure, + and -, the arrows, Escape.
func (v *view) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down || ev.Ctrl || ev.Alt || v.scene == nil {
		return false
	}
	const step = 80
	switch ev.Key {
	case app.KeyLeft:
		v.pan(step, 0)
	case app.KeyRight:
		v.pan(-step, 0)
	case app.KeyUp:
		v.pan(0, step)
	case app.KeyDown:
		v.pan(0, -step)
	case app.KeyHome:
		v.fitAll()
	case app.KeyEscape:
		switch {
		case v.stage > 0:
			v.stage = 0
			v.touch()
		case v.measure:
			v.toggleMeasure()
		case len(v.sel) > 0:
			v.sel = nil
			v.touch()
		default:
			return false
		}
	case app.KeyNone:
		switch ev.Rune {
		case 'f', 'F', '0':
			v.fitAll()
		case 'm', 'M':
			v.toggleMeasure()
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

// ---- layers -----------------------------------------------------------------

func (v *view) set(i int, on bool) {
	v.shows[i] = on
	v.hidden[v.scene.d.Layers[i].Name] = !on
}

func (v *view) changed() {
	v.over = false
	v.sel = slices.DeleteFunc(slices.Clone(v.sel), func(r ref) bool { return !v.shows[v.scene.d.Shapes[r.shape].Layer] })
	v.touch()
}

func (v *view) switchLayer(i int) { v.set(i, !v.shows[i]); v.changed() }

func (v *view) only(l int) {
	for i := range v.shows {
		v.set(i, i == l)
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

// number writes a length: to a thousandth, or finer in a small drawing.
func (v *view) number(x float64) string {
	digits := 3
	if size := max(v.scene.box.W(), v.scene.box.H()); size > 0 && size < 10 {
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
	if v.scene.d.Unit != "" {
		return v.scene.d.Unit
	}
	return v.unit
}

func (v *view) units(s string) string { return strings.TrimSpace(s + " " + v.unitName()) }

func (v *view) long(x float64) string { return v.units(v.number(x)) }

func (v *view) sizeOf(b Box) string { return v.units(v.number(b.W()) + " x " + v.number(b.H())) }

func (v *view) place(p Point) string { return v.number(p.X) + ", " + v.number(p.Y) }

func degrees(a float64) string { return trimmed(a*180/math.Pi, 3) + "°" }

func (v *view) way(a, b Point) string {
	d := b.sub(a)
	return fmt.Sprintf("%s   x %s   y %s", v.long(d.len()), v.number(math.Abs(d.X)), v.number(math.Abs(d.Y)))
}

func (v *view) distance(p, q Point, of ...ref) string {
	s := v.long(p.dist(q))
	for _, r := range of {
		if v.scene.curve(r).about() {
			return "about " + s
		}
	}
	return s
}

// facts are what there is to say about a curve.
func (v *view) facts(r ref) (title string, out []Fact) {
	c := v.scene.curve(r)
	x := &v.scene.d.Shapes[r.shape]
	fact := func(name, value string) { out = append(out, Fact{name, value}) }
	switch {
	case c.kind == dotKind:
		title = "Point"
		fact("Place", v.place(c.a()))
	case c.whole():
		title = "Circle"
		fact("Diameter", v.long(2*c.r()))
		fact("Radius", v.long(c.r()))
		fact("Centre", v.place(c.a()))
		fact("Length", v.long(c.length()))
	case c.kind == arcKind:
		title = "Arc"
		fact("Radius", v.long(c.r()))
		fact("Diameter", v.long(2*c.r()))
		fact("Angle", degrees(c.n[4]))
		fact("Centre", v.place(c.a()))
		fact("Length", v.long(c.length()))
	case c.kind == chainKind:
		title = "Curve"
		fact("Length", "about "+v.long(c.length()))
	default:
		title = "Line"
		d := c.b().sub(c.a())
		a := math.Atan2(d.Y, d.X)
		if a < 0 {
			a += math.Pi
		}
		if a >= math.Pi-1e-9 {
			a = 0
		}
		fact("Length", v.long(c.length()))
		fact("Angle", degrees(a))
		if math.Abs(d.X) > 1e-9*d.len() && math.Abs(d.Y) > 1e-9*d.len() {
			fact("X and Y", v.number(math.Abs(d.X))+", "+v.number(math.Abs(d.Y)))
		}
	}
	fact("Layer", v.scene.d.Layers[x.Layer].Name)
	if n := len(x.Curves); n > 1 {
		sum, about := 0.0, ""
		for i := range x.Curves {
			sum += x.Curves[i].length()
			if x.Curves[i].about() {
				about = "about "
			}
		}
		a, _ := x.Curves[0].ends()
		_, b := x.Curves[n-1].ends()
		kind := "an open line"
		if a.dist(b) <= 1e-6*(1+v.scene.box.W()+v.scene.box.H()) {
			kind = "a closed line"
		}
		fact("Part of", fmt.Sprintf("%s of %d pieces, %s%s", kind, n, about, v.long(sum)))
	}
	return title, out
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
	case v.over:
		title, l := v.facts(v.hover)
		return title + "   " + l[0].Name + " " + l[0].Value + "   " + v.scene.d.Layers[v.scene.d.Shapes[v.hover.shape].Layer].Name
	case v.inside:
		at, _ := v.under()
		return "x " + v.number(at.X) + "   y " + v.number(at.Y)
	}
	if v.scene.size.Empty() {
		return ""
	}
	return v.sizeOf(v.scene.size)
}

// Selection is what goes with the file into a note.
func (v *view) Selection() string {
	if v.scene == nil {
		return ""
	}
	var out []string
	for _, r := range v.sel {
		title, l := v.facts(r)
		for _, f := range l {
			title += ", " + f.Name + " " + f.Value
		}
		out = append(out, title)
	}
	if len(v.sel) == 2 {
		p, q := between(v.scene.curve(v.sel[0]), v.scene.curve(v.sel[1]))
		out = append(out, "Distance "+v.distance(p, q, v.sel...))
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
		return v.s.Empty("Reading "+name+"...", "", "Cancel", v.cancel)
	case v.scene == nil:
		return fail(v.err)
	}
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().Access(ui.Access{Role: ui.RoleImage, Name: "Drawing", Checked: -1, Expanded: -1}).
		Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	v.box = box
	body := ui.Div().Row().Grow().CrossFill().Shrink().Children(box)
	if v.panel && (v.s.PaneWidth() == 0 || v.s.PaneWidth() >= 480) {
		body.Children(v.side(c))
	}
	foot := ui.Div().Row().CrossFill().H(24).PadXY(10, 0).Gap(12).ItemsCenter().BorderTop(1, c.Line).Children(v.small(v.status(), c.Muted).Grow().Truncate())
	switch {
	case v.loading:
		foot.Children(v.small("Reading it again...", c.Muted))
	case v.err != "":
		foot.Children(v.small("Not read again: "+v.err, c.Red).Truncate())
	}
	return ui.Div().Col().Grow().CrossFill().Shrink().Children(v.bar(c), body, foot)
}

func (v *view) button(icon, name, more string, on bool, run func()) ui.Element {
	c := v.s.Colors()
	color := c.Icon
	b := ui.Div().Size(26, 26).Rounded(5).JustifyCenter().ItemsCenter().HoverBg(c.Hover).PressBg(c.Press).OnClick(run).Role(ui.RoleButton, name)
	if on {
		b.Bg(c.RowFocus)
		color = c.Text
	}
	return v.s.Tip(b.Children(workbench.Icon(icon, 18, color)), name, more)
}

func (v *view) bar(c workbench.Colors) ui.Element {
	return ui.Div().Row().CrossFill().H(36).PadXY(6, 0).Gap(3).ItemsCenter().BorderBottom(1, c.Line).Children(
		v.button("drawing-fit", "Fit", "F", false, v.fitAll),
		v.button("drawing-measure", "Measure", "M: from place to place\nWithout it: click a line or circle for its size, and a second one with Ctrl for the distance", v.measure, v.toggleMeasure),
		ui.Div().Grow(),
		v.button("drawing-panel", "Side panel", "", v.panel, func() { v.panel = !v.panel; v.s.Redraw() }))
}

// side is the panel with what is selected, the drawing's size and its layers.
func (v *view) side(c workbench.Colors) ui.Element {
	d := v.scene.d
	list := ui.Scroll(&v.scroll).Grow().AutoHideBar()
	head := func(s string) {
		list.Children(ui.Div().Row().H(rowH+6).PadXY(12, 0).ItemsCenter().Children(v.small(s, c.Faint)))
	}
	fact := func(f Fact) {
		list.Children(ui.Div().Row().PadXY(12, 2).Gap(8).
			Access(ui.Access{Role: ui.RoleStaticText, Name: f.Name + " " + f.Value, Checked: -1, Expanded: -1}).
			Children(v.small(f.Name, c.Muted).W(74), ui.Wrapped(f.Value, c.Text, panelW-108).SizePx(12)))
	}
	chip := func(label, tip string, run func()) ui.Element {
		return ui.Div().Row().H(22).PadXY(8, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press).
			OnClick(run).Role(ui.RoleButton, tip).Children(v.small(label, c.Text))
	}
	for _, r := range v.sel {
		title, l := v.facts(r)
		head(title)
		for _, f := range l {
			fact(f)
		}
	}
	if len(v.sel) == 2 {
		a, b := v.scene.curve(v.sel[0]), v.scene.curve(v.sel[1])
		p, q := between(a, b)
		head("Between the two")
		fact(Fact{"Distance", v.distance(p, q, v.sel...)})
		if a.round() && b.round() {
			fact(Fact{"Centres", v.long(a.a().dist(b.a()))})
		}
	}
	head("Drawing")
	if v.scene.size.Empty() {
		fact(Fact{"Size", "It has no lines"})
	} else {
		fact(Fact{"Size", v.sizeOf(v.scene.size)})
		if b := v.scene.shownSize(v.shows); b.Empty() {
			fact(Fact{"Shown", "Nothing"})
		} else if b != v.scene.size {
			fact(Fact{"Shown", v.sizeOf(b)})
		}
	}
	if d.Unit == "" {
		says := "The file names no unit"
		if v.unit != "" {
			says += ". Read as " + v.unit
		}
		fact(Fact{"Unit", says})
		row := ui.Div().Row().Padding(4, 12, 4, 12).Gap(4)
		for _, u := range d.Units {
			if u != v.unit {
				row.Children(chip("It is "+u, "The numbers are "+u, func() { v.unit = u; v.s.Redraw() }))
			}
		}
		list.Children(row)
	}
	for _, f := range d.Facts {
		fact(f)
	}
	missing := slices.Clip(d.Missing)
	several := func(n int, one, many string) {
		switch {
		case n == 1:
			missing = append(missing, "1 "+one)
		case n > 1:
			missing = append(missing, strconv.Itoa(n)+" "+many)
		}
	}
	several(v.scene.dense, "hatch of too many lines: it is filled instead", "hatches of too many lines: they are filled instead")
	several(v.scene.undone, "filled area that is too large", "filled areas that are too large")
	if len(missing) > 0 {
		head("Not drawn")
		for _, s := range missing {
			list.Children(ui.Div().Row().PadXY(12, 2).Gap(6).Access(ui.Access{Role: ui.RoleStaticText, Name: s, Checked: -1, Expanded: -1}).
				Children(workbench.Icon("warning", 14, c.Yellow), ui.Wrapped(s, c.Text, panelW-48).SizePx(12)))
		}
	}
	head("Layers")
	for i := range d.Layers {
		list.Children(v.layerRow(c, i))
	}
	if slices.Contains(v.shows, false) {
		list.Children(ui.Div().Row().Padding(6, 12, 8, 12).Children(chip("Show all", "Show all layers", v.all)))
	}
	return ui.Div().Col().W(panelW).CrossFill().BorderLeft(1, c.Line).Children(list)
}

func (v *view) layerRow(c workbench.Colors, i int) ui.Element {
	l := &v.scene.d.Layers[i]
	icon, color, eye, verb := "drawing-eye", c.Text, c.Icon, "Hide "
	if !v.shows[i] {
		icon, color, eye, verb = "drawing-hidden", c.Faint, c.Faint, "Show "
	}
	swatch := c.Text
	if l.Color.A > 0 {
		swatch = readable(l.Color, c.Panel, c.Text)
	}
	return ui.Div().Row().H(rowH).PadXY(8, 0).Gap(6).Rounded(5).ItemsCenter().Clip().HoverBg(c.Hover).
		OnClick(func() { v.switchLayer(i) }).OnDoubleClick(func() { v.only(i) }).
		OnSecondaryClick(func() {
			v.s.OpenMenu(v.x, v.y, []workbench.MenuItem{{Label: strings.TrimSpace(verb), Run: func() { v.switchLayer(i) }},
				{Label: "Show only this layer", Run: func() { v.only(i) }}, {Label: "Show all layers", Run: v.all}})
		}).
		Role(ui.RoleButton, verb+l.Name).
		Children(workbench.Icon(icon, 16, eye), ui.Div().Size(10, 10).Rounded(3).Bg(swatch), v.text(l.Name, color).Grow().Truncate(),
			v.small(strconv.Itoa(v.scene.layers[i].count), c.Muted))
}
