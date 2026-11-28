package gml_test

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p3"
	"github.com/sushvibez/gfx/script/gml"
	"github.com/sushvibez/gfx/ui"
)

func TestParityGMLActivationUpdatesAccessibleStatus(t *testing.T) {
	doc, err := gml.LoadString(`
import QtQuick 2.15
import QtQuick.Controls 2.15
Column {
    property bool running: false
    Button {
        text: "Toggle simulation"
        onClicked: running = !running
    }
    Text { text: running ? "Running" : "Paused" }
}`, gml.NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	view := ui.New(nil, nil, doc.View())

	for i, want := range []string{"Paused", "Running", "Paused"} {
		view.Layout(320, 200)
		tree := view.AccessTree()
		if tree.Find(ui.RoleStaticText, want) == nil {
			t.Fatalf("step %d: expected accessible status %q, got:\n%s", i, want, tree)
		}
		if i < 2 && !view.AccessActivate(tree.Find(ui.RoleButton, "Toggle simulation")) {
			t.Fatalf("step %d: could not activate the button", i)
		}
	}
}

func TestParitySceneRenderAndCollisionFollowSameBinding(t *testing.T) {
	env := gml.NewEnv()
	view, err := gml.LoadScene(`
Scene3D {
    property real offset: 0
    Box { id: door; size: [2, 2, 2]; position: [offset, 0, 5] }
}`, env)
	if err != nil {
		t.Fatal(err)
	}
	originalBody, ok := view.Body("door")
	if !ok {
		t.Fatal("the door has no collision body")
	}

	for _, x := range []float32{0, 4, -4, 0} {
		env.Set("offset", float64(x))
		frame, err := view.Frame()
		if err != nil {
			t.Fatal(err)
		}
		if len(frame.Draws) != 1 {
			t.Fatalf("offset %v: expected one draw, got %d", x, len(frame.Draws))
		}
		want := core.V3(x, 0, 5)
		if got := frame.Draws[0].Transform.MulPoint(core.Vec3{}); got != want {
			t.Errorf("offset %v: render position %v, want %v", x, got, want)
		}
		body, ok := view.Body("door")
		if !ok || body != originalBody {
			t.Fatalf("offset %v: door lost its collision identity", x)
		}
		if got, _, ok := view.World().Pose(body); !ok || got != want {
			t.Errorf("offset %v: collision position %v (found %v), want %v", x, got, ok, want)
		}
		if _, hit := view.World().RayCast(core.V3(x, 0, 0), core.V3(0, 0, 1), 10, p3.LayerAll); !hit {
			t.Errorf("offset %v: ray missed the visible door", x)
		}
		if _, hit := view.World().RayCast(core.V3(x+2, 0, 0), core.V3(0, 0, 1), 10, p3.LayerAll); hit {
			t.Errorf("offset %v: ray hit outside the door", x)
		}
	}
}
