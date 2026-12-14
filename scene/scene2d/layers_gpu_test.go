//go:build !js

package scene2d

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/physics/p2"
	"github.com/sushvibez/gfx/render"
)

// drawQueue renders a queue offscreen (needs wgpu-native; skips without).
func drawQueue(t testing.TB, w, h int, draw func(r *render.Renderer2D)) []byte {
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

// Tilemap pixel probes: a red/blue checkerboard drawn through a camera at
// a fractional offset leaves no background showing between tiles (no
// seams), and each tile lands on its cell.
func TestTilemapSeamsAndPlacement(t *testing.T) {
	const W, H = 160, 160
	cam := Camera{PixelsPerUnit: 13.37, Width: W, Height: H, Pos: core.V2(4.31, 4.17)}
	var view *TilemapView
	pix := drawQueue(t, W, H, func(r *render.Renderer2D) {
		pixels := make([]byte, 8*4*4)
		for y := 0; y < 4; y++ {
			for x := 0; x < 8; x++ {
				c := [4]byte{255, 0, 0, 255}
				if x >= 4 {
					c = [4]byte{0, 0, 255, 255}
				}
				copy(pixels[(y*8+x)*4:], c[:])
			}
		}
		a := render.NewAtlas(r.NewImage(8, 4, pixels), 8, 4)
		red, _ := a.Add("red", 0, 0, 4, 4)
		blue, _ := a.Add("blue", 4, 0, 4, 4)
		m := NewTilemap(&Tileset{Name: "check", Tiles: []TileDef{{Region: red}, {Region: blue}}})
		for y := 0; y < 9; y++ {
			for x := 0; x < 9; x++ {
				m.Set(x, y, TileID(1+(x+y)%2))
			}
		}
		view = NewTilemapView(m)
		view.Draw(r, cam)
	})
	// The map covers world [0,9)²; sample every pixel well inside it.
	lo := cam.WorldToScreen(core.V2(0.5, 8.5))
	hi := cam.WorldToScreen(core.V2(8.5, 0.5))
	for y := int(lo.Y); y < int(hi.Y); y++ {
		for x := int(lo.X); x < int(hi.X); x++ {
			if x < 0 || y < 0 || x >= W || y >= H {
				continue
			}
			i := (y*W + x) * 4
			if r, b := pix[i], pix[i+2]; r < 100 && b < 100 {
				t.Fatalf("a seam at (%d,%d): (%d,%d,%d)", x, y, pix[i], pix[i+1], pix[i+2])
			}
		}
	}
	// Placement: cell (0,0) is red, (1,0) blue, (0,1) blue.
	for _, c := range []struct {
		x, y  int
		isRed bool
	}{{0, 0, true}, {1, 0, false}, {0, 1, false}, {3, 3, true}} {
		p := cam.WorldToScreen(core.V2(float32(c.x)+0.5, float32(c.y)+0.5))
		i := (int(p.Y)*W + int(p.X)) * 4
		if got := pix[i] > 200; got != c.isRed {
			t.Errorf("cell (%d,%d) at (%.0f,%.0f): red=%v", c.x, c.y, p.X, p.Y, got)
		}
	}
	if view.Stats.Drawn != view.Stats.Visible || view.Stats.Tiles != 81 {
		t.Fatalf("stats %+v", view.Stats)
	}
}

// tileRegion is a plain 16-pixel tile.
func tileRegion(r *render.Renderer2D) render.AtlasRegion {
	reg, _ := render.NewAtlas(r.NewImage(16, 16, make([]byte, 16*16*4)), 16, 16).Add("a", 0, 0, 16, 16)
	return reg
}

// BenchmarkSpriteQueue: a frame of 5000 sprites on three layers, one of them
// sorted by y, submitted in no order.
func BenchmarkSpriteQueue(b *testing.B) {
	rng := rand.New(rand.NewSource(1))
	items := make([]SpriteItem, 5000)
	for i := range items {
		items[i] = SpriteItem{Layer: rng.Intn(3), ID: uint64(i), Pos: core.V2(rng.Float32()*100, rng.Float32()*60)}
	}
	q := SpriteQueue{Layers: map[int]Layer{0: {Parallax: 0.5}, 1: {YSort: true}}}
	cam := Camera{PixelsPerUnit: 16, Width: 1920, Height: 1080}
	fill := func() {
		q.Reset()
		for _, it := range items {
			q.Add(it)
		}
	}
	b.Run("add", func(b *testing.B) {
		for b.Loop() {
			fill()
		}
	})
	b.Run("add+sort", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			fill()
			q.Sorted()
		}
	})
	b.Run("add+draw", func(b *testing.B) {
		drawQueue(b, 1920, 1080, func(r *render.Renderer2D) {
			reg := tileRegion(r)
			for i := range items {
				items[i].Sprite.Region = reg
			}
			b.ReportAllocs()
			for b.Loop() {
				r.Begin(1920, 1080)
				fill()
				q.Draw(r, cam)
			}
		})
	})
}

// BenchmarkTilemapView: a 1080p view of 16-pixel tiles, all filled, on a map
// of 512 chunks that have all been seen.
func BenchmarkTilemapView(b *testing.B) {
	set := &Tileset{Name: "t", Tiles: []TileDef{{}}}
	m := NewTilemap(set)
	for y := 0; y < 256; y++ {
		for x := 0; x < 512; x++ {
			m.Set(x, y, 1)
		}
	}
	v := NewTilemapView(m)
	v.Prepare(Camera{Pos: core.V2(256, 128), Width: 600, Height: 300})
	cam := Camera{PixelsPerUnit: 16, Width: 1920, Height: 1080, Pos: core.V2(200, 100)}
	b.Run("prepare", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v.Prepare(cam)
		}
	})
	b.Run("draw", func(b *testing.B) {
		drawQueue(b, 1920, 1080, func(r *render.Renderer2D) {
			set.Tiles[0].Region = tileRegion(r)
			v := NewTilemapView(m)
			b.ReportAllocs()
			for b.Loop() {
				r.Begin(1920, 1080)
				v.Draw(r, cam)
			}
			b.ReportMetric(float64(v.Stats.Tiles), "tiles/op")
		})
	})
}

// BenchmarkTileCollisionSync: nothing changed on a map of 512 chunks.
func BenchmarkTileCollisionSync(b *testing.B) {
	m := NewTilemap(&Tileset{Name: "t", Tiles: []TileDef{{Solid: true}}})
	for y := 0; y < 256; y++ {
		for x := 0; x < 512; x++ {
			m.Set(x, y, 1)
		}
	}
	tc := NewTileCollision(m, p2.NewWorld())
	tc.Sync()
	b.ReportAllocs()
	for b.Loop() {
		tc.Sync()
	}
}

// TestDrawLayerParallax: sprites of layers with different parallax, submitted
// mixed, are each drawn where ScreenPos says.
func TestDrawLayerParallax(t *testing.T) {
	const W, H = 200, 100
	cam := Camera{PixelsPerUnit: 10, Width: W, Height: H, Pos: core.V2(4, 0), Rot: 0.3}
	q := SpriteQueue{Layers: map[int]Layer{0: {Parallax: 0.5}, 2: {Fixed: true}}}
	var tint []render.RGBA
	pix := drawQueue(t, W, H, func(r *render.Renderer2D) {
		reg, _ := render.NewAtlas(r.NewImage(4, 4, bytes.Repeat([]byte{255}, 64)), 4, 4).Add("s", 0, 0, 4, 4)
		for i := range 9 {
			c := render.RGBA{R: float32(i+1) / 10, G: 1, A: 1}
			tint = append(tint, c)
			q.Add(SpriteItem{Layer: i % 3, ID: uint64(i), Pos: core.V2(float32(i%3*4-3), float32(i/3*3-3)), Scale: 0.25,
				Sprite: render.Sprite{Region: reg, Pivot: [2]float32{0.5, 0.5}, Tint: c}})
		}
		q.Draw(r, cam)
	})
	for i, it := range q.Sorted() {
		p := q.ScreenPos(it, cam)
		at := (int(p.Y)*W + int(p.X)) * 4
		want := int(tint[it.ID].R*255 + 0.5)
		if got := int(pix[at]); got < want-2 || got > want+2 || pix[at+1] != 255 {
			t.Errorf("item %d (layer %d) is not at %v: pixel %v, want red %d", i, it.Layer, p, pix[at:at+4], want)
		}
	}
}
