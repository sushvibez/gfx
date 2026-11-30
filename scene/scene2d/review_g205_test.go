package scene2d

import (
	"encoding/json"
	"math"
	"testing"
)

func TestReviewG205RejectsChunkOutsideRepresentableCellRange(t *testing.T) {
	set := &Tileset{Name: "test", Tiles: []TileDef{{Name: "tile"}}}
	cells := make([]TileID, ChunkSize*ChunkSize)
	cells[0] = 1
	raw, err := json.Marshal(savedMap{
		Version: 1, Tileset: set.Name, Chunk: ChunkSize,
		Chunks: []savedChunk{{X: math.MaxInt/ChunkSize + 1, Cells: cells}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeTilemap(raw, set)
	if got != nil {
		t.Fatalf("out-of-range positive chunk aliased to %#v; want a coordinate error", got.Chunks())
	}
	if err == nil {
		t.Fatal("out-of-range positive chunk did not return an error")
	}
}
