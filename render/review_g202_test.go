//go:build !js

package render

import (
	"math"
	"testing"
)

func TestReviewG202AtlasRejectsOverflowingRegion(t *testing.T) {
	a := NewAtlas(nil, 16, 16)
	if _, err := a.Add("overflow", math.MaxInt, 0, 2, 1); err == nil {
		t.Error("atlas accepted a region outside its width after integer addition overflow")
	}
}

func TestReviewG202SpriteDoesNotSampleNeighborRegion(t *testing.T) {
	pix := drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
		a := NewAtlas(r.NewImage(2, 1, []byte{255, 0, 0, 255, 0, 255, 0, 255}), 2, 1)
		region, err := a.Add("red", 0, 0, 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		r.DrawSprite(Sprite{Region: region, W: 40, H: 40}, 10, 10)
	})
	if got := spx(pix, 48, 30); !near3(got, red, 3) {
		t.Errorf("red-only region sampled its green neighbor: %v", got)
	}
}
