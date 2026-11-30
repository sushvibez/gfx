//go:build !js

package scene2d

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// TestLightOcclusionProbes (roadmap G2-24): a light left of a wall lights
// the white floor in front of the wall and leaves the floor behind it, at
// the same distance from the light, at the ambient; a HUD square drawn
// after the lighting keeps its exact colour in the dark.
func TestLightOcclusionProbes(t *testing.T) {
	const W, H = 200, 100
	set := &Tileset{Name: "walls", Tiles: []TileDef{{Name: "wall", Solid: true}}}
	m := NewTilemap(set)
	for y := -5; y < 5; y++ {
		m.Set(0, y, 1) // a wall at x 0..1
	}
	cam := Camera{PixelsPerUnit: 10, Width: W, Height: H}
	lg := &Lighting{Ambient: render.RGBA{R: 0.1, G: 0.1, B: 0.1, A: 1},
		Lights:    []Light2D{{Pos: core.V2(-4, 0), Radius: 9, Color: render.RGBA{R: 1, G: 1, B: 1, A: 1}}},
		Occluders: TileOccluders(m, 1)}
	pix := drawQueue(t, W, H, func(r *render.Renderer2D) {
		r.FillRect(0, 0, W, H, render.RGBA{R: 1, G: 1, B: 1, A: 1}) // the lit scene: white
		lg.Draw(r, cam)
		r.FillRect(170, 10, 10, 10, render.RGBA{R: 0, G: 0.5, B: 1, A: 1}) // HUD
	})
	at := func(world core.Vec2) [3]byte {
		s := cam.WorldToScreen(world)
		i := (int(s.Y)*W + int(s.X)) * 4
		return [3]byte{pix[i], pix[i+1], pix[i+2]}
	}
	front := at(core.V2(-1.5, 0.5)) // 2.5 from the light, this side of the wall
	behind := at(core.V2(2.5, 0.5)) // 6.5 from it, behind the wall
	open := at(core.V2(-6.5, 0.5))  // 2.5 from it, the other way: no wall
	if front[0] < 120 || front[0] < behind[0]+80 {
		t.Errorf("in front of the wall %v, behind %v: want lit in front", front, behind)
	}
	if behind[0] > 30 {
		t.Errorf("behind the wall %v, want the ambient (~26)", behind)
	}
	if d := int(front[0]) - int(open[0]); d < -6 || d > 6 {
		t.Errorf("equal distances either side of the light: %v and %v", front, open)
	}
	if hud := [3]byte{pix[(15*W+175)*4], pix[(15*W+175)*4+1], pix[(15*W+175)*4+2]}; hud[0] > 2 || hud[1] < 125 || hud[1] > 130 || hud[2] < 250 {
		t.Errorf("HUD drawn after the lighting is %v, want (0, 128, 255)", hud)
	}
	if lg.Stats.Lights != 1 || lg.Stats.Segments == 0 || lg.Stats.Rays < 48 {
		t.Errorf("stats %+v", lg.Stats)
	}
}
