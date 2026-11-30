package scene2d

import (
	"bytes"
	"testing"
)

// waterSet: tiles 1..16 are water variants for masks 0..15, tile 17 grass.
func waterSet() (*Tileset, *Autotiler) {
	set := &Tileset{Name: "terrain"}
	var water Terrain
	water.Name, water.Base = "water", 16 // the full-mask tile doubles as base
	for m := 0; m < 16; m++ {
		set.Tiles = append(set.Tiles, TileDef{Name: "water"})
		water.Variants[m] = TileID(m + 1)
	}
	set.Tiles = append(set.Tiles, TileDef{Name: "grass"})
	return set, NewAutotiler(water)
}

func maskAt(m *Tilemap, x, y int) int { return int(m.Get(x, y)) - 1 }

// TestTerrainNeighboursAcrossChunks (roadmap G2-17): a stroke across the
// x 15|16 chunk boundary gets end, middle and end variants; painting a
// cell above, across the y 15|16 boundary, updates the cell below it in
// the other chunk; one Undo reverts the neighbour too.
func TestTerrainNeighboursAcrossChunks(t *testing.T) {
	set, auto := waterSet()
	m := NewTilemap(set)
	e := NewTileEditor(m)
	e.Terrain, e.Brush = auto, 1
	e.Press(Cell{14, 15})
	e.Drag(Cell{17, 15})
	e.Release(Cell{17, 15})
	for x, want := range map[int]int{14: TerrainE, 15: TerrainE | TerrainW, 16: TerrainE | TerrainW, 17: TerrainW} {
		if got := maskAt(m, x, 15); got != want {
			t.Errorf("(%d, 15) shows mask %04b, want %04b", x, got, want)
		}
	}
	strip := m.Encode()
	e.Press(Cell{16, 16}) // above (16,15), in chunk (1,1)
	e.Release(Cell{16, 16})
	if got := maskAt(m, 16, 15); got != TerrainE|TerrainW|TerrainN {
		t.Errorf("(16, 15) under the new cell: mask %04b, want E|W|N", got)
	}
	if got := maskAt(m, 16, 16); got != TerrainS {
		t.Errorf("(16, 16): mask %04b, want S", got)
	}
	if !e.Undo() || !bytes.Equal(m.Encode(), strip) {
		t.Error("one Undo did not revert the neighbour's variant with the paint")
	}
	// Erasing the middle of the strip turns its neighbours into ends.
	e.Tool = ToolErase
	e.Press(Cell{15, 15})
	e.Release(Cell{15, 15})
	if maskAt(m, 14, 15) != 0 || maskAt(m, 16, 15) != TerrainE {
		t.Errorf("after erasing (15,15): (14,15) %04b, (16,15) %04b", maskAt(m, 14, 15), maskAt(m, 16, 15))
	}
}

// TestTerrainDeterministic: the same shape painted in two different
// orders (and one drawn without the editor, then re-tiled) gives the same
// tiles; another terrain or plain tile next to water does not join it.
func TestTerrainDeterministic(t *testing.T) {
	shape := []Cell{{15, 14}, {15, 15}, {15, 16}, {16, 15}, {14, 15}, {16, 16}, {17, 16}, {-1, 15}, {0, 15}}
	paint := func(order []Cell) []byte {
		set, auto := waterSet()
		m := NewTilemap(set)
		m.Set(17, 15, 17) // grass beside the water
		e := NewTileEditor(m)
		e.Terrain, e.Brush = auto, 1
		for _, c := range order {
			e.Press(c)
			e.Release(c)
		}
		return m.Encode()
	}
	fwd := paint(shape)
	rev := make([]Cell, len(shape))
	for i, c := range shape {
		rev[len(shape)-1-i] = c
	}
	if !bytes.Equal(fwd, paint(rev)) {
		t.Error("painting order changed the tiles")
	}
	set, auto := waterSet()
	m := NewTilemap(set)
	m.Set(17, 15, 17)
	for _, c := range shape {
		m.Set(c.X, c.Y, 5)
	}
	if _, err := auto.Retile(m, shape); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fwd, m.Encode()) {
		t.Error("Retile of the same shape differs from painting it")
	}
	if got := maskAt(m, 16, 15); got != TerrainN|TerrainW {
		t.Errorf("(16,15) next to grass: mask %04b, want N|W (grass is not water)", got)
	}
	if m.Get(17, 15) != 17 {
		t.Error("the grass was re-tiled")
	}
}
