package scenefile

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
)

func hexID(c byte) content.ID {
	v, _ := content.ParseID(strings.Repeat(string(c), 32))
	return v
}

var (
	lampScene = hexID('a')
	lampRoot  = hexID('1')
	lampBulb  = hexID('2')
	mainRoom  = hexID('5')
	instA     = hexID('6')
	instB     = hexID('7')
)

// lamp: a root with a bulb one unit above it.
func lampDoc() *Doc {
	return &Doc{Nodes: []Node{
		{ID: lampRoot, Name: "lamp", Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1)},
		{ID: lampBulb, Parent: lampRoot, Name: "bulb", Pos: core.V3(0, 1, 0), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1)},
	}}
}

// room: two lamps; lamp B's bulb is overridden higher and renamed.
func roomDoc() *Doc {
	y := [3]float32{0, 3, 0}
	name := "tall bulb"
	return &Doc{Nodes: []Node{
		{ID: mainRoom, Name: "room", Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1)},
		{ID: instA, Parent: mainRoom, Name: "lamp A", Pos: core.V3(-2, 0, 0), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
			Components: []Component{Instance{Scene: lampScene}}},
		{ID: instB, Parent: mainRoom, Name: "lamp B", Pos: core.V3(2, 0, 0), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
			Components: []Component{Instance{Scene: lampScene, Overrides: []Override{{Node: lampBulb, Pos: &y, Name: &name}}}}},
	}}
}

func loader(id content.ID) (*Doc, error) {
	if id == lampScene {
		return lampDoc(), nil
	}
	return nil, errors.New("no such scene")
}

type log struct{ events []string }

func (l *log) hooks(names map[content.ID]string) Hooks {
	return Hooks{
		Create:  func(id content.ID, n *Node) { l.events = append(l.events, "create "+n.Name) },
		Ready:   func(id content.ID) { l.events = append(l.events, "ready "+names[id]) },
		Destroy: func(id content.ID) { l.events = append(l.events, "destroy "+names[id]) },
	}
}

func world(l *Live, id content.ID) core.Vec3 {
	_, n, _ := l.Node(id)
	return l.Tree.WorldMatrix(n).MulPoint(core.Vec3{})
}

func TestInstancesAreIndependentWithOverrides(t *testing.T) {
	live := NewLive(scene.NewTree(), loader)
	if err := live.Add(roomDoc(), content.ID{}); err != nil {
		t.Fatal(err)
	}
	live.Tree.Update()
	if live.Len() != 7 { // room, two instance nodes, two lamp roots, two bulbs
		t.Fatalf("%d live nodes, want 7", live.Len())
	}
	bulbA, bulbB := InstanceNodeID(instA, lampBulb), InstanceNodeID(instB, lampBulb)
	if bulbA == bulbB {
		t.Fatal("two instances' bulbs share an ID")
	}
	if _, n, _ := live.Node(bulbB); live.Tree.Name(n) != "tall bulb" {
		t.Fatalf("the tree calls the overridden bulb %q", live.Tree.Name(n))
	}
	if p := world(live, bulbA); p != core.V3(-2, 1, 0) {
		t.Fatalf("lamp A's bulb at %v", p)
	}
	if p := world(live, bulbB); p != core.V3(2, 3, 0) {
		t.Fatalf("lamp B's overridden bulb at %v", p)
	}
	if d, _, _ := live.Node(bulbB); d.Name != "tall bulb" {
		t.Fatalf("override name: %q", d.Name)
	}
	// Moving one instance's node leaves the other alone.
	_, nA, _ := live.Node(bulbA)
	live.Tree.Local(nA).Pos = core.V3(0, 9, 0)
	live.Tree.Update()
	if p := world(live, bulbB); p != core.V3(2, 3, 0) {
		t.Fatalf("editing lamp A moved lamp B's bulb to %v", p)
	}
}

// The override is data in the instancing scene: saved and loaded again,
// it applies to the same inner node, and the instanced IDs are the same.
func TestOverrideSurvivesReload(t *testing.T) {
	b, err := roomDoc().Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(b)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	live := NewLive(scene.NewTree(), loader)
	if err := live.Add(back, content.ID{}); err != nil {
		t.Fatal(err)
	}
	live.Tree.Update()
	if p := world(live, InstanceNodeID(instB, lampBulb)); p != core.V3(2, 3, 0) {
		t.Fatalf("after reload lamp B's bulb is at %v", p)
	}
	// An override of a node the scene no longer has is an error naming it.
	bad := roomDoc()
	y := [3]float32{}
	bad.Nodes[2].Components = []Component{Instance{Scene: lampScene, Overrides: []Override{{Node: hexID('9'), Pos: &y}}}}
	l2 := NewLive(scene.NewTree(), loader)
	if err := l2.Add(bad, content.ID{}); err == nil || !strings.Contains(err.Error(), hexID('9').String()) || l2.Len() != 0 {
		t.Fatalf("stale override: %v (live %d)", err, l2.Len())
	}
}

// Create runs parents first, Ready children first; Remove tears a
// subtree down children first, each node exactly once.
func TestInstanceLifecycleOrder(t *testing.T) {
	names := map[content.ID]string{mainRoom: "room", instA: "lamp A", instB: "lamp B",
		InstanceNodeID(instA, lampRoot): "A.lamp", InstanceNodeID(instA, lampBulb): "A.bulb",
		InstanceNodeID(instB, lampRoot): "B.lamp", InstanceNodeID(instB, lampBulb): "B.bulb"}
	var lg log
	live := NewLive(scene.NewTree(), loader)
	live.Hooks = lg.hooks(names)
	if err := live.Add(roomDoc(), content.ID{}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"create room", "create lamp A", "create lamp", "create bulb", "create lamp B", "create lamp", "create tall bulb",
		"ready B.bulb", "ready B.lamp", "ready lamp B", "ready A.bulb", "ready A.lamp", "ready lamp A", "ready room",
	}
	if !reflect.DeepEqual(lg.events, want) {
		t.Fatalf("add order:\n%v\nwant\n%v", lg.events, want)
	}
	lg.events = nil
	live.Remove(instA)
	if want := []string{"destroy A.bulb", "destroy A.lamp", "destroy lamp A"}; !reflect.DeepEqual(lg.events, want) {
		t.Fatalf("remove order %v, want %v", lg.events, want)
	}
	if live.Len() != 4 {
		t.Fatalf("%d nodes left, want 4", live.Len())
	}
	if _, _, ok := live.Node(InstanceNodeID(instA, lampBulb)); ok {
		t.Fatal("a removed child is still live")
	}
	lg.events = nil
	live.Remove(instA) // again: nothing
	live.Remove(mainRoom)
	if want := []string{"destroy B.bulb", "destroy B.lamp", "destroy lamp B", "destroy room"}; !reflect.DeepEqual(lg.events, want) {
		t.Fatalf("second remove %v, want %v", lg.events, want)
	}
	if live.Len() != 0 {
		t.Fatal("nodes left after removing the root")
	}
}

func TestInstanceCycleRejected(t *testing.T) {
	self := &Doc{Nodes: []Node{{ID: hexID('3'), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
		Components: []Component{Instance{Scene: hexID('c')}}}}}
	live := NewLive(scene.NewTree(), func(id content.ID) (*Doc, error) { return self, nil })
	err := live.Add(&Doc{Nodes: []Node{{ID: hexID('4'), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
		Components: []Component{Instance{Scene: hexID('c')}}}}}, content.ID{})
	if err == nil || !strings.Contains(err.Error(), "instances itself") || live.Len() != 0 {
		t.Fatalf("cycle: %v (live %d)", err, live.Len())
	}
}

// tagsComp is a registered component holding a slice: the case a shallow
// copy would still share.
type tagsComp struct {
	Tags []string `json:"tags"`
}

func (*tagsComp) Kind() string { return "test-tags" }

func init() { Register("test-tags", func() Component { return &tagsComp{} }) }

// TestInstancePayloadsIndependent (roadmap G-11): every live node gets its
// own deep copy of its components, so a Create hook editing one
// instance's payload — even inside a slice — leaves its sibling and the
// prefab Doc unchanged.
func TestInstancePayloadsIndependent(t *testing.T) {
	child := content.PathID("child")
	src := &tagsComp{Tags: []string{"a"}}
	prefab := &Doc{Nodes: []Node{{ID: child, Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1), Components: []Component{src, Light{Type: "point", Intensity: 1}}}}}
	live := NewLive(scene.NewTree(), func(content.ID) (*Doc, error) { return prefab, nil })
	one, two := content.PathID("one"), content.PathID("two")
	live.Hooks.Create = func(id content.ID, n *Node) {
		if id == InstanceNodeID(one, child) {
			n.Components[0].(*tagsComp).Tags[0] = "edited"
		}
	}
	inst := func(id content.ID) Node {
		return Node{ID: id, Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1), Components: []Component{Instance{Scene: content.PathID("prefab")}}}
	}
	if err := live.Add(&Doc{Nodes: []Node{inst(one), inst(two)}}, content.ID{}); err != nil {
		t.Fatal(err)
	}
	a, _, _ := live.Node(InstanceNodeID(one, child))
	b, _, _ := live.Node(InstanceNodeID(two, child))
	if got := a.Components[0].(*tagsComp).Tags[0]; got != "edited" {
		t.Fatalf("the hook's edit was lost: %q", got)
	}
	if got := b.Components[0].(*tagsComp).Tags[0]; got != "a" || src.Tags[0] != "a" {
		t.Errorf("sibling %q, prefab %q; want both unchanged", got, src.Tags[0])
	}
	if _, ok := b.Components[1].(Light); !ok {
		t.Errorf("a value component came back as %T, want Light", b.Components[1])
	}
}

// Remove goes by the tree as it is: a node moved away stays, one moved in
// goes, and so does what the game spawned there itself.
func TestRemoveGoesByTheTree(t *testing.T) {
	live := NewLive(scene.NewTree(), loader)
	var gone []content.ID
	live.Hooks.Destroy = func(id content.ID) { gone = append(gone, id) }
	if err := live.Add(roomDoc(), content.ID{}); err != nil {
		t.Fatal(err)
	}
	rootA, bulbA, rootB := InstanceNodeID(instA, lampRoot), InstanceNodeID(instA, lampBulb), InstanceNodeID(instB, lampRoot)
	at := func(id content.ID) scene.Node { _, n, _ := live.Node(id); return n }
	tr := live.Tree
	stray := tr.Spawn(at(instA))
	if err := tr.SetParent(at(bulbA), scene.Node{}); err != nil {
		t.Fatal(err)
	}
	if err := tr.SetParent(at(rootB), stray); err != nil { // below a node no document has
		t.Fatal(err)
	}
	live.Remove(instA)
	want := []content.ID{InstanceNodeID(instB, lampBulb), rootB, rootA, instA}
	if !reflect.DeepEqual(gone, want) {
		t.Errorf("destroyed %v, want %v", gone, want)
	}
	if tr.World.Alive(stray) || !tr.World.Alive(at(bulbA)) || live.Len() != 3 {
		t.Errorf("stray alive %v, the bulb moved away alive %v, %d nodes", tr.World.Alive(stray), tr.World.Alive(at(bulbA)), live.Len())
	}
}
