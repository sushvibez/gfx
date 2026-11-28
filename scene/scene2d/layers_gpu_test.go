//go:build !js

package scene2d

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// drawQueue renders a queue offscreen (needs wgpu-native; skips without).
func drawQueue(t *testing.T, w, h int, draw func(r *render.Renderer2D)) []byte {
	t.Helper()
	lib := os.Getenv("GFX_WGPU_LIB")
	if lib == "" {
		p, _ := filepath.Abs(filepath.Join("..", "..", "build", "wgpu", gpu.DefaultLibNames()[0]))
		if _, err := os.Stat(p); err != nil {
			t.Skip("wgpu-native not found")
		}
		lib = p
	}
	inst, err := gpu.NewInstance(lib)
	if err != nil {
		t.Skip(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Skip(err)
	}
	queue := device.Queue()
	target := device.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	view := target.CreateView()
	r, err := render.New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	r.Begin(w, h)
	draw(r)
	enc := device.CreateCommandEncoder()
	pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
	if err := r.Flush(pass); err != nil {
		t.Fatal(err)
	}
	pass.End()
	queue.Submit(enc.Finish())
	pix, err := device.ReadTexture(queue, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	return pix
}

// Occlusion probes: with y-sort the nearer (lower) sprite covers the
// farther one whatever the submission order; without it, ID decides.
func TestLayerOcclusionProbes(t *testing.T) {
	const W, H = 100, 100
	solid := func(r *render.Renderer2D, c [4]byte) render.AtlasRegion {
		pix := make([]byte, 4*4*4)
		for i := 0; i < len(pix); i += 4 {
			copy(pix[i:], c[:])
		}
		a := render.NewAtlas(r.NewImage(4, 4, pix), 4, 4)
		reg, _ := a.Add("s", 0, 0, 4, 4)
		return reg
	}
	cam := Camera{PixelsPerUnit: 10, Width: W, Height: H}
	probe := func(ysort bool, redFirst bool) (byte, byte) {
		pix := drawQueue(t, W, H, func(r *render.Renderer2D) {
			red, blue := solid(r, [4]byte{255, 0, 0, 255}), solid(r, [4]byte{0, 0, 255, 255})
			q := SpriteQueue{Layers: map[int]Layer{0: {YSort: ysort}}}
			// Red stands lower (nearer, y -0.5) with ID 1; blue higher (y 0.5)
			// with ID 2, so the two rules disagree. Both 4x4 px sprites scaled to 3x3 world units,
			// centred, overlapping in the middle of the screen.
			r1 := SpriteItem{ID: 1, Pos: core.V2(0, -0.5), Scale: 0.75, Sprite: render.Sprite{Region: red, Pivot: [2]float32{0.5, 0.5}}}
			b1 := SpriteItem{ID: 2, Pos: core.V2(0, 0.5), Scale: 0.75, Sprite: render.Sprite{Region: blue, Pivot: [2]float32{0.5, 0.5}}}
			if redFirst {
				q.Add(r1)
				q.Add(b1)
			} else {
				q.Add(b1)
				q.Add(r1)
			}
			q.Draw(r, cam)
		})
		i := (50*W + 50) * 4 // the overlap, at the screen centre
		return pix[i], pix[i+2]
	}
	for _, redFirst := range []bool{true, false} {
		// Y-sorted: red is nearer, so red covers blue despite its lower ID.
		if rr, bb := probe(true, redFirst); rr < 200 || bb > 50 {
			t.Errorf("y-sort, red submitted first=%v: centre (%d,_,%d), want red", redFirst, rr, bb)
		}
		// Not y-sorted: blue's ID 2 draws after red's ID 1, so blue covers
		// red — and the submission order never matters.
		if rr, bb := probe(false, redFirst); rr > 50 || bb < 200 {
			t.Errorf("no y-sort, red submitted first=%v: centre (%d,_,%d), want blue (higher ID on top)", redFirst, rr, bb)
		}
	}
}
