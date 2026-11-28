package scene2d

import (
	"testing"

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
