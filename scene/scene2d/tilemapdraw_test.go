package scene2d

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

func bigMap(t *testing.T, w, h int) *Tilemap {
	t.Helper()
	m := NewTilemap(tileset())
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if err := m.Set(x, y, TileID(1+(x+y)%3)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return m
}

// Panning over a large map visits a bounded number of chunks: only those
// the view overlaps, rebuilt the first time they are seen and not after.
func TestTilemapPanIsBounded(t *testing.T) {
	m := bigMap(t, 512, 256) // 32×16 = 512 chunks
	v := NewTilemapView(m)
	cam := Camera{PixelsPerUnit: 16, Width: 800, Height: 600, Pos: core.V2(25, 20)}
	// 800×600 px at 16 px a cell is 50×37.5 cells: at most 5×4 chunks.
	maxVisible := 0
	totalRebuilt := 0
	for i := 0; i < 400; i++ {
		cam.Pos.X = 25 + float32(i)*1.1 // pan right across the map
		v.Prepare(cam)
		if v.Stats.Visible > maxVisible {
			maxVisible = v.Stats.Visible
		}
		totalRebuilt += v.Stats.Rebuilt
	}
	if maxVisible > 20 || maxVisible < 12 {
		t.Fatalf("up to %d chunks visible at once, want 12..20", maxVisible)
	}
	// Every chunk crossed is built once: the pan covers about 29 columns of
	// 3 or 4 chunk rows.
	if totalRebuilt > 32*4 {
		t.Fatalf("%d rebuilds over the pan; chunks are being rebuilt again", totalRebuilt)
	}
	v.Prepare(cam)
	if v.Stats.Rebuilt != 0 {
		t.Fatalf("a still frame rebuilt %d chunks", v.Stats.Rebuilt)
	}
}

// One cell edit rebuilds one chunk.
func TestTilemapEditRebuildsOneChunk(t *testing.T) {
	m := bigMap(t, 64, 64)
	v := NewTilemapView(m)
	cam := Camera{PixelsPerUnit: 8, Width: 640, Height: 640, Pos: core.V2(32, 32)} // sees the whole map
	v.Prepare(cam)
	if v.Stats.Visible != 16 || v.Stats.Rebuilt != 16 {
		t.Fatalf("first frame: %+v", v.Stats)
	}
	m.Set(17, 40, 2) // chunk (1, 2)
	v.Prepare(cam)
	if v.Stats.Rebuilt != 1 {
		t.Fatalf("after one edit: rebuilt %d chunks, want 1", v.Stats.Rebuilt)
	}
	// Clearing a whole chunk drops it from the view and the cache.
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			m.Set(x, y, 0)
		}
	}
	v.Prepare(cam)
	if v.Stats.Visible != 15 || len(v.cache) != 15 {
		t.Fatalf("after clearing a chunk: %+v, cache %d", v.Stats, len(v.cache))
	}
}

// TestTilemapCacheFollowsMap: chunks emptied out of view, and those of a map
// that was replaced, are forgotten at the next frame, also when the new map
// has the old one's version.
func TestTilemapCacheFollowsMap(t *testing.T) {
	m := NewTilemap(tileset())
	m.Set(0, 0, 1)
	m.Set(40, 0, 1)
	v := NewTilemapView(m)
	cam := Camera{PixelsPerUnit: 8, Width: 80, Height: 80}
	v.Prepare(cam)
	cam.Pos.X = 40
	v.Prepare(cam)
	if len(v.cache) != 2 {
		t.Fatalf("%d chunks kept, want the 2 seen", len(v.cache))
	}
	m.Set(0, 0, 0) // out of view
	v.Prepare(cam)
	if len(v.cache) != 1 {
		t.Errorf("%d chunks kept after one was emptied, want 1", len(v.cache))
	}
	other := NewTilemap(tileset())
	for range 3 { // to the same version, 3
		other.Set(-40, 0, 3-other.Get(-40, 0))
	}
	if other.version != m.version {
		t.Fatalf("versions %d and %d, want equal ones", other.version, m.version)
	}
	v.Map = other
	v.Prepare(cam)
	if len(v.cache) != 0 {
		t.Errorf("%d chunks of the old map kept", len(v.cache))
	}
}

// TestCameraProjection: a projection worked out once puts points, bit for
// bit, where WorldToScreen's formula does.
func TestCameraProjection(t *testing.T) {
	for _, cam := range []Camera{{}, {Rot: 0.7, Zoom: 1.3, PixelsPerUnit: 16, Width: 801, Height: 599, Pos: core.V2(1e6, -3)}, {Rot: -3, Width: 10, Height: 10}} {
		view := cam.projection()
		for _, p := range []core.Vec2{{}, {X: 1e6, Y: 2}, {X: -0.1, Y: 7.3}} {
			k := one(cam.PixelsPerUnit) * one(cam.Zoom)
			s, co := math32.Sincos(-cam.Rot)
			dx, dy := p.X-cam.Pos.X, p.Y-cam.Pos.Y
			want := core.V2(co*k*dx-s*k*dy+cam.Width/2, -s*k*dx-co*k*dy+cam.Height/2)
			if got := view.screen(p); got != want || cam.WorldToScreen(p) != want {
				t.Errorf("%+v: %v is at %v, want %v", cam, p, got, want)
			}
		}
	}
}
