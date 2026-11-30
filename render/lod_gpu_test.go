//go:build !js

package render

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// TestLODDebugView (roadmap G3-09): the cooked sphere's levels, chosen by
// distance through Select and drawn in the debug view, show each level's
// colour at the centre of the picture — green close up through red far
// away — and the coarser levels draw fewer triangles.
func TestLODDebugView(t *testing.T) {
	const w, h = 160, 120
	out, err := LODCooker{}.Cook(content.Asset{Source: "rock.glb", Data: sphereGLB(64)})
	if err != nil {
		t.Fatal(err)
	}
	levels, err := DecodeLODs(out["lods.bin"])
	if err != nil {
		t.Fatal(err)
	}
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = 0
	fs.Ambient = RGBA{R: 1, G: 1, B: 1, A: 1}
	r3.SetFrameSettings(fs)
	set := r3.NewLODSet(levels)
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	depth := dev.CreateTexture2D(w, h, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	dview := depth.CreateView()
	defer func() { dview.Release(); depth.Release(); view.Release(); target.Release() }()
	const fov = 0.9
	// Distances at which the set's bounding sphere projects to 400, 180,
	// 90 and 30 px on a 720-px-high view: levels 0 to 3.
	for want, px := range []float32{400, 180, 90, 30} {
		dist := set.Radius * 720 / (px * math32.Tan(fov/2))
		eye := core.V3(0, 0, dist)
		l := set.Select(0, core.Mat4Identity(), eye, fov, 720)
		if l != want {
			t.Fatalf("at distance %v: level %d, want %d", dist, l, want)
		}
		// Drawn close enough to probe, in the debug colour.
		cam := core.V3(0, 0, 4)
		vp := core.Mat4Perspective(fov, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(cam, core.Vec3{}, core.V3(0, 1, 0)))
		r3.Begin(vp, core.V3(0, -1, -1), cam)
		r3.DrawMaterial(set.Levels[l], core.Mat4Identity(), &Material{Color: LODDebugColor(l), Roughness: 1})
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		i := (h/2*w + w/2) * 4
		got := [3]float32{float32(pix[i]), float32(pix[i+1]), float32(pix[i+2])}
		c := LODDebugColor(l)
		order := func(a [3]float32) [3]bool { return [3]bool{a[0] > a[1], a[1] > a[2], a[0] > a[2]} }
		if order(got) != order([3]float32{c.R, c.G, c.B}) || got[0]+got[1]+got[2] < 60 {
			t.Errorf("level %d drawn %v at the centre, want the hue of %v", l, got, c)
		}
		if l > 0 && set.Tris[l] >= set.Tris[l-1] {
			t.Errorf("level %d has %d triangles, level %d %d", l, set.Tris[l], l-1, set.Tris[l-1])
		}
	}
}
