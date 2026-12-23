package render

import (
	"fmt"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Roadmap G3-28: foot placement on the legged fixture (biped.glb), walked
// by an idle/walk machine over a course of flat ground, staircases and
// slopes. The tests here need no device; footik_gpu_test.go has the
// picture and the camera cut.

const (
	fkDT    = float32(1) / 60
	fkTread = float32(bipedSpeed / 2) // the feet fall this far apart: one tread each
	fkRise  = float32(0.15)
)

// fkCourse is the ground along the walker's way, the same to both sides:
// risers (the ground jumps by dy at z) and slopes (it gains rise between
// z0 and z1). charY is where the character's transform stands: on the
// slopes, and over a staircase on the ramp through the middle of its
// treads, as a character controller has it.
type fkCourse struct {
	risers []fkRiser
	slopes []fkSlope
}

type fkRiser struct{ z, dy float32 }

type fkSlope struct{ z0, z1, rise float32 }

func (c *fkCourse) ground(z float32) (y float32, n core.Vec3) {
	n = core.V3(0, 1, 0)
	for _, r := range c.risers {
		if z >= r.z {
			y += r.dy
		}
	}
	for _, s := range c.slopes {
		y += s.rise * min(max((z-s.z0)/(s.z1-s.z0), 0), 1)
		if z > s.z0 && z < s.z1 {
			n = core.V3(0, s.z1-s.z0, -s.rise).Normalize()
		}
	}
	return y, n
}

func (c *fkCourse) charY(z float32) (y float32) {
	for _, r := range c.risers {
		y += r.dy * min(max((z-(r.z-fkTread/2))/fkTread, 0), 1)
	}
	for _, s := range c.slopes {
		y += s.rise * min(max((z-s.z0)/(s.z1-s.z0), 0), 1)
	}
	return y
}

// nearRiser is the distance from z to the nearest riser.
func (c *fkCourse) nearRiser(z float32) float32 {
	d := float32(math32.MaxFloat32)
	for _, r := range c.risers {
		d = min(d, math32.Abs(z-r.z))
	}
	return d
}

// fkScript is the walker's input: the ticks at which it starts to walk
// and stops.
type fkScript []struct {
	tick  int
	speed float32
}

func (s fkScript) speed(tick int) (v float32) {
	for _, e := range s {
		if tick >= e.tick {
			v = e.speed
		}
	}
	return v
}

// fkRun is one walker on a course: the fixture's skeleton, its idle/walk
// machine, and with ik its foot placement. The body moves forward at the
// walking speed times the Walk clip's share of the pose, so a planted foot
// stands still on the ground. The course can lie anywhere in the world:
// from origin along the direction yaw turns +Z to, and scaled with the
// character.
type fkRun struct {
	m      *Model
	p      *AnimationPlayer
	st     *AnimStates
	feet   *FootIK
	legs   [2]*FootLeg
	c      *fkCourse
	z      float32 // how far along the course the body is, in model units
	origin core.Vec3
	yaw    float32
	scale  float32
	tick   int
	place  core.Mat4
	asked  int // ground queries answered
}

var (
	fkFeet     = [2]int{bpFootL, bpFootR}
	fkLegNames = [2][3]string{{"LeftUpLeg", "LeftLeg", "LeftFoot"}, {"RightUpLeg", "RightLeg", "RightFoot"}}
)

// fkStates is the walker's idle/walk machine on a player.
func fkStates(t testing.TB, p *AnimationPlayer) *AnimStates {
	t.Helper()
	st, err := NewAnimStates(p, "idle",
		[]AnimState{{Name: "idle", Clip: "Idle", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
		[]AnimTransition{
			{From: "idle", To: "walk", Fade: 0.25, When: func(a AnimParams) bool { return a["speed"] > 0.2 }},
			{From: "walk", To: "idle", Fade: 0.3, When: func(a AnimParams) bool { return a["speed"] < 0.1 }},
		})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func newFkRun(t testing.TB, doc *gltf.Document, c *fkCourse, ik bool) *fkRun {
	t.Helper()
	return newFkRunOn(t, bipedBare(doc), doc, c, ik)
}

// newFkRunOn is a run on a model the caller made (a built one, for the
// tests that draw).
func newFkRunOn(t testing.TB, m *Model, doc *gltf.Document, c *fkCourse, ik bool) *fkRun {
	t.Helper()
	r := &fkRun{m: m, c: c, scale: 1}
	r.p = NewAnimationPlayer(r.m, doc.Animations)
	r.st = fkStates(t, r.p)
	if ik {
		var err error
		if r.feet, err = NewFootIK(r.m, "Hips", r.query); err != nil {
			t.Fatal(err)
		}
		for i, names := range fkLegNames {
			if r.legs[i], err = r.feet.AddLeg(names[0], names[1], names[2]); err != nil {
				t.Fatal(err)
			}
			// The model is in the machine's first pose, not its bind
			// pose: there too the fixture's feet stand on the ground.
			if h := r.legs[i].Height; math32.Abs(h-bipedAnkle) > 1e-5 {
				t.Fatalf("AddLeg measured a foot height of %v, the fixture's is %v", h, bipedAnkle)
			}
			r.legs[i].Height = bipedAnkle
		}
	}
	r.setPlace()
	return r
}

func (r *fkRun) turn() core.Mat4 { return core.Mat4RotateY(r.yaw) }

// along is how far along the course a world point is, in model units.
func (r *fkRun) along(p core.Vec3) float32 {
	dir := r.turn().MulDir(core.V3(0, 0, 1))
	return p.Sub(r.origin).Dot(dir) / r.scale
}

// query is the course as the placer's GroundQuery.
func (r *fkRun) query(p core.Vec3, down float32) (float32, core.Vec3, bool) {
	r.asked++
	y, n := r.c.ground(r.along(p))
	return r.origin.Y + r.scale*y, r.turn().MulDir(n), true
}

func (r *fkRun) setPlace() {
	at := r.origin.Add(r.turn().MulDir(core.V3(0, r.c.charY(r.z), r.z)).Scale(r.scale))
	r.place = core.Mat4Translate(at)
	if r.yaw != 0 || r.scale != 1 {
		r.place = r.place.Mul(r.turn()).Mul(core.Mat4Scale(core.V3(r.scale, r.scale, r.scale)))
	}
	r.m.IK().SetTransform(r.place)
}

// step is one tick: the body moves as far as the pose it is in walks, the
// feet's tick, then the machine's, which poses the model with its feet
// placed.
func (r *fkRun) step(speed float32) {
	r.st.Set("speed", speed)
	r.z += bipedSpeed * weightOf(r.p, "Walk") * fkDT
	r.setPlace()
	if r.feet != nil {
		r.feet.Step(fkDT)
	}
	r.st.Step(fkDT)
	r.tick++
}

// hold is a tick in which the clip stands still: the feet's tick and the
// same pose again.
func (r *fkRun) hold() {
	r.feet.Step(fkDT)
	r.m.IK().Solve()
}

// sole is the middle of a foot's sole in the world: the ankle's height
// below the foot joint along the foot's own up.
func (r *fkRun) sole(leg int) core.Vec3 {
	w := r.place.Mul(r.m.worlds[fkFeet[leg]])
	return matPos(w).Sub(r.footUp(leg).Scale(bipedAnkle * r.scale))
}

func (r *fkRun) footUp(leg int) core.Vec3 {
	w := r.place.Mul(r.m.worlds[fkFeet[leg]])
	return core.Vec3{X: w[4], Y: w[5], Z: w[6]}.Normalize()
}

// off is how far a foot's sole is above the course's ground under it, in
// model units.
func (r *fkRun) off(leg int) float32 {
	s := r.sole(leg)
	y, _ := r.c.ground(r.along(s))
	return (s.Y-r.origin.Y)/r.scale - y
}

// clipSole is the height of a foot's sole over the clip's own ground: in
// a run without foot placement, what the clip alone does.
func (r *fkRun) clipSole(leg int) float32 { return r.m.at(fkFeet[leg]).Y - bipedAnkle }

func sameWorlds(a, b *Model) bool {
	for i := range a.worlds {
		if a.worlds[i] != b.worlds[i] {
			return false
		}
	}
	return true
}

// worldsApart is the largest distance between two models' joints.
func worldsApart(a, b *Model) (d float32) {
	for j := bpHips; j < bpNodes; j++ {
		d = max(d, dist(a.at(j), b.at(j)))
	}
	return d
}

// The acceptance course: idle, a walk over five steps up to a landing, a
// stop there, a walk down five steps and up a 15 degree slope, a stop on
// the slope, a walk over its top and down a 10 degree slope, a stop.
var fkWalk = fkScript{{30, 1}, {450, 0}, {540, 1}, {960, 0}, {1050, 1}, {1500, 0}}

const fkWalkTicks = 1590

// fkAcceptCourse lays the staircases to the walker's stride, as stairs are
// built to the step: a riser half a tread before a footfall, so every foot
// comes down in the middle of a tread. TestFootIKRiserPhase moves the
// risers through the stride.
func fkAcceptCourse(t testing.TB, doc *gltf.Document) *fkCourse {
	// Where the feet come down: the script run without foot placement, on
	// no course (the ground has no say in how the body moves).
	r := newFkRun(t, doc, &fkCourse{}, false)
	type fall struct {
		tick int
		z    float32
	}
	var falls []fall
	var zAt []float32
	was := [2]bool{true, true}
	for tick := 0; tick < fkWalkTicks; tick++ {
		r.step(fkWalk.speed(tick))
		zAt = append(zAt, r.z)
		for leg := 0; leg < 2; leg++ {
			in := r.clipSole(leg) <= 1e-4
			if in && !was[leg] {
				falls = append(falls, fall{tick, r.sole(leg).Z})
			}
			was[leg] = in
		}
	}
	first := func(afterTick int, z float32) float32 {
		for _, f := range falls {
			if f.tick > afterTick && f.z >= z {
				return f.z
			}
		}
		t.Fatalf("no footfall after tick %d beyond z %.2f", afterTick, z)
		return 0
	}
	c := &fkCourse{}
	up := first(30, 1.0)
	for i := 0; i < 5; i++ {
		c.risers = append(c.risers, fkRiser{up - fkTread/2 + fkTread*float32(i), fkRise})
	}
	down := first(540, zAt[540]+0.5)
	for i := 0; i < 5; i++ {
		c.risers = append(c.risers, fkRiser{down - fkTread/2 + fkTread*float32(i), -fkRise})
	}
	z := down + 4.5*fkTread + 0.8
	c.slopes = append(c.slopes, fkSlope{z, z + 2, 2 * math32.Tan(15*math32.Pi/180)})
	c.slopes = append(c.slopes, fkSlope{z + 2.8, z + 4.8, -2 * math32.Tan(10*math32.Pi/180)})
	return c
}

// fkWorst is what a run with foot placement measured against its twin
// without.
type fkWorst struct {
	contacts  int      // foot ticks in contact
	off       float32  // a contact foot's sole from the ground, at worst
	track     float32  // the same less the height the clip itself had the sole at
	clipOff   float32  // a contact foot's sole from the ground without foot placement
	foot      float32  // a foot joint's correction changed this much in a tick, at worst
	up, down  float32  // the pelvis' (and the spine's, head's and hip joints'), rising and falling
	knee      float32  // a knee's
	late      []string // contact foot ticks over the tolerance, away from a riser
	edge      int      // and those within fkEdge of a riser
	edgeOff   float32  // the worst of them
	flips     int      // ticks at which the pelvis' correction turned round at over a centimetre a tick
	lastDY    float32
	lowPelvis float32
	hiPelvis  float32
}

// fkEdge is how near a riser a foot stands on its edge: where the ground
// under the foot is one height or the other within the reach of the
// foot's corrections (rise/FootSpeed seconds of the foot's last motion).
const fkEdge = 0.03

// measure steps both runs one tick and adds to the tally. prev holds the
// corrections of the tick before.
func (w *fkWorst) measure(a, b *fkRun, speed float32, prev *[bpNodes]core.Vec3) {
	a.step(speed)
	b.step(speed)
	for leg := 0; leg < 2; leg++ {
		if a.legs[leg].Contact() < 1 {
			continue
		}
		w.contacts++
		off := a.off(leg)
		w.clipOff = max(w.clipOff, math32.Abs(b.off(leg)))
		z := a.along(a.sole(leg))
		if a.c.nearRiser(z) <= fkEdge {
			if math32.Abs(off) > FootTolerance {
				w.edge++
				w.edgeOff = max(w.edgeOff, math32.Abs(off))
			}
			continue
		}
		w.off = max(w.off, math32.Abs(off))
		w.track = max(w.track, math32.Abs(off-b.clipSole(leg)))
		if math32.Abs(off) > FootTolerance {
			w.late = append(w.late, fmt.Sprintf("tick %d leg %d at z %.3f (%.3f from a riser): %.4f from the ground",
				a.tick-1, leg, z, a.c.nearRiser(z), off))
		}
	}
	w.lowPelvis, w.hiPelvis = min(w.lowPelvis, a.feet.PelvisOffset()), max(w.hiPelvis, a.feet.PelvisOffset())
	for j := bpHips; j < bpNodes; j++ {
		cor := a.m.at(j).Sub(b.m.at(j))
		if a.tick > 1 { // the first pose snaps
			d := cor.Sub(prev[j]).Length()
			switch j {
			case bpFootL, bpFootR:
				w.foot = max(w.foot, d)
			case bpShinL, bpShinR:
				w.knee = max(w.knee, d)
			default:
				if cor.Y < prev[j].Y {
					w.down = max(w.down, d)
				} else {
					w.up = max(w.up, d)
				}
			}
			if j == bpHips {
				dy := cor.Y - prev[j].Y
				if dy*w.lastDY < 0 && math32.Abs(dy) > 0.01 && math32.Abs(w.lastDY) > 0.01 {
					w.flips++
				}
				w.lastDY = dy
			}
		}
		prev[j] = cor
	}
}

// The no-pop bounds, per tick, in model units: a foot joint's correction
// moves at most FootSpeed·dt; the pelvis' (and all that hangs from it but
// the legs) at most PelvisSpeed·dt rising and FootSpeed·dt falling; and a
// knee, which the two-bone solve puts between its hip and its foot, at
// most the foot's and the pelvis' together (twice FootSpeed·dt) on legs
// bent as this walk bends them. The pelvis' correction never turns round
// from one tick to the next (no flicker).
func (w *fkWorst) checkPops(t *testing.T, f *FootIK) {
	t.Helper()
	const slack = 1e-4
	foot, pelvis := f.FootSpeed*fkDT, f.PelvisSpeed*fkDT
	if w.foot > foot+slack {
		t.Errorf("a foot's correction changed %.4f in a tick, the bound is FootSpeed·dt = %.4f", w.foot, foot)
	}
	if w.up > pelvis+slack {
		t.Errorf("the pelvis' correction rose %.4f in a tick, the bound is PelvisSpeed·dt = %.4f", w.up, pelvis)
	}
	if w.down > foot+slack {
		t.Errorf("the pelvis' correction fell %.4f in a tick, the bound is FootSpeed·dt = %.4f", w.down, foot)
	}
	if w.knee > 2*foot+slack {
		t.Errorf("a knee's correction changed %.4f in a tick, the bound is %.4f", w.knee, 2*foot)
	}
	if w.flips != 0 {
		t.Errorf("the pelvis' correction turned round %d times from one tick to the next", w.flips)
	}
}

// TestFootIKStepsAndSlope is the acceptance run: over the staircases and
// the slopes, through idle, walk and stop, on every tick a foot is in
// contact its sole is within FootTolerance of the ground under it, and no
// joint's correction changes by more than its bound from one tick to the
// next. The same walk without foot placement leaves contact feet 10 cm
// from the ground.
func TestFootIKStepsAndSlope(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	a, b := newFkRun(t, doc, c, true), newFkRun(t, doc, c, false)
	var w fkWorst
	var prev [bpNodes]core.Vec3
	var onStairs, onSlope, tilted int
	var straight float32
	states := map[string]int{}
	for tick := 0; tick < fkWalkTicks; tick++ {
		w.measure(a, b, fkWalk.speed(tick), &prev)
		states[a.st.State()]++
		for leg := 0; leg < 2; leg++ {
			if a.legs[leg].Contact() < 1 {
				continue
			}
			z := a.along(a.sole(leg))
			if z > c.risers[0].z && z < c.risers[9].z {
				onStairs++
			}
			_, n := c.ground(z)
			if n.Y < 1 {
				onSlope++
				// A planted foot on the slope lies along it, once its
				// tilt has had time to follow (TiltSpeed).
				if ang := angleBetween(a.footUp(leg), n); ang < 0.01 {
					tilted++
				}
			} else if c.nearRiser(z) < 1 {
				straight = max(straight, angleBetween(a.footUp(leg), n))
			}
		}
		// Where the stops are.
		switch tick {
		case 539:
			if y, _ := c.ground(a.z); a.z < c.risers[4].z+0.3 || a.z > c.risers[5].z-0.3 || y != 5*fkRise {
				t.Fatalf("the first stop is at z %.2f, not on the landing", a.z)
			}
		case 1049:
			if s := c.slopes[0]; a.z < s.z0+0.3 || a.z > s.z1-0.3 {
				t.Fatalf("the second stop is at z %.2f, not on the slope %v", a.z, s)
			}
			for leg := 0; leg < 2; leg++ {
				_, n := c.ground(a.along(a.sole(leg)))
				if ang := angleBetween(a.footUp(leg), n); a.legs[leg].Contact() < 1 || ang > 0.01 {
					t.Errorf("standing on the slope: leg %d contact %v, its sole %.3f rad from the slope", leg, a.legs[leg].Contact(), ang)
				}
			}
		}
	}
	t.Logf("%d foot ticks in contact (%d on the stairs, %d on the slopes); sole from the ground at worst %.4f (tolerance %.2f), %.5f beyond the clip's own height; without foot placement %.4f",
		w.contacts, onStairs, onSlope, w.off, FootTolerance, w.track, w.clipOff)
	t.Logf("correction change per tick at worst: foot %.4f, pelvis %.4f up and %.4f down, knee %.4f; pelvis offset from %.3f to %.3f",
		w.foot, w.up, w.down, w.knee, w.lowPelvis, w.hiPelvis)
	for _, l := range w.late {
		t.Error(l)
	}
	if w.edge != 0 {
		t.Errorf("%d contact foot ticks on a riser's edge: the stairs are not laid to the stride", w.edge)
	}
	// A foot in contact that a crossfade slides keeps the ground of where
	// it came down for GroundHold (1 cm), which on the 15 degree slope is
	// 2.7 mm of height; everywhere else the foot is where the clip holds
	// it over the ground.
	if w.track > 3e-3 {
		t.Errorf("a contact foot was %.5f from where the clip holds it over the ground", w.track)
	}
	w.checkPops(t, a.feet)
	// What the run must have been for the figures to mean anything.
	if states["idle"] < 300 || states["walk"] < 1000 {
		t.Errorf("states %v", states)
	}
	if w.contacts < 1900 || onStairs < 250 || onSlope < 500 {
		t.Errorf("%d contact ticks, %d on the stairs, %d on the slopes", w.contacts, onStairs, onSlope)
	}
	if tilted < onSlope*8/10 {
		t.Errorf("of %d contact ticks on the slopes the sole lay along the slope on %d", onSlope, tilted)
	}
	if straight > 1e-4 {
		t.Errorf("a foot on a tread was turned by %.4f rad", straight)
	}
	if w.clipOff < 0.08 {
		t.Errorf("without foot placement the worst contact foot is only %.3f from the ground: the course asks nothing", w.clipOff)
	}
	if w.lowPelvis > -0.08 || w.hiPelvis < 0.01 {
		t.Errorf("the pelvis offset stayed within %.3f..%.3f", w.lowPelvis, w.hiPelvis)
	}
}

// TestFootIKRiserPhase moves the staircases through the stride, a twentieth
// of a tread at a time, so the feet come down anywhere on a tread. At
// every phase the corrections keep their per-tick bounds, the pelvis does
// not flicker, and a contact foot is within the tolerance wherever it
// stands more than fkEdge (3 cm) from a riser. A foot that comes down on
// a riser's edge is the stated exception, its ground having jumped less
// than rise/FootSpeed seconds before: it is at most a rise out, for the
// few ticks its correction takes, or for its stance where the edge is
// exactly under it and the two heights are both its ground.
func TestFootIKRiserPhase(t *testing.T) {
	doc := bipedDoc(t)
	base := fkAcceptCourse(t, doc)
	clean := 0
	const phases = 20
	for ph := 0; ph < phases; ph++ {
		shift := fkTread * float32(ph) / phases
		c := &fkCourse{slopes: base.slopes}
		for _, r := range base.risers {
			c.risers = append(c.risers, fkRiser{r.z + shift, r.dy})
		}
		a, b := newFkRun(t, doc, c, true), newFkRun(t, doc, c, false)
		var w fkWorst
		var prev [bpNodes]core.Vec3
		for tick := 0; tick < 960; tick++ {
			w.measure(a, b, fkWalk.speed(tick), &prev)
		}
		t.Logf("risers %.3f later: %d contact foot ticks, away from an edge at worst %.4f from the ground, on an edge %d over the tolerance (worst %.4f); per tick foot %.4f, pelvis %.4f up %.4f down, knee %.4f",
			shift, w.contacts, w.off, w.edge, w.edgeOff, w.foot, w.up, w.down, w.knee)
		w.checkPops(t, a.feet)
		for _, l := range w.late {
			t.Errorf("risers %.3f later: %s", shift, l)
		}
		if w.edgeOff > fkRise+FootTolerance {
			t.Errorf("risers %.3f later: a contact foot on an edge was %.4f from the ground, more than a rise", shift, w.edgeOff)
		}
		if w.edge == 0 {
			clean++
		}
	}
	if clean < phases*8/10 {
		t.Errorf("no foot was out on an edge at only %d of %d phases", clean, phases)
	}
}

// TestFootIKFlatGroundIsTheClip: on flat ground at the clip's own plane
// foot placement changes nothing. Every correction is exactly zero, the
// goals are skipped and the pose is the clip's bit for bit, through idle,
// walk and both crossfades, also for a character that stands turned,
// scaled and away from the origin. On ground a tenth of a millimetre
// uneven the pose stays within a few times that of the clip's.
func TestFootIKFlatGroundIsTheClip(t *testing.T) {
	doc := bipedDoc(t)
	flat := &fkCourse{}
	script := fkScript{{20, 1}, {200, 0}, {260, 1}}
	for _, placed := range []bool{false, true} {
		a, b := newFkRun(t, doc, flat, true), newFkRun(t, doc, flat, false)
		if placed {
			for _, r := range []*fkRun{a, b} {
				r.origin, r.yaw, r.scale = core.V3(3.3, 1.7, -2.1), 0.7, 1.25
				r.setPlace()
			}
		}
		for tick := 0; tick < 400; tick++ {
			a.step(script.speed(tick))
			b.step(script.speed(tick))
			if !sameWorlds(a.m, b.m) {
				t.Fatalf("placed %v, tick %d (%s): the pose differs from the clip's by %.2g", placed, tick, a.st.State(), worldsApart(a.m, b.m))
			}
			for leg, l := range a.legs {
				if l.Goal().Weight != 0 || l.Offset() != 0 || !l.Grounded() {
					t.Fatalf("placed %v, tick %d leg %d: goal weight %v, offset %v, grounded %v", placed, tick, leg, l.Goal().Weight, l.Offset(), l.Grounded())
				}
			}
		}
		// The ground is asked once per leg per pose: one pose a tick, the
		// one the first Step makes for itself, and one more at each of the
		// script's three transitions, where the machine's Play poses the
		// model before its Advance does.
		if a.asked != 2*(400+1+3) {
			t.Fatalf("the ground was asked %d times in 400 ticks of two legs", a.asked)
		}
	}
	// Uneven by 0.1 mm, with a normal that leans with it.
	a, b := newFkRun(t, doc, flat, true), newFkRun(t, doc, flat, false)
	a.feet.Ground = func(p core.Vec3, down float32) (float32, core.Vec3, bool) {
		return 1e-4 * math32.Sin(40*p.Z), core.V3(0, 1, -4e-3*math32.Cos(40*p.Z)), true
	}
	var worst float32
	for tick := 0; tick < 400; tick++ {
		a.step(script.speed(tick))
		b.step(script.speed(tick))
		worst = max(worst, worldsApart(a.m, b.m))
	}
	t.Logf("on ground uneven by 1e-4 the pose is at most %.2g from the clip's", worst)
	if worst > 5e-4 || worst == 0 {
		t.Errorf("on ground uneven by 1e-4 the pose is %.2g from the clip's", worst)
	}
}

// TestFootIKTransformed: the solve is the same wherever the character
// stands. The acceptance course turned, moved and scaled by 1.5 with the
// character gives the model-space pose of the plain run, and the feet are
// on that ground within the tolerance, which scales with the character.
func TestFootIKTransformed(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	plain, moved := newFkRun(t, doc, c, true), newFkRun(t, doc, c, true)
	moved.origin, moved.yaw, moved.scale = core.V3(-4, 2.5, 7), 2.2, 1.5
	moved.setPlace()
	var apart, off float32
	for tick := 0; tick < 960; tick++ {
		plain.step(fkWalk.speed(tick))
		moved.step(fkWalk.speed(tick))
		apart = max(apart, worldsApart(plain.m, moved.m))
		for leg := 0; leg < 2; leg++ {
			if d := math32.Abs(moved.legs[leg].Contact() - plain.legs[leg].Contact()); d > 1e-3 {
				t.Fatalf("tick %d leg %d: contact %v moved, %v plain", tick, leg, moved.legs[leg].Contact(), plain.legs[leg].Contact())
			}
			if moved.legs[leg].Contact() == 1 {
				off = max(off, math32.Abs(moved.off(leg)))
			}
		}
	}
	t.Logf("turned, moved and scaled: the pose is at most %.2g from the plain run's, a contact foot %.4f model units from the ground", apart, off)
	if apart > 2e-4 {
		t.Errorf("the pose of the moved run is %.2g from the plain run's", apart)
	}
	if off > FootTolerance {
		t.Errorf("a contact foot of the moved run is %.4f model units from the ground", off)
	}
}

// fkSnapshot is every world matrix of a run, tick by tick, with the
// placer's state.
type fkSnapshot struct {
	worlds []core.Mat4
	state  []float32
}

func (s *fkSnapshot) add(r *fkRun) {
	s.worlds = append(s.worlds, r.m.worlds...)
	s.state = append(s.state, r.feet.PelvisOffset())
	for _, l := range r.legs {
		s.state = append(s.state, l.Offset(), l.Contact())
	}
}

// same reports whether two runs are the same bit for bit, and if not the
// first tick at which they differ.
func (s *fkSnapshot) same(o *fkSnapshot, nodes int) (int, bool) {
	if len(s.worlds) != len(o.worlds) || len(s.state) != len(o.state) {
		return 0, false
	}
	for i := range s.worlds {
		if s.worlds[i] != o.worlds[i] {
			return i / nodes, false
		}
	}
	for i := range s.state {
		if s.state[i] != o.state[i] {
			return i / 5, false
		}
	}
	return 0, true
}

// TestFootIKReplayDeterministic: a replay of the ticks gives the same
// poses and the same state, bit for bit. A tick moves the corrections
// once however often the model is posed in it: a run that poses the model
// again between its ticks (IKRig.Solve, as a second reader of the joints
// would, and a Seek to where the clip already is) has the same poses too.
func TestFootIKReplayDeterministic(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	run := func(extra bool) *fkSnapshot {
		r := newFkRun(t, doc, c, true)
		s := &fkSnapshot{}
		for tick := 0; tick < fkWalkTicks; tick++ {
			r.step(fkWalk.speed(tick))
			if extra {
				r.m.IK().Solve()
				r.p.Seek(r.p.Position())
				r.m.IK().Solve()
			}
			s.add(r)
		}
		return s
	}
	a, b, x := run(false), run(false), run(true)
	if tick, ok := a.same(b, bpNodes); !ok {
		t.Fatalf("two runs of the same ticks differ at tick %d", tick)
	}
	if tick, ok := a.same(x, bpNodes); !ok {
		t.Fatalf("posing the model again between ticks changed the run at tick %d", tick)
	}
}

// TestFootIKTeleportReset: after a teleport with Reset the first pose is
// the solved one. The walker is taken from the middle of the staircase to
// the slope: with Reset its feet are on the slope at once, as high above
// it as the clip holds them above its own ground and lying along it, and
// further Steps of the same pose move nothing; it is also the pose of a
// placer that starts there. Without Reset the corrections travel there at
// their bounded rates, which is the settle Reset is for.
func TestFootIKTeleportReset(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	slope := c.slopes[0]
	const at = 160 // ticks: on the stairs, mid stride
	walkTo := func(ik bool) *fkRun {
		r := newFkRun(t, doc, c, ik)
		for tick := 0; tick < at; tick++ {
			r.step(fkWalk.speed(tick))
		}
		return r
	}
	arrive := func(reset bool) (*fkRun, float32) {
		r := walkTo(true)
		if r.z < c.risers[0].z || r.z > c.risers[4].z || r.feet.PelvisOffset() == 0 {
			t.Fatalf("before the teleport: z %.2f, pelvis offset %v", r.z, r.feet.PelvisOffset())
		}
		before := r.feet.PelvisOffset()
		r.z = slope.z0 + 1.1
		r.setPlace()
		if reset {
			r.feet.Reset()
		} else {
			r.m.IK().Solve()
		}
		return r, before
	}
	r, before := arrive(true)
	twin := walkTo(false) // the clip's pose at that tick
	for leg := 0; leg < 2; leg++ {
		want := twin.clipSole(leg)
		if got := r.off(leg); math32.Abs(got-want) > 1e-3 {
			t.Errorf("after Reset leg %d's sole is %.4f above the slope, the clip holds it %.4f above its ground", leg, got, want)
		}
		_, n := c.ground(r.along(r.sole(leg)))
		if ang := angleBetween(r.footUp(leg), n); ang > 1e-3 {
			t.Errorf("after Reset leg %d's sole is %.4f rad from the slope", leg, ang)
		}
	}
	// Nothing left to settle: more ticks of the held pose change nothing.
	first := append([]core.Mat4(nil), r.m.worlds...)
	for i := 0; i < 60; i++ {
		r.hold()
		for j := range first {
			if r.m.worlds[j] != first[j] {
				t.Fatalf("step %d after Reset moved %s", i, doc.Nodes[j].Name)
			}
		}
	}
	// A placer that starts there has the same pose.
	fresh := walkTo(false)
	fresh.z = r.z
	feet, err := NewFootIK(fresh.m, "Hips", fresh.query)
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range fkLegNames {
		l, err := feet.AddLeg(names[0], names[1], names[2])
		if err != nil {
			t.Fatal(err)
		}
		l.Height = bipedAnkle // added mid stride, where a foot is in the air
	}
	fresh.setPlace()
	fresh.m.IK().Solve()
	if d := worldsApart(fresh.m, r.m); d > 1e-6 {
		t.Errorf("the pose after Reset is %.2g from the pose of a placer that starts there", d)
	}

	// Without Reset: the same teleport leaves the feet off the slope and
	// the corrections arrive over the following ticks.
	slow, _ := arrive(false)
	if d := worldsApart(slow.m, r.m); d < 0.02 {
		t.Fatalf("without Reset the pose is already within %.4f of the solved one: the teleport asks nothing", d)
	}
	settle := 0
	for ; settle < 120 && worldsApart(slow.m, r.m) > 1e-5; settle++ {
		was := append([]core.Mat4(nil), slow.m.worlds...)
		slow.hold()
		for _, j := range fkFeet {
			if d := dist(matPos(was[j]), slow.m.at(j)); d > slow.feet.FootSpeed*fkDT+1e-4 {
				t.Fatalf("settling: a foot moved %.4f in a tick", d)
			}
		}
	}
	t.Logf("teleport from a pelvis offset of %.3f to the slope: solved at once with Reset, in %d ticks without", before, settle)
	if settle < 2 || settle >= 120 {
		t.Errorf("without Reset the pose settled in %d ticks", settle)
	}
}

// TestFootIKUnreachable: ground a foot cannot have. All of it is bounded
// and finite, and each case has its stated fallback.
func TestFootIKUnreachable(t *testing.T) {
	doc := bipedDoc(t)
	flat := &fkCourse{}
	up := core.V3(0, 1, 0)
	// The walker stands; the ground under its left foot (x > 0) is what
	// the case says, under its right foot the flat ground.
	stand := func(left GroundQuery, tune func(*FootIK)) (*fkRun, *fkRun) {
		a, b := newFkRun(t, doc, flat, true), newFkRun(t, doc, flat, false)
		a.feet.Ground = func(p core.Vec3, down float32) (float32, core.Vec3, bool) {
			if p.X > 0 {
				return left(p, down)
			}
			return 0, up, true
		}
		if tune != nil {
			tune(a.feet)
		}
		var prev [bpNodes]core.Vec3
		for tick := 0; tick < 240; tick++ {
			a.step(0)
			b.step(0)
			finite(t, a.m)
			for j := bpHips; j < bpNodes; j++ {
				cor := a.m.at(j).Sub(b.m.at(j))
				if tick > 0 { // the first pose snaps
					if d := cor.Sub(prev[j]).Length(); d > 2*a.feet.FootSpeed*fkDT+1e-4 {
						t.Fatalf("tick %d: %s's correction changed %.4f", tick, doc.Nodes[j].Name, d)
					}
				}
				prev[j] = cor
			}
		}
		return a, b
	}
	legLen := float32(bipedThigh + bipedShin)

	// A drop of two metres under one foot, within StepDown: deeper than
	// the leg. The pelvis goes down by PelvisDrop and no further, the
	// right foot stays planted, the left leg is stretched straight
	// towards its ground and ends short of it.
	a, b := stand(func(core.Vec3, float32) (float32, core.Vec3, bool) { return -2, up, true },
		func(f *FootIK) { f.StepDown = 3 })
	if got := a.feet.PelvisOffset(); math32.Abs(got+a.feet.PelvisDrop) > 1e-6 {
		t.Errorf("a 2 m drop under one foot: pelvis offset %.4f, want -PelvisDrop = %.2f", got, -a.feet.PelvisDrop)
	}
	if a.legs[1].Contact() != 1 || math32.Abs(a.off(1)) > FootTolerance {
		t.Errorf("the foot on the ground: contact %v, %.4f from the ground", a.legs[1].Contact(), a.off(1))
	}
	hip, foot := a.m.at(bpThighL), a.m.at(bpFootL)
	if d := dist(hip, foot); d > legLen+1e-4 || d < legLen-1e-3 {
		t.Errorf("the leg over the drop is %.4f long, the bones make %.2f", d, legLen)
	}
	if foot.Y > b.m.at(bpFootL).Y-0.3 || foot.Y < -2+bipedAnkle {
		t.Errorf("the foot over the drop is at y %.3f", foot.Y)
	}
	if d := core.V2(foot.X-hip.X, foot.Z-hip.Z).Length(); d > 1e-3 {
		t.Errorf("the leg over the drop points %.4f off straight down", d)
	}
	t.Logf("a 2 m drop under one foot: pelvis %.3f, that foot hangs at y %.3f on a straight leg, the other is %.4f from its ground",
		a.feet.PelvisOffset(), foot.Y, a.off(1))

	// No ground at all under one foot (the query says so), ground below
	// StepDown, ground above StepUp, and answers that are not numbers:
	// that foot keeps the clip's pose and the pelvis ignores it. A normal
	// that is no direction, or too flat to stand on, counts as straight
	// up. With the other foot on flat ground the pose is then the clip's,
	// bit for bit.
	nan := math32.NaN()
	for _, tc := range []struct {
		name     string
		grounded bool
		left     GroundQuery
	}{
		{"none", false, func(core.Vec3, float32) (float32, core.Vec3, bool) { return 0, up, false }},
		{"below StepDown", false, func(core.Vec3, float32) (float32, core.Vec3, bool) { return -0.41, up, true }},
		{"above StepUp", false, func(core.Vec3, float32) (float32, core.Vec3, bool) { return 0.41, up, true }},
		{"NaN", false, func(core.Vec3, float32) (float32, core.Vec3, bool) { return nan, up, true }},
		{"infinite", false, func(core.Vec3, float32) (float32, core.Vec3, bool) { return math32.Inf(-1), up, true }},
		{"NaN normal", true, func(core.Vec3, float32) (float32, core.Vec3, bool) { return 0, core.V3(nan, nan, nan), true }},
		{"no normal", true, func(core.Vec3, float32) (float32, core.Vec3, bool) { return 0, core.Vec3{}, true }},
		{"a wall", true, func(core.Vec3, float32) (float32, core.Vec3, bool) { return 0, core.V3(1, 0.1, 0), true }},
		{"a ceiling", true, func(core.Vec3, float32) (float32, core.Vec3, bool) { return 0, core.V3(0, -1, 0), true }},
	} {
		a, b := stand(tc.left, nil)
		if !sameWorlds(a.m, b.m) {
			t.Errorf("%s under one foot: the pose is %.2g from the clip's", tc.name, worldsApart(a.m, b.m))
		}
		if a.legs[0].Grounded() != tc.grounded || !a.legs[1].Grounded() {
			t.Errorf("%s under one foot: grounded %v and %v", tc.name, a.legs[0].Grounded(), a.legs[1].Grounded())
		}
	}

	// From the drop back to no ground: the corrections go back to the
	// clip at their rates and end on it exactly.
	a, b = stand(func(core.Vec3, float32) (float32, core.Vec3, bool) { return -2, up, true },
		func(f *FootIK) { f.StepDown = 3 })
	a.feet.StepDown = 0.4
	for tick := 0; tick < 60; tick++ {
		was := a.feet.PelvisOffset()
		a.step(0)
		b.step(0)
		finite(t, a.m)
		if d := a.feet.PelvisOffset() - was; d > a.feet.PelvisSpeed*fkDT+1e-6 || d < 0 {
			t.Fatalf("back from the drop: the pelvis moved %.4f in a tick", d)
		}
	}
	if !sameWorlds(a.m, b.m) {
		t.Errorf("back from the drop the pose is %.2g from the clip's", worldsApart(a.m, b.m))
	}

	// A slope steeper than MaxTilt: the foot is turned by MaxTilt, no
	// more, and its sole's middle is still on the ground.
	steep := core.V3(0, 1, -1).Normalize() // 45 degrees
	a, _ = stand(func(p core.Vec3, _ float32) (float32, core.Vec3, bool) { return p.Z, steep, true }, nil)
	if ang := angleBetween(a.footUp(0), up); math32.Abs(ang-a.feet.MaxTilt) > 1e-3 {
		t.Errorf("on a 45 degree slope the foot is turned %.4f rad, MaxTilt is %.2f", ang, a.feet.MaxTilt)
	}
	if s := a.sole(0); math32.Abs(s.Y-s.Z) > 2e-3 {
		t.Errorf("on a 45 degree slope the sole's middle is at height %.4f where the ground is at %.4f", s.Y, s.Z)
	}

	// A transform that cannot be inverted, and one that is not a number:
	// the clip's pose.
	for name, place := range map[string]core.Mat4{
		"flattened": core.Mat4Scale(core.V3(1, 0, 1)),
		"NaN":       core.Mat4Translate(core.V3(nan, 0, 0)),
	} {
		a, b := newFkRun(t, doc, flat, true), newFkRun(t, doc, flat, false)
		a.feet.Ground = func(core.Vec3, float32) (float32, core.Vec3, bool) { return -0.2, up, true }
		for tick := 0; tick < 30; tick++ {
			a.m.IK().SetTransform(place)
			a.feet.Step(fkDT)
			a.st.Step(fkDT)
			b.st.Step(fkDT)
			finite(t, a.m)
		}
		if !sameWorlds(a.m, b.m) {
			t.Errorf("a %s transform: the pose is %.2g from the clip's", name, worldsApart(a.m, b.m))
		}
	}
}

// TestFootIKWeight: Weight 0 takes the corrections back to the clip at
// their rates and leaves its pose bit for bit; Weight 1 brings them back.
// A nil Ground does the same.
func TestFootIKWeight(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	a, b := newFkRun(t, doc, c, true), newFkRun(t, doc, c, false)
	var prev [bpNodes]core.Vec3
	var w fkWorst
	script := fkScript{{30, 1}, {160, 0}} // stops on the stairs
	tick := 0
	run := func(n int) {
		for end := tick + n; tick < end; tick++ {
			w.measure(a, b, script.speed(tick), &prev)
		}
	}
	run(260)
	if a.feet.PelvisOffset() == 0 || sameWorlds(a.m, b.m) {
		t.Fatalf("standing on the stairs the pelvis offset is %v", a.feet.PelvisOffset())
	}
	a.feet.Weight = 0
	run(40)
	if !sameWorlds(a.m, b.m) {
		t.Errorf("at Weight 0 the pose is %.2g from the clip's", worldsApart(a.m, b.m))
	}
	a.feet.Weight = 1
	run(40)
	a.feet.Ground = nil
	run(40)
	if !sameWorlds(a.m, b.m) {
		t.Errorf("with no Ground the pose is %.2g from the clip's", worldsApart(a.m, b.m))
	}
	a.feet.Ground = a.query
	run(60)
	back := newFkRun(t, doc, c, true)
	for i := 0; i < tick; i++ {
		back.step(script.speed(i))
	}
	if d := worldsApart(a.m, back.m); d > 1e-6 {
		t.Errorf("back at Weight 1 the pose is %.2g from that of a run that never left it", d)
	}
	w.checkPops(t, a.feet)
}

// TestFootIKSetup: the joints a placer is given are checked, the first
// pose takes the targets at once (Step makes one if there was none), and
// Remove takes the placer off the rig.
func TestFootIKSetup(t *testing.T) {
	doc := bipedDoc(t)
	m := bipedBare(doc)
	if _, err := NewFootIK(m, "Pelvis", nil); err == nil {
		t.Error("a pelvis the model does not have was accepted")
	}
	onSpine, err := NewFootIK(m, "Spine", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := onSpine.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot"); err == nil {
		t.Error("a leg that does not hang from the pelvis was accepted")
	}
	onSpine.Remove()
	feet, err := NewFootIK(m, "Hips", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := feet.AddLeg("LeftUpLeg", "LeftLeg", "Toe"); err == nil {
		t.Error("a foot the model does not have was accepted")
	}
	if _, err := feet.AddLeg("LeftUpLeg", "LeftFoot", "LeftLeg"); err == nil {
		t.Error("a leg whose joints are out of order was accepted")
	}
	leg, err := feet.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot")
	if err != nil {
		t.Fatal(err)
	}
	if math32.Abs(leg.Height-bipedAnkle) > 1e-6 {
		t.Errorf("in the bind pose AddLeg measured a foot height of %v, the fixture's is %v", leg.Height, bipedAnkle)
	}
	if got := len(m.IK().Goals()); got != 2 || len(feet.Legs()) != 1 || feet.Legs()[0] != leg {
		t.Fatalf("%d goals on the rig, %d legs", got, len(feet.Legs()))
	}
	clip := append([]core.Mat4(nil), m.worlds...)
	feet.Ground = func(core.Vec3, float32) (float32, core.Vec3, bool) { return -0.1, core.Vec3{}, true }
	feet.Step(fkDT)
	if feet.PelvisOffset() != -0.1 || math32.Abs(m.at(bpHips).Y-(clip[bpHips][13]-0.1)) > 1e-6 {
		t.Fatalf("the first Step: pelvis offset %v, hips at %v", feet.PelvisOffset(), m.at(bpHips).Y)
	}
	feet.Remove()
	if got := len(m.IK().Goals()); got != 0 {
		t.Errorf("%d goals on the rig after Remove", got)
	}
	for i := range clip {
		if m.worlds[i] != clip[i] {
			t.Fatalf("after Remove %s is not where the clip has it", doc.Nodes[i].Name)
		}
	}
}

// TestFootIKContact: contact is the clip's foot low and still. In a steady
// walk each foot is in contact for its stance, 60% of the cycle, and not
// while it swings; walking on the spot nothing is still, and with
// ContactSpeed 0 the height alone decides.
func TestFootIKContact(t *testing.T) {
	doc := bipedDoc(t)
	r := newFkRun(t, doc, &fkCourse{}, true)
	for tick := 0; tick < 120; tick++ {
		r.step(1)
	}
	in := 0
	for tick := 0; tick < 120; tick++ {
		r.step(1)
		ph := r.p.Position() // the left foot lands at 0
		for leg := 0; leg < 2; leg++ {
			p := ph + 0.5*float32(leg)
			p -= math32.Floor(p)
			c := r.legs[leg].Contact()
			switch {
			case p > 0.03 && p < bipedStance-0.01:
				if c != 1 {
					t.Fatalf("leg %d at phase %.3f of its cycle (stance): contact %v", leg, p, c)
				}
			case p > bipedStance+0.02 && p < 0.99:
				if c != 0 {
					t.Fatalf("leg %d at phase %.3f of its cycle (swing): contact %v", leg, p, c)
				}
			}
			if c == 1 {
				in++
			}
		}
	}
	if in < 136 || in > 148 {
		t.Errorf("%d foot ticks in contact over two cycles of two feet, the stance is %d", in, int(2*2*60*bipedStance))
	}
	// On the spot: the feet slide under the body.
	spot := func(speed float32) (in int) {
		r := newFkRun(t, doc, &fkCourse{}, true)
		r.feet.ContactSpeed = speed
		r.p.Play("Walk", PlayOpts{Loop: true})
		for tick := 0; tick < 180; tick++ {
			r.feet.Step(fkDT)
			r.p.Advance(fkDT)
			if tick >= 60 && r.legs[0].Contact() == 1 {
				in++
			}
		}
		return in
	}
	// By height and speed only the end of a swing counts, where the foot
	// is low and for a moment still under the body.
	if still, low := spot(0.3), spot(0); still > 6 || low < 70 || low > 82 {
		t.Errorf("walking on the spot: %d ticks in contact by height and speed, %d by height alone (the stance is 72, the band a little more)", still, low)
	}
}

// TestFootIKNoAllocs: a tick of the machine and the feet allocates
// nothing once warm, on the stairs with every correction at work.
func TestFootIKNoAllocs(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	r := newFkRun(t, doc, c, true)
	for tick := 0; tick < 120; tick++ {
		r.step(fkWalk.speed(tick))
	}
	if r.feet.PelvisOffset() == 0 || r.legs[0].Goal().Weight != 1 {
		t.Fatalf("not on the stairs: z %.2f", r.z)
	}
	r.st.Set("speed", 1)
	allocs := testing.AllocsPerRun(200, func() {
		r.z += bipedSpeed * fkDT
		r.setPlace()
		r.feet.Step(fkDT)
		r.st.Step(fkDT)
	})
	if allocs != 0 {
		t.Errorf("a tick with foot placement allocates %v times", allocs)
	}
	if reset := testing.AllocsPerRun(50, func() { r.feet.Reset() }); reset != 0 {
		t.Errorf("Reset allocates %v times", reset)
	}
}

// BenchmarkFootIK is the cost of a character's tick on the acceptance
// course: the clip alone (the machine's Step: sample, write, worlds), and
// with the feet placed (the same with FootIK.Step before it: two ground
// queries, the corrections, the pelvis' subtree shifted and two two-bone
// solves, inside the pose's one hierarchy pass). The difference is what
// foot placement costs per character per tick.
func BenchmarkFootIK(b *testing.B) {
	doc := bipedDoc(b)
	c := fkAcceptCourse(b, doc)
	lap := func(b *testing.B, ik bool) {
		r := newFkRun(b, doc, c, ik)
		r.st.Set("speed", 1)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if r.z += bipedSpeed * fkDT; r.z > 12 {
				r.z = 0 // back to the start of the course, in step
			}
			r.setPlace()
			if ik {
				r.feet.Step(fkDT)
			}
			r.st.Step(fkDT)
		}
	}
	b.Run("clip", func(b *testing.B) { lap(b, false) })
	b.Run("feet", func(b *testing.B) { lap(b, true) })
	// The 60-joint rig of the animation benchmarks, with a pelvis and two
	// legs picked from its joints: the cost does not grow with the rig,
	// only with what hangs from the pelvis (the shift).
	rig := func(b *testing.B, ik bool) {
		m, clips := benchRig(60, 300, false, true, 1)
		p := NewAnimationPlayer(m, clips)
		p.PlayIndex(0, PlayOpts{Loop: true})
		var feet *FootIK
		if ik {
			var err error
			if feet, err = NewFootIKAt(m, 1, func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
				return 0.05 * math32.Sin(p.X+p.Z), core.V3(0, 1, 0.1), true
			}); err != nil {
				b.Fatal(err)
			}
			legs := benchLegs(m, 1)
			if len(legs) < 2 {
				b.Fatalf("the rig has %d legs under joint 1", len(legs))
			}
			for _, l := range legs[:2] {
				leg, err := feet.AddLegAt(l[0], l[1], l[2])
				if err != nil {
					b.Fatal(err)
				}
				leg.Height = 0
			}
			feet.StepUp, feet.StepDown = 1e3, 1e3
			k := m.IK()
			b.Logf("under the pelvis %d of the rig's %d joints, under the two legs %d and %d", k.end[1]-k.at[1], len(m.nodes),
				k.end[legs[0][0]]-k.at[legs[0][0]], k.end[legs[1][0]]-k.at[legs[1][0]])
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if ik {
				feet.Step(fkDT)
			}
			p.Advance(fkDT)
		}
	}
	b.Run("rig60 clip", func(b *testing.B) { rig(b, false) })
	b.Run("rig60 feet", func(b *testing.B) { rig(b, true) })
}

// benchLegs finds chains of three joints below a joint of a bare model,
// each under a different child.
func benchLegs(m *Model, pelvis int) (legs [][3]int) {
	var walk func(n int)
	walk = func(n int) {
		for _, c := range m.nodes[n].Children {
			if len(m.nodes[c].Children) > 0 && len(m.nodes[m.nodes[c].Children[0]].Children) > 0 {
				mid := m.nodes[c].Children[0]
				legs = append(legs, [3]int{c, mid, m.nodes[mid].Children[0]})
				continue
			}
			walk(c)
		}
	}
	walk(pelvis)
	return legs
}

// TestFootIKPoleAtEveryPose: a leg the caller gave a pole is solved at
// every pose, so its knee is on the pole's side where nothing is corrected
// (flat ground, Weight 0, a transform that cannot be inverted) as it is on
// a step, and does not jump there when a correction starts or ends. The
// foot stays the clip's, and the leg without a pole is the clip's bit for
// bit.
func TestFootIKPoleAtEveryPose(t *testing.T) {
	doc := bipedDoc(t)
	flat := &fkCourse{}
	pole := core.V3(0.34, 0, 0.94) // 20 degrees off the plane the clip bends the knee in
	a, p, b := newFkRun(t, doc, flat, true), newFkRun(t, doc, flat, true), newFkRun(t, doc, flat, false)
	for _, r := range []*fkRun{a, p} {
		r.legs[0].Goal().PoleMode, r.legs[0].Goal().Pole = IKPoleDir, pole
	}
	// a stands with its left foot (x > 0) on ground 8 cm down, then is
	// taken off the ground (Weight 0); p stands on flat ground throughout.
	a.feet.Ground = func(q core.Vec3, _ float32) (float32, core.Vec3, bool) {
		if q.X > 0 {
			return -0.08, core.V3(0, 1, 0), true
		}
		return 0, core.V3(0, 1, 0), true
	}
	run := func(n int) {
		for i := 0; i < n; i++ {
			a.step(0)
			p.step(0)
			b.step(0)
		}
	}
	run(60)
	if a.legs[0].Offset() != -0.08 {
		t.Fatalf("on the step the left foot's correction is %v", a.legs[0].Offset())
	}
	a.feet.Weight = 0
	run(60)
	if a.feet.PelvisOffset() != 0 || a.legs[0].Offset() != 0 || a.legs[1].Offset() != 0 {
		t.Fatalf("at Weight 0 the corrections are %v, %v and %v", a.feet.PelvisOffset(), a.legs[0].Offset(), a.legs[1].Offset())
	}
	// Flat ground: the pole's knee, the clip's foot, the other leg untouched.
	if p.legs[0].Goal().Weight != 1 || p.legs[1].Goal().Weight != 0 {
		t.Errorf("on flat ground the goals' weights are %v with a pole and %v without", p.legs[0].Goal().Weight, p.legs[1].Goal().Weight)
	}
	if d := dist(p.m.at(bpShinL), b.m.at(bpShinL)); d < 0.01 {
		t.Errorf("on flat ground the knee with a pole is %.4f from the clip's: the pole is not applied", d)
	}
	if d := dist(p.m.at(bpFootL), b.m.at(bpFootL)); d > 1e-5 {
		t.Errorf("on flat ground the foot of the leg with a pole is %.2g from the clip's", d)
	}
	for _, j := range []int{bpHips, bpSpine, bpHead, bpThighR, bpShinR, bpFootR} {
		if p.m.worlds[j] != b.m.worlds[j] {
			t.Errorf("on flat ground %s is not the clip's bit for bit", doc.Nodes[j].Name)
		}
	}
	// Weight 0: the same pose as on flat ground, so the knee did not go
	// back to the clip's side when the corrections ran out.
	if d := worldsApart(a.m, p.m); d > 1e-5 {
		t.Errorf("at Weight 0 the pose is %.2g from the pose on flat ground with the same pole", d)
	}
	// No inverse: the same again.
	a.m.IK().SetTransform(core.Mat4Scale(core.V3(0, 0, 0)))
	a.feet.Step(fkDT)
	a.st.Step(fkDT)
	p.step(0)
	finite(t, a.m)
	if d := worldsApart(a.m, p.m); d > 1e-5 {
		t.Errorf("under a transform with no inverse the pose is %.2g from the pose on flat ground with the same pole", d)
	}
}

// TestFootIKFieldValues: what a field that is not a number, infinite or
// negative does, for every public field. The pose and everything the
// placer reports stay numbers (Contact from 0 to 1), the ground is never
// asked from a place or over a distance that is not a number or over a
// negative one, and PelvisDrop has the meaning its comment gives each kind
// of value.
func TestFootIKFieldValues(t *testing.T) {
	doc := bipedDoc(t)
	flat := &fkCourse{}
	nan, inf := math32.NaN(), math32.Inf(1)
	up := core.V3(0, 1, 0)
	fields := map[string]func(f *FootIK, l *FootLeg, v float32){
		"Weight":         func(f *FootIK, l *FootLeg, v float32) { f.Weight = v },
		"GroundY":        func(f *FootIK, l *FootLeg, v float32) { f.GroundY = v },
		"ContactHeight":  func(f *FootIK, l *FootLeg, v float32) { f.ContactHeight = v },
		"ContactSpeed":   func(f *FootIK, l *FootLeg, v float32) { f.ContactSpeed = v },
		"StepUp":         func(f *FootIK, l *FootLeg, v float32) { f.StepUp = v },
		"StepDown":       func(f *FootIK, l *FootLeg, v float32) { f.StepDown = v },
		"PelvisDrop":     func(f *FootIK, l *FootLeg, v float32) { f.PelvisDrop = v },
		"FootSpeed":      func(f *FootIK, l *FootLeg, v float32) { f.FootSpeed = v },
		"PelvisSpeed":    func(f *FootIK, l *FootLeg, v float32) { f.PelvisSpeed = v },
		"TiltSpeed":      func(f *FootIK, l *FootLeg, v float32) { f.TiltSpeed = v },
		"MaxTilt":        func(f *FootIK, l *FootLeg, v float32) { f.MaxTilt = v },
		"GroundHold":     func(f *FootIK, l *FootLeg, v float32) { f.GroundHold = v },
		"FootLeg.Height": func(f *FootIK, l *FootLeg, v float32) { l.Height = v },
	}
	for name, set := range fields {
		for _, v := range []float32{nan, inf, -inf, -1, -1e-3, 0} {
			r := newFkRun(t, doc, flat, true)
			var badAsk string
			r.feet.Ground = func(p core.Vec3, down float32) (float32, core.Vec3, bool) {
				if !finite3(p) || !finite32(down) || down < 0 {
					badAsk = fmt.Sprintf("from %v over %v", p, down)
				}
				return 0.05 * math32.Sin(p.X*7+p.Z*5), core.V3(0.1, 1, 0.1), true
			}
			script := fkScript{{10, 1}, {50, 0}}
			for tick := 0; tick < 70; tick++ {
				if tick == 5 {
					set(r.feet, r.legs[0], v)
				}
				r.step(script.speed(tick))
				for j := range r.m.worlds {
					for _, x := range r.m.worlds[j] {
						if !finite32(x) {
							t.Fatalf("%s = %v: %s is not a number at tick %d", name, v, doc.Nodes[j].Name, tick)
						}
					}
				}
				if !finite32(r.feet.PelvisOffset()) {
					t.Fatalf("%s = %v: the pelvis offset is %v at tick %d", name, v, r.feet.PelvisOffset(), tick)
				}
				for leg, l := range r.legs {
					if c := l.Contact(); !(c >= 0 && c <= 1) || !finite32(l.Offset()) {
						t.Fatalf("%s = %v: leg %d has contact %v and offset %v at tick %d", name, v, leg, c, l.Offset(), tick)
					}
				}
				if badAsk != "" {
					t.Fatalf("%s = %v: the ground was asked %s at tick %d", name, v, badAsk, tick)
				}
			}
		}
	}

	// PelvisDrop: ground 0.2 under the left foot (x > 0), the clip's plane
	// under the right. A drop that is not a positive number leaves the
	// pelvis with the higher foot; a drop without limit takes it all the
	// way down with the lower one.
	for _, c := range []struct{ drop, want float32 }{
		{nan, 0}, {-inf, 0}, {-0.5, 0}, {0, 0}, {0.05, -0.05}, {0.35, -0.2}, {inf, -0.2},
	} {
		r := newFkRun(t, doc, flat, true)
		r.feet.Ground = func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
			if p.X > 0 {
				return -0.2, up, true
			}
			return 0, up, true
		}
		r.feet.PelvisDrop = c.drop
		for tick := 0; tick < 30; tick++ {
			r.step(0)
		}
		if got := r.feet.PelvisOffset(); math32.Abs(got-c.want) > 1e-6 {
			t.Errorf("PelvisDrop %v, one foot's ground 0.2 down: the pelvis offset is %v, want %v", c.drop, got, c.want)
		}
		if got := r.legs[0].Offset(); got != -0.2 {
			t.Errorf("PelvisDrop %v: the lower foot's correction is %v, want -0.2", c.drop, got)
		}
	}
	// It is not a limit on the pelvis itself: with the ground further down
	// than PelvisDrop under both feet, the pelvis goes all the way.
	r := newFkRun(t, doc, flat, true)
	r.feet.Ground = func(core.Vec3, float32) (float32, core.Vec3, bool) { return -0.39, up, true }
	for tick := 0; tick < 30; tick++ {
		r.step(0)
	}
	if got := r.feet.PelvisOffset(); got != -0.39 || r.feet.PelvisDrop != 0.35 {
		t.Errorf("ground 0.39 down under both feet, PelvisDrop %v: the pelvis offset is %v, want -0.39", r.feet.PelvisDrop, got)
	}
}

// TestFootIKOnePlacerAPelvis: a pelvis has one placer. A second on the
// same joint is refused and leaves the rig as it was; after Remove the
// pelvis takes a new one, and the removed placer is at its end: AddLeg is
// an error, and Step, Reset and Remove change nothing.
func TestFootIKOnePlacerAPelvis(t *testing.T) {
	doc := bipedDoc(t)
	r := newFkRun(t, doc, &fkCourse{}, true)
	r.feet.Ground = func(core.Vec3, float32) (float32, core.Vec3, bool) { return -0.1, core.Vec3{}, true }
	for i := 0; i < 10; i++ {
		r.step(0)
	}
	rig := r.m.IK()
	if _, err := NewFootIK(r.m, "Hips", nil); err == nil {
		t.Fatal("a second placer on a pelvis that has one was accepted")
	}
	if _, err := NewFootIKAt(r.m, bpHips, nil); err == nil {
		t.Fatal("a second placer on a pelvis that has one was accepted by index")
	}
	if n := len(rig.Goals()); n != 3 {
		t.Fatalf("%d goals on the rig after the refusals, want the placer's 3", n)
	}
	r.step(0)
	if r.feet.PelvisOffset() != -0.1 || math32.Abs(r.clipSole(0)+0.1) > 1e-5 {
		t.Errorf("after the refusals the pelvis offset is %v and the left sole at %v, want -0.1 and -0.1", r.feet.PelvisOffset(), r.clipSole(0))
	}
	// A placer elsewhere on the same model is no second placer of this pelvis.
	other, err := NewFootIK(r.m, "Spine", nil)
	if err != nil {
		t.Fatalf("a placer on another joint was refused: %v", err)
	}
	other.Remove()

	old := r.feet
	old.Remove()
	if n := len(rig.Goals()); n != 0 {
		t.Fatalf("%d goals on the rig after Remove", n)
	}
	clip := append([]core.Mat4(nil), r.m.worlds...)
	if _, err := old.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot"); err == nil {
		t.Error("AddLeg on a removed placer was accepted")
	}
	if _, err := old.AddLegAt(bpThighL, bpShinL, bpFootL); err == nil {
		t.Error("AddLegAt on a removed placer was accepted")
	}
	old.Step(fkDT)
	old.Reset()
	old.Remove()
	if n := len(rig.Goals()); n != 0 || old.PelvisOffset() != 0 || len(old.Legs()) != 0 {
		t.Errorf("a removed placer: %d goals on the rig, pelvis offset %v, %d legs", n, old.PelvisOffset(), len(old.Legs()))
	}
	for i := range clip {
		if r.m.worlds[i] != clip[i] {
			t.Fatalf("Step, Reset or Remove on a removed placer moved %s", doc.Nodes[i].Name)
		}
	}
	if _, err := NewFootIK(r.m, "Hips", nil); err != nil {
		t.Errorf("after Remove a new placer on the pelvis was refused: %v", err)
	}
}

// TestFootIKGoalsAreThePlacers: the goals IKRig.Goals hands out for a
// placer cannot be taken from under it. IKRig.Remove on the pelvis goal
// takes the whole placer off (no leg goal is left on its last target,
// which nailed the feet in model space before), and on a leg's goal takes
// that leg off the placer, which places the other on as before and no
// longer counts the removed one for the pelvis.
func TestFootIKGoalsAreThePlacers(t *testing.T) {
	doc := bipedDoc(t)
	up := core.V3(0, 1, 0)
	// The left foot's ground (x > 0) is 0.2 down, the right's 0.05 down.
	uneven := func(p core.Vec3, _ float32) (float32, core.Vec3, bool) {
		if p.X > 0 {
			return -0.2, up, true
		}
		return -0.05, up, true
	}
	stand := func() (*fkRun, *fkRun) {
		a, b := newFkRun(t, doc, &fkCourse{}, true), newFkRun(t, doc, &fkCourse{}, false)
		a.feet.Ground = uneven
		for i := 0; i < 30; i++ {
			a.step(0)
			b.step(0)
		}
		if a.feet.PelvisOffset() != -0.2 || a.legs[1].Offset() != -0.05 {
			t.Fatalf("standing: pelvis offset %v, right foot %v", a.feet.PelvisOffset(), a.legs[1].Offset())
		}
		return a, b
	}

	// The pelvis goal, by hand.
	a, b := stand()
	rig := a.m.IK()
	var pelvis *IKGoal
	for _, g := range rig.Goals() {
		if j := g.Joints(); len(j) == 1 && j[0] == bpHips {
			pelvis = g
		}
	}
	if pelvis == nil {
		t.Fatal("the placer's pelvis goal is not among the rig's goals")
	}
	// Another model's rig has no say over it.
	bipedBare(doc).IK().Remove(pelvis)
	if n := len(rig.Goals()); n != 3 || len(a.feet.Legs()) != 2 {
		t.Fatalf("Remove on another model's rig left %d goals on this one and %d legs on the placer", n, len(a.feet.Legs()))
	}
	rig.Remove(pelvis)
	if n := len(rig.Goals()); n != 0 || len(a.feet.Legs()) != 0 {
		t.Fatalf("the pelvis goal removed by hand: %d goals left on the rig, %d legs on the placer", n, len(a.feet.Legs()))
	}
	for i := 0; i < 5; i++ {
		a.step(0)
		b.step(0)
		if !sameWorlds(a.m, b.m) {
			t.Fatalf("the pelvis goal removed by hand: %d ticks later the pose is %.2g from the clip's", i+1, worldsApart(a.m, b.m))
		}
	}
	if _, err := a.feet.AddLeg("LeftUpLeg", "LeftLeg", "LeftFoot"); err == nil {
		t.Error("the pelvis goal removed by hand: AddLeg on the placer was accepted")
	}
	rig.Remove(pelvis) // again: nothing
	rig.Remove(nil)

	// A leg's goal, by hand: the left leg, the one the pelvis was down for.
	a, b = stand()
	rig = a.m.IK()
	rig.Remove(a.legs[0].Goal())
	if n := len(rig.Goals()); n != 2 || len(a.feet.Legs()) != 1 || a.feet.Legs()[0] != a.legs[1] {
		t.Fatalf("a leg's goal removed by hand: %d goals on the rig, %d legs on the placer", n, len(a.feet.Legs()))
	}
	for i := 0; i < 30; i++ {
		a.step(0)
		b.step(0)
	}
	if got := a.feet.PelvisOffset(); got != -0.05 {
		t.Errorf("a leg's goal removed by hand: the pelvis offset is %v, want the other foot's -0.05", got)
	}
	if got := a.clipSole(1); math32.Abs(got+0.05) > 1e-5 {
		t.Errorf("a leg's goal removed by hand: the other sole is at %v, want -0.05", got)
	}
	// The removed leg is the clip's, hanging from the pelvis where the
	// other leg has it.
	for _, j := range []int{bpThighL, bpShinL, bpFootL} {
		want := b.m.at(j).Add(core.V3(0, -0.05, 0))
		if d := dist(a.m.at(j), want); d > 1e-5 {
			t.Errorf("a leg's goal removed by hand: %s is %.2g from the clip's under the shifted pelvis", doc.Nodes[j].Name, d)
		}
	}
	a.feet.Remove()
	if n := len(rig.Goals()); n != 0 {
		t.Errorf("%d goals on the rig after Remove", n)
	}
}

// TestFootIKHeldGroundAtAnEdge measures the tolerance's exception that
// GroundHold makes, and holds it to what the documentation says of it. A
// standing character is slid over a riser slower than ContactSpeed, so its
// feet are in contact all the way. A foot keeps the ground of where it
// came down until it is GroundHold from there and only then ramps, so its
// sole is outside the tolerance from the tick it crosses the edge for at
// most GroundHold/speed seconds and a tick, plus the ramp of rise/FootSpeed
// seconds; on every other tick it is within it. A foot that stops within
// GroundHold of the edge stands on one of the two heights and stays there
// (no flicker).
func TestFootIKHeldGroundAtAnEdge(t *testing.T) {
	doc := bipedDoc(t)
	const edgeZ = float32(0.4)
	slide := func(rise, v, back, stopPast float32) (r *fkRun, out, full, late int, held bool) {
		c := &fkCourse{risers: []fkRiser{{edgeZ, rise}}}
		r = newFkRun(t, doc, c, true)
		r.z = edgeZ - 0.1 - back
		r.setPlace()
		f := r.feet
		window := int(math32.Ceil(f.GroundHold/(v*fkDT))) + 1 + int(math32.Ceil(math32.Abs(rise)/(f.FootSpeed*fkDT)))
		crossed := [2]int{-1, -1}
		stopped, level := 0, [2]float32{}
		for tick := 0; tick < 900 && stopped < 120; tick++ {
			if stopPast > 0 && r.sole(0).Z >= edgeZ+stopPast {
				if stopped == 20 { // the ramp is over
					level = [2]float32{r.legs[0].Offset(), r.legs[1].Offset()}
				}
				stopped++
			} else {
				r.z += v * fkDT
			}
			r.setPlace()
			r.feet.Step(fkDT)
			r.st.Step(fkDT)
			for leg := 0; leg < 2; leg++ {
				if r.legs[leg].Contact() != 1 {
					t.Fatalf("rise %v at %v/s, tick %d: foot %d slid out of contact (%v)", rise, v, tick, leg, r.legs[leg].Contact())
				}
				if crossed[leg] < 0 && r.sole(leg).Z >= edgeZ {
					crossed[leg] = tick
				}
				off := math32.Abs(r.off(leg))
				if stopped > 20 {
					if r.legs[leg].Offset() != level[leg] {
						t.Fatalf("rise %v, stopped %v past the edge: foot %d's correction went from %v to %v while it stood", rise, stopPast, leg, level[leg], r.legs[leg].Offset())
					}
					if off > FootTolerance && math32.Abs(off-math32.Abs(rise)) > FootTolerance {
						t.Fatalf("rise %v, stopped %v past the edge: foot %d stands %.4f from the ground, on neither height", rise, stopPast, leg, off)
					}
					held = held || off > FootTolerance
					continue
				}
				if off <= FootTolerance {
					continue
				}
				out++
				if off > math32.Abs(rise)-1e-3 {
					full++
				}
				if stopPast == 0 && (crossed[leg] < 0 || tick >= crossed[leg]+window) {
					late++
					t.Errorf("rise %v at %v/s: foot %d is %.4f from the ground at tick %d; it crossed the edge at tick %d and the exception is %d ticks", rise, v, leg, off, tick, crossed[leg], window)
				}
			}
			if stopPast == 0 && r.sole(0).Z > edgeZ+0.15 {
				break
			}
		}
		if crossed[0] < 0 || crossed[1] < 0 {
			t.Fatalf("rise %v at %v/s: the feet never crossed the edge", rise, v)
		}
		return r, out / 2, full / 2, late, held
	}
	// The start is moved back a millimetre at a time, so the edge falls
	// anywhere between the places a foot's ground is held from.
	for _, rise := range []float32{0.10, -0.10} {
		for _, v := range []float32{0.25, 0.1, 0.02} {
			var out, full, hold, ramp int
			for mm := 0; mm < 12; mm++ {
				r, o, fl, _, _ := slide(rise, v, float32(mm)*1e-3, 0)
				out, full = max(out, o), max(full, fl)
				hold = int(math32.Ceil(r.feet.GroundHold/(v*fkDT))) + 1
				ramp = int(math32.Ceil(math32.Abs(rise) / (r.feet.FootSpeed * fkDT)))
			}
			t.Logf("a contact foot slid at %.2f/s over a riser of %+.2f: outside the tolerance for at most %d ticks, the whole rise out for %d (the hold allows %d, the ramp %d)", v, rise, out, full, hold, ramp)
			if out == 0 {
				t.Errorf("rise %v at %v/s: the foot was never outside the tolerance: the slide asked nothing", rise, v)
			}
		}
	}
	// Stopped a few millimetres past the edge: on one height or the other,
	// and still.
	var onOld, places int
	for back := 0; back < 3; back++ {
		for mm := 1; mm <= 9; mm += 2 {
			places++
			if _, _, _, _, held := slide(0.10, 0.02, float32(back)*4e-3, float32(mm)*1e-3); held {
				onOld++
			}
		}
	}
	t.Logf("stopped 1 to 9 mm past a riser of 0.10: in %d of %d places the foot stands on the height it came from, for as long as it stands", onOld, places)

	// The contact band is one-sided: a clip that holds a sole under its own
	// plane is in contact, and placed that far under the ground.
	r := newFkRun(t, doc, &fkCourse{}, true)
	r.feet.GroundY = 0.03
	for tick := 0; tick < 30; tick++ {
		r.step(0)
	}
	t.Logf("a clip that holds the soles 0.03 under its plane: contact %v, the sole %.4f from the ground", r.legs[0].Contact(), r.off(0))
}

// TestFootIKResetForgetsTheOldPlace: the camera cut that moves the
// character. After a teleport and Reset nothing of the old place is left
// in the placer: not the corrections, not the ground normal the feet
// followed, not a planted foot's held ground, not the foot's speed (the
// teleport's distance is not read as a foot that moved). From the first
// pose on, through the walk up the slope, a stop on it and a start, the
// poses and what the placer reports are bit for bit those of a character
// whose placer was made at the new place at that tick, so there is no
// slide from the old place over the frames after the cut.
func TestFootIKResetForgetsTheOldPlace(t *testing.T) {
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)
	const at = 160 // ticks: on the stairs, mid stride
	walkTo := func(ik bool) *fkRun {
		r := newFkRun(t, doc, c, ik)
		for tick := 0; tick < at; tick++ {
			r.step(fkWalk.speed(tick))
		}
		return r
	}
	dest := c.slopes[0].z0 + 1.1

	// The placer that has been somewhere: corrections at work, a planted
	// foot holding its ground, level treads under it where the slope leans.
	r := walkTo(true)
	planted := -1
	for leg, l := range r.legs {
		if l.Contact() == 1 && l.kept.held {
			planted = leg
		}
	}
	if r.feet.PelvisOffset() == 0 || planted < 0 || r.legs[0].now.n != core.V3(0, 1, 0) {
		t.Fatalf("before the teleport: pelvis offset %v, planted foot %d, normal %v", r.feet.PelvisOffset(), planted, r.legs[0].now.n)
	}
	r.z = dest
	r.setPlace()
	r.feet.Reset()

	// The one that starts there: the same clip state, no placer until now.
	fresh := walkTo(false)
	fresh.z = dest
	feet, err := NewFootIK(fresh.m, "Hips", fresh.query)
	if err != nil {
		t.Fatal(err)
	}
	fresh.feet = feet
	for i, names := range fkLegNames {
		if fresh.legs[i], err = feet.AddLeg(names[0], names[1], names[2]); err != nil {
			t.Fatal(err)
		}
		fresh.legs[i].Height = bipedAnkle // added mid stride, where a foot is in the air
	}
	fresh.setPlace()
	fresh.m.IK().Solve()

	same := func(when string) {
		t.Helper()
		if !sameWorlds(r.m, fresh.m) {
			t.Fatalf("%s: the pose is %.2g from that of a placer that started at the new place", when, worldsApart(r.m, fresh.m))
		}
		if a, b := r.feet.PelvisOffset(), fresh.feet.PelvisOffset(); a != b {
			t.Fatalf("%s: pelvis offset %v, a placer that started there has %v", when, a, b)
		}
		for leg := 0; leg < 2; leg++ {
			a, b := r.legs[leg], fresh.legs[leg]
			if a.Offset() != b.Offset() || a.Contact() != b.Contact() || a.Grounded() != b.Grounded() || a.now != b.now {
				t.Fatalf("%s, leg %d: offset %v contact %v grounded %v state %+v; a placer that started there has %v, %v, %v, %+v",
					when, leg, a.Offset(), a.Contact(), a.Grounded(), a.now, b.Offset(), b.Contact(), b.Grounded(), b.now)
			}
		}
	}
	same("at the Reset")
	if r.legs[0].now.n == core.V3(0, 1, 0) || r.feet.PelvisOffset() == 0 {
		t.Fatalf("the slope asks nothing: normal %v, pelvis offset %v", r.legs[0].now.n, r.feet.PelvisOffset())
	}
	script := fkScript{{0, 1}, {100, 0}, {170, 1}}
	contacts := 0
	for tick := 0; tick < 260; tick++ {
		r.step(script.speed(tick))
		fresh.step(script.speed(tick))
		same(fmt.Sprintf("%d ticks after the Reset (%s)", tick+1, r.st.State()))
		for leg := 0; leg < 2; leg++ {
			if r.legs[leg].Contact() == 1 {
				contacts++
				if off := math32.Abs(r.off(leg)); off > FootTolerance {
					t.Fatalf("%d ticks after the Reset: foot %d in contact is %.4f from the slope", tick+1, leg, off)
				}
			}
		}
	}
	if contacts < 150 {
		t.Errorf("only %d contact foot ticks after the Reset", contacts)
	}
}
