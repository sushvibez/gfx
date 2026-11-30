package scene2d

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/sushvibez/gfx/physics/p2"
	"github.com/sushvibez/gfx/render"
)

// Tilemaps (roadmap G2-05): an orthogonal grid of tiles from a reusable
// Tileset, stored sparsely in square chunks.
//
// Coordinates: a cell (x, y) is integer, x right and y UP like the rest
// of scene2d; cell (x, y) covers world [x, x+1)×[y, y+1) times the tile
// size the drawing uses. Chunks are ChunkSize cells square, chunk (cx,
// cy) holding cells [cx*n, cx*n+n)×[cy*n, cy*n+n) — floor division, so
// cell -1 is in chunk -1 at local 15 (for n = 16), never in chunk 0.
//
// Tile 0 is empty. Setting a cell changes only its chunk: that chunk's
// Version goes up, others are untouched, and a chunk that becomes empty
// is dropped. A tile ID the tileset does not have is refused with the
// cell's coordinates, whether set directly or read from a saved map.

// TileID names a tile of a tileset; 0 is no tile.
type TileID uint32

// TileDef is one tile of a tileset.
type TileDef struct {
	Name   string
	Region render.AtlasRegion
	Solid  bool // TileCollision makes a collider for it
	// CollisionLayer is the physics layer its collider is on (zero: the
	// TileCollision's default): collision layers are the physics world's,
	// separate from the layers sprites are drawn on.
	CollisionLayer p2.Layer
	// Props are the tile's custom data (a game's own fields: footstep
	// sound, damage), saved with a level (EncodeLevel).
	Props map[string]string
}

// Tileset is a reusable set of tiles. Tile i+1 is Tiles[i].
type Tileset struct {
	Name         string
	TileW, TileH int // pixels
	Tiles        []TileDef
}

// Tile returns a tile's definition.
func (s *Tileset) Tile(id TileID) (TileDef, bool) {
	if id == 0 || int(id) > len(s.Tiles) {
		return TileDef{}, false
	}
	return s.Tiles[id-1], true
}

// ChunkSize is a chunk's side in cells.
const ChunkSize = 16

// ChunkCoord names a chunk.
type ChunkCoord struct{ X, Y int }

// Chunk is ChunkSize×ChunkSize cells, row by row from its lowest y.
type Chunk struct {
	Cells   [ChunkSize * ChunkSize]TileID
	Version uint64 // goes up on every change to one of its cells
	filled  int
}

// Tilemap is a sparse grid of tiles.
type Tilemap struct {
	Tileset *Tileset
	chunks  map[ChunkCoord]*Chunk
	version uint64
}

// NewTilemap returns an empty map over a tileset.
func NewTilemap(set *Tileset) *Tilemap {
	return &Tilemap{Tileset: set, chunks: map[ChunkCoord]*Chunk{}}
}

func floorDiv(a, n int) int {
	q := a / n
	if a%n != 0 && a < 0 {
		q--
	}
	return q
}

// ChunkOf is the chunk holding cell (x, y) and the cell's place in it.
func ChunkOf(x, y int) (c ChunkCoord, lx, ly int) {
	c = ChunkCoord{floorDiv(x, ChunkSize), floorDiv(y, ChunkSize)}
	return c, x - c.X*ChunkSize, y - c.Y*ChunkSize
}

// CellOf is the cell at local (lx, ly) of chunk c.
func CellOf(c ChunkCoord, lx, ly int) (x, y int) {
	return c.X*ChunkSize + lx, c.Y*ChunkSize + ly
}

// Get is the tile at a cell (0: empty).
func (m *Tilemap) Get(x, y int) TileID {
	c, lx, ly := ChunkOf(x, y)
	if ch := m.chunks[c]; ch != nil {
		return ch.Cells[ly*ChunkSize+lx]
	}
	return 0
}

// Set puts a tile in a cell (0 clears it). Setting what is already there
// changes nothing.
func (m *Tilemap) Set(x, y int, id TileID) error {
	if id != 0 {
		if _, ok := m.Tileset.Tile(id); !ok {
			return fmt.Errorf("scene2d: tile %d at cell (%d, %d) is not in tileset %q (%d tiles)", id, x, y, m.Tileset.Name, len(m.Tileset.Tiles))
		}
	}
	c, lx, ly := ChunkOf(x, y)
	ch := m.chunks[c]
	if ch == nil {
		if id == 0 {
			return nil
		}
		ch = &Chunk{}
		m.chunks[c] = ch
	}
	i := ly*ChunkSize + lx
	old := ch.Cells[i]
	if old == id {
		return nil
	}
	ch.Cells[i] = id
	switch {
	case old == 0:
		ch.filled++
	case id == 0:
		ch.filled--
	}
	m.version++
	ch.Version = m.version
	if ch.filled == 0 {
		delete(m.chunks, c)
	}
	return nil
}

// Chunk returns a chunk (nil when it holds no tile).
func (m *Tilemap) Chunk(c ChunkCoord) *Chunk { return m.chunks[c] }

// Chunks lists the non-empty chunks, by y then x.
func (m *Tilemap) Chunks() []ChunkCoord {
	out := make([]ChunkCoord, 0, len(m.chunks))
	for c := range m.chunks {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b ChunkCoord) int {
		if c := cmp.Compare(a.Y, b.Y); c != 0 {
			return c
		}
		return cmp.Compare(a.X, b.X)
	})
	return out
}

// ---- saved form ----

type savedMap struct {
	Version int          `json:"version"`
	Tileset string       `json:"tileset"`
	Chunk   int          `json:"chunk"`
	Chunks  []savedChunk `json:"chunks"`
}

type savedChunk struct {
	X     int      `json:"x"`
	Y     int      `json:"y"`
	Cells []TileID `json:"cells"`
}

// Encode writes the map sparsely: its non-empty chunks, in Chunks order.
func (m *Tilemap) Encode() []byte {
	s := savedMap{Version: 1, Tileset: m.Tileset.Name, Chunk: ChunkSize}
	for _, c := range m.Chunks() {
		s.Chunks = append(s.Chunks, savedChunk{X: c.X, Y: c.Y, Cells: m.chunks[c].Cells[:]})
	}
	b, _ := json.Marshal(s)
	return b
}

// chunkRepresentable reports whether chunk coordinate c's cells are all
// representable: c*ChunkSize .. c*ChunkSize+ChunkSize-1 within an int.
func chunkRepresentable(c int) bool {
	return c >= math.MinInt/ChunkSize && c <= (math.MaxInt-(ChunkSize-1))/ChunkSize
}

// DecodeTilemap reads a map written by Encode against a tileset; a tile the
// set does not have is an error naming its cell.
func DecodeTilemap(b []byte, set *Tileset) (*Tilemap, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s savedMap
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("scene2d: tilemap: %w", err)
	}
	if s.Version != 1 || s.Chunk != ChunkSize {
		return nil, fmt.Errorf("scene2d: tilemap version %d with %d-cell chunks; this build reads version 1 with %d", s.Version, s.Chunk, ChunkSize)
	}
	if s.Tileset != set.Name {
		return nil, fmt.Errorf("scene2d: tilemap is for tileset %q, not %q", s.Tileset, set.Name)
	}
	m := NewTilemap(set)
	for _, sc := range s.Chunks {
		if len(sc.Cells) != ChunkSize*ChunkSize {
			return nil, fmt.Errorf("scene2d: tilemap chunk (%d, %d) has %d cells", sc.X, sc.Y, len(sc.Cells))
		}
		// Every cell of the chunk must be an int: chunk*ChunkSize and the
		// last cell after it, without wrapping into another chunk's range.
		if !chunkRepresentable(sc.X) || !chunkRepresentable(sc.Y) {
			return nil, fmt.Errorf("scene2d: tilemap chunk (%d, %d) is outside the cell coordinates an int holds", sc.X, sc.Y)
		}
		for i, id := range sc.Cells {
			x, y := CellOf(ChunkCoord{sc.X, sc.Y}, i%ChunkSize, i/ChunkSize)
			if err := m.Set(x, y, id); err != nil {
				return nil, err
			}
		}
	}
	return m, nil
}
