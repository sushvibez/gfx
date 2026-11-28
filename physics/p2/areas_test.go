package p2

import (
	"reflect"
	"testing"

	"github.com/sushvibez/gfx/core"
)

const (
	layerPlayer Layer = 1 << (iota + 4)
	layerEnemy
	layerZone
)

type ev struct {
	area, body string
	enter      bool
	gone       bool
}

func events(w *World, names map[BodyID]string) []ev {
	var out []ev
	for _, e := range w.Areas(nil) {
		out = append(out, ev{names[e.Area], names[e.Body], e.Enter, e.Gone})
	}
	return out
}

// Enter fires once, a continuing overlap is quiet, leaving fires Exit
// once; areas see only the layers they mask and never each other.
func TestAreaEnterStayExit(t *testing.T) {
	w := NewWorld()
	zone := w.AddArea(Box(2, 2), core.V2(0, 0), layerZone, layerPlayer)
	coin := w.AddArea(Circle(0.5), core.V2(10, 0), layerZone, layerPlayer|layerEnemy)
	player := w.Add(Circle(0.5), core.V2(-5, 0), layerPlayer)
	enemy := w.Add(Circle(0.5), core.V2(0, 0), layerEnemy) // inside the zone, but the zone does not mask enemies
	names := map[BodyID]string{zone: "zone", coin: "coin", player: "player", enemy: "enemy"}

	if got := events(w, names); len(got) != 0 {
		t.Fatalf("nothing overlaps a masked area yet: %v", got)
	}
	w.SetPos(player, core.V2(-2.5, 0)) // touching the zone's edge: closed shapes
	if got, want := events(w, names), []ev{{"zone", "player", true, false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("touching: %v, want %v", got, want)
	}
	for i := 0; i < 3; i++ {
		w.SetPos(player, core.V2(float32(-1+i), 0)) // moving inside
		if got := events(w, names); len(got) != 0 {
			t.Fatalf("staying inside reported %v", got)
		}
	}
	w.SetPos(player, core.V2(9.5, 0)) // out of the zone and onto the coin in one step
	if got, want := events(w, names), []ev{{"zone", "player", false, false}, {"coin", "player", true, false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("zone to coin: %v, want exits before enters %v", got, want)
	}
	if w.IsArea(player) || !w.IsArea(zone) {
		t.Fatal("IsArea")
	}
	// Areas are invisible to queries.
	if _, hit := w.RayCast(core.V2(-10, 0), core.V2(1, 0), 30, LayerAll); !hit {
		t.Fatal("the ray should hit the player")
	} else if h, _ := w.RayCast(core.V2(-10, 0), core.V2(1, 0), 30, LayerAll); h.Body == zone {
		t.Fatal("a ray hit an area")
	}
	var seen []BodyID
	w.OverlapPoint(core.V2(0, 0), LayerAll, func(id BodyID) { seen = append(seen, id) })
	if len(seen) != 1 || seen[0] != enemy {
		t.Fatalf("OverlapPoint saw %v, want only the enemy", seen)
	}
}

// Removing the body or the area ends their pairs with Exit marked Gone,
// once; a mask change exits normally.
func TestAreaRemovalAndMasks(t *testing.T) {
	w := NewWorld()
	zone := w.AddArea(Box(2, 2), core.V2(0, 0), layerZone, layerPlayer|layerEnemy)
	player := w.Add(Circle(0.5), core.V2(0, 0), layerPlayer)
	enemy := w.Add(Circle(0.5), core.V2(1, 0), layerEnemy)
	names := map[BodyID]string{zone: "zone", player: "player", enemy: "enemy"}
	if got, want := events(w, names), []ev{{"zone", "player", true, false}, {"zone", "enemy", true, false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("both enter: %v", got)
	}
	// The enemy stops matching the mask: a normal exit.
	w.SetAreaMask(zone, layerPlayer)
	if got, want := events(w, names), []ev{{"zone", "enemy", false, false}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("mask change: %v, want %v", got, want)
	}
	// The player is removed (and its slot reused at once): a Gone exit.
	w.Remove(player)
	reused := w.Add(Circle(0.5), core.V2(50, 50), layerPlayer)
	names[reused] = "reused"
	if got, want := events(w, names), []ev{{"zone", "player", false, true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed body: %v, want %v", got, want)
	}
	if got := events(w, names); len(got) != 0 {
		t.Fatalf("the Gone exit repeated: %v", got)
	}
	// The area is removed with a body inside: Gone exit for the pair.
	w.SetPos(reused, core.V2(0, 0))
	if got := events(w, names); len(got) != 1 || !got[0].enter {
		t.Fatalf("reused enters: %v", got)
	}
	w.Remove(zone)
	if got, want := events(w, names), []ev{{"zone", "reused", false, true}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("removed area: %v, want %v", got, want)
	}
	// Stale handles are refused.
	if w.SetAreaMask(zone, LayerAll) || w.SetAreaMask(reused, LayerAll) {
		t.Fatal("SetAreaMask accepted a stale or non-area handle")
	}
}

// The order is the same however the overlaps came about.
func TestAreaEventOrder(t *testing.T) {
	w := NewWorld()
	a := w.AddArea(Box(10, 10), core.V2(0, 0), layerZone, layerPlayer)
	b := w.AddArea(Box(10, 10), core.V2(0, 0), layerZone, layerPlayer)
	p := w.Add(Circle(0.5), core.V2(100, 0), layerPlayer)
	q := w.Add(Circle(0.5), core.V2(100, 0), layerPlayer)
	names := map[BodyID]string{a: "a", b: "b", p: "p", q: "q"}
	w.SetPos(q, core.V2(0, 0)) // moved in the other order on purpose
	w.SetPos(p, core.V2(0, 0))
	want := []ev{{"a", "p", true, false}, {"a", "q", true, false}, {"b", "p", true, false}, {"b", "q", true, false}}
	if got := events(w, names); !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}
