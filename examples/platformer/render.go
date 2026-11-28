//go:build linux || windows || js

package main

import (
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/scene2d"
	"github.com/sushvibez/gfx/ui"
)

// The art is generated: a 16x16-cell atlas of flat, outlined tiles, four
// run frames, a coin, a flag and a platform plank. Nothing is
// downloaded.
type atlasRegions struct {
	wall, plank, coin, flag, check render.AtlasRegion
	run                            [4]render.AtlasRegion
}

const cell = 16

func makeAtlas(r *render.Renderer2D) (*atlasRegions, error) {
	// Cells sit 2 px apart with transparent gutters: a filtered sample at a
	// region's edge then reads empty space, not the next cell's colour.
	const cols, gap = 10, 2
	stride := cell + gap
	w, h := cols*stride, cell+gap
	pix := make([]byte, w*h*4)
	set := func(x, y int, c [4]byte) { copy(pix[(y*w+x)*4:], c[:]) }
	fill := func(slot int, f func(x, y int) [4]byte) {
		for y := 0; y < cell; y++ {
			for x := 0; x < cell; x++ {
				set(slot*stride+gap/2+x, gap/2+y, f(x, y))
			}
		}
	}
	edge := func(x, y int) bool { return x == 0 || y == 0 || x == cell-1 || y == cell-1 }
	fill(0, func(x, y int) [4]byte { // wall: brick
		if edge(x, y) || y == cell/2 {
			return [4]byte{60, 40, 30, 255}
		}
		return [4]byte{150, 90, 60, 255}
	})
	fill(1, func(x, y int) [4]byte { // plank
		if y < 3 {
			return [4]byte{190, 150, 90, 255}
		}
		return [4]byte{}
	})
	fill(2, func(x, y int) [4]byte { // coin
		dx, dy := float32(x)-7.5, float32(y)-7.5
		if dx*dx+dy*dy < 30 {
			return [4]byte{250, 210, 60, 255}
		}
		return [4]byte{}
	})
	fill(3, func(x, y int) [4]byte { // finish flag
		if x == 2 || (x > 2 && x < 13 && y < 7) {
			return [4]byte{230, 230, 240, 255}
		}
		return [4]byte{}
	})
	fill(4, func(x, y int) [4]byte { // checkpoint post
		if x >= 6 && x <= 9 {
			return [4]byte{90, 200, 120, 255}
		}
		return [4]byte{}
	})
	for f := 0; f < 4; f++ { // the runner: a body and legs that swing
		f := f
		fill(5+f, func(x, y int) [4]byte {
			switch {
			case y < 9 && x >= 4 && x <= 11:
				return [4]byte{70, 140, 230, 255}
			case y >= 9 && (x == 5+f || x == 10-f):
				return [4]byte{40, 60, 120, 255}
			}
			return [4]byte{}
		})
	}
	a := render.NewAtlas(r.NewImage(w, h, pix), w, h)
	var out atlasRegions
	var err error
	add := func(dst *render.AtlasRegion, name string, slot int) {
		if err == nil {
			*dst, err = a.Add(name, slot*stride+gap/2, gap/2, cell, cell)
		}
	}
	add(&out.wall, "wall", 0)
	add(&out.plank, "plank", 1)
	add(&out.coin, "coin", 2)
	add(&out.flag, "flag", 3)
	add(&out.check, "check", 4)
	for i := range out.run {
		add(&out.run[i], "run"+string(rune('0'+i)), 5+i)
	}
	return &out, err
}

// view holds the drawing state of a running game.
type view struct {
	g       *game
	regions *atlasRegions
	tiles   *scene2d.TilemapView
	sprites scene2d.SpriteQueue
	hud     *ui.UI
}

func newView(g *game, regions *atlasRegions, r *render.Renderer2D, font *render.Font) *view {
	v := &view{g: g, regions: regions, tiles: scene2d.NewTilemapView(g.tiles)}
	v.sprites.Layers = map[int]scene2d.Layer{0: {Parallax: 1}, 1: {YSort: true}}
	v.hud = ui.New(r, font, func() ui.Element {
		return ui.Div().P(10).Children(ui.Div().P(6).Bg(ui.RGBA{A: 0.55}).Children(ui.Text(g.hud(), ui.RGB(0xffffff))))
	})
	return v
}

// camera follows the player along x, a little ahead in the direction it
// faces, and frames the level's height.
func (v *view) camera(w, h float32) scene2d.Camera {
	p := v.g.player.Pos
	return scene2d.Camera{Pos: core.V2(p.X+2*v.g.facing, 5), PixelsPerUnit: h / 12, Width: w, Height: h}
}

// draw queues the frame's 2D drawing between r.Begin and r.Flush.
func (v *view) draw(r *render.Renderer2D, w, h float32) {
	cam := v.camera(w, h)
	r.FillRect(0, 0, w, h, render.RGBA{R: 0.45, G: 0.65, B: 0.9, A: 1})
	v.tiles.Draw(r, cam)
	v.sprites.Reset()
	id := uint64(0)
	add := func(layer int, reg render.AtlasRegion, p core.Vec2, flip bool) {
		id++
		v.sprites.Add(scene2d.SpriteItem{Layer: layer, ID: id, Pos: p,
			Sprite: render.Sprite{Region: reg, W: cell, H: cell, Pivot: [2]float32{0.5, 0.5}, FlipX: flip}, Scale: 1.0 / cell})
	}
	for _, p := range v.g.oneways {
		add(0, v.regions.plank, core.V2(p.X, p.Y-0.4), false)
	}
	for _, p := range v.g.coins {
		add(0, v.regions.coin, p, false)
	}
	for _, p := range v.g.checks {
		add(0, v.regions.check, p, false)
	}
	if b, ok := v.g.world.Pos(v.g.finish); ok {
		add(0, v.regions.flag, b, false)
	}
	add(1, v.g.run.Region(), v.g.player.Pos, v.g.facing < 0)
	v.sprites.Draw(r, cam)
	v.hud.Frame(w, h)
}
