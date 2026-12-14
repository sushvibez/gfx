package scene2d

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// Drawing a tilemap (roadmap G2-06). A TilemapView draws only the chunks
// the camera sees, and keeps each chunk's tile quads from frame to frame,
// rebuilding a chunk's only when its Version changed (an edit to one cell
// rebuilds one chunk) or it is no longer the same chunk — Map replaced by
// another map (a level switch), or the map's Tileset replaced — so
// replacing Map rebuilds what the new map shows. Stats says what the last
// frame did.
//
// Cell (x, y) covers world [x, x+1)×[y, y+1) times TileUnit; tiles are
// drawn axis-aligned in the camera's view (y up), each at its atlas
// region, in chunk order (rows from the lowest y, then x) and within a
// chunk row by row, so the order is fixed. Neighbouring tiles share their
// edge exactly: no seam opens between them at any camera offset.

// TilemapStats counts a frame's chunk work.
type TilemapStats struct {
	Visible int // chunks overlapping the view that hold tiles
	Rebuilt int // of those, whose tile quads were rebuilt
	Drawn   int // chunks drawn
	Tiles   int // tiles drawn
}

type chunkQuads struct {
	chunk   *Chunk   // the chunk built from: another map's chunk at the same coordinate is not it
	tileset *Tileset // the tileset its regions came from
	version uint64
	tiles   []tileQuad
}

type tileQuad struct {
	x, y   int // the cell
	region render.AtlasRegion
}

// TilemapView draws a Tilemap through a camera.
type TilemapView struct {
	Map      *Tilemap
	TileUnit float32 // world units per cell (zero: 1)
	Stats    TilemapStats
	cache    map[ChunkCoord]*chunkQuads
	visible  []ChunkCoord

	pruned  *Tilemap // the map, and its version, that cache was last pruned to
	version uint64
}

// NewTilemapView returns a view of m.
func NewTilemapView(m *Tilemap) *TilemapView {
	return &TilemapView{Map: m, cache: map[ChunkCoord]*chunkQuads{}}
}

func (v *TilemapView) unit() float32 { return one(v.TileUnit) }

// Prepare finds the chunks the camera sees and rebuilds the stale ones;
// Draw calls it. It needs no GPU, so a test or a profiler can count the
// work of a pan.
func (v *TilemapView) Prepare(cam Camera) []ChunkCoord {
	v.Stats = TilemapStats{}
	v.visible = v.visible[:0]
	lo, hi := cam.VisibleBounds()
	u := v.unit()
	span := float32(ChunkSize) * u
	cx0, cy0 := int(math32.Floor(lo.X/span)), int(math32.Floor(lo.Y/span))
	cx1, cy1 := int(math32.Floor(hi.X/span)), int(math32.Floor(hi.Y/span))
	for cy := cy0; cy <= cy1; cy++ {
		for cx := cx0; cx <= cx1; cx++ {
			c := ChunkCoord{cx, cy}
			ch := v.Map.Chunk(c)
			if ch == nil {
				continue
			}
			v.Stats.Visible++
			v.visible = append(v.visible, c)
			q := v.cache[c]
			if q == nil || q.chunk != ch || q.version != ch.Version || q.tileset != v.Map.Tileset {
				if q == nil {
					q = &chunkQuads{}
					v.cache[c] = q
				}
				v.rebuild(c, ch, q)
				v.Stats.Rebuilt++
			}
		}
	}
	// Forget chunks that no longer exist (emptied), so the cache follows
	// the map rather than everything ever seen.
	if v.pruned != v.Map || v.version != v.Map.version {
		v.pruned, v.version = v.Map, v.Map.version
		for c := range v.cache {
			if v.Map.Chunk(c) == nil {
				delete(v.cache, c)
			}
		}
	}
	return v.visible
}

func (v *TilemapView) rebuild(c ChunkCoord, ch *Chunk, q *chunkQuads) {
	q.chunk, q.tileset, q.version = ch, v.Map.Tileset, ch.Version
	q.tiles = q.tiles[:0]
	for i, id := range ch.Cells {
		if id == 0 {
			continue
		}
		def, ok := v.Map.Tileset.Tile(id)
		if !ok {
			continue
		}
		x, y := CellOf(c, i%ChunkSize, i/ChunkSize)
		q.tiles = append(q.tiles, tileQuad{x: x, y: y, region: def.Region})
	}
}

// Draw draws the visible chunks.
func (v *TilemapView) Draw(r *render.Renderer2D, cam Camera) {
	u := v.unit()
	k := one(cam.PixelsPerUnit) * one(cam.Zoom) * u // pixels per cell
	view := cam.projection()
	for _, c := range v.Prepare(cam) {
		q := v.cache[c]
		for _, t := range q.tiles {
			// The cell's top-left corner on screen (world y up: its top
			// is y+1).
			p := view.screen(core.V2(float32(t.x)*u, float32(t.y+1)*u))
			r.DrawSprite(render.Sprite{Region: t.region, W: k, H: k, Rot: -cam.Rot}, p.X, p.Y)
		}
		v.Stats.Drawn++
		v.Stats.Tiles += len(q.tiles)
	}
}
