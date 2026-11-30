package p2

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
)

const stepDT = float32(1) / 60

func groundWorld(friction float32) (*World, BodyID) {
	w := NewWorld()
	w.Gravity = core.V2(0, -10)
	g := w.Add(Box(20, 1), core.V2(0, -1), 1) // top at y = 0
	w.SetMaterial(g, Material{Friction: friction})
	return w, g
}

func run(w *World, seconds float32, each func()) {
	for i := 0; i < int(seconds/stepDT+0.5); i++ {
		w.Step(stepDT)
		if each != nil {
			each()
		}
	}
}

// TestDynamicImpulseResponse: an impulse changes velocity by impulse/mass,
// and the body travels at it.
func TestDynamicImpulseResponse(t *testing.T) {
	w := NewWorld()
	b := w.AddDynamic(Circle(0.5), core.Vec2{}, 1, 2, Material{})
	w.ApplyImpulse(b, core.V2(4, -2))
	if v, _ := w.Velocity(b); v != core.V2(2, -1) {
		t.Fatalf("velocity %v, want (2, -1)", v)
	}
	run(w, 1, nil)
	if p, _ := w.Pos(b); math.Abs(float64(p.X-2)) > 1e-4 || math.Abs(float64(p.Y+1)) > 1e-4 {
		t.Errorf("after a second at (2, -1): %v", p)
	}
	if w.ApplyImpulse(w.Add(Circle(1), core.Vec2{}, 1), core.V2(1, 0)) {
		t.Error("a static body took an impulse")
	}
}

// TestDynamicBounce: a ball dropped 4.5 m onto the ground with
// restitution 0.5 leaves at half its impact speed, so it rises a quarter
// of the height; a slow touch does not bounce at all.
func TestDynamicBounce(t *testing.T) {
	w, _ := groundWorld(0)
	ball := w.AddDynamic(Circle(0.5), core.V2(0, 5), 1, 1, Material{Restitution: 0.5})
	var impact, peak float32
	bounced := false
	prev := float32(0)
	run(w, 3, func() {
		v, _ := w.Velocity(ball)
		p, _ := w.Pos(ball)
		if !bounced && v.Y > 0 {
			bounced, impact = true, -prev
		}
		if bounced && p.Y-0.5 > peak {
			peak = p.Y - 0.5
		}
		prev = v.Y
	})
	if want := float32(math.Sqrt(2 * 10 * 4.5)); math.Abs(float64(impact-want)) > 0.3 {
		t.Errorf("impact speed %.2f, want about %.2f", impact, want)
	}
	if math.Abs(float64(peak-1.125)) > 0.15 {
		t.Errorf("rebound height %.3f, want about 1.125 (a quarter of 4.5)", peak)
	}
	// Dropped from just above the ground: under the threshold, no bounce.
	w2, _ := groundWorld(0)
	b2 := w2.AddDynamic(Circle(0.5), core.V2(0, 0.52), 1, 1, Material{Restitution: 0.9})
	run(w2, 1, nil)
	if v, _ := w2.Velocity(b2); math.Abs(float64(v.Y)) > 0.05 {
		t.Errorf("a slow touch is still moving: %v", v)
	}
}

// TestDynamicFrictionStops: a box sliding at 4 m/s on μ = 0.5 stops after
// v²/(2μg) = 1.6 m.
func TestDynamicFrictionStops(t *testing.T) {
	w, _ := groundWorld(0.5)
	box := w.AddDynamic(Box(0.5, 0.5), core.V2(0, 0.5), 1, 1, Material{Friction: 0.5})
	w.SetVelocity(box, core.V2(4, 0))
	run(w, 2, nil)
	p, _ := w.Pos(box)
	v, _ := w.Velocity(box)
	if math.Abs(float64(p.X-1.6)) > 0.12 || math.Abs(float64(v.X)) > 1e-3 {
		t.Errorf("slid to x %.3f at %v; want to stop at about 1.6", p.X, v)
	}
}

// TestDynamicStackRests: five boxes stacked on the ground come to rest and
// stay there — over the last two of five seconds no box moves more than
// a couple of millimetres, slides sideways or keeps speed.
func TestDynamicStackRests(t *testing.T) {
	w, _ := groundWorld(0.6)
	var boxes []BodyID
	for i := 0; i < 5; i++ {
		boxes = append(boxes, w.AddDynamic(Box(0.5, 0.5), core.V2(0, 0.5+float32(i)*1.01), 1, 1, Material{Friction: 0.6}))
	}
	run(w, 3, nil)
	start := make([]core.Vec2, len(boxes))
	for i, b := range boxes {
		start[i], _ = w.Pos(b)
	}
	var drift, speed float32
	run(w, 2, func() {
		for i, b := range boxes {
			p, _ := w.Pos(b)
			v, _ := w.Velocity(b)
			drift = max(drift, p.Sub(start[i]).Length())
			speed = max(speed, v.Length())
		}
	})
	if drift > 0.003 || speed > 0.2 {
		t.Errorf("the resting stack drifted %.4f m, peak speed %.3f m/s", drift, speed)
	}
	// Each contact under the stack rests overlapped by about the solver's
	// slop, so a box sits up to a centimetre per level low.
	for i, b := range boxes {
		p, _ := w.Pos(b)
		want := 0.5 + float32(i)
		if math.Abs(float64(p.Y-want)) > 0.01*float64(i+1) || math.Abs(float64(p.X)) > 0.01 {
			t.Errorf("box %d at %v, want about (0, %.1f)", i, p, want)
		}
	}
}

// TestDynamicNoStaleContacts: a change to a body's collide mask, layers or
// shape, or removing what it rests on, takes effect on the next step.
func TestDynamicNoStaleContacts(t *testing.T) {
	fallsThrough := func(name string, setup func(w *World, g, b BodyID)) {
		t.Helper()
		w, g := groundWorld(0.5)
		b := w.AddDynamic(Box(0.5, 0.5), core.V2(0, 0.5), 1, 1, Material{Friction: 0.5})
		w.SetCollideMask(b, 1) // it collides with layer 1, the ground's
		run(w, 0.5, nil)       // resting
		setup(w, g, b)
		run(w, 0.5, nil)
		if p, _ := w.Pos(b); p.Y > -0.5 {
			t.Errorf("%s: still held up at %v", name, p)
		}
	}
	fallsThrough("collide mask", func(w *World, _, b BodyID) { w.SetCollideMask(b, 2) })
	fallsThrough("ground layer", func(w *World, g, _ BodyID) { w.SetLayer(g, 4) }) // off the box's mask
	fallsThrough("ground removed", func(w *World, g, _ BodyID) { w.Remove(g) })

	// A shrunk ball settles to its new size instead of hovering.
	w, _ := groundWorld(0.5)
	ball := w.AddDynamic(Circle(1), core.V2(0, 1), 1, 1, Material{})
	run(w, 0.5, nil)
	w.SetShape(ball, Circle(0.25))
	run(w, 1, nil)
	if p, _ := w.Pos(ball); math.Abs(float64(p.Y-0.25)) > 0.02 {
		t.Errorf("shrunk ball rests at %.3f, want about 0.25", p.Y)
	}
}

// TestDynamicStackStabilityMeasure measures stacks of 2 to 10 boxes: the
// largest movement over seconds 3–5 and how low the top box rests. Run
// with -v to read the table; it fails only if a stack topples or will not
// settle. Without warm starting (contacts are not kept between steps),
// tall stacks sag: about 2 cm at four boxes, 10 cm at ten, at 60 Hz with
// 24 iterations.
func TestDynamicStackStabilityMeasure(t *testing.T) {
	for n := 2; n <= 10; n += 2 {
		w, _ := groundWorld(0.6)
		var boxes []BodyID
		for i := 0; i < n; i++ {
			boxes = append(boxes, w.AddDynamic(Box(0.5, 0.5), core.V2(0, 0.5+float32(i)*1.01), 1, 1, Material{Friction: 0.6}))
		}
		run(w, 3, nil)
		start := make([]core.Vec2, n)
		for i, b := range boxes {
			start[i], _ = w.Pos(b)
		}
		var drift float32
		run(w, 2, func() {
			for i, b := range boxes {
				p, _ := w.Pos(b)
				drift = max(drift, p.Sub(start[i]).Length())
			}
		})
		top, _ := w.Pos(boxes[n-1])
		sag := float32(n) - 0.5 - top.Y
		t.Logf("%2d boxes: drift %.4f m over 2 s, top %.3f m low, sideways %.4f m", n, drift, sag, top.X)
		if math.Abs(float64(top.X)) > 0.05 || drift > 0.01 || sag > 0.15 {
			t.Errorf("%d boxes: the stack did not hold (top at %v, drift %.4f)", n, top, drift)
		}
	}
}
