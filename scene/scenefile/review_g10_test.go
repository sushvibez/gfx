package scenefile

import (
	"fmt"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
)

func TestReviewG10RejectsNullTypedPayload(t *testing.T) {
	data := fmt.Sprintf(`{"version":2,"nodes":[{"id":%q,"pos":[0,0,0],"rot":[0,0,0,1],"scale":[1,1,1],"components":[{"type":"mesh","data":null}]}]}`, content.PathID("null-mesh").String())
	doc, err := Decode([]byte(data))
	if doc != nil || err == nil {
		t.Fatalf("decoded a scene with a null mesh payload: doc=%+v err=%v", doc, err)
	}
}

func TestReviewG10NilComponentRejectedBeforeInstantiation(t *testing.T) {
	for name, component := range map[string]Component{"nil interface": nil, "nil mesh pointer": (*Mesh)(nil)} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("invalid component panicked instead of returning a validation error: %v", p)
				}
			}()
			doc := &Doc{Nodes: []Node{{
				ID: content.PathID(name), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
				Components: []Component{component},
			}}}
			nodes, err := doc.Instantiate(scene.NewTree(), scene.Node{})
			if nodes != nil || err == nil {
				t.Fatalf("invalid component was published: nodes=%v err=%v", nodes, err)
			}
		})
	}
}
