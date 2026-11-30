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

func TestReviewG02OrbitStartsNewDragAfterCancel(t *testing.T) {
	cam := New(core.Vec3{}, 5)
	cam.Handle([]app.MouseEvent{
		{Kind: app.MouseDown, Button: 1, X: 10, Y: 10},
		{Kind: app.MouseCancel, Button: 1},
		{Kind: app.MouseMove, X: 100, Y: 100},
		{Kind: app.MouseDown, Button: 1, X: 100, Y: 100},
		{Kind: app.MouseMove, X: 105, Y: 105},
	})
	want := New(core.Vec3{}, 5)
	want.Handle([]app.MouseEvent{
		{Kind: app.MouseDown, Button: 1, X: 100, Y: 100},
		{Kind: app.MouseMove, X: 105, Y: 105},
	})
	if cam.Yaw != want.Yaw || cam.Pitch != want.Pitch {
		t.Fatalf("new drag started from stale coordinates: got (%v, %v), want (%v, %v)", cam.Yaw, cam.Pitch, want.Yaw, want.Pitch)
	}
}
