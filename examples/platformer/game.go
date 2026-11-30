//go:build linux || windows || js

package main

import (
	"fmt"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/app/action"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p2"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/scene2d"
)

// The 2D slice (roadmap G2-11): a side-scroller on the 2D stack — a
// tilemap with baked collision, one-way platforms, a swept character,
// overlap areas for coins, a checkpoint and the finish, an animated
// sprite, and actions from the input map — simulated at fixed ticks so a
// replay reaches the same finish every time.

const tickHz = 60

const (
	layerSolid p2.Layer = 1 << iota
	layerItem
	layerPlayer
)

// Tiles.
const (
	tileWall scene2d.TileID = 1
)

type game struct {
	world    *p2.World
	tiles    *scene2d.Tilemap
	collide  *scene2d.TileCollision
	player   *p2.Character
	actions  *action.Map
	run      *render.ClipPlayer
	start    core.Vec2
	respawn  core.Vec2
	coins    map[p2.BodyID]core.Vec2
	checks   map[p2.BodyID]core.Vec2
	finish   p2.BodyID
	score    int
	deaths   int
	finished bool
	tick     uint64
	facing   float32
	events   []p2.AreaEvent
	pbody    p2.BodyID   // the player's presence for the areas, moved each tick
	oneways  []core.Vec2 // one-way platform centres, for drawing
	taken    []core.Vec2 // coins collected this visit (campaign.go keeps them)
}

// newGame builds the level; regions, when given, are the atlas regions
// the tiles and the player's clip draw with (nil for a sim-only run).
func newGame(lv *level, regions *atlasRegions) (*game, error) {
	g := &game{world: p2.NewWorld(), coins: map[p2.BodyID]core.Vec2{}, checks: map[p2.BodyID]core.Vec2{}, facing: 1}
	set, err := tilesetFor(lv.Tileset, regions)
	if err != nil {
		return nil, err
	}
	g.tiles = scene2d.NewTilemap(set)
	hasStart, hasFinish := false, false
	for r, row := range lv.Rows {
		for x, ch := range row {
			cx, cy := lv.cellPos(x, r)
			centre := core.V2(float32(cx)+0.5, float32(cy)+0.5)
			switch ch {
			case '#':
				if err := g.tiles.Set(cx, cy, tileWall); err != nil {
					return nil, err
				}
			case '=':
				p := core.V2(centre.X, float32(cy)+0.9)
				g.world.AddOneWay(0.5, 0.1, p, layerSolid)
				g.oneways = append(g.oneways, p)
			case 'c':
				g.coins[g.world.AddArea(p2.Circle(0.3), centre, layerItem, layerPlayer)] = centre
			case 'C':
				g.checks[g.world.AddArea(p2.Box(0.5, 1), centre, layerItem, layerPlayer)] = centre
			case 'F':
				g.finish, hasFinish = g.world.AddArea(p2.Box(0.5, 1), centre, layerItem, layerPlayer), true
			case 'P':
				g.start, hasStart = centre, true
			}
		}
	}
	g.collide = scene2d.NewTileCollision(g.tiles, g.world)
	g.collide.Layer = layerSolid
	g.collide.Sync()
	if !hasStart || !hasFinish {
		return nil, fmt.Errorf("level %q needs a start (P) and a finish (F)", lv.Name)
	}
	g.respawn = g.start
	g.player = &p2.Character{World: g.world, Pos: g.start, Half: core.V2(0.35, 0.45), Mask: layerSolid,
		Speed: 6, Gravity: -30, JumpVel: 12}
	g.pbody = g.world.Add(p2.Box(0.35, 0.45), g.start, layerPlayer)
	g.actions = action.NewMap()
	g.actions.Bind("left", action.Rune('a'), action.Key(app.KeyLeft), action.PadAxis(0, -1), action.PadButton(app.PadLeft))
	g.actions.Bind("right", action.Rune('d'), action.Key(app.KeyRight), action.PadAxis(0, +1), action.PadButton(app.PadRight))
	g.actions.Bind("jump", action.Rune(' '), action.Key(app.KeyUp), action.PadButton(app.PadA))
	g.actions.Bind("drop", action.Rune('s'), action.Key(app.KeyDown), action.PadButton(app.PadDown))
	var frames []render.ClipFrame
	for i := 0; i < 4; i++ {
		f := render.ClipFrame{Dur: 100 * time.Millisecond}
		if regions != nil {
			f.Region = regions.run[i]
		}
		if i == 1 || i == 3 {
			f.Event = "step"
		}
		frames = append(frames, f)
	}
	clip, err := render.NewClip(true, frames...)
	if err != nil {
		return nil, err
	}
	g.run = render.NewClipPlayer(clip)
	return g, nil
}

// tilesetFor is a level's tileset: each has one solid tile, tile 1, drawn
// from its own atlas region.
func tilesetFor(name string, regions *atlasRegions) (*scene2d.Tileset, error) {
	var set *scene2d.Tileset
	switch name {
	case "", "platformer":
		set = &scene2d.Tileset{Name: "platformer", TileW: 16, TileH: 16, Tiles: []scene2d.TileDef{{Name: "wall", Solid: true}}}
		if regions != nil {
			set.Tiles[0].Region = regions.wall
		}
	case "ice":
		set = &scene2d.Tileset{Name: "ice", TileW: 16, TileH: 16, Tiles: []scene2d.TileDef{{Name: "ice", Solid: true}}}
		if regions != nil {
			set.Tiles[0].Region = regions.ice
		}
	default:
		return nil, fmt.Errorf("unknown tileset %q", name)
	}
	return set, nil
}

// step runs one fixed tick on one tick's input.
func (g *game) step(in action.Input) {
	dt := float32(1) / tickHz
	g.actions.Update(in)
	if g.finished {
		g.tick++
		return
	}
	mv := p2.Move{X: g.actions.Axis("left", "right"), Jump: g.actions.Pressed("jump")}
	if g.actions.Pressed("drop") {
		g.player.DropThrough()
	}
	if mv.X != 0 {
		g.facing = mv.X
	}
	g.player.Step(mv, dt)
	if mv.X != 0 && g.player.OnGround {
		g.run.Play()
	} else {
		g.run.Pause()
	}
	g.run.Advance(time.Second/tickHz, nil)
	// Fell off the world: back to the last checkpoint.
	if g.player.Pos.Y < -5 {
		g.player.Pos, g.player.Vel = g.respawn, core.Vec2{}
		g.deaths++
	}
	g.world.SetPos(g.pbody, g.player.Pos)
	g.events = g.world.Areas(g.events[:0])
	for _, e := range g.events {
		if !e.Enter {
			continue
		}
		switch {
		case e.Area == g.finish:
			g.finished = true
		default:
			if p, ok := g.coins[e.Area]; ok {
				g.taken = append(g.taken, p)
				g.score++
				delete(g.coins, e.Area)
				g.world.Remove(e.Area)
			} else if p, ok := g.checks[e.Area]; ok {
				g.respawn = core.V2(p.X, p.Y-0.5+g.player.Half.Y+p2.Skin)
			}
		}
	}
	g.tick++
}

func (g *game) hud() string {
	s := fmt.Sprintf("coins %d   falls %d   x %.1f", g.score, g.deaths, g.player.Pos.X)
	if g.finished {
		s += "   FINISHED"
	}
	return s
}

// camera follows the player along x, a little ahead in the direction it
// faces, and frames the level's height.
func (g *game) camera(w, h float32) scene2d.Camera {
	p := g.player.Pos
	return scene2d.Camera{Pos: core.V2(p.X+2*g.facing, 5), PixelsPerUnit: h / 12, Width: w, Height: h}
}
