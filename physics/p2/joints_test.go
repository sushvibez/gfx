package p2

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// hang is a world with a ceiling (bottom face at y = 4.5) and a ball
// hanging 2 m below its centre.
func hang(t *testing.T) (*World, BodyID, BodyID, JointID) {
	t.Helper()
	w := NewWorld()
	w.Gravity = core.V2(0, -10)
	ceiling := w.Add(Box(2, 0.5), core.V2(0, 5), 1)
	ball := w.AddDynamic(Circle(0.25), core.V2(0, 2.5), 2, 1, Material{})
	j, ok := w.AddDistanceJoint(ceiling, ball, core.V2(0, -0.5), core.Vec2{}, 0)
	if !ok {
		t.Fatal("AddDistanceJoint failed")
	}
	return w, ceiling, ball, j
}

func abs32(v float32) float64 { return math.Abs(float64(v)) }

// TestJointSuspendedBodyHolds: a ball hanging 2 m from a ceiling stays
// within a millimetre of its length under gravity at every step, and comes
// to rest straight below its anchor.
func TestJointSuspendedBodyHolds(t *testing.T) {
	w, _, ball, j := hang(t)
	worst := 0.0
	run(w, 3, func() {
		e, _ := w.JointError(j)
		worst = max(worst, abs32(e))
	})
	if worst > JointSlop+1e-4 {
		t.Errorf("worst length error %.5f m, want within %.4f", worst, JointSlop)
	}
	p, _ := w.Pos(ball)
	v, _ := w.Velocity(ball)
	if abs32(p.X) > 1e-4 || abs32(p.Y-2.5) > 2e-3 || v.Length() > 0.02 {
		t.Errorf("ball at %v moving %v, want at rest at (0, 2.5)", p, v)
	}
}

// TestJointPendulumSwings: pushed sideways the ball swings on its joint —
// it moves sideways and rises — and the length still holds within
// tolerance; a chain of two balls holds both links.
func TestJointPendulumSwings(t *testing.T) {
	w, _, ball, j := hang(t)
	w.SetVelocity(ball, core.V2(4, 0))
	var worst, reach, rise float64
	run(w, 3, func() {
		e, _ := w.JointError(j)
		p, _ := w.Pos(ball)
		worst = max(worst, abs32(e))
		reach = max(reach, abs32(p.X))
		rise = max(rise, float64(p.Y-2.5))
	})
	t.Logf("swing: worst error %.5f m, reach %.3f m, rise %.3f m", worst, reach, rise)
	if worst > 0.01 {
		t.Errorf("swinging: worst length error %.4f m", worst)
	}
	// v²/2g = 0.8 m of rise at most (the solver loses some energy).
	if reach < 0.8 || rise < 0.3 || rise > 0.85 {
		t.Errorf("swing reached %.2f m sideways and rose %.2f m", reach, rise)
	}

	// A chain: ceiling - a - b, each link 1 m.
	w2 := NewWorld()
	w2.Gravity = core.V2(0, -10)
	c := w2.Add(Box(1, 0.5), core.V2(0, 5), 1)
	a := w2.AddDynamic(Circle(0.2), core.V2(0.5, 3.6), 2, 1, Material{})
	b := w2.AddDynamic(Circle(0.2), core.V2(1, 2.7), 2, 1, Material{})
	ja, _ := w2.AddDistanceJoint(c, a, core.V2(0, -0.5), core.Vec2{}, 1)
	jb, _ := w2.AddDistanceJoint(a, b, core.Vec2{}, core.Vec2{}, 1)
	run(w2, 1, nil) // settle from the start pose
	worst = 0
	run(w2, 3, func() {
		for _, j := range []JointID{ja, jb} {
			e, _ := w2.JointError(j)
			worst = max(worst, abs32(e))
		}
	})
	t.Logf("chain: worst error %.5f m", worst)
	if worst > 0.01 {
		t.Errorf("chain: worst length error %.4f m", worst)
	}
}

// TestJointReleasedWithEndpoint: removing either endpoint releases the
// joint at once — the handle goes stale (and stays stale when its slot is
// reused) and the other body falls freely.
func TestJointReleasedWithEndpoint(t *testing.T) {
	w, ceiling, ball, j := hang(t)
	run(w, 0.5, nil)
	w.Remove(ceiling)
	if w.JointValid(j) || w.JointCount() != 0 || len(w.JointLines(nil)) != 0 {
		t.Fatal("the joint outlived its ceiling")
	}
	before, _ := w.Pos(ball)
	run(w, 0.5, nil)
	after, _ := w.Pos(ball)
	if fall := before.Y - after.Y; abs32(fall-1.25) > 0.1 {
		t.Errorf("released ball fell %.3f m in 0.5 s, want about 1.25", fall)
	}

	// The dynamic endpoint removed: the joint goes too, and a new joint in
	// the reused slot does not revive the old handle.
	w, ceiling, ball, j = hang(t)
	w.Remove(ball)
	if w.JointValid(j) {
		t.Fatal("the joint outlived its ball")
	}
	other := w.AddDynamic(Circle(0.25), core.V2(0, 3), 2, 1, Material{})
	j2, ok := w.AddDistanceJoint(ceiling, other, core.V2(0, -0.5), core.Vec2{}, 0)
	if !ok || j2 == j || w.JointValid(j) || !w.JointValid(j2) {
		t.Errorf("slot reuse: new %v ok=%v, old %v valid=%v", j2, ok, j, w.JointValid(j))
	}
	w.RemoveJoint(j) // stale: ignored
	if !w.JointValid(j2) {
		t.Error("removing a stale handle removed the joint in its slot")
	}
	run(w, 1, nil)
	if e, _ := w.JointError(j2); abs32(e) > 2e-3 {
		t.Errorf("new joint error %.4f", e)
	}
}

// TestJointRejected: a joint needs two different live bodies, one dynamic.
func TestJointRejected(t *testing.T) {
	w := NewWorld()
	s1, s2 := w.Add(Circle(1), core.Vec2{}, 1), w.Add(Circle(1), core.V2(3, 0), 1)
	d := w.AddDynamic(Circle(1), core.V2(0, 3), 1, 1, Material{})
	gone := w.AddDynamic(Circle(1), core.V2(0, 6), 1, 1, Material{})
	w.Remove(gone)
	for name, pair := range map[string][2]BodyID{"both static": {s1, s2}, "itself": {d, d}, "removed": {s1, gone}} {
		if _, ok := w.AddDistanceJoint(pair[0], pair[1], core.Vec2{}, core.Vec2{}, 1); ok {
			t.Errorf("%s: joint accepted", name)
		}
	}
}

// TestJointLines: the debug lines are the joints' anchors in world space
// with their errors.
func TestJointLines(t *testing.T) {
	w, _, _, j := hang(t)
	ls := w.JointLines(nil)
	if len(ls) != 1 || ls[0].ID != j || ls[0].A != core.V2(0, 4.5) || ls[0].B != core.V2(0, 2.5) || ls[0].Error != 0 {
		t.Errorf("lines %+v", ls)
	}
}
