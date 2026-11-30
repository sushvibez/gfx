package nav

import (
	"errors"
	"fmt"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// twoRooms: a floor 20 × 10 split by a wall at x 9.5..10.5 with two
// doorways (z 2..3, door "north", and z 7..8, door "south").
func twoRooms() *Mesh {
	wall := func(z0, z1 float32) Box { return Box{core.V3(9.5, 0, z0), core.V3(10.5, 3, z1)} }
	return Bake(Input{
		Floors:      []Box{{core.V3(0, -0.1, 0), core.V3(20, 0, 10)}},
		Walls:       []Box{wall(0, 1.5), wall(3.5, 6.5), wall(8.5, 10)},
		Doors:       []Door{{"north", Box{core.V3(9.5, 0, 1.5), core.V3(10.5, 3, 3.5)}}, {"south", Box{core.V3(9.5, 0, 6.5), core.V3(10.5, 3, 8.5)}}},
		CellSize:    0.25,
		AgentRadius: 0.3,
	})
}

// onMesh: every point along the path, sampled finely, stands on an open
// region.
func onMesh(t *testing.T, m *Mesh, path []core.Vec3) {
	t.Helper()
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		for s := float32(0); s <= 1; s += 0.01 {
			p := a.Add(b.Sub(a).Scale(s))
			r := m.RegionAt(p)
			if r < 0 || !m.passable(r) {
				t.Fatalf("path leaves the mesh at %v (segment %d: %v → %v)", p, i, a, b)
			}
		}
	}
}

func length(p []core.Vec3) float32 {
	var l float32
	for i := 1; i < len(p); i++ {
		l += p[i].Sub(p[i-1]).Length()
	}
	return l
}

// TestNavPathThroughDoor (roadmap G3-18): a path from the west room to the
// east stays on the mesh, goes through the nearer doorway, is straight
// where it can be (a handful of corners, close to the straight-line
// length), and is the same on every query.
func TestNavPathThroughDoor(t *testing.T) {
	m := twoRooms()
	from, to := core.V3(2, 0, 2.5), core.V3(18, 0, 2.5)
	p, err := m.Path(from, to)
	if err != nil {
		t.Fatal(err)
	}
	onMesh(t, m, p)
	if len(p) > 3 || length(p) > 16.01 {
		t.Errorf("straight through the north door: %d points, length %.3f: %v", len(p), length(p), p)
	}
	// Diagonal: from the north-west to the south-east, through a door,
	// bending at its posts.
	p, err = m.Path(core.V3(2, 0, 9), core.V3(18, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	onMesh(t, m, p)
	q, _ := m.Path(core.V3(2, 0, 9), core.V3(18, 0, 1))
	if fmt.Sprint(p) != fmt.Sprint(q) {
		t.Error("two queries differ")
	}
	t.Logf("diagonal: %d points, length %.2f: %v", len(p), length(p), p)
	if len(p) > 5 || length(p) > 19 {
		t.Errorf("diagonal path %d points, length %.2f", len(p), length(p))
	}
}

// TestNavDoorClosure: closing the door an agent is walking towards makes
// it reroute through the other; closing both stops it with ErrNoPath where
// it stands; reopening lets it arrive. The run is reproducible tick for
// tick.
func TestNavDoorClosure(t *testing.T) {
	run := func() (string, error) {
		m := twoRooms()
		a := &Agent{Mesh: m, Pos: core.V3(2, 0, 2.5), Speed: 0.1}
		if err := a.SetGoal(core.V3(18, 0, 2.5)); err != nil {
			return "", err
		}
		var log string
		for tick := 0; tick < 600 && !a.Arrived(); tick++ {
			switch tick {
			case 20:
				m.SetDoor("north", false)
			case 60:
				m.SetDoor("south", false)
			case 90:
				m.SetDoor("south", true)
			}
			a.Step()
			if tick == 59 || tick == 89 || tick%100 == 0 {
				log += fmt.Sprintf("%d:%.3f,%.3f err=%v; ", tick, a.Pos.X, a.Pos.Z, a.Err != nil)
			}
			onMesh(t, m, []core.Vec3{a.Pos, a.Pos})
			if tick >= 60 && tick < 90 && !errors.Is(a.Err, ErrNoPath) {
				return log, fmt.Errorf("tick %d with both doors closed: err %v", tick, a.Err)
			}
		}
		if !a.Arrived() {
			return log, fmt.Errorf("never arrived: at %v, err %v", a.Pos, a.Err)
		}
		log += fmt.Sprintf("arrived %.3f,%.3f", a.Pos.X, a.Pos.Z)
		return log, nil
	}
	l1, err := run()
	if err != nil {
		t.Fatal(err, l1)
	}
	l2, _ := run()
	if l1 != l2 {
		t.Errorf("two runs differ:\n%s\n%s", l1, l2)
	}
	t.Log(l1)
}

// TestNavErrors: points off the mesh and goals no route reaches are
// reported; doors are set by name.
func TestNavErrors(t *testing.T) {
	m := twoRooms()
	if _, err := m.Path(core.V3(-5, 0, 0), core.V3(18, 0, 2)); !errors.Is(err, ErrOffMesh) {
		t.Errorf("start off the mesh: %v", err)
	}
	if _, err := m.Path(core.V3(2, 0, 2), core.V3(10, 0, 5)); !errors.Is(err, ErrOffMesh) {
		t.Errorf("goal in the wall: %v", err)
	}
	m.SetDoor("north", false)
	m.SetDoor("south", false)
	if _, err := m.Path(core.V3(2, 0, 2), core.V3(18, 0, 2)); !errors.Is(err, ErrNoPath) {
		t.Errorf("both doors closed: %v", err)
	}
	if !m.SetDoor("north", true) || m.SetDoor("east", true) {
		t.Error("SetDoor by name")
	}
}
