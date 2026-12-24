package render

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Reviewer tests for roadmap G3-28 (ground-aligned foot IK on the
// locomotion fixture).
//
// They share nothing with footik_test.go but the fixture file: the ground
// here is a function of both x and z (the two feet stand on different
// ground), the walker crosses it at an angle, its body follows a character
// controller of its own (speed with a bounded acceleration, height a
// rate-limited mean of the ground under the body), and it stops wherever
// the script says, also in the middle of a staircase. Joints are read
// through Model.JointWorld.

const (
	rv328DT    = float32(1) / 60
	rv328Ankle = float32(0.06) // testdata/README.md: the foot joint above the sole
	rv328Walk  = float32(0.6)  // testdata/README.md: the Walk clip's speed
)

var (
	rv328Feet  = [2]string{"LeftFoot", "RightFoot"}
	rv328Knees = [2]string{"LeftLeg", "RightLeg"}
	rv328Legs  = [2][3]string{{"LeftUpLeg", "LeftLeg", "LeftFoot"}, {"RightUpLeg", "RightLeg", "RightFoot"}}
	rv328Up    = core.Vec3{Y: 1}
)

func rv328Doc(t testing.TB) *gltf.Document {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "biped.glb"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// rv328Model is the fixture's skeleton without meshes (no device).
func rv328Model(doc *gltf.Document) *Model {
	m := &Model{nodes: append([]gltf.Node(nil), doc.Nodes...), roots: append([]int(nil), doc.Roots...)}
	m.updateWorlds()
	return m
}

func rv328Joint(t testing.TB, m *Model, name string) core.Mat4 {
	t.Helper()
	w, ok := m.JointWorld(name)
	if !ok {
		t.Fatalf("the model has no joint %q", name)
	}
	return w
}

func rv328Pos(m core.Mat4) core.Vec3 { return core.Vec3{X: m[12], Y: m[13], Z: m[14]} }

func rv328Finite(v core.Vec3) bool {
	s := v.X + v.Y + v.Z
	return s-s == 0
}

func rv328Toward(cur, target, step float32) float32 {
	switch d := target - cur; {
	case d > step:
		return cur + step
	case d < -step:
		return cur - step
	}
	return target
}

func rv328Smooth(a, b, v float32) float32 {
	u := min(max((v-a)/(b-a), 0), 1)
	return u * u * (3 - 2*u)
}

// rv328Ground is a world's ground: its height at (x, z) and its normal.
type rv328Ground interface {
	at(x, z float32) (y float32, n core.Vec3)
	// edge is the horizontal distance from (x, z) to the nearest place the
	// height jumps.
	edge(x, z float32) float32
}

// rv328Flat is level ground at a height.
type rv328Flat float32

func (f rv328Flat) at(x, z float32) (float32, core.Vec3) { return float32(f), rv328Up }
func (f rv328Flat) edge(x, z float32) float32            { return math32.MaxFloat32 }

// rv328Course is the reviewer's course. Along z: flat ground, a staircase
// up of four uneven steps (risers of 12, 17, 10 and 15 cm, treads of 37,
// 34 and 49 cm), a landing, three steps down (18, 14 and 22 cm), flat
// ground, and from z = 6 to 10 a hill that also leans to one side (so the
// left and the right foot stand at different heights) with ripples on it.
// The walker crosses it at an angle: pathX is where its path is at z.
type rv328Course struct {
	pathX0, pathSlope float32
}

var rv328Risers = []struct{ z, dy float32 }{
	{1.0, 0.12}, {1.37, 0.17}, {1.71, 0.10}, {2.2, 0.15},
	{4.0, -0.18}, {4.33, -0.14}, {4.8, -0.22},
}

func (c *rv328Course) height(x, z float32) float32 {
	var y float32
	for _, r := range rv328Risers {
		if z >= r.z {
			y += r.dy
		}
	}
	if z > 6 && z < 10 {
		s := math32.Sin(math32.Pi * (z - 6) / 4)
		y += s * s * (0.25 + 0.2*(x-c.pathX0-c.pathSlope*z) + 0.02*math32.Sin(6*z))
	}
	return y
}

func (c *rv328Course) at(x, z float32) (float32, core.Vec3) {
	y := c.height(x, z)
	if z <= 6 || z >= 10 {
		return y, rv328Up
	}
	const e = 1e-3
	dx := (c.height(x+e, z) - c.height(x-e, z)) / (2 * e)
	dz := (c.height(x, z+e) - c.height(x, z-e)) / (2 * e)
	return y, core.V3(-dx, 1, -dz).Normalize()
}

func (c *rv328Course) edge(x, z float32) float32 {
	d := float32(math32.MaxFloat32)
	for _, r := range rv328Risers {
		d = min(d, math32.Abs(z-r.z))
	}
	return d
}

// rv328Walker is the fixture walking in a world: its idle/walk machine, a
// character controller, and with ik its foot placement.
type rv328Walker struct {
	t     testing.TB
	m     *Model
	p     *AnimationPlayer
	st    *AnimStates
	feet  *FootIK
	legs  [2]*FootLeg
	g     rv328Ground
	pos   core.Vec3 // the transform's translation
	yaw   float32
	scale float32
	v     float32 // the body's speed, model units per second
	dt    float32
	place core.Mat4
	tick  int
	asks  int
}

func rv328NewWalker(t testing.TB, doc *gltf.Document, g rv328Ground, start core.Vec3, yaw, scale float32, ik bool) *rv328Walker {
	t.Helper()
	w := &rv328Walker{t: t, m: rv328Model(doc), g: g, pos: start, yaw: yaw, scale: scale, dt: rv328DT}
	w.p = NewAnimationPlayer(w.m, doc.Animations)
	var err error
	w.st, err = NewAnimStates(w.p, "stand",
		[]AnimState{{Name: "stand", Clip: "Idle", Loop: true}, {Name: "go", Clip: "Walk", Loop: true}},
		[]AnimTransition{
			{From: "stand", To: "go", Fade: 0.2, When: func(a AnimParams) bool { return a["v"] > 0.15 }},
			{From: "go", To: "stand", Fade: 0.35, When: func(a AnimParams) bool { return a["v"] < 0.12 }},
		})
	if err != nil {
		t.Fatal(err)
	}
	w.pos.Y = w.bodyHeight()
	w.setPlace()
	if ik {
		if w.feet, err = NewFootIK(w.m, "Hips", w.query); err != nil {
			t.Fatal(err)
		}
		for i, n := range rv328Legs {
			if w.legs[i], err = w.feet.AddLeg(n[0], n[1], n[2]); err != nil {
				t.Fatal(err)
			}
		}
	}
	return w
}

func (w *rv328Walker) query(p core.Vec3, down float32) (float32, core.Vec3, bool) {
	w.asks++
	y, n := w.g.at(p.X, p.Z)
	return y, n, true
}

func (w *rv328Walker) heading() core.Vec3 {
	return core.Mat4RotateY(w.yaw).MulDir(core.V3(0, 0, 1))
}

// bodyHeight is where the controller wants the transform: the mean of the
// ground under the body, 20 cm ahead and behind.
func (w *rv328Walker) bodyHeight() float32 {
	dir := w.heading()
	var sum float32
	for k := -4; k <= 4; k++ {
		p := w.pos.Add(dir.Scale(0.05 * float32(k) * w.scale))
		y, _ := w.g.at(p.X, p.Z)
		sum += y
	}
	return sum / 9
}

func (w *rv328Walker) setPlace() {
	w.place = core.Mat4Translate(w.pos).Mul(core.Mat4RotateY(w.yaw)).Mul(core.Mat4Scale(core.V3(w.scale, w.scale, w.scale)))
	w.m.IK().SetTransform(w.place)
}

// step is one tick: the controller moves the body towards the wanted
// speed (2 units/s²) and its height towards the ground's (1 unit/s), then
// the feet's tick and the machine's.
func (w *rv328Walker) step(want float32) {
	w.v = rv328Toward(w.v, want, 2*w.dt)
	w.pos = w.pos.Add(w.heading().Scale(w.v * w.dt * w.scale))
	w.pos.Y = rv328Toward(w.pos.Y, w.bodyHeight(), 1*w.dt*w.scale)
	w.setPlace()
	w.st.Set("v", w.v)
	if w.feet != nil {
		w.feet.Step(w.dt)
	}
	w.st.Step(w.dt)
	w.tick++
}

// joint is a joint's place in the world.
func (w *rv328Walker) joint(name string) core.Vec3 {
	return w.place.MulPoint(rv328Pos(rv328Joint(w.t, w.m, name)))
}

// footUp is a foot's own up axis in the world.
func (w *rv328Walker) footUp(leg int) core.Vec3 {
	m := w.place.Mul(rv328Joint(w.t, w.m, rv328Feet[leg]))
	return core.Vec3{X: m[4], Y: m[5], Z: m[6]}.Normalize()
}

// sole is the middle of a foot's sole in the world: the ankle's height
// below the joint along the foot's up.
func (w *rv328Walker) sole(leg int) core.Vec3 {
	return w.joint(rv328Feet[leg]).Sub(w.footUp(leg).Scale(rv328Ankle * w.scale))
}

// off is the sole's height over the ground under it, in model units.
func (w *rv328Walker) off(leg int) float32 {
	s := w.sole(leg)
	y, _ := w.g.at(s.X, s.Z)
	return (s.Y - y) / w.scale
}

// clipSole is the height the pose holds a sole at over the clip's own
// plane (model y = 0): on a walker without foot placement, the clip's.
func (w *rv328Walker) clipSole(leg int) float32 {
	return rv328Pos(rv328Joint(w.t, w.m, rv328Feet[leg])).Y - rv328Ankle
}

// rv328Script is where the walker stops on its way (z of the body, in
// course order) and for how many ticks.
type rv328Script struct {
	stops []float32
	wait  int
	lead  int // ticks it stands before it sets off
	next  int
	left  int
}

// want is the speed the walker is asked for at its place.
func (s *rv328Script) want(z float32, tick int) float32 {
	if tick < s.lead {
		return 0
	}
	if s.left > 0 {
		s.left--
		return 0
	}
	if s.next < len(s.stops) && z >= s.stops[s.next] {
		s.next++
		s.left = s.wait
		return 0
	}
	return rv328Walk
}

// rv328Tally is what a walk measured.
type rv328Tally struct {
	contacts, fading, uneven int     // contact foot ticks: all, during a crossfade, with the two feet's ground 5 cm apart
	jumped, onEdge           int     // contact foot ticks left out: ground that jumped, a riser under the foot
	worst, clipWorst         float32 // a contact sole from its ground, with foot placement and without
	late                     []string
	foot, up, down, knee     float32 // the most a correction changed in a tick
	agree, differ            int     // Contact against the reviewer's own reading of the clip
}

// rv328Run walks the course with foot placement (a) and without (b), tick
// for tick, and tallies.
func rv328Run(t *testing.T, a, b *rv328Walker, script *rv328Script, ticks int, axis func(core.Vec3) float32) rv328Tally {
	t.Helper()
	var tl rv328Tally
	var lastGround [2]float32
	var until [2]int
	var lastFoot [2]core.Vec3
	var prev [2][3]core.Vec3 // the corrections of foot, knee and hips a tick ago
	var have bool
	f := a.feet
	for tick := 0; tick < ticks; tick++ {
		want := script.want(axis(a.pos), tick)
		a.step(want)
		b.step(want)
		fading, _ := a.p.Fading()
		var groundAt [2]float32
		for leg := 0; leg < 2; leg++ {
			j := a.joint(rv328Feet[leg])
			groundAt[leg], _ = a.g.at(j.X, j.Z)
		}
		for leg := 0; leg < 2; leg++ {
			j := a.joint(rv328Feet[leg])
			// The ground under the foot jumped: the documented ramp of
			// jump/FootSpeed seconds, and a tick for the tick it was seen in.
			if have {
				if jump := math32.Abs(groundAt[leg] - lastGround[leg]); jump > 0.04*a.scale {
					until[leg] = tick + int(math32.Ceil(jump/a.scale/(f.FootSpeed*a.dt))) + 1
				}
			}
			// The reviewer's own reading of contact: the clip (the twin
			// without foot placement) holds the sole within 1 cm of its
			// plane, and the foot moves over the world's ground slower
			// than 0.3 units a second.
			speed := core.V2(j.X-lastFoot[leg].X, j.Z-lastFoot[leg].Z).Length() / (a.dt * a.scale)
			mine := have && b.clipSole(leg) <= 0.01 && speed < 0.3
			theirs := a.legs[leg].Contact() == 1
			if have {
				if mine == theirs {
					tl.agree++
				} else {
					tl.differ++
				}
			}
			lastFoot[leg], lastGround[leg] = j, groundAt[leg]
			if !theirs {
				continue
			}
			tl.contacts++
			s := a.sole(leg)
			// Left out, as documented: a foot that stands on a riser's edge
			// keeps one of the two heights while it is within GroundHold of
			// it, and ramps (the highest rise/FootSpeed seconds) once it
			// has left; and a foot whose ground has just jumped.
			if a.g.edge(s.X, s.Z) <= (f.GroundHold+0.002)*a.scale {
				until[leg] = max(until[leg], tick+int(math32.Ceil(0.22/(f.FootSpeed*a.dt)))+1)
				tl.onEdge++
				continue
			}
			if tick <= until[leg] {
				tl.jumped++
				continue
			}
			if fading {
				tl.fading++
			}
			if math32.Abs(groundAt[0]-groundAt[1]) > 0.05*a.scale {
				tl.uneven++
			}
			off := a.off(leg)
			tl.worst = max(tl.worst, math32.Abs(off))
			tl.clipWorst = max(tl.clipWorst, math32.Abs(b.off(leg)))
			if math32.Abs(off) > FootTolerance && len(tl.late) < 12 {
				tl.late = append(tl.late, fmt.Sprintf("tick %d (%s): %s in contact is %.4f from the ground, at z %.3f, %.3f from a riser",
					tick, a.st.State(), rv328Feet[leg], off, s.Z, a.g.edge(s.X, s.Z)))
			}
		}
		// No pop: what foot placement adds to each joint (the pose less the
		// twin's, in model units) changes by a bounded amount per tick.
		for leg := 0; leg < 2; leg++ {
			cor := [3]core.Vec3{
				a.joint(rv328Feet[leg]).Sub(a.pos).Sub(b.joint(rv328Feet[leg]).Sub(b.pos)).Scale(1 / a.scale),
				a.joint(rv328Knees[leg]).Sub(a.pos).Sub(b.joint(rv328Knees[leg]).Sub(b.pos)).Scale(1 / a.scale),
				a.joint("Hips").Sub(a.pos).Sub(b.joint("Hips").Sub(b.pos)).Scale(1 / a.scale),
			}
			if have {
				tl.foot = max(tl.foot, cor[0].Sub(prev[leg][0]).Length())
				tl.knee = max(tl.knee, cor[1].Sub(prev[leg][1]).Length())
				if d := cor[2].Sub(prev[leg][2]); d.Y >= 0 {
					tl.up = max(tl.up, d.Length())
				} else {
					tl.down = max(tl.down, d.Length())
				}
			}
			prev[leg] = cor
		}
		have = true
	}
	return tl
}

func rv328Course60(t *testing.T, doc *gltf.Document, yaw, hz float32, phase int) rv328Tally {
	t.Helper()
	c := &rv328Course{pathX0: -0.4, pathSlope: math32.Tan(yaw)}
	start := core.V3(-0.4, 0, -0.075*float32(phase))
	a := rv328NewWalker(t, doc, c, start, yaw, 1, true)
	b := rv328NewWalker(t, doc, c, start, yaw, 1, false)
	a.dt, b.dt = 1/hz, 1/hz
	script := &rv328Script{stops: []float32{1.55, 3.0, 4.45, 7.3, 10.6}, wait: int(1.3 * hz), lead: int(0.6 * hz)}
	tl := rv328Run(t, a, b, script, int(28*hz), func(p core.Vec3) float32 { return p.Z })
	if a.pos.Z < 10.6 {
		t.Fatalf("the walker ended at z %.2f, before the end of the course", a.pos.Z)
	}
	return tl
}

// rv328Bounds holds a tally to the documented per-tick bounds: a foot's
// correction FootSpeed·dt, the pelvis' PelvisSpeed·dt up and FootSpeed·dt
// down, a knee's twice FootSpeed·dt (defaults 2.5 and 1.5 a second).
func rv328Bounds(t *testing.T, name string, tl rv328Tally, hz float32) {
	t.Helper()
	const slack = 1e-4
	if tl.foot > 2.5/hz+slack {
		t.Errorf("%s: a foot's correction changed %.4f in a tick, the bound is %.4f", name, tl.foot, 2.5/hz)
	}
	if tl.up > 1.5/hz+slack || tl.down > 2.5/hz+slack {
		t.Errorf("%s: the pelvis' correction changed %.4f up and %.4f down in a tick, the bounds are %.4f and %.4f", name, tl.up, tl.down, 1.5/hz, 2.5/hz)
	}
	if tl.knee > 2*2.5/hz+slack {
		t.Errorf("%s: a knee's correction changed %.4f in a tick, the bound is %.4f", name, tl.knee, 5/hz)
	}
}

// TestReviewG328ContactToleranceOnTheCourse pins the acceptance's first
// clause on the reviewer's own ground and walk: over uneven steps up and
// down, a hill that leans to one side, and through idle, walk and stop
// (also in the middle of a staircase and on the hill), on every tick a foot
// is in contact its sole is within FootTolerance of the ground under it,
// and no correction changes by more than its documented bound per tick.
// Contact, as the placer reports it, is what the reviewer reads from the
// clip and the foot's speed over the ground.
func TestReviewG328ContactToleranceOnTheCourse(t *testing.T) {
	doc := rv328Doc(t)
	tl := rv328Course60(t, doc, 0.3, 60, 0)
	t.Logf("%d contact foot ticks (%d in a crossfade, %d with the feet's ground 5 cm apart), %d left out after a jump and %d on an edge; worst sole %.4f from the ground (tolerance %.2f), %.4f without foot placement; per tick foot %.4f, pelvis %.4f up %.4f down, knee %.4f; contact agrees on %d foot ticks and differs on %d",
		tl.contacts, tl.fading, tl.uneven, tl.jumped, tl.onEdge, tl.worst, FootTolerance, tl.clipWorst, tl.foot, tl.up, tl.down, tl.knee, tl.agree, tl.differ)
	for _, l := range tl.late {
		t.Error(l)
	}
	rv328Bounds(t, "60 Hz", tl, 60)
	if tl.contacts < 1800 || tl.fading < 40 || tl.uneven < 150 {
		t.Errorf("the walk asked too little: %d contact ticks, %d in a crossfade, %d on uneven ground", tl.contacts, tl.fading, tl.uneven)
	}
	if out := tl.jumped + tl.onEdge; out > tl.contacts/20 {
		t.Errorf("%d of %d contact ticks were left out as exceptions", out, tl.contacts)
	}
	if tl.clipWorst < 0.1 {
		t.Errorf("without foot placement the worst contact foot is only %.3f from the ground", tl.clipWorst)
	}
	if tl.differ > (tl.agree+tl.differ)/100 {
		t.Errorf("Contact differs from the clip's height and the foot's speed on %d of %d foot ticks", tl.differ, tl.agree+tl.differ)
	}
}

// TestReviewG328ToleranceAtAnyStride: the same at 30 and 60 ticks a second,
// straight and at an angle the other way, with the start moved through the
// stride so the feet come down anywhere on the treads.
func TestReviewG328ToleranceAtAnyStride(t *testing.T) {
	doc := rv328Doc(t)
	for _, hz := range []float32{60, 30} {
		for _, yaw := range []float32{0, -0.5} {
			var worst float32
			var contacts, out int
			for ph := 0; ph < 8; ph++ {
				name := fmt.Sprintf("%v Hz, yaw %v, phase %d", hz, yaw, ph)
				tl := rv328Course60(t, doc, yaw, hz, ph)
				for _, l := range tl.late {
					t.Errorf("%s: %s", name, l)
				}
				rv328Bounds(t, name, tl, hz)
				worst, contacts, out = max(worst, tl.worst), contacts+tl.contacts, out+tl.jumped+tl.onEdge
			}
			t.Logf("%v Hz, yaw %v: %d contact foot ticks over 8 phases, %d left out, worst sole %.4f from the ground", hz, yaw, contacts, out, worst)
		}
	}
}

// rv328Stander is the fixture standing in Idle at the origin on a ground
// the test gives.
func rv328Stander(t testing.TB, doc *gltf.Document, ground GroundQuery) (*Model, *AnimationPlayer, *FootIK, [2]*FootLeg) {
	t.Helper()
	m := rv328Model(doc)
	p := NewAnimationPlayer(m, doc.Animations)
	if !p.Play("Idle", PlayOpts{Loop: true}) {
		t.Fatal("the fixture has no Idle clip")
	}
	feet, err := NewFootIK(m, "Hips", ground)
	if err != nil {
		t.Fatal(err)
	}
	var legs [2]*FootLeg
	for i, n := range rv328Legs {
		if legs[i], err = feet.AddLeg(n[0], n[1], n[2]); err != nil {
			t.Fatal(err)
		}
	}
	return m, p, feet, legs
}

func rv328AllFinite(m *Model) bool {
	for _, w := range m.worlds {
		for _, v := range w {
			if v-v != 0 {
				return false
			}
		}
	}
	return true
}

func rv328Level(h float32) GroundQuery {
	return func(core.Vec3, float32) (float32, core.Vec3, bool) { return h, rv328Up, true }
}

// TestReviewG328ResetOnASettledPoseChangesNothing: a caller that calls
// Reset at a camera cut, to be safe, gets no jump from it where the feet
// had settled (standing on a slope that leans both ways).
func TestReviewG328ResetOnASettledPoseChangesNothing(t *testing.T) {
	doc := rv328Doc(t)
	m, p, feet, _ := rv328Stander(t, doc, func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
		return 0.1*p.X + 0.2*p.Z - 0.05, core.V3(-0.1, 1, -0.2), true
	})
	for i := 0; i < 120; i++ {
		feet.Step(rv328DT)
		p.Advance(rv328DT)
	}
	if feet.PelvisOffset() == 0 {
		t.Fatal("the slope asked nothing of the pelvis")
	}
	before := append([]core.Mat4(nil), m.worlds...)
	feet.Reset()
	for i := range before {
		if before[i] != m.worlds[i] {
			t.Fatalf("Reset on a settled pose moved %s by %g", doc.Nodes[i].Name, rv328Pos(before[i]).Sub(rv328Pos(m.worlds[i])).Length())
		}
	}
}

// TestReviewG328TickEdges: a tick of no length, of negative, infinite or
// no-number length moves nothing and breaks nothing; a very long one
// arrives exactly.
func TestReviewG328TickEdges(t *testing.T) {
	doc := rv328Doc(t)
	var h float32
	m, p, feet, legs := rv328Stander(t, doc, func(core.Vec3, float32) (float32, core.Vec3, bool) { return h, rv328Up, true })
	feet.Step(rv328DT)
	p.Advance(rv328DT)
	h = -0.2
	for _, dt := range []float32{0, -1, math32.NaN(), math32.Inf(1), math32.Inf(-1)} {
		for i := 0; i < 3; i++ {
			feet.Step(dt)
			p.Advance(0)
		}
		if feet.PelvisOffset() != 0 || legs[0].Offset() != 0 || !rv328AllFinite(m) {
			t.Errorf("ticks of %v: pelvis offset %v, foot offset %v, finite %v", dt, feet.PelvisOffset(), legs[0].Offset(), rv328AllFinite(m))
		}
	}
	feet.Step(1e30)
	p.Advance(0)
	if feet.PelvisOffset() != -0.2 || legs[0].Offset() != -0.2 || legs[1].Offset() != -0.2 || !rv328AllFinite(m) {
		t.Errorf("a tick of 1e30: pelvis offset %v, foot offsets %v and %v, finite %v", feet.PelvisOffset(), legs[0].Offset(), legs[1].Offset(), rv328AllFinite(m))
	}
}

// TestReviewG328OddTransformsStayFinite: transforms outside the documented
// limits (not upright, not uniform, mirrored, degenerate, not numbers)
// leave every joint a number.
func TestReviewG328OddTransformsStayFinite(t *testing.T) {
	doc := rv328Doc(t)
	nan := math32.NaN()
	for name, place := range map[string]core.Mat4{
		"pitched":        core.Mat4RotateX(0.5),
		"rolled":         core.Mat4RotateZ(1.2),
		"lying":          core.Mat4RotateX(math32.Pi / 2),
		"upside down":    core.Mat4RotateX(math32.Pi),
		"non-uniform":    core.Mat4Scale(core.V3(1, 2, 0.5)),
		"mirrored":       core.Mat4Scale(core.V3(-1, 1, 1)),
		"zero":           core.Mat4Scale(core.V3(0, 0, 0)),
		"tiny":           core.Mat4Scale(core.V3(1e-20, 1e-20, 1e-20)),
		"huge":           core.Mat4Scale(core.V3(1e15, 1e15, 1e15)),
		"far":            core.Mat4Translate(core.V3(1e30, 0, 0)),
		"infinitely far": core.Mat4Translate(core.V3(math32.Inf(1), 0, 0)),
		"NaN":            core.Mat4Scale(core.V3(nan, nan, nan)),
	} {
		m, p, feet, _ := rv328Stander(t, doc, func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
			return 0.05 * math32.Sin(p.X*7+p.Z*5), core.V3(0.1, 1, 0.1), true
		})
		m.IK().SetTransform(place)
		for i := 0; i < 30; i++ {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
			if !rv328AllFinite(m) {
				t.Errorf("a %s transform: a joint is not a number at tick %d", name, i)
				break
			}
		}
	}
}

// TestReviewG328NonFiniteFields: a field that is not a number must not
// reach the pose. Finding: a NaN PelvisDrop makes the pelvis' correction
// NaN, and with it every joint under the pelvis.
func TestReviewG328NonFiniteFields(t *testing.T) {
	doc := rv328Doc(t)
	nan, inf := math32.NaN(), math32.Inf(1)
	for _, v := range []float32{nan, inf, -inf} {
		for name, set := range map[string]func(f *FootIK, l *FootLeg){
			"Weight":         func(f *FootIK, l *FootLeg) { f.Weight = v },
			"GroundY":        func(f *FootIK, l *FootLeg) { f.GroundY = v },
			"ContactHeight":  func(f *FootIK, l *FootLeg) { f.ContactHeight = v },
			"ContactSpeed":   func(f *FootIK, l *FootLeg) { f.ContactSpeed = v },
			"StepUp":         func(f *FootIK, l *FootLeg) { f.StepUp = v },
			"StepDown":       func(f *FootIK, l *FootLeg) { f.StepDown = v },
			"PelvisDrop":     func(f *FootIK, l *FootLeg) { f.PelvisDrop = v },
			"FootSpeed":      func(f *FootIK, l *FootLeg) { f.FootSpeed = v },
			"PelvisSpeed":    func(f *FootIK, l *FootLeg) { f.PelvisSpeed = v },
			"TiltSpeed":      func(f *FootIK, l *FootLeg) { f.TiltSpeed = v },
			"MaxTilt":        func(f *FootIK, l *FootLeg) { f.MaxTilt = v },
			"GroundHold":     func(f *FootIK, l *FootLeg) { f.GroundHold = v },
			"FootLeg.Height": func(f *FootIK, l *FootLeg) { l.Height = v },
		} {
			t.Run(fmt.Sprintf("%s=%v", name, v), func(t *testing.T) {
				m, p, feet, legs := rv328Stander(t, doc, func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
					return 0.05 * math32.Sin(p.X*7+p.Z*5), core.V3(0.1, 1, 0.1), true
				})
				for i := 0; i < 5; i++ {
					feet.Step(rv328DT)
					p.Advance(rv328DT)
				}
				set(feet, legs[0])
				for i := 0; i < 30; i++ {
					feet.Step(rv328DT)
					p.Advance(rv328DT)
					if !rv328AllFinite(m) {
						t.Fatalf("a joint is not a number %d ticks after the field was set (pelvis offset %v)", i+1, feet.PelvisOffset())
					}
				}
			})
		}
	}
}

// TestReviewG328SecondPlacerOnThePelvis: finding. A second FootIK on a
// pelvis that already has one is accepted, and the two shift the pelvis
// twice: on ground 10 cm down the feet end 10 cm under it. It should be
// refused, or the feet should still end on the ground.
func TestReviewG328SecondPlacerOnThePelvis(t *testing.T) {
	doc := rv328Doc(t)
	m, p, feet, _ := rv328Stander(t, doc, rv328Level(-0.1))
	second, err := NewFootIK(m, "Hips", rv328Level(-0.1))
	if err != nil {
		return // refused
	}
	for _, n := range rv328Legs {
		if _, err := second.AddLeg(n[0], n[1], n[2]); err != nil {
			return
		}
	}
	for i := 0; i < 30; i++ {
		feet.Step(rv328DT)
		second.Step(rv328DT)
		p.Advance(rv328DT)
	}
	for _, name := range rv328Feet {
		if sole := rv328Pos(rv328Joint(t, m, name)).Y - rv328Ankle; math32.Abs(sole+0.1) > FootTolerance {
			t.Errorf("two placers on one pelvis, ground at -0.1: %s's sole is at %.3f (pelvis offsets %v and %v)", name, sole, feet.PelvisOffset(), second.PelvisOffset())
		}
	}
}

// TestReviewG328AddLegOnARemovedPlacer: finding. After Remove, AddLeg
// still returns a leg and puts its goal on the rig, but nothing drives it:
// the placer's own goal is gone. It should fail, or place the foot.
func TestReviewG328AddLegOnARemovedPlacer(t *testing.T) {
	doc := rv328Doc(t)
	m, p, feet, _ := rv328Stander(t, doc, rv328Level(-0.1))
	feet.Step(rv328DT)
	p.Advance(rv328DT)
	feet.Remove()
	if n := len(m.IK().Goals()); n != 0 {
		t.Fatalf("%d goals on the rig after Remove", n)
	}
	leg, err := feet.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot")
	if err != nil {
		return // refused
	}
	for i := 0; i < 10; i++ {
		feet.Step(rv328DT)
		p.Advance(rv328DT)
	}
	if !leg.Grounded() || feet.PelvisOffset() == 0 {
		t.Errorf("AddLeg on a removed placer returned a leg and no error, left %d goal(s) on the rig, and the foot is never placed (grounded %v, pelvis offset %v)",
			len(m.IK().Goals()), leg.Grounded(), feet.PelvisOffset())
	}
}

// TestReviewG328RemoveThenANewPlacer: a model whose placer was removed
// takes a new one, and is posed as a model that never had the first.
func TestReviewG328RemoveThenANewPlacer(t *testing.T) {
	doc := rv328Doc(t)
	m, p, old, _ := rv328Stander(t, doc, rv328Level(-0.1))
	old.Step(rv328DT)
	p.Advance(rv328DT)
	old.Remove()
	fresh, fp, ff, _ := rv328Stander(t, doc, rv328Level(0.07))
	fp.Advance(rv328DT)
	feet, err := NewFootIK(m, "Hips", rv328Level(0.07))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range rv328Legs {
		if _, err := feet.AddLeg(n[0], n[1], n[2]); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		feet.Step(rv328DT)
		old.Step(rv328DT) // the removed one is stepped by mistake: harmless
		p.Advance(rv328DT)
		ff.Step(rv328DT)
		fp.Advance(rv328DT)
	}
	if feet.PelvisOffset() != 0.07 {
		t.Errorf("the new placer's pelvis offset is %v, want 0.07", feet.PelvisOffset())
	}
	for i := range m.worlds {
		if d := rv328Pos(m.worlds[i]).Sub(rv328Pos(fresh.worlds[i])).Length(); d > 1e-6 {
			t.Errorf("%s is %g from where a model that never had the first placer has it", doc.Nodes[i].Name, d)
		}
	}
}

// TestReviewG328PoleKeepsTheKneeWhenCorrectionsStart: finding. FootLeg.Goal
// leaves PoleMode and Pole to the caller, but the leg's goal is skipped
// while every correction is exactly zero, so the pole is honoured only on
// ground that is not exactly the clip's plane. With a pole 20 degrees off
// the plane the clip bends the knee in, ground that rises by half a
// millimetre under the foot moves the knee by 5 cm in that tick (21 cm for
// a pole to the side), and back when the ground is level again.
func TestReviewG328PoleKeepsTheKneeWhenCorrectionsStart(t *testing.T) {
	doc := rv328Doc(t)
	var bump float32
	m, p, feet, legs := rv328Stander(t, doc, func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
		if p.X > 0 {
			return bump, rv328Up, true
		}
		return 0, rv328Up, true
	})
	legs[0].Goal().PoleMode, legs[0].Goal().Pole = IKPoleDir, core.V3(0.34, 0, 0.94)
	var last core.Vec3
	for tick := 0; tick < 90; tick++ {
		switch tick {
		case 30:
			bump = 0.0005
		case 60:
			bump = 0
		}
		feet.Step(rv328DT)
		p.Advance(rv328DT)
		knee := rv328Pos(rv328Joint(t, m, "LeftLeg"))
		if d := knee.Sub(last).Length(); tick > 0 && d > 0.005 {
			t.Errorf("tick %d (ground under the foot at %v): the knee moved %.4f in the tick", tick, bump, d)
		}
		last = knee
	}
}

// TestReviewG328Defaults: the defaults and the tolerance docs/3d.md states.
func TestReviewG328Defaults(t *testing.T) {
	f, err := NewFootIK(rv328Model(rv328Doc(t)), "Hips", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := [11]float32{f.Weight, f.GroundY, f.ContactHeight, f.ContactSpeed, f.StepUp, f.StepDown, f.PelvisDrop, f.FootSpeed, f.PelvisSpeed, f.TiltSpeed, f.MaxTilt}
	want := [11]float32{1, 0, 0.01, 0.3, 0.4, 0.4, 0.35, 2.5, 1.5, 4, 0.6}
	if got != want || f.GroundHold != 0.01 {
		t.Errorf("defaults %v and GroundHold %v, the documentation says %v and 0.01", got, f.GroundHold, want)
	}
	if FootTolerance != 0.02 {
		t.Errorf("FootTolerance is %v, the documentation says 0.02", float32(FootTolerance))
	}
}

// ---------------------------------------------------------------------
// Round 2 (commit f679d05): the fix round's four findings, each tried
// away from the case its own test makes.

// rv328r2Uneven is ground left down under the left foot (x > 0) and right
// under the right.
func rv328r2Uneven(left, right float32) GroundQuery {
	return func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
		if p.X > 0 {
			return left, rv328Up, true
		}
		return right, rv328Up, true
	}
}

// TestReviewG328R2PoleOnFlatGround: what solving a leg at every pose does
// to a walk on flat ground at the clip's plane. With a pole in the plane
// the clip bends the knee in (the fixture's: model +Z) the whole pose
// stays the clip's within rounding; with a Soft the documentation says
// the foot is the clip's.
func TestReviewG328R2PoleOnFlatGround(t *testing.T) {
	doc := rv328Doc(t)
	run := func(name string, shape func(g *IKGoal)) (foot, knee, sole float32) {
		a := rv328NewWalker(t, doc, rv328Flat(0), core.Vec3{}, 0.3, 1, true)
		b := rv328NewWalker(t, doc, rv328Flat(0), core.Vec3{}, 0.3, 1, false)
		for _, l := range a.legs {
			shape(l.Goal())
		}
		script := &rv328Script{stops: []float32{1.0, 2.2}, wait: 80, lead: 30}
		for tick := 0; tick < 600; tick++ {
			want := script.want(a.pos.Z, tick)
			a.step(want)
			b.step(want)
			if a.feet.PelvisOffset() != 0 {
				t.Fatalf("%s: flat ground, pelvis offset %v", name, a.feet.PelvisOffset())
			}
			for leg := 0; leg < 2; leg++ {
				foot = max(foot, a.joint(rv328Feet[leg]).Sub(b.joint(rv328Feet[leg])).Length())
				knee = max(knee, a.joint(rv328Knees[leg]).Sub(b.joint(rv328Knees[leg])).Length())
				if a.legs[leg].Contact() == 1 {
					sole = max(sole, math32.Abs(a.off(leg)))
				}
			}
			for _, j := range []string{"Hips", "Spine", "Head"} {
				if rv328Joint(t, a.m, j) != rv328Joint(t, b.m, j) {
					t.Fatalf("%s: %s is not the clip's on flat ground", name, j)
				}
			}
		}
		t.Logf("%s: on flat ground a foot is at most %.2g from the clip's, a knee %.2g; a contact sole %.4f from the ground", name, foot, knee, sole)
		return
	}
	foot, knee, _ := run("pole in the bend plane", func(g *IKGoal) { g.PoleMode, g.Pole = IKPoleDir, core.V3(0, 0, 1) })
	if foot > 1e-5 || knee > 1e-4 {
		t.Errorf("a pole in the clip's own bend plane moved a foot %.2g and a knee %.2g from the clip's on flat ground", foot, knee)
	}
	foot, knee, _ = run("pole 20 degrees off", func(g *IKGoal) { g.PoleMode, g.Pole = IKPoleDir, core.V3(0.34, 0, 0.94) })
	if foot > 1e-5 || knee < 0.01 {
		t.Errorf("a pole 20 degrees off the bend plane: foot %.2g from the clip's (want none), knee %.2g (want the pole's)", foot, knee)
	}
	// Soft: docs/3d.md says of a leg with a pole or a Soft "its foot is the
	// clip's". A soft zone misses a target inside it by design (ik.go), and
	// this walk's legs are within 5% of straight for part of the stride.
	// The fixture's knees stay bent enough for a Soft of 0.05 to change
	// nothing.
	foot, _, sole := run("Soft 0.05", func(g *IKGoal) { g.Soft = 0.05 })
	if foot > 1e-4 {
		t.Errorf("Soft 0.05 on flat ground: a foot is %.4f from the clip's; a contact sole is %.4f from the ground (FootTolerance %.2f)", foot, sole, FootTolerance)
	}
	foot, _, sole = run("Soft 0.2", func(g *IKGoal) { g.Soft = 0.2 })
	// Measured only: TestReviewG328R2SoftOnAStraightLeg is the finding.
	t.Logf("Soft 0.2 on flat ground: a contact sole is at most %.4f from the ground (FootTolerance %.2f), a foot %.4f from the clip's", sole, FootTolerance, foot)
}

// TestReviewG328R2SoftOnAStraightLeg: finding. The fixture's clips keep the
// knees bent (the legs at 92% of their length standing), so a usual Soft of
// 0.05 never shows there. Most characters stand on straight legs. In the
// bind pose (legs straight, soles on the plane) on flat ground at the
// clip's plane, where nothing is corrected, a leg with a Soft is now solved
// at every pose, to a target inside its soft zone, which the soft zone
// misses by design: the foot is not the clip's (docs/3d.md says it is), and
// from a Soft of about 0.07 a sole in contact is outside FootTolerance on
// level ground, under none of the four exceptions.
func TestReviewG328R2SoftOnAStraightLeg(t *testing.T) {
	doc := rv328Doc(t)
	for _, soft := range []float32{0.05, 0.1} {
		m := rv328Model(doc)
		feet, err := NewFootIK(m, "Hips", rv328Level(0))
		if err != nil {
			t.Fatal(err)
		}
		var legs [2]*FootLeg
		for i, n := range rv328Legs {
			if legs[i], err = feet.AddLeg(n[0], n[1], n[2]); err != nil {
				t.Fatal(err)
			}
			legs[i].Goal().Soft = soft
		}
		for i := 0; i < 10; i++ {
			feet.Step(rv328DT)
			m.IK().Solve()
		}
		sole := rv328Pos(rv328Joint(t, m, "LeftFoot")).Y - rv328Ankle
		t.Logf("legs straight on level ground, Soft %v: contact %v, pelvis offset %v, foot offset %v, the sole %.4f above the ground", soft, legs[0].Contact(), feet.PelvisOffset(), legs[0].Offset(), sole)
		if legs[0].Contact() != 1 || feet.PelvisOffset() != 0 || legs[0].Offset() != 0 {
			t.Fatalf("Soft %v: not standing in contact with nothing to correct", soft)
		}
		// (Adapted after round 2. As written this held the sole to the
		// clip's (1e-4) and to FootTolerance, and failed: 0.0147 at a Soft
		// of 0.05, 0.0294 at 0.1. The review's finding was that the docs
		// said the foot was the clip's and that no exception named the
		// miss; it allowed either a solve that does not miss or saying so.
		// The second was taken: the miss is the tolerance's fifth exception
		// (footik.go, docs/3d.md), bounded by Soft × the leg's length / e.
		// So this now holds the documented bound, and from below that the
		// soft zone is at work on level ground at all, which is what keeps
		// the foot from jumping at the tick a correction starts: a placer
		// that skipped a leg with a Soft there, as before the fix round,
		// leaves the sole at 0 and fails.)
		hip, knee, foot := rv328Pos(rv328Joint(t, m, "LeftUpLeg")), rv328Pos(rv328Joint(t, m, "LeftLeg")), rv328Pos(rv328Joint(t, m, "LeftFoot"))
		length := knee.Sub(hip).Length() + foot.Sub(knee).Length()
		bound := soft * length * math32.Exp(-1)
		t.Logf("Soft %v: the leg is %.4f long, the documented bound on the miss %.4f", soft, length, bound)
		if sole > bound+1e-4 {
			t.Errorf("Soft %v, legs straight on level ground: the sole is %.4f above the ground, over the documented bound Soft × length / e = %.4f (the tolerance's fifth exception)", soft, sole, bound)
		}
		if sole < 0.5*bound {
			t.Errorf("Soft %v, legs straight on level ground: the sole is %.4f above the ground, under half the soft zone's miss on a straight leg (%.4f): the leg is not solved with its Soft while nothing is corrected, so its foot would jump when a correction starts", soft, sole, bound)
		}
	}
}

// TestReviewG328R2PoleOnTheCourse: the round-1 course walked with a pole
// on both legs. The tolerance and the per-tick bounds hold as without.
func TestReviewG328R2PoleOnTheCourse(t *testing.T) {
	doc := rv328Doc(t)
	for _, pole := range []core.Vec3{core.V3(0, 0, 1), core.V3(0.34, 0, 0.94)} {
		c := &rv328Course{pathX0: -0.4, pathSlope: math32.Tan(0.3)}
		start := core.V3(-0.4, 0, 0)
		a := rv328NewWalker(t, doc, c, start, 0.3, 1, true)
		b := rv328NewWalker(t, doc, c, start, 0.3, 1, false)
		for _, l := range a.legs {
			l.Goal().PoleMode, l.Goal().Pole = IKPoleDir, pole
		}
		script := &rv328Script{stops: []float32{1.55, 3.0, 4.45, 7.3, 10.6}, wait: 78, lead: 36}
		tl := rv328Run(t, a, b, script, 28*60, func(p core.Vec3) float32 { return p.Z })
		t.Logf("pole %v: %d contact foot ticks, %d left out, worst sole %.4f; per tick foot %.4f, pelvis %.4f up %.4f down, knee %.4f",
			pole, tl.contacts, tl.jumped+tl.onEdge, tl.worst, tl.foot, tl.up, tl.down, tl.knee)
		for _, l := range tl.late {
			t.Errorf("pole %v: %s", pole, l)
		}
		rv328Bounds(t, fmt.Sprintf("pole %v", pole), tl, 60)
		if tl.contacts < 1800 {
			t.Errorf("pole %v: only %d contact ticks", pole, tl.contacts)
		}
	}
}

// TestReviewG328R2PoleTransitions: with a pole off the bend plane on both
// legs, a knee moves in a tick only as far as the corrections of that tick
// carry it, through every way a correction can start or end: Weight from 0
// to 1 and back, the ground taken away (nil) and given back, a correction
// that starts under one foot only, and a half weight.
func TestReviewG328R2PoleTransitions(t *testing.T) {
	doc := rv328Doc(t)
	ground := rv328r2Uneven(-0.08, 0)
	m, p, feet, legs := rv328Stander(t, doc, ground)
	ref, rp, rfeet, rlegs := rv328Stander(t, doc, rv328Level(0)) // the same pole on flat ground
	for _, l := range append(legs[:], rlegs[:]...) {
		l.Goal().PoleMode, l.Goal().Pole = IKPoleDir, core.V3(0.34, 0, 0.94)
	}
	feet.Weight = 0
	var last [2]core.Vec3
	var lastSum float32
	var worstRatio, worstStill float32
	events := 0
	for tick := 0; tick < 330; tick++ {
		switch tick {
		case 20:
			feet.Weight = 1
			events++
		case 70:
			feet.Ground = nil
			events++
		case 120:
			feet.Ground = ground
			events++
		case 170:
			feet.Weight = 0.5
			events++
		case 210:
			feet.Weight, feet.Ground = 1, rv328r2Uneven(0, 0)
			events++
		case 250:
			feet.Ground = rv328r2Uneven(0, -0.05) // a correction under the right foot only
			events++
		case 290:
			feet.Weight = 0
			events++
		}
		feet.Step(rv328DT)
		p.Advance(rv328DT)
		rfeet.Step(rv328DT)
		rp.Advance(rv328DT)
		// What changed this tick: the corrections, summed.
		sum := math32.Abs(feet.PelvisOffset()) + math32.Abs(legs[0].Offset()) + math32.Abs(legs[1].Offset())
		moved := math32.Abs(sum - lastSum)
		for leg := 0; leg < 2; leg++ {
			cor := rv328Pos(rv328Joint(t, m, rv328Knees[leg])).Sub(rv328Pos(rv328Joint(t, ref, rv328Knees[leg])))
			if tick > 0 {
				d := cor.Sub(last[leg]).Length()
				step := 2 * feet.FootSpeed * rv328DT
				if d > step+1e-4 {
					t.Errorf("tick %d: %s moved %.4f against the same pole on flat ground, the bound is %.4f", tick, rv328Knees[leg], d, step)
				}
				if moved < 1e-6 {
					worstStill = max(worstStill, d)
				} else {
					worstRatio = max(worstRatio, d/moved)
				}
			}
			last[leg] = cor
		}
		lastSum = sum
	}
	t.Logf("with a pole 20 degrees off on both legs, through %d transitions: a knee moved at most %.2g in a tick in which no correction changed, and %.1f times the change of the corrections otherwise", events, worstStill, worstRatio)
	// The Idle clip moves the hips a few tenths of a millimetre a tick, and
	// a knee under a pelvis 8 cm down answers that a little differently.
	if worstStill > 5e-4 {
		t.Errorf("a knee moved %.4f in a tick in which no correction changed", worstStill)
	}
	if worstRatio > 4 {
		t.Errorf("a knee moved %.1f times as far as the corrections changed in a tick", worstRatio)
	}
}

// TestReviewG328R2PoleSwitchedOnMidWalk measures the follow-up the
// implementer left open: a pole given to a leg that had none is applied in
// the next pose, whole. Nothing is asserted but that the pose stays finite
// and the foot stays where it was.
func TestReviewG328R2PoleSwitchedOnMidWalk(t *testing.T) {
	doc := rv328Doc(t)
	for _, pole := range []core.Vec3{core.V3(0, 0, 1), core.V3(0.34, 0, 0.94), core.V3(1, 0, 0)} {
		a := rv328NewWalker(t, doc, rv328Flat(0), core.Vec3{}, 0, 1, true)
		b := rv328NewWalker(t, doc, rv328Flat(0), core.Vec3{}, 0, 1, false)
		for tick := 0; tick < 100; tick++ {
			a.step(rv328Walk)
			b.step(rv328Walk)
		}
		a.legs[0].Goal().PoleMode, a.legs[0].Goal().Pole = IKPoleDir, pole
		a.step(rv328Walk)
		b.step(rv328Walk)
		knee := a.joint("LeftLeg").Sub(b.joint("LeftLeg")).Length()
		foot := a.joint("LeftFoot").Sub(b.joint("LeftFoot")).Length()
		t.Logf("a pole %v switched on mid-walk on flat ground: the knee is %.4f from the clip's in the next pose, the foot %.2g", pole, knee, foot)
		if !rv328AllFinite(a.m) || foot > 1e-5 {
			t.Errorf("pole %v switched on: finite %v, foot %.2g from the clip's", pole, rv328AllFinite(a.m), foot)
		}
	}
}

// rv328r2Rand is a small deterministic generator (no math/rand, so the
// values are the same on every platform and Go version).
type rv328r2Rand uint64

func (r *rv328r2Rand) next() uint32 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return uint32(*r >> 33)
}

// odd is a value from the edges of float32, or sometimes an ordinary one.
func (r *rv328r2Rand) odd(plain float32) float32 {
	edge := []float32{math32.NaN(), math32.Inf(1), math32.Inf(-1), 0, math32.Copysign(0, -1),
		math32.MaxFloat32, -math32.MaxFloat32, 1e-45, -1e-45, 1e-38, 1e30, -1e30, 1e19, -1e19, 1, -1, 0.5, 1e-3, -1e-3}
	n := r.next() % uint32(2*len(edge))
	if int(n) < len(edge) {
		return edge[n]
	}
	return plain * (float32(r.next()%2000)/1000 - 1)
}

// TestReviewG328R2FieldFuzz: every public field of FootIK and FootLeg and
// everything the ground query answers, set to values from the edges of
// float32, several at once, while the character walks and stops on
// leaning ground. Nothing that is not a number may reach a joint, an
// offset, Contact or the query's inputs. The leg goal's own Pole and Soft
// (the caller's, from batch 1's IKGoal) are fuzzed in a second pass and
// reported apart.
func TestReviewG328R2FieldFuzz(t *testing.T) {
	doc := rv328Doc(t)
	fuzz := func(seed uint64, goalFields, tick bool) (bad string) {
		rnd := rv328r2Rand(seed)
		a := rv328NewWalker(t, doc, rv328Flat(0), core.Vec3{}, 0.3, 1, true)
		var gy float32
		gn := rv328Up
		gok := true
		oddGround := false
		var badAsk string
		a.feet.Ground = func(p core.Vec3, down float32) (float32, core.Vec3, bool) {
			if !rv328Finite(p) || down-down != 0 || down < 0 {
				badAsk = fmt.Sprintf("asked from %v over %v", p, down)
			}
			if oddGround {
				return gy, gn, gok
			}
			return 0.05 * math32.Sin(p.X*7+p.Z*5), core.V3(0.1, 1, 0.1), true
		}
		f := a.feet
		fields := []*float32{&f.Weight, &f.GroundY, &f.ContactHeight, &f.ContactSpeed, &f.StepUp, &f.StepDown, &f.PelvisDrop,
			&f.FootSpeed, &f.PelvisSpeed, &f.TiltSpeed, &f.MaxTilt, &f.GroundHold, &a.legs[0].Height, &a.legs[1].Height}
		names := []string{"Weight", "GroundY", "ContactHeight", "ContactSpeed", "StepUp", "StepDown", "PelvisDrop",
			"FootSpeed", "PelvisSpeed", "TiltSpeed", "MaxTilt", "GroundHold", "Height[0]", "Height[1]"}
		set := map[string]float32{}
		dt := rv328DT
		for step := 0; step < 90; step++ {
			if step%6 == 3 {
				// One to three fields at once; now and then the ground too.
				for n := 1 + rnd.next()%3; n > 0; n-- {
					i := rnd.next() % uint32(len(fields))
					*fields[i] = rnd.odd(2)
					set[names[i]] = *fields[i]
				}
				if rnd.next()%3 == 0 {
					oddGround = true
					gy, gok = rnd.odd(0.3), rnd.next()%8 != 0
					gn = core.V3(rnd.odd(1), rnd.odd(1), rnd.odd(1))
					set["ground y"], set["normal x"], set["normal y"], set["normal z"] = gy, gn.X, gn.Y, gn.Z
				}
				if goalFields {
					g := a.legs[rnd.next()%2].Goal()
					g.PoleMode = IKPole(rnd.next() % 4)
					g.Pole = core.V3(rnd.odd(1), rnd.odd(1), rnd.odd(1))
					g.Soft = rnd.odd(0.3)
					set["goal PoleMode"], set["goal Soft"] = float32(g.PoleMode), g.Soft
					set["goal Pole x"], set["goal Pole y"], set["goal Pole z"] = g.Pole.X, g.Pole.Y, g.Pole.Z
				}
				if tick {
					dt = rnd.odd(0.05)
					set["dt"] = dt
				}
			}
			want := rv328Walk
			if step%40 > 28 {
				want = 0
			}
			// The walker's own controller keeps an ordinary tick, so that
			// it is not what breaks.
			a.v = rv328Toward(a.v, want, 2*rv328DT)
			a.pos = a.pos.Add(a.heading().Scale(a.v * rv328DT))
			a.setPlace()
			a.st.Set("v", a.v)
			a.feet.Step(dt)
			a.st.Step(rv328DT)
			if step%11 == 5 {
				a.feet.Reset()
			}
			what := ""
			switch {
			case !rv328AllFinite(a.m):
				what = "a joint is not a number"
			case f.PelvisOffset()-f.PelvisOffset() != 0:
				what = fmt.Sprintf("the pelvis offset is %v", f.PelvisOffset())
			case badAsk != "":
				what = "the ground was " + badAsk
			}
			for leg, l := range a.legs {
				if c := l.Contact(); !(c >= 0 && c <= 1) {
					what = fmt.Sprintf("leg %d's contact is %v", leg, c)
				}
				if o := l.Offset(); o-o != 0 {
					what = fmt.Sprintf("leg %d's offset is %v", leg, o)
				}
			}
			if what != "" {
				return fmt.Sprintf("seed %d, step %d: %s; set so far: %v", seed, step, what, set)
			}
		}
		return ""
	}
	bad := 0
	for seed := uint64(1); seed <= 1500 && bad < 4; seed++ {
		if msg := fuzz(seed, false, seed%3 == 0); msg != "" {
			bad++
			t.Errorf("FootIK's own fields: %s", msg)
		}
	}
	// The goal's fields are batch 1's: counted, and shown, apart.
	goalBad := 0
	var first string
	for seed := uint64(1); seed <= 600; seed++ {
		if msg := fuzz(seed, true, false); msg != "" {
			if goalBad++; first == "" {
				first = msg
			}
		}
	}
	if goalBad > 0 {
		t.Errorf("with the leg goal's PoleMode, Pole and Soft fuzzed too, %d of 600 runs broke; the first: %s", goalBad, first)
	}
}

// TestReviewG328R2GoalFields: the smallest cases of what the fuzz finds in
// the leg goal's own fields, one value at a time.
func TestReviewG328R2GoalFields(t *testing.T) {
	doc := rv328Doc(t)
	for _, v := range []float32{math32.NaN(), math32.Inf(1), math32.Inf(-1), -1, 2} {
		m, p, feet, legs := rv328Stander(t, doc, rv328r2Uneven(-0.08, 0))
		legs[0].Goal().Soft = v
		for i := 0; i < 20; i++ {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}
		if !rv328AllFinite(m) {
			t.Errorf("FootLeg.Goal().Soft = %v: a joint is not a number", v)
		}
	}
	for _, v := range []core.Vec3{{X: math32.NaN()}, {X: math32.Inf(1)}, {}, {Y: 1e30}, {Y: -1}, {X: math32.MaxFloat32, Z: math32.MaxFloat32}} {
		for _, mode := range []IKPole{IKPoleDir, IKPolePoint} {
			m, p, feet, legs := rv328Stander(t, doc, rv328r2Uneven(-0.08, 0))
			legs[0].Goal().PoleMode, legs[0].Goal().Pole = mode, v
			for i := 0; i < 20; i++ {
				feet.Step(rv328DT)
				p.Advance(rv328DT)
			}
			if !rv328AllFinite(m) {
				t.Errorf("FootLeg.Goal().Pole = %v (mode %v): a joint is not a number", v, mode)
			}
		}
	}
}

// TestReviewG328R2RigRemove: IKRig.Remove and a placer's goals, every way
// round. The rig's list and the placer agree afterwards, a goal goes once,
// other goals on the rig are left alone and keep their order, and another
// rig cannot take a placer's goal.
func TestReviewG328R2RigRemove(t *testing.T) {
	doc := rv328Doc(t)
	setup := func() (*Model, *AnimationPlayer, *FootIK, [2]*FootLeg, *IKGoal, *IKGoal) {
		m, p, feet, legs := rv328Stander(t, doc, rv328r2Uneven(-0.2, -0.05))
		head, err := m.IK().AddAim("Head")
		if err != nil {
			t.Fatal(err)
		}
		spine, err := m.IK().AddAim("Spine")
		if err != nil {
			t.Fatal(err)
		}
		head.Weight, spine.Weight = 0, 0
		for i := 0; i < 20; i++ {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}
		return m, p, feet, legs, head, spine
	}
	count := func(m *Model) (placer, others int) {
		for _, g := range m.IK().Goals() {
			if g.feet != nil {
				placer++
			} else {
				others++
			}
		}
		return
	}
	tick := func(p *AnimationPlayer, feet *FootIK) {
		feet.Step(rv328DT)
		p.Advance(rv328DT)
	}

	// Every goal removed while walking the list Goals() gave.
	m, p, feet, legs, head, spine := setup()
	for _, g := range m.IK().Goals() {
		if g != head && g != spine {
			m.IK().Remove(g)
		}
	}
	if pl, ot := count(m); pl != 0 || ot != 2 || len(feet.Legs()) != 0 || len(m.IK().Goals()) != 2 {
		t.Fatalf("every placer goal removed from the list: %d placer goals and %d others on the rig (%d in all), %d legs on the placer", pl, ot, len(m.IK().Goals()), len(feet.Legs()))
	}
	if gs := m.IK().Goals(); gs[0] != spine || gs[1] != head {
		t.Errorf("the other goals are not as they were (spine above head)")
	}
	if _, err := feet.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot"); err == nil {
		t.Error("AddLeg after the pelvis goal went by the rig was accepted")
	}
	feet.Reset()
	tick(p, feet)
	feet.Remove()
	if feet.PelvisOffset() != 0 || !rv328AllFinite(m) {
		t.Errorf("a placer removed by the rig: pelvis offset %v", feet.PelvisOffset())
	}
	for _, l := range legs {
		_, _, _, _ = l.Contact(), l.Offset(), l.Grounded(), l.Goal() // a held leg stays safe to read
	}
	// The same pelvis takes a new placer.
	if _, err := NewFootIK(m, "Hips", nil); err != nil {
		t.Errorf("after the pelvis goal went by the rig, a new placer was refused: %v", err)
	}

	// A leg goal removed twice, then the leg added again.
	m, p, feet, legs, _, _ = setup()
	lg := legs[0].Goal()
	m.IK().Remove(lg)
	m.IK().Remove(lg)
	if pl, ot := count(m); pl != 2 || ot != 2 || len(feet.Legs()) != 1 {
		t.Fatalf("a leg's goal removed twice: %d placer goals, %d others, %d legs", pl, ot, len(feet.Legs()))
	}
	again, err := feet.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot")
	if err != nil {
		t.Fatalf("the leg could not be added again: %v", err)
	}
	// Mid-correction the pelvis is shifted: the height must be the clip's.
	if math32.Abs(again.Height-rv328Ankle) > 1e-5 {
		t.Errorf("AddLeg on a placer at work measured a foot height of %v, the fixture's is %v", again.Height, rv328Ankle)
	}
	for i := 0; i < 30; i++ {
		tick(p, feet)
	}
	if feet.PelvisOffset() != -0.2 || again.Offset() != -0.2 {
		t.Errorf("the leg added again: pelvis offset %v, its foot %v, want -0.2 and -0.2", feet.PelvisOffset(), again.Offset())
	}
	if pl, _ := count(m); pl != 3 {
		t.Errorf("%d placer goals after the leg was added again", pl)
	}
	// The old goal, now nobody's, on the rig again: nothing.
	m.IK().Remove(lg)
	if pl, _ := count(m); pl != 3 || len(feet.Legs()) != 2 {
		t.Errorf("removing the leg's old goal again took something: %d placer goals, %d legs", pl, len(feet.Legs()))
	}

	// Another model's rig, both ways.
	m2, _, feet2, legs2, _, _ := setup()
	m.IK().Remove(legs2[0].Goal())
	m.IK().Remove(feet2.goal)
	m2.IK().Remove(feet.Legs()[1].Goal())
	if pl, _ := count(m2); pl != 3 || len(feet2.Legs()) != 2 {
		t.Errorf("another rig took a placer's goal: %d placer goals, %d legs", pl, len(feet2.Legs()))
	}
	if pl, _ := count(m); pl != 3 || len(feet.Legs()) != 2 {
		t.Errorf("a foreign goal passed to Remove changed this rig: %d placer goals, %d legs", pl, len(feet.Legs()))
	}

	// FootIK.Remove after one leg went by the rig.
	m.IK().Remove(feet.Legs()[0].Goal())
	feet.Remove()
	if pl, ot := count(m); pl != 0 || ot != 2 {
		t.Errorf("Remove after a leg went by the rig: %d placer goals, %d others", pl, ot)
	}

	// Removed from inside the ground query (a pose in progress): no panic,
	// and after the pelvis goal went the next pose is the clip's.
	for _, which := range []string{"pelvis", "leg 0", "leg 1"} {
		m, p, feet, legs, _, _ = setup()
		clip, cp, cf, _ := rv328Stander(t, doc, nil)
		armed := true
		feet.Ground = func(q core.Vec3, _ float32) (float32, core.Vec3, bool) {
			if armed {
				armed = false
				switch which {
				case "pelvis":
					m.IK().Remove(feet.goal)
				case "leg 0":
					m.IK().Remove(legs[0].Goal())
				default:
					m.IK().Remove(legs[1].Goal())
				}
			}
			return -0.1, rv328Up, true
		}
		for i := 0; i < 20; i++ {
			tick(cp, cf)
		}
		tick(p, feet)
		tick(cp, cf)
		if !rv328AllFinite(m) {
			t.Errorf("the %s goal removed inside the ground query: a joint is not a number", which)
		}
		if which == "pelvis" {
			tick(p, feet)
			tick(cp, cf)
			for i := range m.worlds {
				if d := rv328Pos(m.worlds[i]).Sub(rv328Pos(clip.worlds[i])).Length(); d > 1e-6 {
					t.Errorf("the pelvis goal removed inside the ground query: a tick later %s is %.3g from the clip's", doc.Nodes[i].Name, d)
				}
			}
		}
	}
}

// TestReviewG328R2ResetInPlace: Reset where the character has not moved (a
// cut in the animation, a camera cut the caller resets at to be safe). The
// documentation says a planted foot's held ground starts again: a foot
// that stands past an edge on the height it came from is on the ground
// under it after Reset, as a placer made there would have it.
func TestReviewG328R2ResetInPlace(t *testing.T) {
	doc := rv328Doc(t)
	edge := float32(0.30)
	ground := func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
		if p.Z >= edge {
			return 0.1, rv328Up, true
		}
		return 0, rv328Up, true
	}
	found := 0
	for mm := 0; mm < 10; mm++ {
		m, p, feet, legs := rv328Stander(t, doc, ground)
		z := edge - 0.004 - float32(mm)*1e-3
		place := func() { m.IK().SetTransform(core.Mat4Translate(core.V3(0, 0, z))) }
		place()
		for i := 0; i < 10; i++ {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}
		// Slide forward slowly, in contact, to 3 mm past the edge.
		for z < edge+0.003 {
			z += 0.02 * rv328DT
			place()
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}
		for i := 0; i < 30; i++ {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}
		if legs[0].Contact() != 1 || legs[0].Offset() != 0 {
			continue // this start has the foot on the new height already
		}
		found++
		feet.Reset()
		fresh, fp, ff, fl := rv328Stander(t, doc, ground)
		fresh.IK().SetTransform(core.Mat4Translate(core.V3(0, 0, z)))
		fp.Seek(p.Position())
		ff.Reset()
		if legs[0].Offset() != fl[0].Offset() || feet.PelvisOffset() != ff.PelvisOffset() || legs[0].Offset() != 0.1 {
			t.Errorf("Reset in place, a foot held on the old height 3 mm past an edge: foot offset %v, pelvis %v; a placer made there has %v and %v (the ground there is 0.1 up)",
				legs[0].Offset(), feet.PelvisOffset(), fl[0].Offset(), ff.PelvisOffset())
		}
		for i := range m.worlds {
			if d := rv328Pos(m.worlds[i]).Sub(rv328Pos(fresh.worlds[i])).Length(); d > 1e-6 {
				t.Errorf("Reset in place: %s is %.3g from where a placer made there has it", doc.Nodes[i].Name, d)
			}
		}
	}
	if found == 0 {
		t.Fatal("no start left a foot held on the old height past the edge: the test asks nothing")
	}
	t.Logf("%d of 10 starts left a foot held on the old height 3 mm past the edge; Reset put each on the ground under it", found)
}

// TestReviewG328R2TeleportWithoutReset: the caller forgets Reset. The
// documentation leaves the feet to catch up at their rates; held to that,
// nothing pops: per tick the corrections keep their bounds, everything is
// a number, and the corrections come to rest. The teleport's distance is
// read as a foot that moved for one tick (contact 0).
func TestReviewG328R2TeleportWithoutReset(t *testing.T) {
	doc := rv328Doc(t)
	c := &rv328Course{pathX0: -0.4, pathSlope: 0}
	for _, to := range []core.Vec3{core.V3(-0.4, 0, 8), core.V3(-0.4, 0, 2.5), core.V3(-0.4, 0, 4.9), core.V3(-0.4, 5, 0)} {
		a := rv328NewWalker(t, doc, c, core.V3(-0.4, 0, 0), 0, 1, true)
		for tick := 0; tick < 150; tick++ { // onto the stairs, mid stride
			a.step(rv328Walk)
		}
		a.pos = to
		if to.Y == 0 {
			a.pos.Y = a.bodyHeight()
		}
		fo, po := [2]float32{a.legs[0].Offset(), a.legs[1].Offset()}, a.feet.PelvisOffset()
		lastMove := -1
		for tick := 0; tick < 120; tick++ {
			// It stands where it landed, the controller's height held, so
			// only the feet's catching up is seen.
			a.setPlace()
			a.st.Set("v", 0)
			a.feet.Step(a.dt)
			a.st.Step(a.dt)
			if !rv328AllFinite(a.m) {
				t.Fatalf("teleport to %v without Reset: a joint is not a number at tick %d", to, tick)
			}
			if tick == 0 && to.Y == 0 && (a.legs[0].Contact() != 0 || a.legs[1].Contact() != 0) {
				t.Errorf("teleport to %v: contact %v and %v in the tick of the teleport (the feet moved metres)", to, a.legs[0].Contact(), a.legs[1].Contact())
			}
			for leg, l := range a.legs {
				d := math32.Abs(l.Offset() - fo[leg])
				if d > a.feet.FootSpeed*a.dt+1e-5 {
					t.Errorf("teleport to %v without Reset, tick %d: foot %d's correction changed %.4f in a tick", to, tick, leg, d)
				}
				if d > 1e-6 {
					lastMove = tick
				}
				fo[leg] = l.Offset()
			}
			d := math32.Abs(a.feet.PelvisOffset() - po)
			if d > a.feet.FootSpeed*a.dt+1e-5 {
				t.Errorf("teleport to %v without Reset, tick %d: the pelvis' correction changed %.4f in a tick", to, tick, d)
			}
			if d > 1e-6 {
				lastMove = tick
			}
			po = a.feet.PelvisOffset()
		}
		if lastMove > 60 {
			t.Errorf("teleport to %v without Reset: the corrections were still moving at tick %d", to, lastMove)
		}
		before := append([]core.Mat4(nil), a.m.worlds...)
		a.feet.Reset()
		var apart float32
		for i := range before {
			apart = max(apart, rv328Pos(before[i]).Sub(rv328Pos(a.m.worlds[i])).Length())
		}
		t.Logf("teleport to %v without Reset: the corrections last moved at tick %d; a Reset after that moves the pose by %.2g", to, lastMove, apart)
	}
}

// TestReviewG328R2ReplayAtAnyTick: the same ticks give the same bits, at
// 30, 60 and 144 ticks a second and at a tick that changes from one to the
// next, also with poles on the legs (solved at every pose) and with the
// model posed again between ticks.
func TestReviewG328R2ReplayAtAnyTick(t *testing.T) {
	doc := rv328Doc(t)
	run := func(hz float32, vary, pole, extra bool) []core.Mat4 {
		c := &rv328Course{pathX0: -0.4, pathSlope: math32.Tan(0.3)}
		a := rv328NewWalker(t, doc, c, core.V3(-0.4, 0, 0), 0.3, 1, true)
		if pole {
			for _, l := range a.legs {
				l.Goal().PoleMode, l.Goal().Pole = IKPoleDir, core.V3(0.2, 0, 1)
			}
		}
		script := &rv328Script{stops: []float32{1.55, 3.0, 4.45, 7.3}, wait: int(1.3 * hz), lead: int(0.6 * hz)}
		var out []core.Mat4
		for tick := 0; tick < int(18*hz); tick++ {
			a.dt = 1 / hz
			if vary {
				a.dt = (1 + 0.6*math32.Sin(float32(tick)*0.37)) / hz
			}
			a.step(script.want(a.pos.Z, tick))
			if extra {
				a.m.IK().Solve()
				a.p.Seek(a.p.Position())
				a.m.IK().Solve()
			}
			out = append(out, a.m.worlds...)
			out = append(out, core.Mat4{a.feet.PelvisOffset(), a.legs[0].Offset(), a.legs[1].Offset(), a.legs[0].Contact(), a.legs[1].Contact()})
		}
		if a.feet.PelvisOffset() == 0 && a.pos.Z < 3 {
			t.Fatalf("%v Hz: the walk asked nothing (z %.2f)", hz, a.pos.Z)
		}
		return out
	}
	for _, hz := range []float32{30, 60, 144} {
		for _, vary := range []bool{false, true} {
			for _, pole := range []bool{false, true} {
				one, two, x := run(hz, vary, pole, false), run(hz, vary, pole, false), run(hz, vary, pole, true)
				for i := range one {
					if one[i] != two[i] {
						t.Fatalf("%v Hz, varying %v, pole %v: two runs differ at entry %d", hz, vary, pole, i)
					}
					if one[i] != x[i] {
						t.Fatalf("%v Hz, varying %v, pole %v: posing again between ticks changed the run at entry %d of %d", hz, vary, pole, i, len(one))
					}
				}
			}
		}
	}
}

// TestReviewG328R2NoAllocsWithPoles: a tick allocates nothing with the
// legs solved at every pose either, on flat ground and on uneven.
func TestReviewG328R2NoAllocsWithPoles(t *testing.T) {
	doc := rv328Doc(t)
	for _, ground := range []GroundQuery{rv328Level(0), rv328r2Uneven(-0.08, 0.03)} {
		_, p, feet, legs := rv328Stander(t, doc, ground)
		for _, l := range legs {
			l.Goal().PoleMode, l.Goal().Pole, l.Goal().Soft = IKPoleDir, core.V3(0.3, 0, 1), 0.02
		}
		for i := 0; i < 30; i++ {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}
		if legs[0].Goal().Weight != 1 {
			t.Fatal("a leg with a pole is not solved")
		}
		if n := testing.AllocsPerRun(200, func() {
			feet.Step(rv328DT)
			p.Advance(rv328DT)
		}); n != 0 {
			t.Errorf("a tick with poles allocates %v times", n)
		}
	}
}

// TestReviewG328R2SoleUnderThePlane pins the fourth exception's figure,
// which the implementer's test only logs: a clip that holds the soles 3 cm
// under its own plane is in contact and stands 3 cm under the ground.
func TestReviewG328R2SoleUnderThePlane(t *testing.T) {
	doc := rv328Doc(t)
	a := rv328NewWalker(t, doc, rv328Flat(0), core.Vec3{}, 0, 1, true)
	a.feet.GroundY = 0.03
	for _, l := range a.legs {
		l.Height = rv328Ankle
	}
	for tick := 0; tick < 40; tick++ {
		a.step(0)
	}
	for leg, l := range a.legs {
		if off := a.off(leg); l.Contact() != 1 || math32.Abs(off+0.03) > 1e-4 {
			t.Errorf("a clip that holds the soles 0.03 under its plane: leg %d contact %v, sole %.4f from the ground (the documentation says in contact, 0.03 under)", leg, l.Contact(), off)
		}
	}
}

// BenchmarkReviewG328R2Pole is what solving the legs at every pose costs
// on flat ground, where a leg without a pole is skipped.
func BenchmarkReviewG328R2Pole(b *testing.B) {
	doc := rv328Doc(b)
	lap := func(b *testing.B, ik, pole bool) {
		m := rv328Model(doc)
		p := NewAnimationPlayer(m, doc.Animations)
		p.Play("Walk", PlayOpts{Loop: true})
		var feet *FootIK
		if ik {
			feet, _ = NewFootIK(m, "Hips", rv328Level(0))
			for _, n := range rv328Legs {
				l, _ := feet.AddLeg(n[0], n[1], n[2])
				l.Height = rv328Ankle
				if pole {
					l.Goal().PoleMode, l.Goal().Pole = IKPoleDir, core.V3(0, 0, 1)
				}
			}
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if ik {
				feet.Step(rv328DT)
			}
			p.Advance(rv328DT)
		}
	}
	b.Run("clip", func(b *testing.B) { lap(b, false, false) })
	b.Run("feet", func(b *testing.B) { lap(b, true, false) })
	b.Run("feet+poles", func(b *testing.B) { lap(b, true, true) })
}
