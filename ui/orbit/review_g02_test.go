package orbit

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
)

func TestReviewG02OrbitCancelEndsDrag(t *testing.T) {
	for _, button := range []int{1, 3} {
		cam := New(core.Vec3{}, 5)
		cam.Handle([]app.MouseEvent{
			{Kind: app.MouseDown, Button: button, X: 10, Y: 10},
			{Kind: app.MouseMove, X: 20, Y: 20},
		})
		yaw, pitch, target := cam.Yaw, cam.Pitch, cam.Target
		cam.Handle([]app.MouseEvent{
			{Kind: app.MouseCancel, Button: button},
			{Kind: app.MouseMove, X: 40, Y: 40},
		})
		if cam.Yaw != yaw || cam.Pitch != pitch || cam.Target != target {
			t.Errorf("button %d: pointer motion after cancel changed the camera", button)
		}
	}
}
