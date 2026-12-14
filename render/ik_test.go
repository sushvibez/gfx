package render

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// The IK solvers on bare models (no meshes, so no device): the arm below,
// a six-joint chain, and the 60-joint rig of the animation benchmarks.

func ikNode(name string, t core.Vec3, r core.Quat, s core.Vec3, children ...int) gltf.Node {
	n := gltf.Node{Name: name, Mesh: -1, Skin: -1, T: t, R: r, S: s, HasTRS: true, Children: children}
	n.RecomputeLocal()
	return n
}

var one3 = core.V3(1, 1, 1)

// Node indices of ikArm.
const (
	armRoot = iota
	armSpine
	armHead
	armShoulder
	armElbow
	armHand
	armFinger
)

// ikArm is a body with a spine, a head and one arm whose bones lie along no
// principal axis: the shoulder and the elbow are both turned, the elbow bent
// by about 40 degrees.
func ikArm(rootScale core.Vec3) *Model {
	tilt := core.QuatAxisAngle(core.V3(0.3, 1, 0.2), 0.7)
	bend := core.QuatAxisAngle(core.V3(0.1, 0.2, 1), 0.7)
	nodes := []gltf.Node{
		armRoot:     ikNode("Root", core.V3(0.2, 0, -0.1), core.QuatAxisAngle(core.V3(0, 1, 0), 0.3), rootScale, armSpine),
		armSpine:    ikNode("Spine", core.V3(0, 1, 0), core.QuatIdentity(), one3, armHead, armShoulder),
		armHead:     ikNode("Head", core.V3(0, 0.5, 0), core.QuatIdentity(), one3),
		armShoulder: ikNode("Shoulder", core.V3(0.2, 0.3, 0), tilt, one3, armElbow),
		armElbow:    ikNode("Elbow", core.V3(0.5, 0.1, 0.05), bend, one3, armHand),
		armHand:     ikNode("Hand", core.V3(0.45, -0.05, 0.1), core.QuatIdentity(), one3, armFinger),
		armFinger:   ikNode("Finger", core.V3(0.1, 0.02, 0), core.QuatIdentity(), one3),
	}
	m := &Model{nodes: nodes, roots: []int{armRoot}}
	m.updateWorlds()
	return m
}

func (m *Model) at(i int) core.Vec3 { return matPos(m.worlds[i]) }

func dist(a, b core.Vec3) float32 { return a.Sub(b).Length() }

func finite(t *testing.T, m *Model) {
	t.Helper()
	for i, w := range m.worlds {
		for _, v := range w {
			if math32.IsNaN(v) || math32.IsInf(v, 0) {
				t.Fatalf("node %d (%s): world matrix %v", i, m.nodes[i].Name, w)
			}
		}
	}
}

func mustGoal(t *testing.T) func(g *IKGoal, err error) *IKGoal {
	return func(g *IKGoal, err error) *IKGoal {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
}

// A reachable target is reached, the bones keep their lengths and what
// hangs off the hand comes along rigidly.
func TestIKTwoBoneReach(t *testing.T) {
	for _, scale := range []core.Vec3{one3, core.V3(1, 2, 0.5)} {
		m := ikArm(scale)
		sh, el, hand, finger := m.at(armShoulder), m.at(armElbow), m.at(armHand), m.at(armFinger)
		la, lb, lf := dist(sh, el), dist(el, hand), dist(hand, finger)
		g := mustGoal(t)(m.IK().AddTwoBone("Shoulder", "Elbow", "Hand"))
		for i, off := range []core.Vec3{
			core.V3(0.5, 0.2, 0.1), core.V3(-0.3, 0.4, 0.5), core.V3(0, -0.8, 0.1),
			core.V3(0.1, 0.1, -0.6), core.V3(-0.2, -0.2, -0.2), core.V3(0, 0, 0.99),
		} {
			g.Target = sh.Add(off.Scale((la + lb) / 1.2))
			if d := dist(g.Target, sh); d > la+lb || d < math32.Abs(la-lb) {
				t.Fatalf("target %d is not reachable: %.3f of %.3f", i, d, la+lb)
			}
			m.IK().Solve()
			finite(t, m)
			if d := dist(m.at(armHand), g.Target); d > 1e-3*lb {
				t.Errorf("scale %v target %d: the hand is %.2g from it (lower bone %.3f)", scale, i, d, lb)
			}
			if m.at(armShoulder) != sh {
				t.Errorf("the shoulder moved")
			}
			for _, b := range []struct {
				name     string
				from, to int
				want     float32
			}{{"upper", armShoulder, armElbow, la}, {"lower", armElbow, armHand, lb}, {"finger", armHand, armFinger, lf}} {
				if got := dist(m.at(b.from), m.at(b.to)); math32.Abs(got-b.want) > 1e-4*b.want {
					t.Errorf("scale %v target %d: %s bone is %.5f long, was %.5f", scale, i, b.name, got, b.want)
				}
			}
			if g.Sampled() != hand {
				t.Errorf("Sampled %v, the clip's hand is at %v", g.Sampled(), hand)
			}
		}
		// The head is not below the shoulder: it stays where it was.
		m2 := ikArm(scale)
		if m.worlds[armHead] != m2.worlds[armHead] || m.worlds[armSpine] != m2.worlds[armSpine] {
			t.Errorf("the goal moved joints outside its chain's subtree")
		}
	}
}

// A target out of reach: the arm straightens towards it, with no NaN; with
// a soft zone it eases there and never bends back.
func TestIKTwoBoneUnreachable(t *testing.T) {
	m := ikArm(one3)
	sh := m.at(armShoulder)
	la, lb := dist(sh, m.at(armElbow)), dist(m.at(armElbow), m.at(armHand))
	g := mustGoal(t)(m.IK().AddTwoBone("Shoulder", "Elbow", "Hand"))
	for _, far := range []float32{1.0001, 1.5, 10, 1e6, 1e30} {
		dir := core.V3(0.3, -0.5, 0.8).Normalize()
		g.Target = sh.Add(dir.Scale((la + lb) * far))
		m.IK().Solve()
		finite(t, m)
		want := sh.Add(dir.Scale(la + lb))
		if d := dist(m.at(armHand), want); d > 2e-3*(la+lb) {
			t.Errorf("target at %g reaches: the hand is %.3g from full extension towards it", far, d)
		}
		if d := dist(m.at(armElbow), sh.Add(dir.Scale(la))); d > 2e-2*la {
			t.Errorf("target at %g reaches: the elbow is %.3g off the line", far, d)
		}
	}
	// On the shoulder itself, and with nothing to solve.
	g.Target = sh
	m.IK().Solve()
	finite(t, m)
	if got := dist(m.at(armElbow), m.at(armHand)); math32.Abs(got-lb) > 1e-4 {
		t.Errorf("target on the root: lower bone %.5f long, was %.5f", got, lb)
	}
	// Soft: the reach grows with the target's distance and stays short of
	// the full length until the target is far.
	g.Soft = 0.1
	prev := float32(0)
	for _, far := range []float32{0.5, 0.85, 0.95, 1, 1.05, 1.2, 2} {
		dir := core.V3(0.3, -0.5, 0.8).Normalize()
		g.Target = sh.Add(dir.Scale((la + lb) * far))
		m.IK().Solve()
		finite(t, m)
		reach := dist(m.at(armHand), sh) / (la + lb)
		if reach <= prev || reach > 1+1e-5 {
			t.Errorf("soft reach %.4f for a target at %.2f, after %.4f", reach, far, prev)
		}
		if far <= 0.85 && math32.Abs(reach-far) > 1e-3 {
			t.Errorf("soft reach %.4f for a target at %.2f: inside the free range it is exact", reach, far)
		}
		if far >= 0.95 && far <= 1.2 && reach > 0.9999 {
			t.Errorf("soft reach %.5f for a target at %.2f: fully extended already", reach, far)
		}
		prev = reach
	}
}

// The pole picks the side of the elbow.
func TestIKTwoBonePole(t *testing.T) {
	m := ikArm(one3)
	sh := m.at(armShoulder)
	la, lb := dist(sh, m.at(armElbow)), dist(m.at(armElbow), m.at(armHand))
	g := mustGoal(t)(m.IK().AddTwoBone("Shoulder", "Elbow", "Hand"))
	g.Target = sh.Add(core.V3(0.7*(la+lb), 0, 0))
	side := func() float32 {
		m.IK().Solve()
		finite(t, m)
		if d := dist(m.at(armHand), g.Target); d > 1e-3*lb {
			t.Errorf("the hand is %.2g from the target", d)
		}
		return m.at(armElbow).Z - sh.Z
	}
	g.PoleMode, g.Pole = IKPoleDir, core.V3(0, 0, 1)
	front := side()
	g.Pole = core.V3(0, 0, -1)
	back := side()
	if !(front > 0.1*la) || !(back < -0.1*la) || math32.Abs(front+back) > 1e-4 {
		t.Errorf("elbow at z %+.3f with the pole in front, %+.3f with it behind", front, back)
	}
	// The same as a point, and a point along the limb falls back to the
	// clip's side without a NaN.
	g.PoleMode, g.Pole = IKPolePoint, sh.Add(core.V3(0.3, 0, 5))
	if z := side(); math32.Abs(z-front) > 1e-3 {
		t.Errorf("elbow at z %+.3f with a pole point in front, %+.3f with the direction", z, front)
	}
	g.PoleMode, g.Pole = IKPoleDir, core.V3(1, 0, 0)
	side()
	// With the elbow's hinge kept: the lower bone's turn relative to the
	// upper one is about the normal of the plane the limb bends in, so the
	// clip's plane normal, carried by the upper bone, is the new normal.
	g.PoleMode, g.Pole = IKPoleDir, core.V3(0, 1, 0.4)
	rest := ikArm(one3)
	n0 := rest.at(armElbow).Sub(sh).Cross(rest.at(armHand).Sub(rest.at(armElbow))).Normalize()
	side()
	n1 := m.at(armElbow).Sub(sh).Cross(m.at(armHand).Sub(m.at(armElbow))).Normalize()
	inv, _ := rest.worlds[armShoulder].Inverse()
	carried := m.worlds[armShoulder].MulDir(inv.MulDir(n0)).Normalize()
	if carried.Dot(n1) < 0.9999 {
		t.Errorf("the upper bone carries the bend plane's normal to %v, the limb bends about %v", carried, n1)
	}
}

// The end joint: with the lower bone, kept, or turned to a rotation.
func TestIKTwoBoneEnd(t *testing.T) {
	rest := ikArm(one3)
	m := ikArm(one3)
	g := mustGoal(t)(m.IK().AddTwoBone("Shoulder", "Elbow", "Hand"))
	g.Target = m.at(armShoulder).Add(core.V3(0.2, -0.5, 0.3))
	g.End = IKEndKeep
	m.IK().Solve()
	for i := 0; i < 11; i++ {
		if math32.Abs(m.worlds[armHand][i]-rest.worlds[armHand][i]) > 1e-5 {
			t.Fatalf("kept hand: axes %v, the clip's %v", m.worlds[armHand], rest.worlds[armHand])
		}
	}
	want := core.QuatAxisAngle(core.V3(1, 2, 3), 1.1)
	g.End, g.Rotation = IKEndTarget, want
	m.IK().Solve()
	got := quatFromBasis(m.worlds[armHand])
	if d := math32.Abs(got.X*want.X + got.Y*want.Y + got.Z*want.Z + got.W*want.W); d < 0.99999 {
		t.Errorf("hand rotation %v, want %v", got, want)
	}
	if d := dist(m.at(armHand), g.Target); d > 1e-3 {
		t.Errorf("the hand is %.2g from the target", d)
	}
	if d := dist(m.at(armHand), m.at(armFinger)); math32.Abs(d-dist(rest.at(armHand), rest.at(armFinger))) > 1e-5 {
		t.Errorf("the finger is %.5f from the hand", d)
	}
}

// Weight 0 is the clip's pose bit for bit, weight 0.5 lies between the
// clip's pose and the solved one, and the same inputs give the same bits.
func TestIKWeight(t *testing.T) {
	plain, clips := benchRig(60, 300, false, true, 1)
	rigged, _ := benchRig(60, 300, false, true, 1)
	again, _ := benchRig(60, 300, false, true, 1)
	pp, pr, pa := NewAnimationPlayer(plain, clips), NewAnimationPlayer(rigged, clips), NewAnimationPlayer(again, clips)
	goals := func(m *Model) (reach, chain, aim *IKGoal) {
		k := m.IK()
		reach = mustGoal(t)(k.AddTwoBoneAt(11, 12, 13))
		chain = mustGoal(t)(k.AddChainAt(16, 17, 18, 19))
		aim = mustGoal(t)(k.AddAimAt(5))
		reach.PoleMode, reach.Pole = IKPoleDir, core.V3(0, 0, 1)
		aim.Up = core.V3(0, 1, 0)
		return
	}
	reach, chain, aim := goals(rigged)
	r2, c2, a2 := goals(again)
	for _, p := range []*AnimationPlayer{pp, pr, pa} {
		p.PlayIndex(0, PlayOpts{Loop: true})
	}
	set := func(w float32, target core.Vec3) {
		for _, g := range []*IKGoal{reach, chain, aim, r2, c2, a2} {
			g.Weight, g.Target = w, target
		}
	}
	for f := 0; f < 40; f++ {
		target := core.V3(0.4*math32.Sin(float32(f)*0.2), 1+0.3*math32.Cos(float32(f)*0.13), 0.5)
		set(0, target)
		pp.Advance(1.0 / 30)
		pr.Advance(1.0 / 30)
		pa.Advance(1.0 / 30)
		for i := range plain.worlds {
			if plain.worlds[i] != rigged.worlds[i] {
				t.Fatalf("frame %d: weight 0 changed node %d: %v, without IK %v", f, i, rigged.worlds[i], plain.worlds[i])
			}
		}
		clip := plain.at(13)
		set(1, target)
		rigged.IK().Solve()
		again.IK().Solve()
		finite(t, rigged)
		full := rigged.at(13)
		for i := range rigged.worlds {
			if again.worlds[i] != rigged.worlds[i] {
				t.Fatalf("frame %d: two solves of the same pose differ at node %d", f, i)
			}
		}
		set(0.5, target)
		rigged.IK().Solve()
		again.IK().Solve()
		half := rigged.at(13)
		if span := dist(clip, full); span > 1e-3 {
			if a, b := dist(clip, half), dist(half, full); !(a < span && b < span && a > 0.1*span && b > 0.1*span) {
				t.Errorf("frame %d: at weight 0.5 the end is %.3f from the clip's and %.3f from the solved, which are %.3f apart", f, a, b, span)
			}
		}
		for i := range rigged.nodes {
			if rigged.nodes[i].Local != plain.nodes[i].Local {
				t.Fatalf("frame %d: the solve wrote node %d's local", f, i)
			}
		}
	}
}

// ikChain6 is six joints in a zigzag, a leaf on the end.
func ikChain6() *Model {
	nodes := make([]gltf.Node, 7)
	for i := range nodes {
		tr := core.V3(0.3, 0.1+0.02*float32(i), 0.05*float32(i%2))
		rot := core.QuatAxisAngle(core.V3(0.2, 0.3, 1), 0.5-0.25*float32(i%3))
		if i == 0 {
			tr = core.V3(0.1, 0.2, 0)
		}
		var kids []int
		if i < len(nodes)-1 {
			kids = []int{i + 1}
		}
		nodes[i] = ikNode("J"+string(rune('0'+i)), tr, rot, one3, kids...)
	}
	m := &Model{nodes: nodes, roots: []int{0}}
	m.updateWorlds()
	return m
}

// FABRIK on a six-joint chain: it converges within the tolerance in the
// iterations it has, keeps every bone's length, and straightens towards a
// target out of reach.
func TestIKChain(t *testing.T) {
	rest := ikChain6()
	m := ikChain6()
	g := mustGoal(t)(m.IK().AddChain("J0", "J1", "J2", "J3", "J4", "J5"))
	var lens [6]float32
	var total float32
	for i := 0; i < 5; i++ {
		lens[i] = dist(rest.at(i), rest.at(i+1))
		total += lens[i]
	}
	lens[5] = dist(rest.at(5), rest.at(6))
	root := rest.at(0)
	check := func(name string) {
		t.Helper()
		finite(t, m)
		for i := 0; i < 6; i++ {
			if got := dist(m.at(i), m.at(i+1)); math32.Abs(got-lens[i]) > 1e-4*lens[i] {
				t.Errorf("%s: bone %d is %.5f long, was %.5f", name, i, got, lens[i])
			}
		}
		if m.at(0) != root {
			t.Errorf("%s: the root moved", name)
		}
	}
	g.Tolerance, g.Iterations = 1e-3*total, 32
	for i, off := range []core.Vec3{
		core.V3(0.6, 0.2, 0.1), core.V3(-0.4, 0.5, 0.3), core.V3(0.1, -0.7, -0.2),
		core.V3(0.05, 0.1, 0.02), core.V3(-0.3, -0.3, 0.6), core.V3(0, 0.9, 0),
	} {
		g.Target = root.Add(off.Scale(total))
		m.IK().Solve()
		check("reachable")
		if d := dist(m.at(5), g.Target); d > g.Tolerance*1.01 {
			t.Errorf("target %d: the end is %.4f from it, tolerance %.4f", i, d, g.Tolerance)
		}
	}
	// One iteration does not get there, and is still a chain.
	g.Iterations, g.Tolerance = 1, 0
	g.Target = root.Add(core.V3(-0.4, 0.5, 0.3).Scale(total))
	m.IK().Solve()
	check("one iteration")
	// Out of reach.
	g.Iterations = 0
	dir := core.V3(-0.5, 0.2, 0.7).Normalize()
	g.Target = root.Add(dir.Scale(3 * total))
	m.IK().Solve()
	check("out of reach")
	if d := dist(m.at(5), root.Add(dir.Scale(total))); d > 1e-3*total {
		t.Errorf("out of reach: the end is %.4f from full extension towards the target", d)
	}
	if _, err := m.IK().AddChain("J0"); err == nil {
		t.Errorf("a chain of one joint was accepted")
	}
}

// The aim points the axis at the target, no further than the clamp, and
// the up vector takes the roll.
func TestIKAim(t *testing.T) {
	rest := ikArm(one3)
	m := ikArm(one3)
	g := mustGoal(t)(m.IK().AddAim("Head"))
	head := rest.at(armHead)
	axis := core.V3(0.2, 0.1, 1).Normalize()
	g.Axis = axis
	fwd0 := rest.worlds[armHead].MulDir(axis).Normalize()
	fwd := func() core.Vec3 { return m.worlds[armHead].MulDir(axis).Normalize() }
	angle := func(a, b core.Vec3) float32 { return math32.Acos(min(max(a.Dot(b), -1), 1)) }
	for i, off := range []core.Vec3{core.V3(1, 0.2, 0.3), core.V3(-1, 1, 0), core.V3(0, -1, -1), fwd0.Neg()} {
		g.Target = head.Add(off)
		g.MaxAngle = 0
		m.IK().Solve()
		finite(t, m)
		if a := angle(fwd(), off.Normalize()); a > 2e-3 {
			t.Errorf("target %d: the axis is %.4f rad off the target", i, a)
		}
		if m.at(armHead) != head {
			t.Errorf("the aimed joint moved")
		}
		open := angle(fwd0, off.Normalize())
		for _, limit := range []float32{0.2, 0.9} {
			g.MaxAngle = limit
			m.IK().Solve()
			turned := angle(fwd0, fwd())
			if open > limit {
				if math32.Abs(turned-limit) > 2e-3 {
					t.Errorf("target %d at %.2f rad, clamp %.2f: turned %.4f", i, open, limit, turned)
				}
				// Towards the target, not just anywhere on the cone.
				if open < 3.1 && angle(fwd(), off.Normalize()) > open-limit+2e-3 {
					t.Errorf("target %d: the clamped aim is not on the arc to the target", i)
				}
			} else if math32.Abs(turned-open) > 2e-3 {
				t.Errorf("target %d at %.2f rad, clamp %.2f: turned %.4f", i, open, limit, turned)
			}
		}
	}
	// Up: the joint's up axis lies in the plane of the aim and Up, on Up's side.
	g.MaxAngle, g.Target = 0, head.Add(core.V3(1, 0.3, -0.4))
	for _, up := range []core.Vec3{core.V3(0, 1, 0), core.V3(1, 0, 1), core.V3(0, -1, 0.2)} {
		g.Up, g.UpAxis = up, core.V3(0, 1, 0)
		m.IK().Solve()
		f := fwd()
		if a := angle(f, g.Target.Sub(head).Normalize()); a > 2e-3 {
			t.Errorf("up %v: the axis is %.4f rad off the target", up, a)
		}
		have, _ := across(m.worlds[armHead].MulDir(g.UpAxis), f)
		want, _ := across(up, f)
		if have.Dot(want) < 0.9999 {
			t.Errorf("up %v: the up axis across the aim is %v, want %v", up, have, want)
		}
	}
}

// Goals compose in hierarchy order whatever order they were added in: the
// spine's aim is solved first and the hand, which hangs off the spine,
// still reaches its target.
func TestIKCompose(t *testing.T) {
	rest := ikArm(one3)
	m := ikArm(one3)
	k := m.IK()
	reach := mustGoal(t)(k.AddTwoBone("Shoulder", "Elbow", "Hand"))
	look := mustGoal(t)(k.AddAim("Head"))
	aim := mustGoal(t)(k.AddAim("Spine"))
	if gs := k.Goals(); len(gs) != 3 || gs[0] != aim || gs[1] != reach || gs[2] != look {
		t.Fatalf("goals are not in hierarchy order")
	}
	aim.Axis, aim.Target = core.V3(0, 1, 0), rest.at(armSpine).Add(core.V3(0.5, 1, 0.2))
	reach.Target = rest.at(armSpine).Add(core.V3(0.6, 0.5, 0.4))
	look.Target = core.V3(3, 1, 3)
	k.Solve()
	finite(t, m)
	up := m.worlds[armSpine].MulDir(core.V3(0, 1, 0)).Normalize()
	if up.Dot(core.V3(0.5, 1, 0.2).Normalize()) < 0.99999 {
		t.Errorf("the spine points along %v", up)
	}
	if m.at(armShoulder) == rest.at(armShoulder) {
		t.Errorf("the spine's aim did not move the shoulder")
	}
	if d := dist(m.at(armHand), reach.Target); d > 1e-3 {
		t.Errorf("the hand is %.3g from its target after the spine's aim", d)
	}
	if f := m.worlds[armHead].MulDir(core.V3(0, 0, 1)).Normalize(); f.Dot(look.Target.Sub(m.at(armHead)).Normalize()) < 0.99999 {
		t.Errorf("the head looks along %v", f)
	}
	// Removing the reach leaves the hand where the aimed spine carries it.
	k.Remove(reach)
	k.Solve()
	if d := dist(m.at(armHand), reach.Target); d < 1e-2 {
		t.Errorf("a removed goal is still solved")
	}
	if _, err := k.AddTwoBone("Shoulder", "Hand", "Elbow"); err == nil {
		t.Errorf("a chain against the hierarchy was accepted")
	}
	if _, err := k.AddAim("Tail"); err == nil {
		t.Errorf("an unknown joint was accepted")
	}
}

// A world-space goal lands on its target once the model's transform is
// applied, for a transform that turns, moves and scales.
func TestIKWorldSpace(t *testing.T) {
	m := ikArm(one3)
	k := m.IK()
	place := core.Mat4Translate(core.V3(4, -1, 2)).Mul(core.Mat4RotateY(1.1)).Mul(core.Mat4RotateX(0.3)).Mul(core.Mat4Scale(core.V3(2.5, 2.5, 2.5)))
	g := mustGoal(t)(k.AddTwoBone("Shoulder", "Elbow", "Hand"))
	g.Space = IKWorld
	g.Target = place.MulPoint(m.at(armShoulder).Add(core.V3(0.3, -0.4, 0.5)))
	g.PoleMode, g.Pole = IKPoleDir, core.V3(0, 1, 0)
	g.End, g.Rotation = IKEndTarget, core.QuatAxisAngle(core.V3(0, 1, 0), 0.4)
	k.SetTransform(place)
	k.Solve()
	finite(t, m)
	if d := dist(place.MulPoint(m.at(armHand)), g.Target); d > 2e-3 {
		t.Errorf("the hand is %.3g from the world-space target", d)
	}
	sh, el, hand := place.MulPoint(m.at(armShoulder)), place.MulPoint(m.at(armElbow)), place.MulPoint(m.at(armHand))
	if n, ok := across(el.Sub(sh), hand.Sub(sh).Normalize()); !ok || n.Y < 0.1 {
		t.Errorf("the elbow is not on the world-space pole's side: %v", n)
	}
	got := quatFromBasis(place.Mul(m.worlds[armHand]))
	if d := math32.Abs(got.X*g.Rotation.X + got.Y*g.Rotation.Y + got.Z*g.Rotation.Z + got.W*g.Rotation.W); d < 0.9999 {
		t.Errorf("hand rotation in world space %v, want %v", got, g.Rotation)
	}
	// A transform with no inverse leaves the goal unsolved, not broken.
	rest := ikArm(one3)
	k.SetTransform(core.Mat4Scale(core.V3(1, 0, 1)))
	k.Solve()
	if m.worlds[armHand] != rest.worlds[armHand] {
		t.Errorf("a world-space goal was solved through a singular transform")
	}
}

// Foot placement on the 60-joint rig while its clip plays: a leg (11, 12,
// 13, with 14 as the toe) whose foot is kept above a floor by a goal that
// is given the clip's foot, lifted, after each Advance.
func TestIKFootPlacement(t *testing.T) {
	m, clips := benchRig(60, 300, false, true, 1)
	p := NewAnimationPlayer(m, clips)
	p.PlayIndex(0, PlayOpts{Loop: true})
	k := m.IK()
	foot := mustGoal(t)(k.AddTwoBoneAt(11, 12, 13))
	foot.End = IKEndKeep
	foot.PoleMode, foot.Pole = IKPoleDir, core.V3(0, 0, 1)
	// The floor: a fifth of the way up the heights the clip takes the foot through.
	lo, hi := float32(math32.MaxFloat32), float32(-math32.MaxFloat32)
	for f := 0; f < 300; f++ {
		foot.Weight = 0
		p.Advance(1.0 / 30)
		lo, hi = min(lo, m.at(13).Y), max(hi, m.at(13).Y)
	}
	floor := lo + 0.2*(hi-lo)
	planted, reached := 0, 0
	for f := 0; f < 300; f++ {
		foot.Weight = 0
		p.Advance(1.0 / 30)
		s := foot.Sampled()
		toe := m.at(14).Sub(m.at(13))
		if s != m.at(13) {
			t.Fatalf("frame %d: Sampled %v, the clip's foot %v", f, s, m.at(13))
		}
		if s.Y >= floor {
			continue
		}
		planted++
		foot.Weight, foot.Target = 1, core.V3(s.X, floor, s.Z)
		k.Solve()
		finite(t, m)
		hip := m.at(11)
		la, lb := dist(hip, m.at(12)), dist(m.at(12), m.at(13))
		if d := dist(hip, foot.Target); d > la+lb || d < math32.Abs(la-lb) {
			// The floor point is out of this leg's reach in this frame
			// (the rig's bones change length with the clip): the foot
			// goes as far as the leg does, on the line to it.
			want := hip.Add(foot.Target.Sub(hip).Normalize().Scale(min(max(d, math32.Abs(la-lb)), la+lb)))
			if e := dist(m.at(13), want); e > 2e-3*(la+lb) {
				t.Errorf("frame %d: out of reach, the foot is %.3g from the nearest point to the floor point", f, e)
			}
		} else {
			reached++
			if e := dist(m.at(13), foot.Target); e > 1e-3*lb {
				t.Errorf("frame %d: the foot is %.3g from the floor point", f, e)
			}
		}
		if d := dist(m.at(14).Sub(m.at(13)), toe); d > 1e-4 {
			t.Errorf("frame %d: the kept foot turned, its toe moved %.3g", f, d)
		}
	}
	t.Logf("floor %.3f in [%.3f, %.3f]: %d frames under it, %d within reach", floor, lo, hi, planted, reached)
	if planted < 30 || reached < 15 {
		t.Errorf("the foot went under the floor in %d frames and was put on it in %d", planted, reached)
	}
}

// A frame with goals of every kind active allocates nothing.
func TestIKAllocs(t *testing.T) {
	m, clips := benchRig(60, 300, false, true, 1)
	p := NewAnimationPlayer(m, clips)
	p.PlayIndex(0, PlayOpts{Loop: true})
	k := m.IK()
	reach := mustGoal(t)(k.AddTwoBoneAt(11, 12, 13))
	reach.Space, reach.Soft, reach.End = IKWorld, 0.05, IKEndTarget
	reach.PoleMode, reach.Pole = IKPolePoint, core.V3(0, 0, 2)
	chain := mustGoal(t)(k.AddChainAt(16, 17, 18, 19))
	aim := mustGoal(t)(k.AddAimAt(5))
	aim.MaxAngle, aim.Up, aim.Weight = 0.6, core.V3(0, 1, 0), 0.7
	p.Advance(1.0 / 60)
	f := 0
	got := testing.AllocsPerRun(200, func() {
		f++
		target := core.V3(0.4*math32.Sin(float32(f)*0.2), 1, 0.5)
		reach.Target, chain.Target, aim.Target = target, target.Add(core.V3(0.5, 0, 0)), target.Scale(3)
		k.SetTransform(core.Mat4Translate(core.V3(float32(f)*0.01, 0, 0)))
		p.Advance(1.0 / 60)
		k.Solve()
	})
	if got != 0 {
		t.Errorf("a frame with three IK goals allocates %.0f times", got)
	}
	finite(t, m)
}

// ---- benchmarks ----

// One two-bone solve: the triangle and the two turns, then with the
// matrices of the chain and its subtree (the leaf below the hand).
func BenchmarkIKTwoBone(b *testing.B) {
	m := ikArm(one3)
	k := m.IK()
	g, _ := k.AddTwoBone("Shoulder", "Elbow", "Hand")
	g.PoleMode, g.Pole = IKPoleDir, core.V3(0, 0, 1)
	sh := m.at(armShoulder)
	rest := append([]core.Mat4(nil), m.worlds...)
	b.Run("solve", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			g.Target = sh.Add(core.V3(0.3+0.2*float32(i&7)/8, -0.2, 0.3))
			k.solveTwoBone(g)
		}
	})
	b.Run("solve+apply", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			copy(m.worlds, rest)
			g.Target = sh.Add(core.V3(0.3+0.2*float32(i&7)/8, -0.2, 0.3))
			k.solveTwoBone(g)
			k.apply(g, 1)
		}
	})
}

// One FABRIK solve of six joints to a reachable target that moves, so the
// solve iterates (the default tolerance, 1e-4 of the chain's length).
func BenchmarkIKChain6(b *testing.B) {
	m := ikChain6()
	k := m.IK()
	g, _ := k.AddChainAt(0, 1, 2, 3, 4, 5)
	root := m.at(0)
	rest := append([]core.Mat4(nil), m.worlds...)
	b.Run("solve", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			g.Target = root.Add(core.V3(0.5+0.3*float32(i&7)/8, 0.4, 0.3))
			k.solveChain(g)
		}
	})
	b.Run("solve+apply", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			copy(m.worlds, rest)
			g.Target = root.Add(core.V3(0.5+0.3*float32(i&7)/8, 0.4, 0.3))
			k.solveChain(g)
			k.apply(g, 1)
		}
	})
}

// An actor's frame (BenchmarkAnimAdvanceRig60Smooth) with two goals: a
// foot's two-bone reach and an aim on a spine joint, which has most of the
// rig below it. "second pass" is what solving after a second walk of the
// whole hierarchy would add instead: the measure behind solving on the
// first pass's matrices.
func BenchmarkAnimAdvanceRig60IK(b *testing.B) {
	setup := func() (*Model, *AnimationPlayer, *IKGoal, *IKGoal) {
		m, clips := benchRig(60, 300, false, true, 1)
		p := NewAnimationPlayer(m, clips)
		p.PlayIndex(0, PlayOpts{Loop: true})
		foot, _ := m.IK().AddTwoBoneAt(11, 12, 13)
		aim, _ := m.IK().AddAimAt(5)
		foot.PoleMode, foot.Pole = IKPoleDir, core.V3(0, 0, 1)
		foot.Target, aim.Target = core.V3(0.2, 0.3, 0.4), core.V3(2, 1, 3)
		return m, p, foot, aim
	}
	b.Run("off", func(b *testing.B) {
		_, p, foot, aim := setup()
		foot.Weight, aim.Weight = 0, 0
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p.Advance(1.0 / 60)
		}
	})
	b.Run("two goals", func(b *testing.B) {
		_, p, _, _ := setup()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p.Advance(1.0 / 60)
		}
	})
	b.Run("foot only", func(b *testing.B) {
		_, p, _, aim := setup()
		aim.Weight = 0
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p.Advance(1.0 / 60)
		}
	})
	b.Run("second pass", func(b *testing.B) {
		m, p, foot, aim := setup()
		foot.Weight, aim.Weight = 0, 0
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			p.Advance(1.0 / 60)
			m.updateWorlds()
		}
	})
}
