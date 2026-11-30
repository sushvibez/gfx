package scene2d

// Terrain autotiling (roadmap G2-17): tiles grouped into a terrain show
// the variant that matches which of their four neighbours are the same
// terrain, and painting refreshes the painted cell's neighbours too.
//
// The rules:
//
//   - A Terrain lists 16 variants indexed by a mask of same-terrain
//     neighbours: TerrainN 1 (y+1), TerrainE 2 (x+1), TerrainS 4 (y-1),
//     TerrainW 8 (x-1). A zero entry falls back to Base. Every variant
//     (and Base) belongs to the terrain.
//   - A cell's variant depends only on which terrain its four neighbours
//     belong to, never on the order cells were painted or on chunk
//     boundaries, so the same painted shape always gives the same tiles.
//   - With TileEditor.Terrain set, every cell a gesture changes is
//     re-tiled with its four neighbours, inside the same transaction: one
//     Undo reverts the neighbours' variants with the paint.
//   - Retile does the same for cells changed outside an editor.

// The neighbour bits of a terrain mask.
const (
	TerrainN = 1 << iota
	TerrainE
	TerrainS
	TerrainW
)

// Terrain is one autotiled terrain.
type Terrain struct {
	Name     string
	Base     TileID
	Variants [16]TileID
}

// Autotiler holds a map's terrains.
type Autotiler struct {
	Terrains []Terrain
	member   map[TileID]int
}

// NewAutotiler returns an autotiler for the terrains.
func NewAutotiler(ts ...Terrain) *Autotiler {
	a := &Autotiler{Terrains: ts, member: map[TileID]int{}}
	for i, t := range ts {
		a.member[t.Base] = i
		for _, v := range t.Variants {
			if v != 0 {
				a.member[v] = i
			}
		}
	}
	return a
}

// TerrainOf is the terrain a tile belongs to (-1: none).
func (a *Autotiler) TerrainOf(id TileID) int {
	if t, ok := a.member[id]; ok && id != 0 {
		return t
	}
	return -1
}

var terrainNeighbours = [4]struct {
	d   Cell
	bit int
}{{Cell{0, 1}, TerrainN}, {Cell{1, 0}, TerrainE}, {Cell{0, -1}, TerrainS}, {Cell{-1, 0}, TerrainW}}

// Mask is the cell's same-terrain neighbour mask (0 for a cell not of a
// terrain).
func (a *Autotiler) Mask(m *Tilemap, c Cell) int {
	t := a.TerrainOf(m.Get(c.X, c.Y))
	if t < 0 {
		return 0
	}
	mask := 0
	for _, n := range terrainNeighbours {
		if a.TerrainOf(m.Get(c.X+n.d.X, c.Y+n.d.Y)) == t {
			mask |= n.bit
		}
	}
	return mask
}

// Variant is the tile the cell should show: its terrain's variant for its
// mask, or its own tile if it is not of a terrain.
func (a *Autotiler) Variant(m *Tilemap, c Cell) TileID {
	id := m.Get(c.X, c.Y)
	t := a.TerrainOf(id)
	if t < 0 {
		return id
	}
	if v := a.Terrains[t].Variants[a.Mask(m, c)]; v != 0 {
		return v
	}
	return a.Terrains[t].Base
}

// affected is the cell and its four neighbours.
func affected(c Cell) [5]Cell {
	return [5]Cell{c, {c.X, c.Y + 1}, {c.X + 1, c.Y}, {c.X, c.Y - 1}, {c.X - 1, c.Y}}
}

// Retile re-tiles changed cells and their neighbours and reports the
// cells whose tile changed.
func (a *Autotiler) Retile(m *Tilemap, changed []Cell) ([]Cell, error) {
	var out []Cell
	seen := map[Cell]bool{}
	for _, c := range changed {
		for _, n := range affected(c) {
			if seen[n] {
				continue
			}
			seen[n] = true
			if v := a.Variant(m, n); v != m.Get(n.X, n.Y) {
				if err := m.Set(n.X, n.Y, v); err != nil {
					return out, err
				}
				out = append(out, n)
			}
		}
	}
	return out, nil
}
