package scene2d

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

func TestReviewG209SyncUpdatesCollisionLayerAndWorldScale(t *testing.T) {
	m := NewTilemap(&Tileset{Name: "test", Tiles: []TileDef{{Name: "solid", Solid: true}}})
	if err := m.Set(1, 0, 1); err != nil {
		t.Fatal(err)
	}
	w := p2.NewWorld()
	baker := NewTileCollision(m, w)
	baker.Layer = 1
	baker.Sync()
	baker.Layer, baker.TileUnit = 2, 2
	baker.Sync()
	oldHits, newHits := 0, 0
	w.OverlapPoint(core.V2(1.5, 0.5), 1, func(p2.BodyID) { oldHits++ })
	w.OverlapPoint(core.V2(3, 1), 2, func(p2.BodyID) { newHits++ })
	if oldHits != 0 || newHits != 1 {
		t.Fatalf("after Sync: %d old-layer colliders at the old position and %d new-layer colliders at the new position, want 0 and 1", oldHits, newHits)
	}
}
