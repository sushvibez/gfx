package scene2d

import (
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

// tileset(): 1 floor (not solid), 2 wall (solid), 3 door.
const (
	floorTile TileID = 1
	wallTile  TileID = 2
)

func rayHits(w *p2.World, x, y float32) bool {
	_, hit := w.RayCast(core.V2(x, y+5), core.V2(0, -1), 10, p2.LayerAll)
	return hit
}

func TestTileCollisionBakesAndUpdates(t *testing.T) {
	m := NewTilemap(tileset())
	// A wall row across two chunks (x -8..23 at y 0), and floor tiles,
	// which are not solid, above it.
	for x := -8; x < 24; x++ {
		m.Set(x, 0, wallTile)
		m.Set(x, 1, floorTile)
	}
	w := p2.NewWorld()
	tc := NewTileCollision(m, w)
	tc.Sync()
	if tc.Rebaked != 3 { // chunks -1, 0 and 1 along y = 0
		t.Fatalf("first sync baked %d chunks", tc.Rebaked)
	}
	// One box per chunk row: the run is merged.
	for _, c := range []ChunkCoord{{-1, 0}, {0, 0}, {1, 0}} {
		if n := len(tc.Bodies(c)); n != 1 {
			t.Fatalf("chunk %v has %d bodies, want 1 merged run", c, n)
		}
	}
	if !rayHits(w, 3.5, 0) || !rayHits(w, -7.5, 0) || !rayHits(w, 23.5, 0) || rayHits(w, 24.5, 0) {
		t.Fatal("the wall's colliders are not where its tiles are")
	}
	// A ray from above stops on the wall top (y 1), through the floor tiles.
	if h, _ := w.RayCast(core.V2(3.5, 6), core.V2(0, -1), 10, p2.LayerAll); h.Point.Y != 1 {
		t.Fatalf("ray stopped at y %v, want the wall top 1 (floor tiles are not solid)", h.Point.Y)
	}

	// Remove one solid tile: its collider goes; the neighbouring chunks'
	// bodies are untouched.
	before := map[ChunkCoord][]p2.BodyID{}
	for _, c := range m.Chunks() {
		before[c] = slices.Clone(tc.Bodies(c))
	}
	m.Set(3, 0, 0)
	tc.Sync()
	if tc.Rebaked != 1 {
		t.Fatalf("one edit re-baked %d chunks", tc.Rebaked)
	}
	if rayHits(w, 3.5, 0) {
		t.Fatal("the removed tile still collides")
	}
	if !rayHits(w, 2.5, 0) || !rayHits(w, 4.5, 0) {
		t.Fatal("the tiles beside the removed one lost their colliders")
	}
	for _, c := range []ChunkCoord{{-1, 0}, {1, 0}} {
		if !slices.Equal(tc.Bodies(c), before[c]) {
			t.Fatalf("chunk %v's bodies changed", c)
		}
		for _, id := range tc.Bodies(c) {
			if !w.Valid(id) {
				t.Fatalf("chunk %v lost a body", c)
			}
		}
	}
	if n := len(tc.Bodies(ChunkCoord{0, 0})); n != 2 {
		t.Fatalf("the split run is %d bodies, want 2", n)
	}
	// Emptying a chunk removes its bodies.
	old := tc.Bodies(ChunkCoord{1, 0})
	for x := 16; x < 24; x++ {
		m.Set(x, 0, 0)
		m.Set(x, 1, 0)
	}
	tc.Sync()
	if len(tc.Bodies(ChunkCoord{1, 0})) != 0 || w.Valid(old[0]) || rayHits(w, 20.5, 0) {
		t.Fatal("an emptied chunk kept its colliders")
	}
	if tc.Rebaked != 0 {
		t.Fatalf("removing a chunk re-baked %d others", tc.Rebaked)
	}
	// A still map re-bakes nothing.
	tc.Sync()
	if tc.Rebaked != 0 {
		t.Fatal("a sync with no changes re-baked")
	}
}

// Collision layers are per tile, independent of drawing; runs break where
// the layer changes, and a character stands on baked tiles.
func TestTileCollisionLayers(t *testing.T) {
	const hazard p2.Layer = 1 << 6
	set := &Tileset{Name: "l", Tiles: []TileDef{{Name: "wall", Solid: true}, {Name: "spikes", Solid: true, CollisionLayer: hazard}}}
	m := NewTilemap(set)
	for x := 0; x < 8; x++ {
		id := TileID(1)
		if x >= 4 {
			id = 2
		}
		m.Set(x, 0, id)
	}
	w := p2.NewWorld()
	tc := NewTileCollision(m, w)
	tc.Layer = 1 << 1
	tc.Sync()
	if n := len(tc.Bodies(ChunkCoord{0, 0})); n != 2 {
		t.Fatalf("%d bodies, want two runs split by layer", n)
	}
	if _, hit := w.RayCast(core.V2(5.5, 5), core.V2(0, -1), 10, 1<<1); hit {
		t.Fatal("the hazard tiles are on the wall layer")
	}
	if _, hit := w.RayCast(core.V2(5.5, 5), core.V2(0, -1), 10, hazard); !hit {
		t.Fatal("the hazard tiles have no collider on their layer")
	}
	c := &p2.Character{World: w, Pos: core.V2(1.5, 3), Half: core.V2(0.4, 0.5), Mask: 1 << 1, Gravity: -30}
	for i := 0; i < 120; i++ {
		c.Step(p2.Move{}, 1.0/60)
	}
	if !c.OnGround || c.Pos.Y-c.Half.Y < 1-1e-3 || c.Pos.Y-c.Half.Y > 1+3e-3 {
		t.Fatalf("character on the baked floor: grounded %v feet %v", c.OnGround, c.Pos.Y-c.Half.Y)
	}
}

// TestTileCollisionSyncUnchanged: a Sync with nothing to do does nothing;
// each thing the bodies depend on still makes one re-bake.
func TestTileCollisionSyncUnchanged(t *testing.T) {
	m := bigMap(t, 64, 64) // 16 chunks
	w := p2.NewWorld()
	tc := NewTileCollision(m, w)
	tc.Sync()
	if a := testing.AllocsPerRun(10, tc.Sync); a != 0 || tc.Rebaked != 0 {
		t.Errorf("an unchanged map: %v allocations and %d chunks re-baked, want none", a, tc.Rebaked)
	}
	same := bigMap(t, 64, 64)
	otherSet := tileset()
	ed := NewTileEditor(m)
	for _, c := range []struct {
		name   string
		change func()
		chunks int
	}{
		{"a cell", func() { m.Set(20, 20, 0) }, 1},
		{"a tile's definition", func() {
			if err := ed.SetTileMeta(floorTile, true, 2, nil); err != nil {
				t.Fatal(err)
			}
		}, 16},
		{"the layer", func() { tc.Layer = 4 }, 16},
		{"the unit", func() { tc.TileUnit = 2 }, 16},
		{"the tileset", func() { m.Tileset = otherSet }, 16},
		{"the map", func() { tc.Map = same }, 16},
		{"a chunk emptied", func() {
			for i := range ChunkSize * ChunkSize {
				same.Set(i%ChunkSize, i/ChunkSize, 0)
			}
		}, 0},
	} {
		c.change()
		tc.Sync()
		if tc.Rebaked != c.chunks {
			t.Errorf("%s changed: %d chunks re-baked, want %d", c.name, tc.Rebaked, c.chunks)
		}
		bodies := 0
		for _, cc := range tc.Map.Chunks() {
			bodies += len(tc.Bodies(cc))
		}
		if bodies == 0 || bodies != w.Count() {
			t.Errorf("%s changed: %d bodies in the world, the map's are %d", c.name, w.Count(), bodies)
		}
		if tc.Sync(); tc.Rebaked != 0 {
			t.Errorf("%s changed: the Sync after re-baked %d chunks", c.name, tc.Rebaked)
		}
	}
}
