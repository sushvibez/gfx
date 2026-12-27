//go:build !js

package render

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// A second Renderer3D of a device and format compiles nothing, draws the same
// picture, also once the first is released, and leaves with the device.
func TestNew3DSharesPipelines(t *testing.T) {
	inst, err := gpu.NewInstance(wgpuLib(t))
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
	errs := gpu.ErrorCount()
	const w, h = 160, 100
	target, depth := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm), dev.CreateDepthTexture(w, h)
	view, depthView := target.CreateView(), depth.CreateView()
	eye := core.V3(2, 2, 6)
	vp := core.Mat4Perspective(1.0, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0.5, 0), core.V3(0, 1, 0)))
	picture := func(r *Renderer3D) []byte {
		t.Helper()
		r.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
		r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, 1, 0)), &Material{Color: RGBA{R: 1, G: 0.5, B: 0.2, A: 1}})
		r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(1, 1, 1)), &Material{Color: RGBA{R: 0.2, G: 0.5, B: 1, A: 0.5}})
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, view, depthView, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	a, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	first := picture(a)
	if l := lumAt(first, w, w/2, h/2); l < 20 {
		t.Fatalf("nothing in the picture: %v", l)
	}
	built := pipeBuilds.pipelines.Load()
	b, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	if n := pipeBuilds.pipelines.Load() - built; n != 0 {
		t.Errorf("the second renderer built %d pipelines", n)
	}
	a.Release()
	if !bytes.Equal(picture(b), first) {
		t.Error("the second renderer draws another picture")
	}
	// Another format has its own.
	c, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	if pipeBuilds.pipelines.Load() == built {
		t.Error("a renderer for another format uses the first one's pipelines")
	}
	c.Release()
	b.Release()
	if e := gpu.ErrorCount(); e != errs {
		t.Errorf("%d GPU errors", e-errs)
	}
	for _, x := range []interface{ Release() }{view, depthView, target, depth} {
		x.Release()
	}
	dev.Release()
	if n := postPipesFor(dev); n != 0 {
		t.Errorf("%d pipelines still cached after the device was released", n)
	}
}
