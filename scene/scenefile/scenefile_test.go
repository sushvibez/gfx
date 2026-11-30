package scenefile

import (
	"errors"
	"flag"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/scene"
)

var update = flag.Bool("update", false, "rewrite testdata/room_v2.json")

func id(t *testing.T, s string) content.ID {
	t.Helper()
	v, err := content.ParseID(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// sample: a root, a child turned and scaled, a grandchild; children
// listed before parents on purpose.
func sample(t *testing.T) *Doc {
	root, child, grand := id(t, strings.Repeat("1", 32)), id(t, strings.Repeat("2", 32)), id(t, strings.Repeat("3", 32))
	q := core.QuatAxisAngle(core.V3(0, 1, 0), math32.Pi/2)
	return &Doc{Nodes: []Node{
		{ID: grand, Parent: child, Name: "lamp", Pos: core.V3(0, 1, 0), Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1),
			Components: []Component{Light{Type: "point", Color: [3]float32{1, 0.9, 0.8}, Intensity: 3, Range: 5}}},
		{ID: child, Parent: root, Name: "table", Pos: core.V3(2, 0, 1), Rot: q, Scale: core.V3(2, 2, 2),
			Components: []Component{Mesh{Asset: id(t, strings.Repeat("b", 32))}, Collider{Shape: "box", Size: [3]float32{1, 0.5, 1}}}},
		{ID: root, Name: "room", Rot: core.QuatIdentity(), Scale: core.V3(1, 1, 1)},
	}}
}

func TestRoundTripKeepsIDsAndTransforms(t *testing.T) {
	d := sample(t)
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(b)
	if err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	// Encode writes parents first; compare by ID.
	byID := map[content.ID]Node{}
	for _, n := range back.Nodes {
		byID[n.ID] = n
	}
	for _, n := range d.Nodes {
		if got, ok := byID[n.ID]; !ok || !reflect.DeepEqual(got, n) {
			t.Fatalf("node %s: %+v, want %+v", n.ID, got, n)
		}
	}
	if back.Nodes[0].Name != "room" || back.Nodes[2].Name != "lamp" {
		t.Fatalf("not parents first: %s %s %s", back.Nodes[0].Name, back.Nodes[1].Name, back.Nodes[2].Name)
	}
	b2, _ := back.Encode()
	if string(b2) != string(b) {
		t.Fatal("encoding is not stable")
	}
	// Instantiated, the world transforms compose: the lamp sits one unit
	// above the table's origin, scaled by 2.
	tr := scene.NewTree()
	nodes, err := back.Instantiate(tr, scene.Node{})
	if err != nil {
		t.Fatal(err)
	}
	tr.Update()
	lamp := tr.WorldMatrix(nodes[d.Nodes[0].ID]).MulPoint(core.Vec3{})
	if lamp.Sub(core.V3(2, 2, 1)).Length() > 1e-5 {
		t.Fatalf("lamp at %v, want (2,2,1)", lamp)
	}
}

func TestDecodeRejectsBeforePublishing(t *testing.T) {
	good, err := sample(t).Encode()
	if err != nil {
		t.Fatal(err)
	}
	s := string(good)
	one, two, three := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	cases := []struct {
		name, src string
		want      error
		mention   string
	}{
		{"duplicate ID", strings.Replace(s, `"id":"`+three, `"id":"`+two, 1), ErrInvalid, "share the ID"},
		{"zero ID", strings.Replace(s, `"id":"`+one+`"`, `"id":"00000000000000000000000000000000"`, 1), nil, "zero content ID"},
		{"missing parent", strings.Replace(s, `"parent":"`+one, `"parent":"`+strings.Repeat("9", 32), 1), ErrInvalid, "is not in the document"},
		{"two-node cycle", strings.Replace(strings.Replace(s, `{"id":"`+one+`"`, `{"id":"`+one+`","parent":"`+two+`"`, 1), "", "", 0), ErrInvalid, "parent cycle"},
		{"unknown component", strings.Replace(s, `"type":"collider"`, `"type":"teleporter"`, 1), ErrComponent, "teleporter"},
		{"unknown field", strings.Replace(s, `"name":"room"`, `"name":"room","colour":1`, 1), nil, "unknown field"},
		{"bad component data", strings.Replace(s, `"shape":"box"`, `"shape":"box","mass":3`, 1), nil, "collider"},
		{"future version", strings.Replace(s, `"version":2`, `"version":3`, 1), ErrVersion, "version 3"},
		{"not a unit rotation", strings.Replace(s, `"rot":[0,0,0,1]`, `"rot":[0,0,0,2]`, 1), ErrInvalid, "unit quaternion"},
	}
	for _, c := range cases {
		if c.src == s {
			t.Fatalf("%s: the edit did not apply", c.name)
		}
		d, err := Decode([]byte(c.src))
		if err == nil || d != nil {
			t.Errorf("%s: accepted (doc %v)", c.name, d != nil)
			continue
		}
		if c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if !strings.Contains(err.Error(), c.mention) {
			t.Errorf("%s: %q does not mention %q", c.name, err, c.mention)
		}
	}
	// A self-parent and NaN can only be built in memory; Encode refuses
	// them as well.
	d := sample(t)
	d.Nodes[2].Parent = d.Nodes[2].ID
	if _, err := d.Encode(); !errors.Is(err, ErrInvalid) {
		t.Errorf("self-parent: %v", err)
	}
	d = sample(t)
	d.Nodes[0].Pos.X = float32(math32.NaN())
	if _, err := d.Encode(); !errors.Is(err, ErrInvalid) {
		t.Errorf("NaN: %v", err)
	}
}

// A version-1 file migrates to the version-2 document recorded in
// testdata/room_v2.json (go test -update re-records it).
func TestMigrateV1Fixture(t *testing.T) {
	v1, err := os.ReadFile("testdata/room_v1.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(v1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile("testdata/room_v2.json", got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/room_v2.json")
	if err != nil {
		t.Fatalf("%v (record it with -update)", err)
	}
	if string(got) != string(want) {
		t.Fatalf("migration changed:\n%s\nwant\n%s", got, want)
	}
	// The specifics: parents by name became IDs, yaw 90° a quaternion
	// about +Y, the uniform scale three axes, the mesh a component.
	table := d.Nodes[1]
	if table.Name != "table" || table.Parent != d.Nodes[0].ID || table.Scale != core.V3(2, 2, 2) {
		t.Fatalf("table: %+v", table)
	}
	if r := table.Rot.Rotate(core.V3(0, 0, 1)); r.Sub(core.V3(1, 0, 0)).Length() > 1e-5 {
		t.Fatalf("yaw 90 turns +z to %v, want +x", r)
	}
	if len(table.Components) != 1 || table.Components[0] != (Mesh{Asset: id(t, strings.Repeat("b", 31)+"1")}) {
		t.Fatalf("table components %+v", table.Components)
	}
	if d.Nodes[0].Scale != core.V3(1, 1, 1) {
		t.Fatal("an omitted version-1 scale is not 1")
	}
	// Version-1 errors are reported, not guessed around.
	for _, bad := range []string{
		strings.Replace(string(v1), `"name": "lamp"`, `"name": "table"`, 1),
		strings.Replace(string(v1), `"parent": "table"`, `"parent": "desk"`, 1),
	} {
		if d, err := Decode([]byte(bad)); err == nil || d != nil {
			t.Error("a bad version-1 file migrated")
		}
	}
}

type marker struct {
	Note string `json:"note"`
}

func (marker) Kind() string { return "test.marker" }

func TestRegisteredComponent(t *testing.T) {
	Register("test.marker", func() Component { return &marker{} })
	d := sample(t)
	d.Nodes[2].Components = []Component{marker{Note: "spawn"}}
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := back.Nodes[0].Components[0].(*marker); !ok || m.Note != "spawn" {
		t.Fatalf("registered component came back as %#v", back.Nodes[0].Components[0])
	}
	defer func() {
		if recover() == nil {
			t.Error("registering twice did not panic")
		}
	}()
	Register("test.marker", func() Component { return &marker{} })
}

// Each built-in payload is checked before a document is published: a
// mesh with no asset, an unknown light type, a negative collider size and
// an instance with no scene are errors naming the node and component
// (review G-10 r1).
func TestDecodeRejectsInvalidPayloads(t *testing.T) {
	id := content.PathID("payload-node").String()
	for name, comp := range map[string]string{
		"empty mesh":       `{"type":"mesh","data":{}}`,
		"null mesh":        `{"type":"mesh","data":null}`,
		"bad light":        `{"type":"light","data":{"type":"laser","color":[1,1,1],"intensity":1}}`,
		"negative size":    `{"type":"collider","data":{"shape":"box","size":[1,-1,1]}}`,
		"instance noscene": `{"type":"instance","data":{}}`,
	} {
		data := `{"version":2,"nodes":[{"id":"` + id + `","pos":[0,0,0],"rot":[0,0,0,1],"scale":[1,1,1],"components":[` + comp + `]}]}`
		doc, err := Decode([]byte(data))
		if doc != nil || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), id) {
			t.Errorf("%s: doc %v, err %v", name, doc, err)
		}
	}
}
