package scene2d

import (
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

// Tile collision (roadmap G2-09): solid tiles become static boxes in a
// p2.World, baked per chunk. Within a chunk, each row's runs of
// neighbouring solid tiles on the same collision layer become one box, so
// a floor is one body per chunk row, not one per tile. Sync does
// nothing while the map is unchanged, and otherwise re-bakes only the chunks whose Version changed since the last Sync (removing a solid
// tile clears its collider at the next Sync; the other chunks' bodies
// stay exactly as they were) and removes the bodies of chunks the map no
// longer has. The bake's configuration — Layer, TileUnit, the Map and its
// Tileset — is an input too: changing any of them re-bakes every chunk at
// the next Sync.

// TileCollision keeps a world's bodies in step with a tilemap.
type TileCollision struct {
	Map      *Tilemap
	World    *p2.World
	Layer    p2.Layer // the default collision layer (zero: p2.LayerAll)
	TileUnit float32  // world units per cell (zero: 1)

	baked   map[ChunkCoord]bakedChunk
	config  bakeConfig // what the baked bodies were made with
	version uint64     // the map's, when they were
	Rebaked int        // chunks re-baked by the last Sync
}

type bakedChunk struct {
	chunk   *Chunk
	version uint64
	bodies  []p2.BodyID
}

type bakeConfig struct {
	layer   p2.Layer
	unit    float32
	m       *Tilemap
	tileset *Tileset
}

// NewTileCollision returns a baker for m into w; call Sync.
func NewTileCollision(m *Tilemap, w *p2.World) *TileCollision {
	return &TileCollision{Map: m, World: w, baked: map[ChunkCoord]bakedChunk{}}
}

// Bodies returns a chunk's current bodies.
func (tc *TileCollision) Bodies(c ChunkCoord) []p2.BodyID { return tc.baked[c].bodies }

// Sync brings the world up to date with the map.
func (tc *TileCollision) Sync() {
	tc.Rebaked = 0
	cfg := bakeConfig{tc.Layer, one(tc.TileUnit), tc.Map, tc.Map.Tileset}
	stale := cfg != tc.config
	if !stale && tc.version == tc.Map.version {
		return
	}
	tc.config, tc.version = cfg, tc.Map.version
	for c, b := range tc.baked {
		if ch := tc.Map.Chunk(c); ch == nil || stale || ch != b.chunk {
			for _, id := range b.bodies {
				tc.World.Remove(id)
			}
			delete(tc.baked, c)
		}
	}
	for _, c := range tc.Map.Chunks() {
		ch := tc.Map.Chunk(c)
		b, ok := tc.baked[c]
		if ok && b.chunk == ch && b.version == ch.Version {
			continue
		}
		for _, id := range b.bodies {
			tc.World.Remove(id)
		}
		tc.baked[c] = bakedChunk{chunk: ch, version: ch.Version, bodies: tc.bake(c, ch)}
		tc.Rebaked++
	}
}

func (tc *TileCollision) bake(c ChunkCoord, ch *Chunk) []p2.BodyID {
	u := one(tc.TileUnit)
	def := tc.Layer
	if def == 0 {
		def = p2.LayerAll
	}
	layerOf := func(id TileID) (p2.Layer, bool) {
		d, ok := tc.Map.Tileset.Tile(id)
		if !ok || !d.Solid {
			return 0, false
		}
		if d.CollisionLayer != 0 {
			return d.CollisionLayer, true
		}
		return def, true
	}
	var out []p2.BodyID
	for ly := 0; ly < ChunkSize; ly++ {
		for lx := 0; lx < ChunkSize; {
			layer, solid := layerOf(ch.Cells[ly*ChunkSize+lx])
			if !solid {
				lx++
				continue
			}
			start := lx
			for lx < ChunkSize {
				l, s := layerOf(ch.Cells[ly*ChunkSize+lx])
				if !s || l != layer {
					break
				}
				lx++
			}
			x0, y := CellOf(c, start, ly)
			n := float32(lx - start)
			centre := core.V2((float32(x0)+n/2)*u, (float32(y)+0.5)*u)
			out = append(out, tc.World.Add(p2.Box(n*u/2, u/2), centre, layer))
		}
	}
	return out
}
