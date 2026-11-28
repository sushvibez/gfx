package scene2d

import (
	"math/rand"
	"reflect"
	"testing"

	"github.com/sushvibez/gfx/core"
)

func ids(items []SpriteItem) []uint64 {
	var out []uint64
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

// The draw order is a function of the items, not of submission order.
func TestSpriteOrderStableUnderShuffle(t *testing.T) {
	items := []SpriteItem{
		{Layer: 1, ID: 7, Pos: core.V2(0, 3)},
		{Layer: 1, ID: 2, Pos: core.V2(0, 3)}, // equal y with 7: ID decides
		{Layer: 1, ID: 9, Pos: core.V2(0, 5)}, // higher y: behind, drawn first
		{Layer: 1, ID: 4, Pos: core.V2(0, -1), Order: -1},
		{Layer: 0, ID: 8, Pos: core.V2(0, -9)}, // background layer, no y-sort
		{Layer: 0, ID: 3, Pos: core.V2(0, 9)},
		{Layer: 0, ID: 5, Pos: core.V2(0, 9), Order: 1},
		{Layer: 2, ID: 1, Pos: core.V2(0, 0)},
	}
	layers := map[int]Layer{1: {YSort: true}}
	want := []uint64{3, 8, 5, 9, 2, 7, 4, 1}
	rng := rand.New(rand.NewSource(1))
	for trial := 0; trial < 50; trial++ {
		q := SpriteQueue{Layers: layers}
		for _, i := range rng.Perm(len(items)) {
			q.Add(items[i])
		}
		if got := ids(q.Sorted()); !reflect.DeepEqual(got, want) {
			t.Fatalf("trial %d: order %v, want %v", trial, got, want)
		}
	}
}

// Parallax: the world layer follows the camera fully, a 0.5 layer half,
// a fixed layer not at all.
func TestLayerParallax(t *testing.T) {
	q := SpriteQueue{Layers: map[int]Layer{0: {Parallax: 0.5}, 1: {}, 2: {Fixed: true}}}
	cam := Camera{PixelsPerUnit: 10, Width: 200, Height: 100}
	at := func(layer int, camX float32) float32 {
		c := cam
		c.Pos = core.V2(camX, 0)
		return q.ScreenPos(SpriteItem{Layer: layer, Pos: core.V2(0, 0)}, c).X
	}
	for layer, want := range map[int]float32{0: -20, 1: -40, 2: 0} {
		if shift := at(layer, 4) - at(layer, 0); shift != want {
			t.Errorf("layer %d: moving the camera 4 units shifts it %v px, want %v", layer, shift, want)
		}
	}
}
