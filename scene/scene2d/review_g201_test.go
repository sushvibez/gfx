package scene2d

import (
	"math"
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

func TestReviewG201CameraPositionMapsToViewportCenter(t *testing.T) {
	cam := Camera{
		Pos: core.V2(1_048_576, -1_048_576), Zoom: 32,
		Width: 801, Height: 601, Scale: 1.25,
	}
	want := core.V2(cam.Width/2, cam.Height/2)
	if got := cam.WorldToScreen(cam.Pos); !near(got, want, 0.01) {
		t.Errorf("logical center = %v, want %v", got, want)
	}
	if got, want := cam.WorldToPixel(cam.Pos), want.Scale(cam.Scale); !near(got, want, 0.01) {
		t.Errorf("physical center = %v, want %v", got, want)
	}
}

func TestReviewG201TranslatedCameraRotatesAndRoundTripsSpritePivot(t *testing.T) {
	cam := Camera{
		Pos: core.V2(1_048_576, -1_048_576), Zoom: 32, Rot: math.Pi / 2,
		Width: 801, Height: 601, Scale: 1.25,
	}
	world := cam.Pos.Add(core.V2(0.25, -0.5))
	wantScreen := core.V2(cam.Width/2-16, cam.Height/2+8)
	queue := SpriteQueue{}
	screen := queue.ScreenPos(SpriteItem{Pos: world}, cam)
	if !near(screen, wantScreen, 0.001) {
		t.Errorf("sprite projects to %v, want %v", screen, wantScreen)
	}
	if got := cam.ScreenToWorld(screen); got != world {
		t.Errorf("sprite screen position unprojects to %v, want %v", got, world)
	}
	pixel := cam.WorldToPixel(world)
	if wantPixel := wantScreen.Scale(cam.Scale); !near(pixel, wantPixel, 0.001) {
		t.Errorf("sprite projects to physical %v, want %v", pixel, wantPixel)
	}
	if got := cam.PixelToWorld(pixel); got != world {
		t.Errorf("sprite physical position unprojects to %v, want %v", got, world)
	}
}
