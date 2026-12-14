package play

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p3"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/scenefile"
)

func hexID(c byte) content.ID {
	v, _ := content.ParseID(strings.Repeat(string(c), 32))
	return v
}

var (
	crateScene, crateRoot, crateLid = hexID('a'), hexID('1'), hexID('2')
	yard, left, right, ball, zone   = hexID('3'), hexID('4'), hexID('5'), hexID('6'), hexID('7')
)

func node(id, parent content.ID, pos core.Vec3, cs ...scenefile.Component) scenefile.Node {
	return scenefile.Node{ID: id, Parent: parent, Pos: pos, Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1), Components: cs}
}

// yardDoc is a yard with two crates, each a 2 m cube with a ball on its lid,
// a pill and a trigger zone; through the file format and back.
func yardDoc(t *testing.T) (*scenefile.Doc, func(content.ID) (*scenefile.Doc, error)) {
	t.Helper()
	crate := &scenefile.Doc{Nodes: []scenefile.Node{
		node(crateRoot, content.ID{}, core.Vec3{}, scenefile.Collider{Shape: "box", Size: [3]float32{2, 2, 2}}),
		node(crateLid, crateRoot, core.V3(0, 2, 0), scenefile.Collider{Shape: "sphere", Size: [3]float32{1}}),
	}}
	doc := &scenefile.Doc{Nodes: []scenefile.Node{
		node(yard, content.ID{}, core.Vec3{}),
		node(left, yard, core.V3(-10, 0, 0), scenefile.Instance{Scene: crateScene}),
		node(right, yard, core.V3(10, 0, 0), scenefile.Instance{Scene: crateScene}),
		node(ball, yard, core.V3(0, 0, 10), scenefile.Collider{Shape: "capsule", Size: [3]float32{1, 4}}),
		node(zone, yard, core.V3(0, 0, -10), scenefile.Collider{Shape: "box", Size: [3]float32{2, 2, 2}, Trigger: true},
			scenefile.Light{Type: "point"}), // a type without a Maker
	}}
	b, err := doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if doc, err = scenefile.Decode(b); err != nil {
		t.Fatal(err)
	}
	return doc, func(id content.ID) (*scenefile.Doc, error) {
		if id == crateScene {
			return crate, nil
		}
		return nil, errors.New("no such scene")
	}
}

// solids are yardDoc's colliders a ray meets, and how far above the node's
// middle their top is.
func solids() map[content.ID]float32 {
	m := map[content.ID]float32{ball: 2}
	for _, at := range []content.ID{left, right} {
		m[scenefile.InstanceNodeID(at, crateRoot)] = 1
		m[scenefile.InstanceNodeID(at, crateLid)] = 0.5
	}
	return m
}

// checkSolids casts a ray at each collider's side, along the node's own X,
// and expects it where the tree has the node.
func checkSolids(t *testing.T, s *Scene, when string) {
	t.Helper()
	for id := range solids() {
		n, ok := s.Node(id)
		if !ok {
			t.Fatalf("%s: no node %s", when, id)
		}
		m := s.Tree.WorldMatrix(n)
		dir := m.MulDir(core.V3(1, 0, 0))
		k := dir.Length()
		half := float32(0.5) // the radius of the ball and of the pill
		if id == scenefile.InstanceNodeID(left, crateRoot) || id == scenefile.InstanceNodeID(right, crateRoot) {
			half = 1
		}
		hit, ok := s.World.RayCast(m.MulPoint(core.V3(-5, 0, 0)), dir.Scale(1/k), 5*k, 1)
		if owner, _ := s.Owner(hit.Body); !ok || owner != id || math32.Abs(hit.T-(5-half)*k) > 2e-3*k {
			t.Errorf("%s: the ray to %s hit %v, %s, at %v; want it at %v", when, id, ok, owner, hit.T, (5-half)*k)
		}
	}
}

// empty reports whether nothing is left in the physics world.
func empty(w *p3.World) bool {
	n := 0
	count := func(p3.BodyID, core.Vec3) { n++ }
	w.OverlapSphere(core.Vec3{}, 1e4, p3.LayerAll, count)
	w.OverlapTriggers(core.V3(0, -1, 0), core.V3(0, 1, 0), 1e4, p3.LayerAll, count)
	return n == 0
}

// A saved scene with a prefab used twice: every collider is where the tree
// has its node, follows when a parent moves, turns, grows or is another, and
// goes with it.
func TestCollidersFollowTheScene(t *testing.T) {
	doc, load := yardDoc(t)
	s := New(load)
	if err := s.Add(doc, content.ID{}); err != nil {
		t.Fatal(err)
	}
	checkSolids(t, s, "loaded")
	bodies := map[content.ID]p3.BodyID{}
	for id := range solids() {
		bodies[id] = s.Parts(id)[0].(*Collider).Body
	}
	inZone := func() (got content.ID) {
		n, _ := s.Node(zone)
		at := s.Tree.WorldMatrix(n).MulPoint(core.Vec3{})
		if _, hit := s.World.RayCast(at.Add(core.V3(0, 5, 0)), core.V3(0, -1, 0), 4.5, 1); hit {
			t.Error("the trigger stops a ray")
		}
		s.World.OverlapTriggers(at, at.Add(core.V3(0, 0.1, 0)), 0.1, 1, func(b p3.BodyID, _ core.Vec3) { got, _ = s.Owner(b) })
		return got
	}
	if got := inZone(); got != zone {
		t.Errorf("in the zone: %s", got)
	}

	y, _ := s.Node(yard)
	l, _ := s.Node(left)
	r, _ := s.Node(right)
	turn := core.QuatAxisAngle(core.V3(1, 2, 3).Normalize(), 1.1)
	for _, step := range []struct {
		name string
		do   func() error
	}{
		{"parent moved", func() error { s.Tree.Local(y).Pos = core.V3(3, 40, 5); return nil }},
		{"parent turned", func() error { s.Tree.Local(y).Rot = turn; return nil }},
		{"parent grown", func() error { s.Tree.Local(y).Scale = core.V3(3, 3, 3); return nil }},
		{"one crate mirrored", func() error { s.Tree.Local(l).Scale = core.V3(-0.5, 0.5, 0.5); return nil }},
		{"one crate under the other", func() error { return s.Tree.SetParent(r, l) }},
	} {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if err := s.Update(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		checkSolids(t, s, step.name)
		if got := inZone(); got != zone {
			t.Errorf("%s: in the zone: %s", step.name, got)
		}
	}
	for id, b := range bodies {
		if s.Parts(id)[0].(*Collider).Body != b {
			t.Errorf("the body of %s is another one now", id)
		}
	}

	s.Remove(left) // and with it the crate now under it
	if err := s.Update(); err != nil {
		t.Fatal(err)
	}
	if len(s.owners) != 2 || len(s.parts) != 2 {
		t.Errorf("%d bodies and %d parts left, want 2 and 2", len(s.owners), len(s.parts))
	}
	s.Remove(yard)
	if err := s.Update(); err != nil {
		t.Fatal(err)
	}
	if !empty(s.World) || len(s.owners)+len(s.parts)+len(s.byNode) != 0 || s.live.Len() != 0 {
		t.Errorf("left behind: %d owners, %d parts, %d nodes", len(s.owners), len(s.parts), s.live.Len())
	}
	for range s.Tree.Children(scene.Node{}) {
		t.Error("a node is left in the tree")
	}
	if err := s.Add(doc, content.ID{}); err != nil { // and again
		t.Fatal(err)
	}
	checkSolids(t, s, "loaded again")
}

// What each shape's size and scale come to.
func TestColliderShapes(t *testing.T) {
	unit := core.V3(1, 1, 1)
	for _, c := range []struct {
		shape string
		size  [3]float32
		scale core.Vec3
		want  p3.Shape
		err   string
	}{
		{"box", [3]float32{2, 4, 6}, core.V3(1, 2, 0.5), p3.Box(core.V3(1, 4, 1.5)), ""},
		{"box", [3]float32{2, 0, 6}, unit, p3.Shape{}, "box needs"},
		{"sphere", [3]float32{3, 0, 0}, core.V3(2, 2, 2), p3.Sphere(3), ""},
		{"sphere", [3]float32{3, 0, 0}, core.V3(2, 1, 2), p3.Shape{}, "unevenly"},
		{"sphere", [3]float32{}, unit, p3.Shape{}, "diameter"},
		{"capsule", [3]float32{1, 3, 0}, core.V3(2, 2, 2), p3.Capsule(1, 2), ""},
		{"capsule", [3]float32{1, 1, 0}, unit, p3.Capsule(0.5, 0), ""},
		{"capsule", [3]float32{2, 1, 0}, unit, p3.Shape{}, "height"},
		{"capsule", [3]float32{1, 3, 0}, core.V3(1, 2, 1), p3.Shape{}, "unevenly"},
		{"box", [3]float32{1, 1, 1}, core.Vec3{}, p3.Shape{}, "box needs"},
	} {
		got, _, _, err := colliderShape(scenefile.Collider{Shape: c.shape, Size: c.size}, core.Mat4Scale(c.scale))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s %v x %v: error %v, want one with %q", c.shape, c.size, c.scale, err, c.err)
			}
		} else if err != nil || got != c.want {
			t.Errorf("%s %v x %v: %+v, %v; want %+v", c.shape, c.size, c.scale, got, err, c.want)
		}
	}
	skew := core.Mat4Scale(core.V3(1, 3, 1)).Mul(core.Mat4RotateZ(0.5))
	if _, _, _, err := colliderShape(scenefile.Collider{Shape: "box", Size: [3]float32{1, 1, 1}}, skew); err == nil {
		t.Error("a skewed box has a shape")
	}
}

// A part that cannot follow keeps its place and says so; the rest go on.
func TestUpdateReportsWhatCannotFollow(t *testing.T) {
	doc, load := yardDoc(t)
	s := New(load)
	if err := s.Add(doc, content.ID{}); err != nil {
		t.Fatal(err)
	}
	n, _ := s.Node(ball)
	s.Tree.Local(n).Scale = core.V3(1, 2, 1)
	y, _ := s.Node(yard)
	s.Tree.Local(y).Pos = core.V3(0, 100, 0)
	if err := s.Update(); err == nil || !strings.Contains(err.Error(), ball.String()) {
		t.Errorf("error %v, want one naming %s", err, ball)
	}
	if p, _, _ := s.World.Pose(s.Parts(ball)[0].(*Collider).Body); p != core.V3(0, 0, 10) {
		t.Errorf("the capsule went to %v", p)
	}
	s.Tree.Local(n).Scale = core.V3(1, 1, 1)
	if err := s.Update(); err != nil {
		t.Error(err)
	}
	checkSolids(t, s, "mended")
}

// tracer is a part that writes down what happens to it.
type tracer struct {
	log  *[]string
	name string
}

func (p tracer) Update() error { *p.log = append(*p.log, "update "+p.name); return nil }
func (p tracer) Destroy()      { *p.log = append(*p.log, "destroy "+p.name) }

// A game's own type gets its parts in order, and a Maker's error undoes the
// whole Add, what was there before it staying.
func TestMakers(t *testing.T) {
	a, b, c := hexID('b'), hexID('c'), hexID('d')
	light := func(k float32) scenefile.Light { return scenefile.Light{Type: "point", Intensity: k} }
	s := New(nil)
	var log []string
	s.Handle("light", func(s *Scene, id content.ID, n scene.Node, c scenefile.Component) (Part, error) {
		l := c.(scenefile.Light)
		if l.Intensity == 13 {
			return nil, errors.New("unlucky")
		}
		if !s.Tree.World.Alive(n) {
			t.Error("no node to make a part on")
		}
		p := tracer{&log, id.String()[:1] + string(rune('0'+int(l.Intensity)))}
		log = append(log, "make "+p.name)
		return p, nil
	})
	if err := s.Add(&scenefile.Doc{Nodes: []scenefile.Node{node(a, content.ID{}, core.Vec3{}, light(1))}}, content.ID{}); err != nil {
		t.Fatal(err)
	}
	log = nil
	box := scenefile.Collider{Shape: "box", Size: [3]float32{1, 1, 1}}
	bad := &scenefile.Doc{Nodes: []scenefile.Node{node(b, content.ID{}, core.Vec3{}, light(2), box), node(c, b, core.Vec3{}, box, light(13))}}
	if err := s.Add(bad, a); err == nil || !strings.Contains(err.Error(), "unlucky") || !strings.Contains(err.Error(), c.String()) {
		t.Errorf("error %v", err)
	}
	if want := []string{"make c2", "destroy c2"}; !slices.Equal(log, want) {
		t.Errorf("a failed Add: %v, want %v", log, want)
	}
	if _, ok := s.Node(a); !ok || s.live.Len() != 1 || !empty(s.World) {
		t.Error("a failed Add left something, or took what was there")
	}

	log = nil
	good := &scenefile.Doc{Nodes: []scenefile.Node{node(b, content.ID{}, core.Vec3{}, light(2), light(3)), node(c, b, core.Vec3{}, light(4))}}
	if err := s.Add(good, a); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(); err != nil {
		t.Fatal(err)
	}
	s.Remove(b)
	if err := s.Update(); err != nil {
		t.Fatal(err)
	}
	want := []string{"make c2", "make c3", "make d4", "update b1", "update c2", "update c3", "update d4",
		"destroy d4", "destroy c3", "destroy c2", "update b1"}
	if !slices.Equal(log, want) {
		t.Errorf("got  %v\nwant %v", log, want)
	}
}

func BenchmarkUpdateStill10k(b *testing.B) {
	doc := &scenefile.Doc{}
	for i := range 10000 {
		var id content.ID
		id[0], id[1], id[2] = byte(i), byte(i>>8), 1
		doc.Nodes = append(doc.Nodes, node(id, content.ID{}, core.V3(float32(i%100)*3, 0, float32(i/100)*3),
			scenefile.Collider{Shape: "box", Size: [3]float32{1, 1, 1}}))
	}
	s := New(nil)
	if err := s.Add(doc, content.ID{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := s.Update(); err != nil {
			b.Fatal(err)
		}
	}
}
