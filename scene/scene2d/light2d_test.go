package scene2d

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

// TestLightBounded (roadmap G2-24): a light considers only the segments
// within its radius, so walls far away cost it nothing; its polygon stops
// at the nearest wall.
func TestLightBounded(t *testing.T) {
	set := &Tileset{Name: "walls", Tiles: []TileDef{{Name: "wall", Solid: true}}}
	m := NewTilemap(set)
	m.Set(3, 0, 1)
	for x := 100; x < 400; x++ { // a long wall far away
		m.Set(x, 0, 1)
	}
	occ := TileOccluders(m, 1)
	poly, segs, rays := Visibility(Light2D{Pos: core.V2(0, 0.5), Radius: 5}, occ)
	if segs != 4 || len(occ) < 600 {
		t.Errorf("considered %d of %d segments, want the near cell's 4", segs, len(occ))
	}
	if rays != len(poly) || rays < 48 {
		t.Errorf("%d rays, %d vertices", rays, len(poly))
	}
	// Straight right the light stops at the cell's face, x 3.
	best := float32(99)
	for _, v := range poly {
		if v.Y > 0.45 && v.Y < 0.55 && v.X > 0 {
			best = min(best, v.X)
		}
	}
	if best < 2.99 || best > 3.01 {
		t.Errorf("to the right the light reaches x %.3f, want the wall at 3", best)
	}
}
