//go:build !js

package render

import (
	"bytes"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// drawCalls is what one Render encoded.
type drawCalls struct{ draws, binds, pipes, bufs int64 }

// countRender records the frame's draw list and returns the encoding calls
// Render made (the bufs are vertex- and index-buffer sets together).
func countRender(t *testing.T, r *Renderer3D, dev *gpu.Device, q *gpu.Queue, view, dview *gpu.TextureView) drawCalls {
	t.Helper()
	enc := dev.CreateCommandEncoder()
	d0, b0, p0, _, v0, _, _ := gpu.CallStats()
	if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
		t.Fatal(err)
	}
	d1, b1, p1, _, v1, _, _ := gpu.CallStats()
	q.Submit(enc.Finish())
	return drawCalls{d1 - d0, b1 - b0, p1 - p0, v1 - v0}
}

// drawTargets is a colour and a depth target of one size.
func drawTargets(dev *gpu.Device, w, h int) (target *gpu.Texture, view, dview *gpu.TextureView, release func()) {
	target = dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view = target.CreateView()
	depth := dev.CreateDepthTexture(w, h)
	dview = depth.CreateView()
	return target, view, dview, func() { dview.Release(); depth.Release(); view.Release(); target.Release() }
}

// Two hundred draws that go round two meshes and two materials: what the
// state filter saves on its own, and what ordering the opaque draws adds.
func TestDrawStateCalls(t *testing.T) {
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	r.SetShadowArea(core.V3(0, 0, 0), 40)
	_, view, dview, release := drawTargets(dev, 128, 128)
	defer release()

	meshes := [2]*Mesh{r.CubeMesh(), r.SphereMesh()}
	mats := [2]*Material{
		{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.8},
		{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 1}, Roughness: 0.4},
	}
	defer mats[0].Release()
	defer mats[1].Release()
	eye := core.V3(0, 30, 40)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 200).Mul(core.Mat4LookAt(eye, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	const n = 200
	frame := func(material bool) drawCalls {
		r.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
		for i := 0; i < n; i++ {
			model := core.Mat4Translate(core.V3(float32(i%20)*2-19, 0, float32(i/20)*2-9))
			if material {
				r.DrawMaterial(meshes[i%2], model, mats[i/2%2])
			} else {
				r.Draw(meshes[i%2], model, RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1})
			}
		}
		return countRender(t, r, dev, q, view, dview)
	}
	modes := func(material bool) (plain, filtered, sorted drawCalls) {
		r.noStateFilter, r.noDrawSort = true, true
		plain = frame(material)
		r.noStateFilter = false
		filtered = frame(material)
		r.noDrawSort = false
		sorted = frame(material)
		return
	}

	plain, filtered, sorted := modes(true)
	t.Logf("material, %d draws, shadow pass and main pass together:", n)
	t.Logf("  every state set:   %+v", plain)
	t.Logf("  filtered:          %+v", filtered)
	t.Logf("  filtered, ordered: %+v", sorted)
	if plain.draws != 2*n || filtered.draws != 2*n || sorted.draws != 2*n {
		t.Errorf("draws: %d, %d, %d, want %d each", plain.draws, filtered.draws, sorted.draws, 2*n)
	}
	if plain.bufs != 4*n {
		t.Errorf("unfiltered buffer sets: %d, want %d (the measure has moved)", plain.bufs, 4*n)
	}
	// The meshes alternate, so the filter alone cannot drop a buffer set;
	// it must not add one either.
	if filtered.bufs > plain.bufs || filtered.binds > plain.binds || filtered.pipes > plain.pipes {
		t.Errorf("filtering added calls: %+v, was %+v", filtered, plain)
	}
	// Ordered, each pass sets two meshes' buffers per material at most.
	if sorted.bufs > 2*2*2*2 {
		t.Errorf("ordered buffer sets: %d, want at most 16", sorted.bufs)
	}
	if sorted.binds > 2*2+2 {
		t.Errorf("ordered bind group sets: %d, want at most 6", sorted.binds)
	}

	// One mesh drawn again and again is where the filter alone pays.
	meshes[1] = meshes[0]
	plain, filtered, _ = modes(true)
	t.Logf("material, one mesh: every state set %+v, filtered %+v", plain, filtered)
	if filtered.bufs != 4 {
		t.Errorf("one mesh, filtered: %d buffer sets, want 4 (two a pass)", filtered.bufs)
	}
	plain, filtered, _ = modes(false)
	t.Logf("legacy, one mesh:   every state set %+v, filtered %+v", plain, filtered)
	if filtered.bufs != 4 {
		t.Errorf("legacy, one mesh, filtered: %d buffer sets, want 4", filtered.bufs)
	}
}

// A mixed frame (opaque, masked, blended, double-sided and legacy draws
// queued in turn, under the sun, a shadow-casting spot and the sky map) is
// the same picture to the byte with the state filter and the draw order on
// as with both off.
func TestDrawStateSamePicture(t *testing.T) {
	const w, h = 256, 256
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	fs := DefaultFrameSettings()
	fs.Wetness = 0.4 // the sky map's depth pass
	r.SetFrameSettings(fs)
	r.SetShadowArea(core.V3(0, 0, 0), 24)
	r.SetSpotLights([]SpotLight{{Pos: core.V3(2, 12, 3), Dir: core.V3(-0.1, -1, -0.2), Color: RGBA{R: 1, G: 0.9, B: 0.7, A: 1},
		Energy: 150, Range: 40, Angle: 0.9, Shadow: true}})
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()

	// A checkerboard of holes for the masked material.
	const tw = 8
	tex := make([]byte, tw*tw*4)
	for i := 0; i < tw*tw; i++ {
		a := byte(255)
		if (i%tw+i/tw)%2 == 0 {
			a = 0
		}
		copy(tex[i*4:], []byte{220, 200, 90, a})
	}
	holes := r.NewImage3D(tw, tw, tex)
	defer holes.Release()
	mats := []*Material{
		{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.8},
		{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 1}, Roughness: 0.3, Metallic: 0.6},
		{Albedo: holes, Roughness: 0.7, DoubleSided: true}, // masked
		{Color: RGBA{R: 0.3, G: 0.9, B: 0.4, A: 1}, Alpha: 0.5},
		{Color: RGBA{R: 0.9, G: 0.9, B: 0.3, A: 1}, Roughness: 0.6, DoubleSided: true},
		{Color: RGBA{R: 0.9, G: 0.3, B: 0.9, A: 1}, Alpha: 0.4, DoubleSided: true},
	}
	for _, m := range mats {
		defer m.Release()
	}
	floor := &Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}, Roughness: 0.9}
	defer floor.Release()
	meshes := []*Mesh{r.CubeMesh(), r.SphereMesh(), r.ConeMesh(), r.CylinderMesh()}
	eye := core.V3(6, 9, 13)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 1, 0), core.V3(0, 1, 0)))

	shot := func(plain bool) ([]byte, drawCalls) {
		r.noStateFilter, r.noDrawSort = plain, plain
		r.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
		for i := 0; i < 48; i++ {
			// Three levels, so shapes stand in front of and over each
			// other and the blended ones have opaque ones behind them.
			p := core.V3(float32(i%6)*2.2-5.5, 0.6+float32(i%3)*1.3, float32(i/6%4)*2.2-3.3)
			model := core.Mat4Translate(p).Mul(core.Mat4Scale(core.V3(1.1, 1.1, 1.1)))
			if i%7 == 3 {
				r.Draw(meshes[i%len(meshes)], model, RGBA{R: 0.6, G: 0.6, B: 0.9, A: 1})
				continue
			}
			if i == 20 {
				r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(40, 1, 40))), floor)
			}
			r.DrawMaterial(meshes[i%len(meshes)], model, mats[i*5%len(mats)])
		}
		calls := countRender(t, r, dev, q, view, dview)
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return pix, calls
	}
	want, before := shot(true)
	got, after := shot(false)
	again, _ := shot(true)
	t.Logf("every state set %+v, filtered and ordered %+v", before, after)
	if !bytes.Equal(want, again) {
		t.Fatal("the same frame drawn twice the same way differs: the comparison proves nothing")
	}
	if !bytes.Equal(want, got) {
		diff := 0
		for i := 0; i < len(want); i += 4 {
			if !bytes.Equal(want[i:i+4], got[i:i+4]) {
				diff++
			}
		}
		dumpPNG(t, want, w, h, "drawstate-before")
		dumpPNG(t, got, w, h, "drawstate-after")
		t.Errorf("%d of %d pixels differ with the state filter and the draw order on", diff, w*h)
	}
	// The picture must be a scene, not a blank target.
	seen := map[[3]byte]bool{}
	for i := 0; i < len(want); i += 4 {
		seen[[3]byte{want[i] >> 4, want[i+1] >> 4, want[i+2] >> 4}] = true
	}
	if len(seen) < 40 {
		t.Errorf("only %d colours in the picture: the scene did not draw", len(seen))
	}
}

// orderDraws groups the opaque items by variant, material and mesh in the
// order each first came, keeps the blended ones after them far to near,
// and allocates nothing once its scratch has grown.
func TestOrderDraws(t *testing.T) {
	meshes := [2]*Mesh{{}, {}}
	mats := [3]*Material{{}, {}, {}}
	r := &Renderer3D{}
	add := func(mesh, mat, variant int, depth float32) {
		r.mitems = append(r.mitems, matItem{mesh: meshes[mesh], mat: mats[mat], variant: variant, depth: depth})
	}
	add(1, 1, 0, 0) // 0
	add(0, 2, 2, 5) // 1: blended, nearer
	add(0, 0, 0, 0) // 2
	add(1, 1, 1, 0) // 3: double-sided
	add(1, 0, 0, 0) // 4
	add(0, 2, 2, 9) // 5: blended, farther
	add(0, 1, 0, 0) // 6
	add(1, 1, 0, 0) // 7
	add(0, 2, 2, 5) // 8: blended, as near as 1 and queued after it
	add(1, 0, 0, 0) // 9
	r.orderDraws()
	// Variant 0: material 1 came first and mesh 1 before mesh 0, then
	// material 0 the same way; variant 1; the blended, far to near.
	want := []int{0, 7, 6, 4, 9, 2, 3, 5, 1, 8}
	if !slices.Equal(r.order, want) || r.opaque != 7 {
		t.Errorf("order %v, %d opaque; want %v, 7", r.order, r.opaque, want)
	}
	r.noDrawSort = true
	r.orderDraws()
	if want := []int{0, 2, 3, 4, 6, 7, 9, 5, 1, 8}; !slices.Equal(r.order, want) {
		t.Errorf("unsorted order %v, want %v", r.order, want)
	}
	r.noDrawSort = false
	for i := 0; i < 500; i++ {
		add(i%2, i%3, i/7%2, 0)
		add(i%2, 2, 2, float32(i%13))
	}
	r.orderDraws()
	if n := testing.AllocsPerRun(20, r.orderDraws); n != 0 {
		t.Errorf("orderDraws allocates %.0f times a frame", n)
	}
}
