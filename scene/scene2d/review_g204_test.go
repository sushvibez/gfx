//go:build !js

package scene2d

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

func TestReviewG204SpriteRotationFollowsCameraMapping(t *testing.T) {
	const size = 100
	cam := Camera{Width: size, Height: size, Rot: math.Pi / 2}
	pix := drawQueue(t, size, size, func(r *render.Renderer2D) {
		a := render.NewAtlas(r.NewImage(1, 1, []byte{255, 0, 0, 255}), 1, 1)
		region, err := a.Add("red", 0, 0, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		var q SpriteQueue
		q.Add(SpriteItem{ID: 1, Sprite: render.Sprite{Region: region, W: 20, H: 6}})
		q.Draw(r, cam)
	})
	// The sprite extends along world +X and -Y from its top-left pivot.
	// Pick an interior point using the same camera as its world anchor.
	p := cam.WorldToScreen(core.V2(10, -3))
	i := (int(p.Y)*size + int(p.X)) * 4
	if pix[i] < 200 {
		t.Errorf("world point mapped to %v, where sprite red = %d", p, pix[i])
	}
}
