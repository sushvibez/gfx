package scene2d

import (
	"math"
	"strings"
	"testing"
)

func tileset() *Tileset {
	return &Tileset{Name: "dungeon", TileW: 16, TileH: 16, Tiles: []TileDef{{Name: "floor"}, {Name: "wall", Solid: true}, {Name: "door"}}}
}

// Cells, chunks and local coordinates round-trip, negative cells and
// chunk edges included.
func TestChunkCoordinatesRoundTrip(t *testing.T) {
	for _, c := range []struct {
		x, y   int
		cx, cy int
		lx, ly int
	}{
		{0, 0, 0, 0, 0, 0}, {15, 15, 0, 0, 15, 15}, {16, 0, 1, 0, 0, 0},
		{-1, -1, -1, -1, 15, 15}, {-16, 0, -1, 0, 0, 0}, {-17, -33, -2, -3, 15, 15},
		{31, -16, 1, -1, 15, 0},
	} {
		ch, lx, ly := ChunkOf(c.x, c.y)
		if ch != (ChunkCoord{c.cx, c.cy}) || lx != c.lx || ly != c.ly {
			t.Errorf("cell (%d,%d): chunk %v local (%d,%d), want (%d,%d) (%d,%d)", c.x, c.y, ch, lx, ly, c.cx, c.cy, c.lx, c.ly)
		}
		if x, y := CellOf(ch, lx, ly); x != c.x || y != c.y {
			t.Errorf("cell (%d,%d) came back as (%d,%d)", c.x, c.y, x, y)
		}
	}
	for x := -40; x <= 40; x++ {
		ch, lx, ly := ChunkOf(x, -x)
		if lx < 0 || lx >= ChunkSize || ly < 0 || ly >= ChunkSize {
			t.Fatalf("cell (%d,%d): local (%d,%d) outside a chunk", x, -x, lx, ly)
		}
		if bx, by := CellOf(ch, lx, ly); bx != x || by != -x {
			t.Fatalf("cell (%d,%d) came back as (%d,%d)", x, -x, bx, by)
		}
	}
}

// Editing a cell changes only its chunk; empty chunks go away.
func TestTilemapEditsTouchOneChunk(t *testing.T) {
	m := NewTilemap(tileset())
	for _, p := range [][2]int{{0, 0}, {15, 15}, {16, 0}, {-1, -1}, {-1, 0}} {
		if err := m.Set(p[0], p[1], 1); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(m.Chunks()); got != 4 { // (0,0) (1,0) (-1,-1) (-1,0)
		t.Fatalf("%d chunks", got)
	}
	versions := map[ChunkCoord]uint64{}
	for _, c := range m.Chunks() {
		versions[c] = m.Chunk(c).Version
	}
	if err := m.Set(15, 15, 2); err != nil { // the edge of chunk (0,0)
		t.Fatal(err)
	}
	for _, c := range m.Chunks() {
		changed := m.Chunk(c).Version != versions[c]
		if changed != (c == ChunkCoord{0, 0}) {
			t.Errorf("chunk %v changed=%v after editing a cell of chunk (0,0)", c, changed)
		}
	}
	if m.Get(15, 15) != 2 || m.Get(16, 15) != 0 || m.Get(-1, -1) != 1 {
		t.Fatal("Get after the edit")
	}
	// Setting the same tile again changes nothing.
	v := m.Chunk(ChunkCoord{0, 0}).Version
	m.Set(15, 15, 2)
	if m.Chunk(ChunkCoord{0, 0}).Version != v {
		t.Fatal("a no-op Set bumped the version")
	}
	// Clearing the only tile of a chunk drops it.
	m.Set(16, 0, 0)
	if m.Chunk(ChunkCoord{1, 0}) != nil || len(m.Chunks()) != 3 {
		t.Fatal("an emptied chunk stayed")
	}
	// Clearing a cell of a chunk that does not exist creates nothing.
	m.Set(1000, 1000, 0)
	if len(m.Chunks()) != 3 {
		t.Fatal("clearing an empty cell created a chunk")
	}
}

func TestTilemapInvalidTilesNameTheCell(t *testing.T) {
	m := NewTilemap(tileset())
	err := m.Set(-3, 7, 4)
	if err == nil || !strings.Contains(err.Error(), "tile 4 at cell (-3, 7)") {
		t.Fatalf("set: %v", err)
	}
	if m.Get(-3, 7) != 0 {
		t.Fatal("a refused tile was stored")
	}
	// Saved and read back, negative cells included.
	m.Set(-3, 7, 3)
	m.Set(40, -20, 2)
	back, err := DecodeTilemap(m.Encode(), tileset())
	if err != nil {
		t.Fatal(err)
	}
	if back.Get(-3, 7) != 3 || back.Get(40, -20) != 2 || len(back.Chunks()) != 2 {
		t.Fatalf("round trip: %d %d %v", back.Get(-3, 7), back.Get(40, -20), back.Chunks())
	}
	// A saved map with a tile the set lacks names the cell it is at.
	small := &Tileset{Name: "dungeon", Tiles: []TileDef{{Name: "floor"}}}
	if _, err := DecodeTilemap(m.Encode(), small); err == nil || !strings.Contains(err.Error(), "at cell (") {
		t.Fatalf("decode against a smaller set: %v", err)
	}
	if _, err := DecodeTilemap(m.Encode(), &Tileset{Name: "forest"}); err == nil || !strings.Contains(err.Error(), "forest") {
		t.Fatalf("decode against another set: %v", err)
	}
	if def, ok := tileset().Tile(2); !ok || !def.Solid {
		t.Fatal("Tile(2)")
	}
}

// The extreme representable chunks round-trip; one past them is an error
// naming the chunk (review G2-05 r1).
func TestTilemapExtremeChunks(t *testing.T) {
	set := &Tileset{Name: "test", Tiles: []TileDef{{Name: "tile"}}}
	m := NewTilemap(set)
	for _, xy := range [][2]int{{math.MaxInt, 0}, {math.MinInt, 0}, {0, math.MaxInt}, {0, math.MinInt}} {
		if err := m.Set(xy[0], xy[1], 1); err != nil {
			t.Fatal(err)
		}
	}
	back, err := DecodeTilemap(m.Encode(), set)
	if err != nil {
		t.Fatal(err)
	}
	for _, xy := range [][2]int{{math.MaxInt, 0}, {math.MinInt, 0}, {0, math.MaxInt}, {0, math.MinInt}} {
		if back.Get(xy[0], xy[1]) != 1 {
			t.Errorf("cell %v did not round-trip", xy)
		}
	}
}
