//go:build !js

package mdui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/md/mdrender"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

const rigW, rigH = 400, 300

// rig paints UIs into a texture the way ui/shell does: a partial frame is
// drawn over the last one, restricted to the damage.
type rig struct {
	t      *testing.T
	device *gpu.Device
	queue  *gpu.Queue
	r      *render.Renderer2D
	font   *render.Font
	scale  float32
}

func newRig(t *testing.T) *rig {
	inst, err := gpu.NewInstance(wgpuLib(t))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.New2D(device, device.Queue(), gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	font, err := r.NewFont(goregular.TTF, 15)
	if err != nil {
		t.Fatal(err)
	}
	return &rig{t: t, device: device, queue: device.Queue(), r: r, font: font, scale: 1}
}

// screen is a texture and the UI shown on it.
type screen struct {
	*rig
	u    *ui.UI
	tex  *gpu.Texture
	view *gpu.TextureView
}

func (g *rig) screen(view func() ui.Element) *screen {
	s := &screen{rig: g, u: ui.New(g.r, g.font, view)}
	s.tex = g.device.CreateRenderTexture(rigW, rigH, gpu.FormatRGBA8Unorm)
	s.view = s.tex.CreateView()
	g.t.Cleanup(func() { s.view.Release(); s.tex.Release() })
	s.u.EnableDamage(true)
	return s
}

// frame paints a frame and returns its damage.
func (s *screen) frame() (ui.Rect, bool) {
	k := s.scale
	w, h := rigW/k, rigH/k
	s.r.Begin(rigW, rigH)
	s.r.SetScale(k)
	s.u.Layout(w, h)
	s.u.PrepareDamage()
	d, full := s.u.Damage()
	if !full {
		s.r.FillRect(d.X, d.Y, d.W, d.H, render.RGBA{A: 1})
	}
	s.u.Frame(w, h)
	enc := s.device.CreateCommandEncoder()
	var pass *gpu.RenderPass
	if full {
		pass = enc.BeginRenderPass(s.view, gpu.Color{A: 1})
	} else {
		pass = enc.BeginRenderPassLoad(s.view)
		x0, y0 := int(max(d.X, 0)*k), int(max(d.Y, 0)*k)
		x1, y1 := min(int((d.X+d.W)*k)+1, rigW), min(int((d.Y+d.H)*k)+1, rigH)
		s.r.SetDamage(x0, y0, max(x1-x0, 0), max(y1-y0, 0))
	}
	err := s.r.Flush(pass)
	s.r.ClearDamage()
	if err != nil {
		s.t.Fatal(err)
	}
	pass.End()
	s.queue.Submit(enc.Finish())
	return d, full
}

func (s *screen) pixels() []byte {
	s.t.Helper()
	pix, err := s.device.ReadTexture(s.queue, s.tex, rigW, rigH)
	if err != nil {
		s.t.Fatal(err)
	}
	return bytes.Clone(pix)
}

func samePixels(t *testing.T, what string, got, want []byte) {
	t.Helper()
	n, lit, first := 0, 0, -1
	for i := 0; i < len(want); i += 4 {
		if want[i]|want[i+1]|want[i+2] != 0 {
			lit++
		}
		if !bytes.Equal(got[i:i+4], want[i:i+4]) {
			if n++; first < 0 {
				first = i / 4
			}
		}
	}
	if n > 0 {
		t.Errorf("%s: %d pixels differ, the first at %d,%d", what, n, first%rigW, first/rigW)
	}
	if lit < 500 {
		t.Errorf("%s: only %d pixels drawn, the comparison says nothing", what, lit)
	}
}

func testPNG(t *testing.T, w, h int, c color.Color) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// longDoc has at least this many lines, of every kind of block.
func longDoc(lines int) string {
	var b strings.Builder
	for i := 0; i < lines; i += 33 {
		fmt.Fprintf(&b, "## Section %d\n\nSome **bold** text with `code`, ~~struck~~, a [link](https://example.com) "+
			"and enough words to wrap, ![](small.png) x<sup>2</sup>.\n\n![](tall.png)\n\n- one\n- two\n  - nested\n- [x] done\n\n"+
			"> a quote\n>\n> - with a list\n>\n> > and `a` quote\n> > ```\n> > with code\n> > ```\n\n"+
			"```go\nfunc f%d() int {\n\treturn %d\n}\n```\n\n"+
			"| a | b |\n| - | - |\n| a cell with enough words in it to wrap onto more lines than one | 2 |\n| 3 | ![](small.png) |\n\n", i, i, i)
	}
	return b.String()
}

func testImages(t *testing.T) *mdrender.Images {
	im := mdrender.NewImages(t.TempDir())
	if err := im.Add("small.png", testPNG(t, 20, 34, color.NRGBA{R: 200, G: 80, B: 20, A: 255})); err != nil {
		t.Fatal(err)
	}
	if err := im.Add("tall.png", testPNG(t, 90, 260, color.NRGBA{R: 20, G: 160, B: 90, A: 255})); err != nil {
		t.Fatal(err)
	}
	return im
}

// A page in a Scroll, drawn only where it shows, is the page drawn whole:
// the same pixels at every offset.
func TestClippedPageIsTheWholePage(t *testing.T) {
	g := newRig(t)
	opts := Dark(14)
	opts.Images = testImages(t)
	for name, src := range map[string]string{
		"mixed":     longDoc(400),
		"one quote": "> " + strings.ReplaceAll(longDoc(100), "\n", "\n> "),
		"one code":  "```\n" + strings.Repeat("some code\n", 300) + "```",
		"one table": "| a | b |\n|---|---|\n" + strings.Repeat("| a cell with enough words in it to wrap onto more lines | `2` |\n", 100),
	} {
		st := &ui.ScrollState{}
		var el *Element
		clipped := g.screen(func() ui.Element {
			el = Markdown(src, 360, opts)
			return ui.Div().P(10).Children(ui.Scroll(st).W(380).H(250).Children(el))
		})
		whole := g.screen(func() ui.Element {
			return ui.Div().P(10).Children(ui.Scroll(st).W(380).H(250).Children(
				ui.NewCanvasFlow(360, func(*render.Renderer2D, *render.Font, float32) float32 { return el.Page().H },
					func(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
						el.Page().Draw(r, fontsFor(r, f, opts.Style.Size), rect.X, rect.Y)
					})))
		})
		for _, g.scale = range []float32{1, 1.5} {
			clipped.u.ForceFullRedraw()
			whole.u.ForceFullRedraw()
			st.Y = 0
			clipped.frame()
			bottom := el.Page().H
			for i, y := range []float32{0, 3.5, 61, 130, 222.25, 310, 415, 503.75, 640, bottom / 2, bottom - 400, bottom} {
				st.Y = y
				clipped.u.ForceFullRedraw() // even where the last offset is this one
				clipped.frame()
				whole.frame()
				samePixels(t, fmt.Sprintf("%s, scale %v, offset %v (%d)", name, g.scale, y, i), clipped.pixels(), whole.pixels())
				if el.drawn == 0 || el.drawn > len(el.Page().Ops)/2 {
					t.Errorf("%s at %v: drew %d of %d ops", name, y, el.drawn, len(el.Page().Ops))
				}
			}
		}
		g.scale = 1
	}
}

// What a page costs a frame is what shows of it, and nothing at all when
// something else is what changed.
func TestLongPageCostsWhatShows(t *testing.T) {
	g := newRig(t)
	opts := Dark(14)
	src := longDoc(5000)
	v := NewView(src, opts)
	for _, kind := range []string{"element", "view"} {
		var el *Element
		var page ui.Element
		st := &ui.ScrollState{}
		blink := uint32(0)
		s := g.screen(func() ui.Element {
			if kind == "element" {
				el = Markdown(src, 300, opts)
				page = el
			} else {
				page = v.Element(300)
			}
			return ui.Div().Row().Gap(10).Children(
				ui.Div().W(20).H(20).Bg(ui.RGB(blink)),
				ui.Scroll(st).W(320).H(250).Children(page))
		})
		s.frame()
		st.Y = 5000
		s.frame()
		if el != nil {
			if n := len(el.Page().Ops); n < 5000 || el.drawn == 0 || el.drawn > 400 {
				t.Errorf("%s: drew %d of %d ops", kind, el.drawn, n)
			}
			el.drawn = 0
		}
		for range 3 {
			blink += 0x102030
			d, full := s.frame()
			if full || d.W > 24 || d.H > 24 {
				t.Errorf("%s: damage %v (full %v) for a 20x20 box's change", kind, d, full)
			}
			if el != nil && el.drawn != 0 {
				t.Errorf("%s: %d ops drawn for a change elsewhere", kind, el.drawn)
			}
		}
	}
}

// Everything that changes how a page looks repaints it: after each change
// the damaged frame is the frame drawn from nothing.
func TestPageRepaintsWhenItChanges(t *testing.T) {
	g := newRig(t)
	gates := map[string]chan struct{}{"/element.png": make(chan struct{}), "/view.png": make(chan struct{})}
	data := testPNG(t, 60, 40, color.NRGBA{B: 250, A: 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-gates[r.URL.Path]
		w.Write(data)
	}))
	defer srv.Close()
	for _, kind := range []string{"element", "view"} {
		opts := Dark(14)
		opts.Images = testImages(t)
		src := "Hello [link](#x)\n\n![](" + srv.URL + "/" + kind + ".png)\n\n" + longDoc(60)
		width := float32(360)
		st := &ui.ScrollState{}
		v := NewView(src, opts)
		build := func() ui.Element {
			var el ui.Element
			if kind == "element" {
				el = Markdown(src, width, opts)
			} else {
				el = v.Element(width)
			}
			return ui.Div().Children(ui.Scroll(st).W(380).H(280).Children(el))
		}
		s, fresh := g.screen(build), g.screen(build)
		s.frame()
		last := s.pixels()
		step := func(what string) {
			t.Helper()
			what = kind + ", " + what
			if _, full := s.frame(); full {
				t.Errorf("%s: a full frame, which says nothing", what)
			}
			got := s.pixels()
			if bytes.Equal(got, last) {
				t.Errorf("%s: nothing was repainted", what)
			}
			last = got
			fresh.u.ForceFullRedraw()
			fresh.frame()
			samePixels(t, what, got, fresh.pixels())
			if d, full := s.frame(); full || d.W != 0 {
				t.Errorf("%s: the frame after still has damage %v (full %v)", what, d, full)
			}
		}
		close(gates["/"+kind+".png"])
		opts.Images.Wait()
		step("picture arrived")
		*opts.Style = *mdrender.LightStyle(14)
		opts.Style.Text = render.RGBA{R: 1, A: 1}
		step("theme changed")
		opts.Style.Size = 17
		step("font size changed")
		width = 250
		step("width changed")
		st.Y = 120
		step("scrolled")
		g.scale = 1.25
		step("scale changed")
		g.scale = 1
		step("scale changed back")
		if kind == "view" {
			v.SelectAll()
			step("selected")
			v.caret = v.anchor
			v.caret.Op += 20
			step("selection moved")
			v.hasSel = false
			step("selection cleared")
		}
		st.Y = 0
		src = "Other words\n\n" + src
		v.SetSource(src)
		step("text changed")
	}
}

// One view shown twice in a frame, at two widths, draws each at its own
// and lays neither out again.
func TestOnePageAtTwoWidths(t *testing.T) {
	g := newRig(t)
	src := longDoc(3000) // too long for its pages to be kept for being small
	v := NewView(src, Dark(14))
	pages := func(els []*Element) (ps []*mdrender.Page) {
		for _, e := range els {
			ps = append(ps, e.Page())
		}
		return ps
	}
	var els []*Element
	s := g.screen(func() ui.Element {
		els = []*Element{Markdown(src, 100, v.opts), Markdown(src, 250, v.opts), Markdown(src, 100, v.opts)}
		return ui.Div().Row().Children(els[0], els[1], els[2], v.Element(250), v.Element(100))
	})
	s.frame()
	before, revs := pages(els), pageRevs.Load()
	if before[0] != before[2] || before[0].W != 100 || before[1].W != 250 {
		t.Errorf("pages %v wide, %v and %v", before[0].W, before[1].W, before[2].W)
	}
	for range 3 {
		s.u.ForceFullRedraw()
		s.frame()
	}
	for i, p := range pages(els) {
		if p != before[i] {
			t.Errorf("page %d was laid out again", i)
		}
	}
	if n := pageRevs.Load() - revs; n != 0 {
		t.Errorf("%d layouts with nothing changed", n)
	}
	// Many small texts, each its own width, are all kept too.
	s = g.screen(func() ui.Element {
		col := ui.Div().Col()
		for i := range 40 {
			col.Children(Markdown("word", 50+float32(i), v.opts))
		}
		return col
	})
	s.frame()
	revs = pageRevs.Load()
	s.u.ForceFullRedraw()
	s.frame()
	if n := pageRevs.Load() - revs; n != 0 {
		t.Errorf("%d layouts of a word at 40 widths, with nothing changed", n)
	}
}

// Links are found on a page that was not drawn this frame, and a View
// shown twice is pressed where the pointer is.
func TestClickOnAPageNotRedrawn(t *testing.T) {
	g := newRig(t)
	var el *Element
	blink := uint32(0)
	s := g.screen(func() ui.Element {
		el = Markdown("[here](there)", 200, Dark(14))
		blink += 0x102030
		return ui.Div().P(30).Gap(10).Children(el, ui.Div().W(20).H(20).Bg(ui.RGB(blink)))
	})
	s.frame()
	s.frame()
	if el.drawn != 0 {
		t.Fatal("an unchanged page was drawn again")
	}
	l := el.Page().Links[0]
	if dest, ok := el.Click(30+l.X+2, 30+l.Y+2); !ok || dest != "there" {
		t.Errorf("click found %q, %v", dest, ok)
	}

	v := NewView("[here](there)", Dark(14))
	followed := 0
	v.opts.OnLink = func(string) { followed++ }
	s = g.screen(func() ui.Element {
		return ui.Div().Col().Children(
			ui.Div().H(100).Children(v.Element(200)), ui.Div().H(100).Children(v.Element(200)))
	})
	s.frame()
	for _, y := range []float32{0, 100} {
		ev := app.MouseEvent{Kind: app.MouseDown, Button: 1, X: l.X + 2, Y: y + l.Y + 2}
		up := ev
		up.Kind = app.MouseUp
		s.u.Mouse([]app.MouseEvent{ev, up})
		s.frame()
	}
	if followed != 2 {
		t.Errorf("%d of 2 clicks on the same view's two places followed the link", followed)
	}
}

// Editing a document leaves no trail of its old versions.
func TestEditedVersionsAreLetGo(t *testing.T) {
	g := newRig(t)
	src := longDoc(40)
	v := NewView(src, Dark(14))
	s := g.screen(func() ui.Element {
		return ui.Div().Col().Children(v.Element(300), Markdown(src, 200, v.opts))
	})
	// Old versions live as long as a tree shows them: a frame or two.
	live := func() int {
		runtime.GC()
		docs.Lock()
		defer docs.Unlock()
		n := 0
		for _, ws := range docs.m {
			for _, w := range ws {
				if d := w.Value(); d != nil && strings.HasSuffix(d.src, src[len(src)-200:]) {
					n++
				}
			}
		}
		return n
	}
	base := src
	for i := range 50 {
		src = fmt.Sprintf("edit %d ", i) + base
		v.SetSource(src)
		s.frame()
	}
	s.frame()
	s.frame()
	n := live()
	for i := 0; i < 20 && n > 2; i++ { // the collector may need a second look
		time.Sleep(5 * time.Millisecond)
		n = live()
	}
	if n < 1 || n > 2 {
		t.Errorf("%d versions of an edited document kept, want the one on screen", n)
	}
	// Resizing keeps a handful of pages, not one a width.
	d := v.document()
	for w := range 30 {
		d.layout(pageKey{r: g.r, w: 200 + float32(w), st: *v.opts.Style}, g.font)
	}
	ops := 0
	for _, p := range d.pages {
		ops += len(p.page.Ops)
	}
	if len(d.pages) > keepPages && ops > keepOps {
		t.Errorf("%d pages of %d ops kept after a resize", len(d.pages), ops)
	}
}
