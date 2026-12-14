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

// litLevel is 16 lights of radius 8 over a tile level 256 cells wide: a
// floor, platforms and pillars.
func litLevel() (*Tilemap, *Lighting) {
	m := NewTilemap(&Tileset{Name: "walls", Tiles: []TileDef{{Name: "wall", Solid: true}}})
	for x := 0; x < 256; x++ {
		m.Set(x, 0, 1)
		m.Set(x, 1, 1)
		if x%12 < 7 {
			m.Set(x, 6, 1)
		}
		if x%16 == 9 {
			m.Set(x, 2, 1)
			m.Set(x, 3, 1)
		}
		if x%12 == 3 {
			m.Set(x, 9, 1)
		}
	}
	lg := &Lighting{Ambient: render.RGBA{R: 0.1, G: 0.1, B: 0.1, A: 1}, Occluders: TileOccluders(m, 1)}
	for i := range 16 {
		lg.Lights = append(lg.Lights, Light2D{Pos: core.V2(5+float32(i)*7.3, 4.4), Radius: 8, Color: render.RGBA{R: 1, G: 0.8, B: 0.6, A: 1}})
	}
	return m, lg
}

// BenchmarkLighting: a frame of 16 lights over a tile level.
func BenchmarkLighting(b *testing.B) {
	m, lg := litLevel()
	b.Run("occluders", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			TileOccluders(m, 1)
		}
	})
	b.Run("visibility", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			for _, l := range lg.Lights {
				Visibility(l, lg.Occluders)
			}
		}
	})
	b.Run("update", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			lg.update()
		}
	})
	cam := Camera{PixelsPerUnit: 16, Width: 1920, Height: 1080, Pos: core.V2(60, 5)}
	for _, bench := range []struct {
		name string
		move func(i int)
	}{
		{"still", func(int) {}},
		{"moving lights", func(i int) {
			for k := range lg.Lights {
				lg.Lights[k].Pos.Y = 4 + float32(i%100)*0.01
			}
		}},
		{"a moving occluder", func(i int) {
			lg.Occluders[0].A.X = -float32(i % 100)
		}},
	} {
		b.Run(bench.name, func(b *testing.B) {
			drawQueue(b, 1920, 1080, func(r *render.Renderer2D) {
				b.ReportAllocs()
				i := 0
				for b.Loop() {
					i++
					bench.move(i)
					r.Begin(1920, 1080)
					lg.Draw(r, cam)
				}
				b.ReportMetric(float64(lg.Stats.Segments), "segments/op")
				b.ReportMetric(float64(lg.Stats.Rays), "rays/op")
				b.ReportMetric(float64(len(lg.Occluders)), "occluders")
			})
		})
	}
}
