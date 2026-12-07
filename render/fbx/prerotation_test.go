package fbx

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// TestPreRotation: a bone's fixed turn comes before its curves, so that a clip
// saved with its mesh, whose rest pose the clusters give, retargets as one
// saved without.
func TestPreRotation(t *testing.T) {
	d := chainFBXDoc()
	for _, o := range d.find("Objects").Children {
		if o.Name == "Model" && BaseName(o.Props[1].S)[:5] == "Spine" {
			p := child(o, "Properties70")
			p.Children = append(p.Children, vec3P("PreRotation", core.V3(0, 0, 90)))
		}
	}
	doc, err := ToGLTF(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	spine := nodeNamed(t, doc, "Spine")
	if z := zAngle(doc.Nodes[spine].R); math.Abs(z) > 0.05 {
		t.Errorf("the rest pose is the clusters': %.2f°", z)
	}
	doc.Animations[0].Apply(0.5, doc.Nodes)
	if z := zAngle(doc.Nodes[spine].R); math.Abs(z-120) > 0.05 {
		t.Errorf("at 0.5 s the spine is at %.2f°, want 90 + 30", z)
	}
	if z := zAngle(doc.Nodes[nodeNamed(t, doc, "Head")].R); math.Abs(z-20) > 0.05 {
		t.Errorf("the head, which has none, is at %.2f°", z)
	}
}
