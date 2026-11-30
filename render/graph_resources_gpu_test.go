//go:build !js

package render

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/gpu"
)

// TestGraphLifetimesAndAliasing (roadmap G3-11): in a chain a → b → c →
// target of one size, each transient lives from its writer to its last
// reader and goes back to the pool right after, so c takes a's texture
// (aliased) — and the release order is what Lifetimes reports.
func TestGraphLifetimesAndAliasing(t *testing.T) {
	dev, q := headlessDevice(t)
	g := NewGraph(dev, q)
	defer g.Release()
	target := dev.CreateRenderTexture(16, 16, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	defer func() { view.Release(); target.Release() }()
	var texA, texC *gpu.Texture
	a := g.TextureOf("a", 16, 16, gpu.FormatRGBA16Float)
	b := g.TextureOf("b", 16, 16, gpu.FormatRGBA16Float)
	c := g.TextureOf("c", 16, 16, gpu.FormatRGBA16Float)
	g.AddPass("make a", PassDesc{Color: a}, func(*gpu.RenderPass) { texA = a.Texture() })
	g.AddPass("a to b", PassDesc{Color: b, Reads: []*GraphTexture{a}}, noop)
	g.AddPass("b to c", PassDesc{Color: c, Reads: []*GraphTexture{b}}, func(*gpu.RenderPass) { texC = c.Texture() })
	g.AddPass("final", PassDesc{ToTarget: true, Reads: []*GraphTexture{c}}, noop)
	if err := g.Execute(view); err != nil {
		t.Fatal(err)
	}
	want := []Lifetime{{"a", 0, 1, false}, {"b", 1, 2, false}, {"c", 2, 3, true}}
	got := g.Lifetimes()
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("lifetimes %+v, want %+v", got, want)
	}
	if texA == nil || texA != texC {
		t.Errorf("c did not reuse a's texture (a %p, c %p)", texA, texC)
	}
}

// TestGraphHistoryAndDepth: a history written in one frame is the next
// frame's Previous, read back unchanged (and Fresh only on the first);
// a pass with an HDR colour target and a depth target records.
func TestGraphHistoryAndDepth(t *testing.T) {
	dev, q := headlessDevice(t)
	g := NewGraph(dev, q)
	defer g.Release()
	const W, H = 32, 32
	out := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	outView := out.CreateView()
	defer func() { outView.Release(); out.Release() }()
	r2, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	frame := func(clear gpu.Color) []byte {
		fresh := g.Fresh("taa")
		prev, cur := g.History("taa", W, H, gpu.FormatRGBA8Unorm)
		hdr := g.TextureOf("hdr", W, H, gpu.FormatRGBA16Float)
		z := g.TextureOf("z", W, H, gpu.FormatDepth32Float)
		g.AddPass("scene", PassDesc{Color: hdr, Depth: z}, noop)
		g.AddPass("resolve", PassDesc{Color: cur, Clear: clear, Reads: []*GraphTexture{hdr}}, noop)
		var img *Image
		g.AddPass("show prev", PassDesc{ToTarget: true, Reads: []*GraphTexture{prev}}, func(rp *gpu.RenderPass) {
			img = r2.ImageFromView(prev.View(), W, H)
			r2.Begin(W, H)
			r2.DrawImage(img, 0, 0, W, H, RGBA{R: 1, G: 1, B: 1, A: 1})
			if err := r2.Flush(rp); err != nil {
				t.Fatal(err)
			}
		})
		if err := g.Execute(outView); err != nil {
			t.Fatal(err)
		}
		img.Release()
		pix, err := dev.ReadTexture(q, out, W, H)
		if err != nil {
			t.Fatal(err)
		}
		if fresh != (clear == gpu.Color{R: 1, A: 1}) {
			t.Errorf("Fresh %v on the frame clearing %v", fresh, clear)
		}
		return pix
	}
	first := frame(gpu.Color{R: 1, A: 1})  // writes red; shows the fresh (zero) previous
	second := frame(gpu.Color{B: 1, A: 1}) // writes blue; shows last frame's red
	third := frame(gpu.Color{G: 1, A: 1})  // shows blue
	at := func(p []byte) [3]byte { i := (16*W + 16) * 4; return [3]byte{p[i], p[i+1], p[i+2]} }
	if at(first) != [3]byte{0, 0, 0} || at(second) != [3]byte{255, 0, 0} || at(third) != [3]byte{0, 0, 255} {
		t.Errorf("previous shown: %v, %v, %v; want zero, red, blue", at(first), at(second), at(third))
	}
}

// TestPostBloomThroughGraph: the post stack's bloom chain recorded through
// the graph gives the same picture, byte for byte, as recorded directly.
func TestPostBloomThroughGraph(t *testing.T) {
	render := func(viaGraph bool) []byte {
		postSceneEach = func(i int, p *Post) { p.UseGraph = viaGraph }
		defer func() { postSceneEach = nil }()
		return postScene(t, 160, 120, 8, 1, nil, 3)
	}
	direct, graph := render(false), render(true)
	if !bytes.Equal(direct, graph) {
		n := 0
		for i := range direct {
			if direct[i] != graph[i] {
				n++
			}
		}
		t.Errorf("bloom through the graph differs from the direct chain in %d bytes", n)
	}
	var lit int
	for i := 0; i < len(direct); i += 4 {
		if direct[i] > 200 {
			lit++
		}
	}
	if lit == 0 {
		t.Error("nothing bright in the picture: the bloom comparison proves nothing")
	}
}
