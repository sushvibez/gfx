package scene2d

import (
	"cmp"
	"math/rand"
	"reflect"
	"slices"
	"testing"

	"github.com/chewxy/math32"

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

// sortedItems is the order as its rules say it: a stable sort of the items
// themselves.
func sortedItems(items []SpriteItem, layers map[int]Layer) []SpriteItem {
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b SpriteItem) int {
		if c := cmp.Compare(a.Layer, b.Layer); c != 0 {
			return c
		}
		if layers[a.Layer].YSort {
			if c := cmp.Compare(b.Pos.Y, a.Pos.Y); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// TestSpriteOrderRandom: random frames of a queue that is kept, with many
// equal keys, positions that are not numbers and layers that change between
// frames, come out in the order the rules say, equal items as submitted.
func TestSpriteOrderRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	q := SpriteQueue{Layers: map[int]Layer{}}
	ys := []float32{math32.NaN(), math32.Inf(1), math32.Inf(-1), 0, math32.Copysign(0, -1), 1, 2, 3, -1e-30}
	for frame := range 200 {
		q.Reset()
		for l := range 4 {
			q.Layers[l-2] = Layer{YSort: rng.Intn(2) == 0}
		}
		var items []SpriteItem
		for i := range rng.Intn(200) {
			// Scale tells equal items apart; the order ignores it.
			it := SpriteItem{Layer: rng.Intn(5) - 2, Order: rng.Intn(3) - 1, ID: uint64(rng.Intn(4)), Scale: float32(i),
				Pos: core.V2(0, ys[rng.Intn(len(ys))])}
			items = append(items, it)
			q.Add(it)
		}
		got, want := q.Sorted(), sortedItems(items, q.Layers)
		if len(got) != len(want) {
			t.Fatalf("frame %d: %d items, want %d", frame, len(got), len(want))
		}
		for i := range want {
			if got[i].Scale != want[i].Scale {
				t.Fatalf("frame %d: item %d is %+v, want %+v", frame, i, got[i], want[i])
			}
		}
	}
}
