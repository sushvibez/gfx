//go:build !js

package scene2d

import (
	"testing"

	"github.com/sushvibez/gfx/render"
)

// TestParticlesLayerProbe (roadmap G2-18): a particle on a layer above a
// sprite covers it and on a layer below is covered by it, whichever was
// submitted first.
func TestParticlesLayerProbe(t *testing.T) {
	const W, H = 100, 100
	cam := Camera{PixelsPerUnit: 10, Width: W, Height: H}
	probe := func(particleLayer int, particlesFirst bool) [3]byte {
		pix := drawQueue(t, W, H, func(r *render.Renderer2D) {
			solid := func(c [4]byte) render.AtlasRegion {
				px := make([]byte, 4*4*4)
				for i := 0; i < len(px); i += 4 {
					copy(px[i:], c[:])
				}
				a := render.NewAtlas(r.NewImage(4, 4, px), 4, 4)
				reg, _ := a.Add("s", 0, 0, 4, 4)
				return reg
			}
			e := &ParticleEmitter{Seed: 1, Burst: 1, Life: [2]float32{10, 10}, Layer: particleLayer, Scale: 1,
				Sprite: render.Sprite{Region: solid([4]byte{0, 255, 0, 255}), Pivot: [2]float32{0.5, 0.5}}}
			e.Step(0, nil) // the burst: one particle at the origin, not moving
			q := SpriteQueue{}
			box := SpriteItem{Layer: 0, ID: 1, Scale: 1, Sprite: render.Sprite{Region: solid([4]byte{255, 0, 0, 255}), Pivot: [2]float32{0.5, 0.5}}}
			if particlesFirst {
				e.Submit(&q)
				q.Add(box)
			} else {
				q.Add(box)
				e.Submit(&q)
			}
			q.Draw(r, cam)
		})
		i := (50*W + 50) * 4
		return [3]byte{pix[i], pix[i+1], pix[i+2]}
	}
	for _, first := range []bool{true, false} {
		if c := probe(1, first); c[1] < 200 || c[0] > 50 {
			t.Errorf("particles on layer 1 (first=%v): centre %v, want green over the red sprite", first, c)
		}
		if c := probe(-1, first); c[0] < 200 || c[1] > 50 {
			t.Errorf("particles on layer -1 (first=%v): centre %v, want the red sprite over them", first, c)
		}
	}
}
