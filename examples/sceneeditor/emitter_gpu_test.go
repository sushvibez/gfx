//go:build linux || windows

package main

import (
	"image"
	"os"
	"strconv"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render/particles"
)

// The emitter's preview (roadmap G3-30): the editor's own session on a
// headless device, driven through its UI.

const previewW, previewH = 1100, 680

func needGPU(t *testing.T) {
	t.Helper()
	for _, p := range plat.LibPaths() {
		if _, err := os.Stat(p); err == nil {
			return
		}
	}
	if os.Getenv("GFX_WGPU_LIB") == "" {
		t.Skip("no wgpu-native (scripts/fetch-wgpu.sh)")
	}
}

// gpuHarness is the harness over the program's own session: the UI the
// window has, the renderer and the viewport the window draws.
type gpuHarness struct {
	*harness
	s    *session
	dev  *gpu.Device
	q    *gpu.Queue
	view *gpu.TextureView
}

func newGPUHarness(t *testing.T, emitterPath string) *gpuHarness {
	t.Helper()
	needGPU(t)
	doc, lib := defaultScene()
	e, err := NewEditor(doc, lib)
	if err != nil {
		t.Fatal(err)
	}
	if err := openEmitters(e, "", emitterPath, false); err != nil {
		t.Fatal(err)
	}
	inst, err := gpu.NewInstance(plat.LibPaths()...)
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	q := dev.Queue()
	target := dev.CreateRenderTexture(previewW, previewH, gpu.FormatRGBA8Unorm)
	s, err := newSession(e, dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	g := &gpuHarness{harness: &harness{t: t, e: e, u: s.u, v3: s.v3, vp: s.vp, cam: s.cam}, s: s, dev: dev, q: q, view: target.CreateView()}
	g.layout()
	return g
}

// frame draws a frame of the editor and returns the viewport's picture.
func (g *gpuHarness) frame() *image.RGBA {
	g.t.Helper()
	if err := g.s.frame(g.dev, g.q, g.view, previewW, previewH); err != nil {
		g.t.Fatal(err)
	}
	img, err := g.s.v3.ReadImage(g.q)
	if err != nil {
		g.t.Fatal(err)
	}
	return img
}

// viewportOf is where a world point is in the viewport's picture, in
// pixels, and how many pixels a metre across the view is there.
func (g *gpuHarness) viewportOf(p core.Vec3) (x, y, perMetre float32) {
	w, h := g.s.v3.Size()
	pw, _ := g.s.v3.PixelSize()
	vp, eye := g.cam.ViewProj(w, h)
	c := vp.MulVec4(core.Vec4{X: p.X, Y: p.Y, Z: p.Z, W: 1})
	scale := float32(pw) / float32(w)
	// A metre across the view at p's distance: from a point a metre up
	// the camera's own up axis.
	up := core.V3(0, 1, 0)
	fwd := p.Sub(eye).Normalize()
	right := fwd.Cross(up).Normalize()
	q := p.Add(right.Cross(fwd).Normalize())
	c2 := vp.MulVec4(core.Vec4{X: q.X, Y: q.Y, Z: q.Z, W: 1})
	x, y = (c.X/c.W+1)/2*float32(w)*scale, (1-c.Y/c.W)/2*float32(h)*scale
	x2, y2 := (c2.X/c2.W+1)/2*float32(w)*scale, (1-c2.Y/c2.W)/2*float32(h)*scale
	return x, y, core.V3(x2-x, y2-y, 0).Length()
}

// lit lists the pixels of a that are brighter than b's by more than 8 of
// 255 in some channel: what the emitter added to the picture.
func lit(a, b *image.RGBA) []image.Point {
	var out []image.Point
	for y := 0; y < a.Rect.Dy(); y++ {
		for x := 0; x < a.Rect.Dx(); x++ {
			i := y*a.Stride + x*4
			for k := 0; k < 3; k++ {
				if int(a.Pix[i+k])-int(b.Pix[i+k]) > 8 {
					out = append(out, image.Pt(x, y))
					break
				}
			}
		}
	}
	return out
}

// typeBounds types a box into the inspector's six bounds fields, each
// axis in the order that never has the box inside out on the way.
func (g *gpuHarness) typeBounds(lo, hi [3]float32) {
	g.t.Helper()
	text := func(v float32) string { return strconv.FormatFloat(float64(v), 'g', -1, 32) }
	for a, axis := range []string{"x", "y", "z"} {
		_, cur, _ := g.e.SelectedEmitter()
		if lo[a] > cur.BoundsHi[a] {
			g.typeInto("emitter-hi-"+axis, text(hi[a]))
			g.typeInto("emitter-lo-"+axis, text(lo[a]))
		} else {
			g.typeInto("emitter-lo-"+axis, text(lo[a]))
			g.typeInto("emitter-hi-"+axis, text(hi[a]))
		}
	}
	if o, ok := g.object("inspector-status"); ok {
		g.t.Fatalf("typing the bounds %v to %v: %s", lo, hi, o.Text)
	}
}

// TestEditorEmitterPreview: the viewport runs the emitter with the values
// the designer typed, in the program that was already running. After a
// new rate and new bounds go in through the inspector, the renderer's own
// emitter (the same one: nothing is made again) has them, has restarted
// for the rate and not for the bounds, and has spawned what the new rate
// spawns; the viewport's picture shows the particles where the CPU oracle
// of the edited description has them, all inside the edited bounds'
// outline on screen; bounds typed to where the camera does not look take
// the emitter out of the picture (they are what it is culled by), and
// undoing that brings it back.
func TestEditorEmitterPreview(t *testing.T) {
	g := newGPUHarness(t, "") // the keys are the session's own: newSession installs the editor's keymap
	before := gpu.ErrorCount()
	orig := defaultEmitter()

	// The emitter as opened, 90 ticks in.
	if err := g.s.stepEmitters(90); err != nil {
		t.Fatal(err)
	}
	g.frame()
	pe := g.s.emitters[sparksNode]
	if pe == nil || len(g.s.emitters) != 1 {
		t.Fatalf("the session runs %d emitters, want the sparks'", len(g.s.emitters))
	}
	em := pe.em
	if got := em.Params(); got != orig {
		t.Fatalf("the preview's emitter has %+v, want the resource %+v", got, orig)
	}
	if st := em.Stats(); st.Tick != 90 || st.Spawned != 360 {
		t.Fatalf("90 ticks at 240 a second: %+v", st)
	}

	// The designer's edit, through the inspector.
	g.selectInOutliner("sparks")
	g.typeInto("emitter-rate", "450")
	g.frame()
	if g.s.emitters[sparksNode].em != em {
		t.Fatal("the edit made the preview a new emitter")
	}
	if got := em.Params().Rate; got != 450 {
		t.Fatalf("after the rate edit the preview's emitter has rate %v", got)
	}
	if st := em.Stats(); st.Tick != 0 || st.Spawned != 0 {
		t.Fatalf("a new rate restarts the emitter: %+v", st)
	}
	if err := g.s.stepEmitters(90); err != nil {
		t.Fatal(err)
	}
	lo, hi := [3]float32{-1.25, 0, -1.25}, [3]float32{1.25, 1.25, 1.25}
	g.typeBounds(lo, hi)
	g.u.FocusID("")
	shown := g.frame()
	want := orig
	want.Rate, want.BoundsLo, want.BoundsHi = 450, lo, hi
	if got := em.Params(); got != want || g.s.emitters[sparksNode].em != em {
		t.Fatalf("after the edits the preview's emitter has %+v, want %+v", got, want)
	}
	oracle := particles.NewEmitter(want)
	for i := 0; i < 90; i++ {
		oracle.Step()
	}
	st := em.Stats()
	if st.Tick != 90 || st.Spawned != oracle.Spawned || st.Spawned != 675 || em.Live() != oracle.Live() || st.Culled || st.Dropped != 0 {
		t.Fatalf("90 ticks at 450 a second, the bounds edited on the way: %+v, %d live; the oracle spawned %d, %d live", st, em.Live(), oracle.Spawned, oracle.Live())
	}

	// The picture: what the emitter adds to it.
	em.Hidden = true
	without := g.frame()
	em.Hidden = false
	pix := lit(shown, without)
	if len(pix) < 300 {
		t.Fatalf("the emitter lights %d pixels of the viewport", len(pix))
	}
	// The edited bounds' outline on screen, and the oracle's particles.
	origin := g.e.EmitterPreviews()[0].Origin
	box := image.Rectangle{Min: image.Pt(1<<30, 1<<30), Max: image.Pt(-1<<30, -1<<30)}
	for c := 0; c < 8; c++ {
		p := origin
		for a, v := range []*float32{&p.X, &p.Y, &p.Z} {
			if c>>a&1 == 0 {
				*v += lo[a]
			} else {
				*v += hi[a]
			}
		}
		x, y, _ := g.viewportOf(p)
		box = box.Union(image.Rect(int(x), int(y), int(x)+1, int(y)+1))
	}
	type dot struct{ x, y, r float32 }
	var dots []dot
	inBox := 0
	for _, sp := range oracle.Sprites(nil, particles.Vec3{X: float64(origin.X), Y: float64(origin.Y), Z: float64(origin.Z)}) {
		p := core.V3(float32(sp.Pos.X), float32(sp.Pos.Y), float32(sp.Pos.Z))
		rel := p.Sub(origin)
		if rel.X >= lo[0] && rel.X <= hi[0] && rel.Y >= lo[1] && rel.Y <= hi[1] && rel.Z >= lo[2] && rel.Z <= hi[2] {
			inBox++
		}
		x, y, perMetre := g.viewportOf(p)
		dots = append(dots, dot{x, y, float32(sp.Radius)*perMetre + 2})
	}
	if inBox != len(dots) || len(dots) != oracle.Live() {
		t.Fatalf("%d of the oracle's %d particles are inside the edited bounds: the test's bounds do not hold its emitter", inBox, len(dots))
	}
	outside, stray := 0, 0
	covered := make([]bool, len(dots))
	for _, p := range pix {
		if !p.In(box.Inset(-3)) {
			outside++
		}
		nearDot := false
		for i, d := range dots {
			dx, dy := float32(p.X)+0.5-d.x, float32(p.Y)+0.5-d.y
			if dx*dx+dy*dy <= d.r*d.r {
				nearDot, covered[i] = true, true
			}
		}
		if !nearDot {
			stray++
		}
	}
	seen := 0
	for _, c := range covered {
		if c {
			seen++
		}
	}
	t.Logf("the emitter lights %d pixels of the %dx%d viewport, the bounds' outline is %v; %d outside it, %d not on a particle of the oracle's; %d of its %d particles are lit",
		len(pix), shown.Rect.Dx(), shown.Rect.Dy(), box, outside, stray, seen, len(dots))
	if outside != 0 {
		t.Errorf("%d lit pixels are outside the edited bounds' outline %v", outside, box)
	}
	if stray*50 > len(pix) {
		t.Errorf("%d of %d lit pixels are not on a particle the oracle has", stray, len(pix))
	}
	if seen*10 < len(dots)*8 {
		t.Errorf("%d of the oracle's %d particles are lit in the picture", seen, len(dots))
	}

	// Bounds are what the emitter is culled by: a box behind the camera
	// takes it out of the picture, though it goes on stepping.
	g.selectInOutliner("sparks")
	w, h := g.s.v3.Size()
	_, eye := g.cam.ViewProj(w, h)
	behind := eye.Add(eye.Sub(g.cam.Target).Scale(3)).Sub(origin)
	steps := len(g.e.hist.done)
	g.typeBounds([3]float32{behind.X - 1, behind.Y - 1, behind.Z - 1}, [3]float32{behind.X + 1, behind.Y + 1, behind.Z + 1})
	g.u.FocusID("")
	if err := g.s.stepEmitters(1); err != nil {
		t.Fatal(err)
	}
	culled := g.frame()
	if st := em.Stats(); !st.Culled || st.Tick != 91 {
		t.Fatalf("bounds behind the camera: %+v, want culled at tick 91", st)
	}
	if n := len(lit(culled, without)); n != 0 {
		t.Fatalf("culled, the emitter still lights %d pixels", n)
	}
	for i := 0; len(g.e.hist.done) > steps; i++ {
		if i == 8 {
			t.Fatalf("eight Ctrl+Z in the program's session undid nothing (%d history steps, want %d): its keymap is not the editor's", len(g.e.hist.done), steps)
		}
		g.ctrl('z', false)
	}
	back := g.frame()
	if st := em.Stats(); st.Culled || em.Params() != want {
		t.Fatalf("after undoing the bounds: %+v, %+v", st, em.Params())
	}
	if n := len(lit(back, without)); n < 300 {
		t.Fatalf("after undoing the bounds the emitter lights %d pixels", n)
	}
	if gpu.ErrorCount() != before {
		t.Fatal("GPU validation errors")
	}
}
