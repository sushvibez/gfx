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
