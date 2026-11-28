package orbit

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestReviewG02ExampleOrbitCancelEndsDrag(t *testing.T) {
	cam := &Camera{Distance: 5}
	cam.Handle([]app.MouseEvent{
		{Kind: app.MouseDown, Button: 1, X: 10, Y: 10},
		{Kind: app.MouseCancel, Button: 1},
		{Kind: app.MouseMove, X: 40, Y: 40},
	})
	if cam.Yaw != 0 || cam.Pitch != 0 {
		t.Fatalf("pointer motion after cancel changed the camera to yaw=%v pitch=%v", cam.Yaw, cam.Pitch)
	}
}
