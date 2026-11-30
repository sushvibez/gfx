package scene2d

import (
	"bytes"
	"maps"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

func editSet() *Tileset {
	return &Tileset{Name: "edit", TileW: 16, TileH: 16, Tiles: []TileDef{{Name: "grass"}, {Name: "stone", Solid: true}, {Name: "water"}}}
}

// TestTileStrokeCrossesChunksUndoesOnce (roadmap G2-16): a paint gesture
// dragged fast across three chunks fills every cell on its path with no
// gaps; it is one transaction that one Undo reverts exactly and Redo puts
// back.
func TestTileStrokeCrossesChunksUndoesOnce(t *testing.T) {
	m := NewTilemap(editSet())
	m.Set(15, 3, 3) // a cell the stroke paints over: undo must restore it
	before := m.Encode()
	e := NewTileEditor(m)
	e.Brush = 1
	// Three samples only: (12,3) → (20,3) → (20,-3), across chunks (0,0),
	// (1,0) and (1,-1).
	for i, c := range []Cell{{12, 3}, {20, 3}, {20, -3}} {
		var err error
		if i == 0 {
			err = e.Press(c)
		} else {
			err = e.Drag(c)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Release(Cell{20, -3}); err != nil {
		t.Fatal(err)
	}
	for x := 12; x <= 20; x++ {
		if m.Get(x, 3) != 1 {
			t.Fatalf("gap at (%d, 3)", x)
		}
	}
	for y := -3; y <= 3; y++ {
		if m.Get(20, y) != 1 {
			t.Fatalf("gap at (20, %d)", y)
		}
	}
	if len(m.Chunks()) != 3 {
		t.Errorf("stroke touched chunks %v, want three", m.Chunks())
	}
	painted := m.Encode()
	if u, r := e.History(); u != 1 || r != 0 {
		t.Fatalf("history %d/%d after one stroke, want 1/0", u, r)
	}
	if !e.Undo() || !bytes.Equal(m.Encode(), before) {
		t.Fatalf("one Undo did not restore the map:\n%s\nwant\n%s", m.Encode(), before)
	}
	if e.Undo() {
		t.Error("a second Undo found another transaction")
	}
	if !e.Redo() || !bytes.Equal(m.Encode(), painted) {
		t.Error("Redo did not put the stroke back")
	}
}

// TestTileEraseAndRect: erasing is a gesture like painting; a rectangle
// over negative cells fills on release, undoes in one step; a gesture
// that changes nothing is not recorded; a new edit clears redo.
func TestTileEraseAndRect(t *testing.T) {
	m := NewTilemap(editSet())
	e := NewTileEditor(m)
	e.Tool, e.Brush = ToolRect, 2
	e.Press(Cell{-18, -2})
	e.Drag(Cell{0, 0}) // a rectangle fills only on release
	if m.Get(-18, -2) != 0 {
		t.Fatal("the rectangle filled before release")
	}
	e.Release(Cell{-14, 1})
	n := 0
	for y := -2; y <= 1; y++ {
		for x := -18; x <= -14; x++ {
			if m.Get(x, y) == 2 {
				n++
			}
		}
	}
	if n != 20 || m.Get(-13, 0) != 0 || m.Get(-19, 0) != 0 {
		t.Fatalf("rectangle filled %d of 20 cells", n)
	}
	e.Tool = ToolErase
	e.Press(Cell{-18, 0})
	e.Release(Cell{-14, 0})
	for x := -18; x <= -14; x++ {
		if m.Get(x, 0) != 0 {
			t.Fatalf("erase left (%d, 0)", x)
		}
	}
	// Erasing where nothing is: not recorded.
	e.Press(Cell{100, 100})
	e.Release(Cell{105, 100})
	if u, _ := e.History(); u != 2 {
		t.Fatalf("%d transactions, want 2 (the empty erase not recorded)", u)
	}
	e.Undo()
	if m.Get(-16, 0) != 2 {
		t.Error("undoing the erase did not restore the row")
	}
	// A new edit clears redo.
	e.Tool, e.Brush = ToolPaint, 3
	e.Press(Cell{0, 0})
	e.Release(Cell{0, 0})
	if _, r := e.History(); r != 0 || e.Redo() {
		t.Error("redo survived a new edit")
	}
	e.Undo()
	e.Undo()
	if len(m.Chunks()) != 0 {
		t.Errorf("undoing everything left chunks %v", m.Chunks())
	}
}

// TestTileLevelRoundTrip: tile metadata edited through the editor (and
// undoable) is saved with the map; reopening over a fresh tileset brings
// back the map and the metadata without changing that tileset, and
// editing goes on from there.
func TestTileLevelRoundTrip(t *testing.T) {
	m := NewTilemap(editSet())
	e := NewTileEditor(m)
	e.Brush = 3
	e.Press(Cell{-1, -1})
	e.Drag(Cell{17, 17})
	e.Release(Cell{17, 17})
	if err := e.SetTileMeta(3, true, 4, map[string]string{"sound": "splash"}); err != nil {
		t.Fatal(err)
	}
	e.SetTileMeta(1, false, 0, map[string]string{"speed": "1.5"})
	e.Undo() // the grass edit is undone: not saved
	saved := EncodeLevel(m)

	base := editSet()
	m2, err := DecodeLevel(saved, base)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(m2.Encode(), m.Encode()) {
		t.Errorf("reopened map differs")
	}
	water, _ := m2.Tileset.Tile(3)
	grass, _ := m2.Tileset.Tile(1)
	if !water.Solid || water.CollisionLayer != 4 || !maps.Equal(water.Props, map[string]string{"sound": "splash"}) || grass.Props != nil {
		t.Errorf("reopened metadata: water %+v, grass %+v", water, grass)
	}
	if base.Tiles[2].Solid || base.Tiles[2].Props != nil {
		t.Error("DecodeLevel changed the tileset it was given")
	}
	// The reopened level collides by its metadata and edits on.
	w := p2.NewWorld()
	NewTileCollision(m2, w).Sync()
	hits := 0
	w.OverlapPoint(core.V2(5.5, 5.5), 4, func(p2.BodyID) { hits++ })
	if hits != 1 {
		t.Errorf("reopened water on layer 4: %d colliders at (5.5, 5.5)", hits)
	}
	e2 := NewTileEditor(m2)
	e2.Tool = ToolErase
	e2.Press(Cell{5, 5})
	e2.Release(Cell{5, 5})
	if m2.Get(5, 5) != 0 || !e2.Undo() || m2.Get(5, 5) != 3 {
		t.Error("editing after reopening")
	}
	// A mismatched tileset is refused.
	other := editSet()
	other.Tiles[1].Name = "rock"
	if _, err := DecodeLevel(saved, other); err == nil {
		t.Error("a tileset with another tile 2 was accepted")
	}
}

// TestTileMetaRebuildsCollision: making a tile solid through the editor
// marks the chunks using it changed, so collision re-bakes them.
func TestTileMetaRebuildsCollision(t *testing.T) {
	m := NewTilemap(editSet())
	m.Set(2, 2, 3)
	w := p2.NewWorld()
	tc := NewTileCollision(m, w)
	tc.Sync()
	e := NewTileEditor(m)
	e.SetTileMeta(3, true, 0, nil)
	tc.Sync()
	hits := 0
	w.OverlapPoint(core.V2(2.5, 2.5), p2.LayerAll, func(p2.BodyID) { hits++ })
	if hits != 1 || tc.Rebaked != 1 {
		t.Errorf("after making water solid: %d colliders, %d chunks re-baked", hits, tc.Rebaked)
	}
	e.Undo()
	tc.Sync()
	hits = 0
	w.OverlapPoint(core.V2(2.5, 2.5), p2.LayerAll, func(p2.BodyID) { hits++ })
	if hits != 0 {
		t.Error("undoing the metadata left the collider")
	}
}

func TestCellAt(t *testing.T) {
	if c := CellAt(core.V2(-0.5, 3.99), 2); c != (Cell{-1, 1}) {
		t.Errorf("CellAt %v", c)
	}
}
