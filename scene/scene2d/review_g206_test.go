package scene2d

import "testing"

func TestReviewG206ChangingMapInvalidatesEqualVersionChunk(t *testing.T) {
	set := &Tileset{Name: "test", Tiles: []TileDef{{Name: "tile"}}}
	a, b := NewTilemap(set), NewTilemap(set)
	if err := a.Set(0, 0, 1); err != nil {
		t.Fatal(err)
	}
	if err := b.Set(1, 0, 1); err != nil {
		t.Fatal(err)
	}
	v := NewTilemapView(a)
	cam := Camera{Width: 10, Height: 10}
	v.Prepare(cam)
	v.Map = b
	v.Prepare(cam)
	if v.Stats.Rebuilt != 1 {
		t.Errorf("new map rebuilt %d chunks, want 1", v.Stats.Rebuilt)
	}
	if got := v.cache[ChunkCoord{}].tiles[0].x; got != 1 {
		t.Errorf("new map kept the old map's tile x=%d, want 1", got)
	}
}
