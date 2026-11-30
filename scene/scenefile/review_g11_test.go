package scenefile

import (
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
)

func TestReviewG11InstancesDoNotShareMutableComponentPayloads(t *testing.T) {
	makeNode := func(id content.ID, c Component) Node {
		return Node{ID: id, Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1), Components: []Component{c}}
	}
	asset, child := content.PathID("fixture"), content.PathID("child")
	first, second := content.PathID("first"), content.PathID("second")
	light := &Light{Type: "point", Intensity: 2}
	prefab := &Doc{Nodes: []Node{makeNode(child, light)}}
	live := NewLive(scene.NewTree(), func(content.ID) (*Doc, error) { return prefab, nil })
	firstChild := InstanceNodeID(first, child)
	live.Hooks.Create = func(id content.ID, n *Node) {
		if id != firstChild {
			return
		}
		switch v := n.Components[0].(type) {
		case *Light:
			v.Intensity = 7
		case Light:
			v.Intensity = 7
			n.Components[0] = v
		default:
			t.Fatalf("unexpected light payload %T", v)
		}
	}
	if err := live.Add(&Doc{Nodes: []Node{
		makeNode(first, Instance{Scene: asset}),
		makeNode(second, Instance{Scene: asset}),
	}}, content.ID{}); err != nil {
		t.Fatal(err)
	}
	other, _, ok := live.Node(InstanceNodeID(second, child))
	if !ok {
		t.Fatal("second instance child was not created")
	}
	intensity := float32(-1)
	switch v := other.Components[0].(type) {
	case Light:
		intensity = v.Intensity
	case *Light:
		intensity = v.Intensity
	}
	if intensity != 2 || light.Intensity != 2 {
		t.Fatalf("editing the first instance updated the second to %v and prefab to %v", intensity, light.Intensity)
	}
}
