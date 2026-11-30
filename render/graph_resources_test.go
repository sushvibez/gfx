package render

import (
	"strings"
	"testing"

	"github.com/sushvibez/gfx/gpu"
)

// graphErr declares through fn on a graph with no device and returns
// ExecuteInto's error: validation runs before anything touches the GPU.
func graphErr(fn func(g *Graph)) error {
	g := NewGraph(nil, nil)
	fn(g)
	return g.ExecuteInto(nil, nil)
}

func noop(*gpu.RenderPass) {}

// TestGraphValidation (roadmap G3-11): a frame that reads a transient no
// pass writes, uses a depth format as colour or the reverse, reads what
// it writes, or writes a transient twice fails before any GPU work,
// naming the pass and the resource.
func TestGraphValidation(t *testing.T) {
	cases := []struct {
		name, want string
		fn         func(g *Graph)
	}{
		{"missing producer", `pass "tonemap" reads "lit", which no pass writes (missing producer)`, func(g *Graph) {
			lit := g.TextureOf("lit", 8, 8, gpu.FormatRGBA16Float)
			g.AddPass("tonemap", PassDesc{ToTarget: true, Reads: []*GraphTexture{lit}}, noop)
		}},
		{"missing buffer producer", `pass "draw" reads buffer "cull"`, func(g *Graph) {
			b := g.Buffer("cull", 64)
			g.AddPass("draw", PassDesc{ToTarget: true, ReadBuffers: []*GraphBuffer{b}}, noop)
		}},
		{"depth as colour", `pass "scene": depth texture "z" used as a colour target`, func(g *Graph) {
			z := g.TextureOf("z", 8, 8, gpu.FormatDepth32Float)
			g.AddPass("scene", PassDesc{Color: z}, noop)
			g.AddPass("final", PassDesc{ToTarget: true, Reads: []*GraphTexture{z}}, noop)
		}},
		{"colour as depth", `pass "scene": colour texture "c" used as a depth target`, func(g *Graph) {
			c := g.TextureOf("c", 8, 8, gpu.FormatRGBA8Unorm)
			g.AddPass("scene", PassDesc{ToTarget: true, Depth: c}, noop)
		}},
		{"read what it writes", `pass "blur" reads "a", which it also writes`, func(g *Graph) {
			a := g.TextureOf("a", 8, 8, gpu.FormatRGBA8Unorm)
			g.AddPass("blur", PassDesc{Color: a, Reads: []*GraphTexture{a}}, noop)
			g.AddPass("final", PassDesc{ToTarget: true, Reads: []*GraphTexture{a}}, noop)
		}},
		{"two writers", `pass "second" writes "a", which pass "first" already writes`, func(g *Graph) {
			a := g.TextureOf("a", 8, 8, gpu.FormatRGBA8Unorm)
			g.AddPass("first", PassDesc{Color: a}, noop)
			g.AddPass("second", PassDesc{Color: a}, noop)
			g.AddPass("final", PassDesc{ToTarget: true, Reads: []*GraphTexture{a}}, noop)
		}},
	}
	for _, c := range cases {
		err := graphErr(c.fn)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want …%s…", c.name, err, c.want)
		}
	}
	// An imported texture needs no producer, and a dead pass reading a
	// missing one is culled, not an error: validation passes, and the
	// frame goes on to record (which, with no device, panics — caught).
	func() {
		defer func() { recover() }()
		err := graphErr(func(g *Graph) {
			ext := g.Import("ui", nil, 8, 8, gpu.FormatRGBA8Unorm)
			ghost := g.TextureOf("ghost", 8, 8, gpu.FormatRGBA8Unorm)
			dead := g.TextureOf("dead", 8, 8, gpu.FormatRGBA8Unorm)
			g.AddPass("unused", PassDesc{Color: dead, Reads: []*GraphTexture{ghost}}, noop)
			g.AddPass("final", PassDesc{ToTarget: true, Reads: []*GraphTexture{ext}}, noop)
		})
		if err != nil {
			t.Errorf("imported read / culled dead pass: %v", err)
		}
	}()
}
