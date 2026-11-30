package render

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/render/gltf"
)

// Roadmap G3-04: an idle/walk machine over the player, driven by a
// tick-indexed parameter replay.

func idleWalkPlayer() *AnimationPlayer {
	clip := func(name string, d float32) gltf.Animation {
		return gltf.Animation{Name: name, Duration: d, Channels: []gltf.AnimChannel{{Node: 0, Path: gltf.PathScale,
			Times: []float32{0, d}, Vec: nil}}}
	}
	p := NewAnimationPlayer(nil, []gltf.Animation{clip("Idle", 2), clip("Walk", 1)})
	p.SetClipEvents("Idle", ClipMark{Time: 1, Name: "breath"})
	p.SetClipEvents("Walk", ClipMark{Time: 0.75, Name: "stepR"}, ClipMark{Time: 0.25, Name: "stepL"})
	return p
}

func idleWalk(t *testing.T, p *AnimationPlayer) *AnimStates {
	m, err := NewAnimStates(p, "idle",
		[]AnimState{{Name: "idle", Clip: "Idle", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
		[]AnimTransition{
			{From: "idle", To: "walk", Fade: 0.3, When: func(a AnimParams) bool { return a["speed"] > 0.2 }},
			{From: "walk", To: "idle", Fade: 0.3, When: func(a AnimParams) bool { return a["speed"] < 0.1 }},
		})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// tick is one recorded step.
type animTick struct {
	State   string
	Weights string
	Events  []string
}

// speedAt is the replay's input: still, walk at tick 30, stop at tick 39
// (half way through the fade into walking), walk again at tick 90.
func speedAt(tick int) float32 {
	switch {
	case tick >= 90:
		return 1
	case tick >= 39:
		return 0
	case tick >= 30:
		return 1
	}
	return 0
}

func runIdleWalk(t *testing.T) []animTick {
	p := idleWalkPlayer()
	m := idleWalk(t, p)
	var log []animTick
	var events []string
	p.OnEvent = func(e AnimEvent) { events = append(events, e.Clip+"."+e.Name) }
	for tick := 0; tick < 180; tick++ {
		events = nil
		m.Set("speed", speedAt(tick))
		m.Step(1.0 / 60)
		var ws []string
		for _, w := range p.Weights() {
			ws = append(ws, fmt.Sprintf("%s=%.4f", w.Clip, w.Weight))
		}
		log = append(log, animTick{State: m.State(), Weights: strings.Join(ws, " "), Events: events})
	}
	return log
}

func weightOf(p *AnimationPlayer, clip string) float32 {
	for _, w := range p.Weights() {
		if w.Clip == clip {
			return w.Weight
		}
	}
	return 0
}

// TestAnimStatesReplay: the replay reproduces the same states, crossfade
// weights and events every run; the stop half way into walking fades from
// the blend as it stood (the walk weight goes on from about a half, it
// does not jump); and the events come in the order the clips passed them,
// the outgoing clip's included.
func TestAnimStatesReplay(t *testing.T) {
	a, b := runIdleWalk(t), runIdleWalk(t)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("two runs of the replay differ")
	}
	// The interruption: tick 38 is 9 ticks into the 18-tick fade.
	if a[38].State != "walk" || a[38].Weights != "Idle=0.5000 Walk=0.5000" {
		t.Errorf("tick 38: %+v", a[38])
	}
	if a[39].State != "idle" {
		t.Fatalf("tick 39: %+v", a[39])
	}
	// From the frozen half-and-half pose, 1/18 of the way back to idle.
	f := float32(1) / 18
	want39 := fmt.Sprintf("Idle=%.4f Walk=%.4f", 0.5*(1-f)+f, 0.5*(1-f))
	if a[39].Weights != want39 {
		t.Errorf("tick 39 weights %q, want %q (no jump)", a[39].Weights, want39)
	}
	if a[57].Weights != "Idle=1.0000" {
		t.Errorf("tick 57 (fade done): %q", a[57].Weights)
	}
	// Events, tick by tick.
	var got []string
	for i, tk := range a {
		for _, e := range tk.Events {
			got = append(got, fmt.Sprintf("%d %s", i, e))
		}
	}
	want := []string{
		// Idle restarted at tick 39 (and advanced 1/60 s that step); at
		// tick 90 it becomes the outgoing clip, still advancing: its
		// breath at 1 s is passed during the fade, at tick 99 (t from
		// 60/60 s).
		"99 Idle.breath",
		// Walk from tick 90: steps at 0.25 s and 0.75 s, then the loop.
		"105 Walk.stepL", "135 Walk.stepR", "165 Walk.stepL",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
}

// TestAnimEventsWithinOneStep: one large step passes marks of both clips
// in a crossfade; they fire in the order passed, the outgoing clip's
// first at the same instant, and a looping clip's marks once per lap.
func TestAnimEventsWithinOneStep(t *testing.T) {
	p := idleWalkPlayer()
	var got []string
	p.OnEvent = func(e AnimEvent) { got = append(got, e.Clip+"."+e.Name) }
	p.Play("Idle", PlayOpts{Loop: true})
	p.Advance(0.75) // Idle at 0.75 s
	p.Play("Walk", PlayOpts{Loop: true, Fade: 5})
	p.Advance(1.3) // Idle 0.75 → 2.05 (breath at 1: +0.25 s), Walk 0 → 1.3 (stepL +0.25, stepR +0.75, stepL +1.25)
	// The breath and the first step are passed at the same instant: the
	// outgoing clip's first.
	want := []string{"Idle.breath", "Walk.stepL", "Walk.stepR", "Walk.stepL"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if w := weightOf(p, "Walk"); math.Abs(float64(w)-1.3/5) > 1e-5 {
		t.Errorf("walk weight %v", w)
	}
}

// TestAnimEventsStartAndEnd: a mark at 0 fires as a clip starts; one at
// a non-looping clip's end fires as it finishes, once.
func TestAnimEventsStartAndEnd(t *testing.T) {
	p := NewAnimationPlayer(nil, []gltf.Animation{{Name: "Swing", Duration: 0.5}})
	p.SetClipEvents("Swing", ClipMark{Time: 0, Name: "start"}, ClipMark{Time: 0.5, Name: "end"})
	var got []string
	p.OnEvent = func(e AnimEvent) { got = append(got, e.Name) }
	p.Play("Swing", PlayOpts{})
	for i := 0; i < 5; i++ {
		p.Advance(0.2)
	}
	if !reflect.DeepEqual(got, []string{"start", "end"}) || !p.Finished() {
		t.Errorf("got %q, finished %v", got, p.Finished())
	}
}
