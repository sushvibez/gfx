package app

import (
	"image"
	"testing"
)

func TestNearestSize(t *testing.T) {
	var all []image.Image
	for _, n := range []int{64, 16, 32, 24} {
		all = append(all, image.NewNRGBA(image.Rect(0, 0, n, n)))
	}
	for px, want := range map[int]int{8: 16, 16: 16, 20: 24, 25: 32, 48: 64, 200: 64} {
		if got := nearestSize(all, px).Bounds().Dx(); got != want {
			t.Errorf("for %d: %d, want %d", px, got, want)
		}
	}
}
