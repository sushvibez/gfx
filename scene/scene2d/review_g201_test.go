package scene2d

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

func TestReviewG201CameraRoundTripWithRepresentableExtremeZoom(t *testing.T) {
	// The scale and mapped coordinates are representable float32s.
	// The squared determinant of the camera matrix is not.
	cam := Camera{Zoom: 1e-24, Width: 20, Height: 12, Scale: 1.25}
	world := core.V2(2e24, -3e24)
	for _, tc := range []struct {
		name string
		got  core.Vec2
	}{
		{"logical", cam.ScreenToWorld(cam.WorldToScreen(world))},
		{"physical", cam.PixelToWorld(cam.WorldToPixel(world))},
	} {
		if !near(tc.got, world, 1e19) {
			t.Errorf("%s round trip: got %v, want %v", tc.name, tc.got, world)
		}
	}
}
