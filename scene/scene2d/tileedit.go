package scene2d

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
)

// Tile editing (roadmap G2-16): the model behind a tile-painting editor
// surface — tools driven by a pointer, undoable edit transactions, tile
// metadata, and a level file that keeps both.
//
// The rules:
//
//   - A pointer gesture (Press, Drag…, Release) is one transaction: with
//     ToolPaint or ToolErase every cell the pointer crosses is set (the
//     cells between two pointer samples are filled in along a line, so a
//     fast drag leaves no gaps); with ToolRect the rectangle from the
//     press cell to the release cell is filled with the brush (zero
//     erases) on release. A gesture may cross any number of chunks.
//   - A transaction keeps each cell's tile from before its first change
//     and after its last, so Undo puts back exactly what was there and
//     Redo exactly what the gesture left. A gesture that changed nothing
//     is not recorded. A new transaction clears the redo stack.
//   - Tile metadata (SetTileMeta: solid, collision layer, properties) is
//     edited through the editor too, each change one undoable transaction.
//   - EncodeLevel saves the tileset's metadata with the map; DecodeLevel
//     reads it back over a tileset that supplies the atlas regions (tiles
//     matched by position and name), leaving that tileset untouched.

// TileTool is what a gesture does.
type TileTool uint8

const (
	ToolPaint TileTool = iota
	ToolErase
	ToolRect
)

// TileEditor edits a tilemap.
type TileEditor struct {
	Map   *Tilemap
	Tool  TileTool
	Brush TileID
	// Terrain, when set, re-tiles every changed cell and its neighbours
	// within the same transaction (terrain.go).
	Terrain *Autotiler

	open       *tileTx
	press      Cell
	last       Cell
	undo, redo []*tileTx
}

type cellEdit struct {
	c             Cell
	before, after TileID
}

type metaEdit struct {
	id            TileID
	before, after TileDef
}

// tileTx is one undoable transaction.
type tileTx struct {
	cells []cellEdit
	at    map[Cell]int
	meta  []metaEdit
}

// NewTileEditor returns an editor over m.
func NewTileEditor(m *Tilemap) *TileEditor { return &TileEditor{Map: m} }

// CellAt is the cell under a world position (unit per cell, zero meaning
// 1), as TilemapView draws cells.
func CellAt(p core.Vec2, unit float32) Cell {
	u := one(unit)
	return Cell{int(math32.Floor(p.X / u)), int(math32.Floor(p.Y / u))}
}

// Press starts a gesture at a cell.
func (e *TileEditor) Press(c Cell) error {
	e.open = &tileTx{at: map[Cell]int{}}
	e.press, e.last = c, c
	if e.Tool == ToolRect {
		return nil
	}
	return e.set(c, e.stroke())
}

// Drag moves the pointer during a gesture; paint and erase cover every
// cell on the line from the last sample.
func (e *TileEditor) Drag(c Cell) error {
	if e.open == nil {
		return errors.New("scene2d: tile editor: drag without a press")
	}
	if e.Tool == ToolRect {
		e.last = c
		return nil
	}
	var err error
	line(e.last, c, func(p Cell) {
		if err == nil && p != e.last {
			err = e.set(p, e.stroke())
		}
	})
	e.last = c
	return err
}

// Release ends the gesture and records it as one transaction (a
// rectangle is filled here).
func (e *TileEditor) Release(c Cell) error {
	if e.open == nil {
		return errors.New("scene2d: tile editor: release without a press")
	}
	var err error
	if e.Tool == ToolRect {
		err = e.fill(e.press, c, e.Brush)
	} else {
		err = e.Drag(c)
	}
	e.commit()
	return err
}

// FillRect fills the cells between two corners (inclusive) with a tile,
// as one transaction.
func (e *TileEditor) FillRect(a, b Cell, id TileID) error {
	e.open = &tileTx{at: map[Cell]int{}}
	err := e.fill(a, b, id)
	e.commit()
	return err
}

func (e *TileEditor) fill(a, b Cell, id TileID) error {
	for y := min(a.Y, b.Y); y <= max(a.Y, b.Y); y++ {
		for x := min(a.X, b.X); x <= max(a.X, b.X); x++ {
			if err := e.set(Cell{x, y}, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *TileEditor) stroke() TileID {
	if e.Tool == ToolErase {
		return 0
	}
	return e.Brush
}

// set changes one cell inside the open transaction, and with a terrain
// re-tiles it and its neighbours.
func (e *TileEditor) set(c Cell, id TileID) error {
	if err := e.setRaw(c, id); err != nil || e.Terrain == nil {
		return err
	}
	for _, n := range affected(c) {
		if err := e.setRaw(n, e.Terrain.Variant(e.Map, n)); err != nil {
			return err
		}
	}
	return nil
}

// setRaw changes one cell inside the open transaction.
func (e *TileEditor) setRaw(c Cell, id TileID) error {
	before := e.Map.Get(c.X, c.Y)
	if before == id {
		return nil
	}
	if err := e.Map.Set(c.X, c.Y, id); err != nil {
		return err
	}
	tx := e.open
	if i, ok := tx.at[c]; ok {
		tx.cells[i].after = id
		return nil
	}
	tx.at[c] = len(tx.cells)
	tx.cells = append(tx.cells, cellEdit{c: c, before: before, after: id})
	return nil
}

// commit records the open transaction if it changed anything.
func (e *TileEditor) commit() {
	tx := e.open
	e.open = nil
	if tx == nil {
		return
	}
	n := 0
	for _, ce := range tx.cells {
		if ce.before != ce.after {
			n++
		}
	}
	if n == 0 && len(tx.meta) == 0 {
		return
	}
	e.undo = append(e.undo, tx)
	e.redo = e.redo[:0]
}

// SetTileMeta changes a tile's metadata (its name, solidity, collision
// layer and properties; the atlas region is kept) as one transaction.
func (e *TileEditor) SetTileMeta(id TileID, solid bool, layer p2.Layer, props map[string]string) error {
	def, ok := e.Map.Tileset.Tile(id)
	if !ok {
		return fmt.Errorf("scene2d: tile editor: tileset %q has no tile %d", e.Map.Tileset.Name, id)
	}
	after := def
	after.Solid, after.CollisionLayer, after.Props = solid, layer, maps.Clone(props)
	e.setDef(id, after)
	e.undo = append(e.undo, &tileTx{meta: []metaEdit{{id: id, before: def, after: after}}})
	e.redo = e.redo[:0]
	return nil
}

// setDef replaces a tile's definition and marks the chunks using it
// changed, so views and collision rebuild.
func (e *TileEditor) setDef(id TileID, d TileDef) {
	e.Map.Tileset.Tiles[id-1] = d
	for _, cc := range e.Map.Chunks() {
		ch := e.Map.Chunk(cc)
		for _, v := range ch.Cells {
			if v == id {
				ch.Version++
				e.Map.version++
				break
			}
		}
	}
}

// Undo reverts the last transaction; it reports whether there was one.
func (e *TileEditor) Undo() bool {
	if e.open != nil || len(e.undo) == 0 {
		return false
	}
	tx := e.undo[len(e.undo)-1]
	e.undo = e.undo[:len(e.undo)-1]
	for i := len(tx.cells) - 1; i >= 0; i-- {
		ce := tx.cells[i]
		e.Map.Set(ce.c.X, ce.c.Y, ce.before)
	}
	for i := len(tx.meta) - 1; i >= 0; i-- {
		e.setDef(tx.meta[i].id, tx.meta[i].before)
	}
	e.redo = append(e.redo, tx)
	return true
}

// Redo applies the last undone transaction again.
func (e *TileEditor) Redo() bool {
	if e.open != nil || len(e.redo) == 0 {
		return false
	}
	tx := e.redo[len(e.redo)-1]
	e.redo = e.redo[:len(e.redo)-1]
	for _, ce := range tx.cells {
		e.Map.Set(ce.c.X, ce.c.Y, ce.after)
	}
	for _, m := range tx.meta {
		e.setDef(m.id, m.after)
	}
	e.undo = append(e.undo, tx)
	return true
}

// History is the number of transactions that can be undone and redone.
func (e *TileEditor) History() (undo, redo int) { return len(e.undo), len(e.redo) }

// line visits the cells from a to b (Bresenham), both ends included.
func line(a, b Cell, visit func(Cell)) {
	dx, dy := abs(b.X-a.X), -abs(b.Y-a.Y)
	sx, sy := 1, 1
	if a.X > b.X {
		sx = -1
	}
	if a.Y > b.Y {
		sy = -1
	}
	err := dx + dy
	for {
		visit(a)
		if a == b {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			a.X += sx
		}
		if e2 <= dx {
			err += dx
			a.Y += sy
		}
	}
}

// ---- level file ----

type savedLevel struct {
	Version int             `json:"version"`
	Tileset savedTileset    `json:"tileset"`
	Map     json.RawMessage `json:"map"`
}

type savedTileset struct {
	Name  string      `json:"name"`
	TileW int         `json:"tileW"`
	TileH int         `json:"tileH"`
	Tiles []savedTile `json:"tiles"`
}

type savedTile struct {
	Name           string            `json:"name"`
	Solid          bool              `json:"solid,omitempty"`
	CollisionLayer p2.Layer          `json:"collisionLayer,omitempty"`
	Props          map[string]string `json:"props,omitempty"`
}

// EncodeLevel saves a map with its tileset's metadata.
func EncodeLevel(m *Tilemap) []byte {
	s := savedLevel{Version: 1, Map: m.Encode()}
	set := m.Tileset
	s.Tileset = savedTileset{Name: set.Name, TileW: set.TileW, TileH: set.TileH}
	for _, d := range set.Tiles {
		s.Tileset.Tiles = append(s.Tileset.Tiles, savedTile{Name: d.Name, Solid: d.Solid, CollisionLayer: d.CollisionLayer, Props: d.Props})
	}
	b, _ := json.Marshal(s)
	return b
}

// DecodeLevel reads a level written by EncodeLevel. base supplies the
// tiles' atlas regions; the level's metadata goes onto a copy of it, so
// base is not changed. The tile lists must match by position and name.
func DecodeLevel(b []byte, base *Tileset) (*Tilemap, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var s savedLevel
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("scene2d: level: %w", err)
	}
	if s.Version != 1 {
		return nil, fmt.Errorf("scene2d: level version %d; this build reads version 1", s.Version)
	}
	if s.Tileset.Name != base.Name || len(s.Tileset.Tiles) != len(base.Tiles) {
		return nil, fmt.Errorf("scene2d: level tileset %q has %d tiles; the given one is %q with %d", s.Tileset.Name, len(s.Tileset.Tiles), base.Name, len(base.Tiles))
	}
	set := &Tileset{Name: base.Name, TileW: s.Tileset.TileW, TileH: s.Tileset.TileH, Tiles: make([]TileDef, len(base.Tiles))}
	for i, st := range s.Tileset.Tiles {
		d := base.Tiles[i]
		if st.Name != d.Name {
			return nil, fmt.Errorf("scene2d: level tile %d is %q, the tileset's is %q", i+1, st.Name, d.Name)
		}
		d.Solid, d.CollisionLayer, d.Props = st.Solid, st.CollisionLayer, maps.Clone(st.Props)
		set.Tiles[i] = d
	}
	return DecodeTilemap(s.Map, set)
}
