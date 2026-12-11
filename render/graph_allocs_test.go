//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// postGraphAllocs is what one warm frame through a Post with its bloom on
// allocates, the chain recorded directly or through the render graph.
func postGraphAllocs(t *testing.T, viaGraph bool) float64 {
	t.Helper()
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	r.SetFrameSettings(fs)
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	post.UseGraph = viaGraph
	if post.Settings.Bloom <= 0 {
		post.Settings.Bloom = 0.5
	}
	post.Resize(128, 128)
	target := dev.CreateRenderTexture(128, 128, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	r.KeepDepth = true
	eye := core.V3(0, 3, 6)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	mat := &Material{Color: RGBA{R: 1, G: 0.8, B: 0.5, A: 1}, Unlit: true, Emission: 20}
	defer mat.Release()
	return frameAllocs(func() {
		r.Begin(vp, core.V3(-0.3, -1, -0.2), eye)
		r.DrawMaterial(r.CubeMesh(), core.Mat4Identity(), mat)
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		post.Render(enc, view)
		q.Submit(enc.Finish())
	})
}

// The bloom chain recorded through the render graph allocates no more a
// frame than recorded directly: the graph keeps its handles and working
// lists, and bloomGraph its names and callbacks (TestPostBloomThroughGraph
// holds the two pictures equal).
func TestAllocsPostGraph(t *testing.T) {
	direct, graph := postGraphAllocs(t, false), postGraphAllocs(t, true)
	t.Logf("a Post frame with bloom: %.0f allocs recorded directly, %.0f through the graph", direct, graph)
	if graph > direct {
		t.Errorf("through the graph: %.0f allocs a frame, %.0f directly", graph, direct)
	}
}
