package render

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Roadmap G3-26: a walker of two branches, legs under Hips and arms under
// Spine. Walk drives every joint, Stride the lower body only, Wave and
// Point the upper body only.

const (
	lyRoot = iota
	lyHips
	lyLegL
	lyLegR
	lySpine
	lyArmL
	lyArmR
	lyCount
)

var (
	lyLower = []int{lyRoot, lyHips, lyLegL, lyLegR}
	lyUpper = []int{lySpine, lyArmL, lyArmR}
)

const lyDT = float32(1) / 60

func layerRig() (*Model, []gltf.Animation) {
	names := []string{"Root", "Hips", "LegL", "LegR", "Spine", "ArmL", "ArmR"}
	nodes := make([]gltf.Node, lyCount)
	for i := range nodes {
		nodes[i] = gltf.Node{Name: names[i], Mesh: -1, Skin: -1, T: core.V3(0.1*float32(i), 0.5, 0), R: core.QuatIdentity(), S: core.V3(1, 1, 1), HasTRS: true}
		nodes[i].RecomputeLocal()
	}
	nodes[lyRoot].Children = []int{lyHips, lySpine}
	nodes[lyHips].Children = []int{lyLegL, lyLegR}
	nodes[lySpine].Children = []int{lyArmL, lyArmR}
	clip := func(name string, d, phase float32, joints ...int) gltf.Animation {
		const keys = 13
		a := gltf.Animation{Name: name, Duration: d}
		for _, j := range joints {
			times := make([]float32, keys)
			tr := gltf.AnimChannel{Node: j, Path: gltf.PathTranslation, Vec: make([]core.Vec3, keys)}
			ro := gltf.AnimChannel{Node: j, Path: gltf.PathRotation, Rot: make([]core.Quat, keys)}
			sc := gltf.AnimChannel{Node: j, Path: gltf.PathScale, Vec: make([]core.Vec3, keys)}
			for k := range times {
				times[k] = d * float32(k) / (keys - 1)
				x := phase + float32(j) + 2*math32.Pi*float32(k)/(keys-1)
				tr.Vec[k] = core.V3(0.2*math32.Sin(x), 0.5+0.1*math32.Cos(x), 0.05*phase)
				ro.Rot[k] = core.Quat{X: 0.4 * math32.Sin(x), Y: 0.2 * math32.Cos(x), Z: 0.1 * phase, W: 1}.Normalize()
				sc.Vec[k] = core.V3(1+0.1*math32.Sin(x), 1, 1+0.05*phase)
			}
			tr.Times, ro.Times, sc.Times = times, times, times
			a.Channels = append(a.Channels, tr, ro, sc)
		}
		return a
	}
	return &Model{nodes: nodes, roots: []int{lyRoot}}, []gltf.Animation{
		clip("Walk", 1, 0, lyRoot, lyHips, lyLegL, lyLegR, lySpine, lyArmL, lyArmR),
		clip("Wave", 0.7, 2, lyUpper...),
		clip("Stride", 1, 1, lyLower...),
		clip("Point", 0.5, 4, lyUpper...),
	}
}

type trs struct {
	T core.Vec3
	R core.Quat
	S core.Vec3
}

type rigPose [lyCount]trs

func nodeTRS(m *Model) rigPose {
	var out rigPose
	for i := range out {
		out[i] = trs{m.nodes[i].T, m.nodes[i].R, m.nodes[i].S}
	}
	return out
}

func upperMask(t testing.TB, m *Model) *JointMask {
	t.Helper()
	mask, err := NewJointMask(m).AddBelow("Spine", 1)
	if err != nil {
		t.Fatal(err)
	}
	return mask
}

func mustLayer(t testing.TB, p *AnimationPlayer, name string, mask *JointMask) *AnimLayer {
	t.Helper()
	l, err := p.Layers().Add(name, mask)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func sameLower(t *testing.T, tick int, got, base rigPose) {
	t.Helper()
	for _, j := range lyLower {
		if got[j] != base[j] {
			t.Fatalf("tick %d joint %d: the layer moved the lower body: %+v, base alone %+v", tick, j, got[j], base[j])
		}
	}
}

// runLayered walks for ticks ticks with an upper-body Wave layer at the
// given weight (no layer at all for weight < 0), the spine at mask weight
// spine, and returns every tick's pose and worlds, the layer's clip time
// and the layer.
func runLayered(t *testing.T, ticks int, weight float32, spine float32) (poses []rigPose, worlds [][]core.Mat4, waveT []float32, l *AnimLayer) {
	t.Helper()
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	if weight >= 0 {
		mask := upperMask(t, m)
		if _, err := mask.Add("Spine", spine); err != nil {
			t.Fatal(err)
		}
		l = mustLayer(t, p, "upper", mask)
		l.SetWeight(weight)
		if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < ticks; i++ {
		p.Advance(lyDT)
		poses = append(poses, nodeTRS(m))
		worlds = append(worlds, append([]core.Mat4(nil), m.worlds...))
		if l != nil {
			waveT = append(waveT, l.Player().Position())
		}
	}
	return
}

// TestAnimLayerMask: with a Wave layer on the upper body, every tick's
// lower-body joints are bit for bit the base-only run's, the arms are the
// Wave clip's own sample at full weight, the spine (mask weight 0.5) is the
// mix a crossfade would make, and a layer at weight 0 changes nothing and
// is never sampled.
func TestAnimLayerMask(t *testing.T) {
	const ticks = 150
	base, baseWorlds, _, _ := runLayered(t, ticks, -1, 0)
	full, _, waveT, _ := runLayered(t, ticks, 1, 0.5)
	zero, zeroWorlds, _, idle := runLayered(t, ticks, 0, 0.5)
	half, _, _, _ := runLayered(t, ticks, 0.5, 1)

	m, clips := layerRig()
	rest, want := gltf.NewPose(m.nodes), gltf.NewPose(m.nodes)
	differs := false
	for i := 0; i < ticks; i++ {
		sameLower(t, i, full[i], base[i])
		sameLower(t, i, half[i], base[i])
		want.Reset(rest)
		clips[1].SampleInto(waveT[i], want)
		for _, j := range []int{lyArmL, lyArmR} {
			if (full[i][j] != trs{want.T[j], want.R[j], want.S[j]}) {
				t.Fatalf("tick %d joint %d: arm %+v, the Wave clip has %+v", i, j, full[i][j], want.T[j])
			}
			mix := trs{base[i][j].T.Lerp(want.T[j], 0.5), base[i][j].R.Slerp(want.R[j], 0.5), base[i][j].S.Lerp(want.S[j], 0.5)}
			if half[i][j] != mix {
				t.Fatalf("tick %d joint %d: at weight 0.5 %+v, want %+v", i, j, half[i][j], mix)
			}
			if full[i][j] != base[i][j] {
				differs = true
			}
		}
		// The spine: mask weight 0.5 under layer weight 1.
		b, j := base[i][lySpine], lySpine
		mix := trs{b.T.Lerp(want.T[j], 0.5), b.R.Slerp(want.R[j], 0.5), b.S.Lerp(want.S[j], 0.5)}
		if full[i][j] != mix {
			t.Fatalf("tick %d: spine %+v, want the half mix %+v", i, full[i][j], mix)
		}
		if zero[i] != base[i] {
			t.Fatalf("tick %d: a layer at weight 0 changed the pose", i)
		}
		for n := range baseWorlds[i] {
			if zeroWorlds[i][n] != baseWorlds[i][n] {
				t.Fatalf("tick %d node %d: a layer at weight 0 changed a world matrix", i, n)
			}
		}
	}
	if !differs {
		t.Fatal("the layer never changed the arms")
	}
	if idle.Player().lastOut.Len() != 0 || !idle.Player().stale {
		t.Error("the layer at weight 0 was sampled")
	}
	if idle.Player().Position() == 0 {
		t.Error("the layer at weight 0 did not keep time")
	}
}

// TestAnimLayerErrors: a mask naming a joint the model does not have, a
// layer clip the player does not have, a mask of another model, a layer
// name used twice, a layer on a layer and an action without a length are
// errors.
func TestAnimLayerErrors(t *testing.T) {
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	if _, err := NewJointMask(m).Add("Tail", 1); err == nil {
		t.Error("Add of an unknown joint: no error")
	}
	if _, err := NewJointMask(m).AddBelow("Tail", 1); err == nil {
		t.Error("AddBelow of an unknown joint: no error")
	}
	if _, err := NewJointMask(m).AddBelowAt(lyCount, 1); err == nil {
		t.Error("AddBelowAt out of range: no error")
	}
	if _, err := NewJointMask(m).AddAt(-1, 1); err == nil {
		t.Error("AddAt out of range: no error")
	}
	mask := upperMask(t, m)
	for j, want := range []float32{0, 0, 0, 0, 1, 1, 1} {
		if mask.Weight(j) != want {
			t.Errorf("mask weight of joint %d: %v, want %v", j, mask.Weight(j), want)
		}
	}
	l := mustLayer(t, p, "upper", mask)
	if err := l.Play("Dance", PlayOpts{}); err == nil {
		t.Error("Play of an unknown clip: no error")
	}
	if err := l.PlayAction("Dance", 10, 0, 0); err == nil {
		t.Error("PlayAction of an unknown clip: no error")
	}
	if err := l.PlayAction("Wave", 0, 0, 0); err == nil {
		t.Error("PlayAction of no ticks: no error")
	}
	if err := l.SetReference("Dance", 0); err == nil {
		t.Error("SetReference of an unknown clip: no error")
	}
	if l.Effective() != 0 {
		t.Errorf("a layer with no clip has a share of %v", l.Effective())
	}
	if _, err := p.Layers().Add("upper", mask); err == nil {
		t.Error("a second layer of the same name: no error")
	}
	if _, err := l.Player().Layers().Add("nested", mask); err == nil {
		t.Error("a layer on a layer's player: no error")
	}
	other, _ := benchRig(3, 2, false, false, 1)
	if _, err := p.Layers().Add("other", NewJointMask(other)); err == nil {
		t.Error("a mask of another model: no error")
	}
	if _, err := NewAnimationPlayer(nil, clips).Layers().Add("x", mask); err == nil {
		t.Error("a layer on a player without a model: no error")
	}
	if p.Layers().Len() != 1 || p.Layers().Layer("upper") != l || p.Layers().Layer("nope") != nil {
		t.Error("Len or Layer")
	}
	if _, err := l.NewStates("wave", []AnimState{{Name: "wave", Clip: "Wave", Loop: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.PlayAction("Wave", 10, 0, 0); err == nil {
		t.Error("PlayAction on a layer with a state machine: no error")
	}
	// Walk is 1 s: sixty float32 additions of 1/60 stand at 0.99999994, so
	// the clip ends on the 61st tick.
	if got := [4]int{p.ClipTicks("Wave", lyDT), p.ClipTicks("Walk", lyDT), p.ClipTicks("Dance", lyDT), p.ClipTicks("Walk", 0)}; got != [4]int{42, 61, 0, 0} {
		t.Errorf("ClipTicks of Wave, Walk, an unknown clip and no dt: %v", got)
	}
}

// TestJointMaskCutsClips: a layer samples only the channels of its masked
// joints, the layers of two players that share a clip list and a mask
// share the cut, and a mask changed afterwards cuts again.
func TestJointMaskCutsClips(t *testing.T) {
	m, clips := layerRig()
	mask := upperMask(t, m)
	a := mustLayer(t, NewAnimationPlayer(m, clips), "upper", mask)
	m2, _ := layerRig()
	b := mustLayer(t, NewAnimationPlayer(m2, clips), "upper", mask)
	ca, cb := a.Player().clips, b.Player().clips
	if &ca[0] != &cb[0] {
		t.Error("two layers of one mask and one clip list each cut the clips")
	}
	if len(ca) != len(clips) {
		t.Fatalf("%d clips cut from %d", len(ca), len(clips))
	}
	for i := range ca {
		if ca[i].Name != clips[i].Name || ca[i].Duration != clips[i].Duration {
			t.Errorf("clip %d: %q %v, want %q %v", i, ca[i].Name, ca[i].Duration, clips[i].Name, clips[i].Duration)
		}
		for _, c := range ca[i].Channels {
			if c.Node < lySpine {
				t.Fatalf("clip %s keeps a channel of joint %d, outside the mask", ca[i].Name, c.Node)
			}
		}
	}
	if got := [4]int{len(ca[0].Channels), len(ca[1].Channels), len(ca[2].Channels), len(ca[3].Channels)}; got != [4]int{9, 9, 0, 9} {
		t.Errorf("channels kept by the upper-body mask: %v", got)
	}
	if _, err := mask.Add("Hips", 1); err != nil {
		t.Fatal(err)
	}
	c := mustLayer(t, NewAnimationPlayer(m, clips), "upper", mask)
	if n := len(c.Player().clips[2].Channels); n != 3 {
		t.Errorf("after adding Hips to the mask, Stride keeps %d channels, want 3", n)
	}
	if len(a.joints) != 3 || len(c.joints) != 4 {
		t.Errorf("masked joints: %d before, %d after", len(a.joints), len(c.joints))
	}
}

// TestAnimLayerNoAllocs: a layered Advance allocates nothing once warm:
// an override layer in a weight ramp, an additive layer, and a layer whose
// state machine is in a crossfade.
func TestAnimLayerNoAllocs(t *testing.T) {
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	mask := upperMask(t, m)
	l := mustLayer(t, p, "upper", mask)
	l.SetWeight(0.25)
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	l.FadeTo(1, 1<<30)
	add := mustLayer(t, p, "lean", mask)
	add.Additive = true
	if err := add.SetReference("Point", 0); err != nil {
		t.Fatal(err)
	}
	if err := add.Play("Point", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	sm := mustLayer(t, p, "machine", mask)
	st, err := sm.NewStates("wave", []AnimState{{Name: "wave", Clip: "Wave", Loop: true}, {Name: "point", Clip: "Point", Loop: true}},
		[]AnimTransition{{From: "wave", To: "point", Fade: 1e9, When: func(a AnimParams) bool { return a["point"] > 0 }}})
	if err != nil {
		t.Fatal(err)
	}
	sm.SetWeight(0.5)
	st.Set("point", 1)
	p.Advance(lyDT)
	if fading, _ := sm.Player().Fading(); !fading || st.State() != "point" {
		t.Fatal("the layer's machine is not in its crossfade")
	}
	if n := testing.AllocsPerRun(200, func() { p.Advance(lyDT) }); n != 0 {
		t.Errorf("a layered Advance allocates %v times", n)
	}
	// An action from start to end, and the ticks after it.
	act := mustLayer(t, p, "action", mask)
	if n := testing.AllocsPerRun(20, func() {
		if err := act.PlayAction("Wave", 6, 2, 2); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 9; i++ {
			p.Advance(lyDT)
		}
	}); n != 0 {
		t.Errorf("an action allocates %v times", n)
	}
}

// actionRun is a run of the walker with one upper-body action.
type actionRun struct {
	base        string // the base clip
	loop        bool   // whether it loops
	ticks       int    // the run's length
	at          int    // the tick the action starts on (-1: none)
	n, in, out  int    // its length and fades
	uneven      bool   // steps of two lengths instead of one
	stopAt      int    // the base player is stopped before this tick (0: never)
	resumeAfter int    // and resumed this many ticks later
}

func (r actionRun) run(t *testing.T) (poses []rigPose, eff []float32, l *AnimLayer) {
	t.Helper()
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play(r.base, PlayOpts{Loop: r.loop})
	l = mustLayer(t, p, "upper", upperMask(t, m))
	for i := 0; i < r.ticks; i++ {
		if i == r.at {
			if err := l.PlayAction("Wave", r.n, r.in, r.out); err != nil {
				t.Fatal(err)
			}
		}
		if r.stopAt > 0 && i == r.stopAt {
			p.Stop()
		}
		if r.stopAt > 0 && i == r.stopAt+r.resumeAfter {
			p.Resume()
		}
		dt := lyDT
		if r.uneven && i%3 == 0 {
			dt = lyDT / 2
		}
		p.Advance(dt)
		poses = append(poses, nodeTRS(m))
		eff = append(eff, l.Effective())
	}
	return
}

// actionEnvelope is the documented envelope of an action started on tick
// at, on tick i.
func actionEnvelope(i, at, n, in, out int) float32 {
	k := i - at
	if at < 0 || k < 0 || k >= n {
		return 0
	}
	e := float32(1)
	if in > 0 {
		e = min(e, float32(k+1)/float32(in))
	}
	if out > 0 {
		e = min(e, float32(n-k)/float32(out))
	}
	return e
}

// TestAnimLayerActionBlendsOutOnTick is the G3-26 acceptance: an
// upper-body action started on tick 20, 30 ticks long with a 6-tick fade
// in and a 9-tick fade out, leaves the lower body bit for bit the
// base-only locomotion on every tick; its weight is the documented
// envelope on every tick, 1/9 on its last tick (49) and exactly 0 from
// tick 50 = 20 + 30, from where the whole pose is the base-only run's
// again. The same with a base clip that does not drive the upper body at
// all (the arms go back to rest), with cuts in place of fades, and with
// steps of uneven length (the envelope counts ticks, not seconds).
func TestAnimLayerActionBlendsOutOnTick(t *testing.T) {
	const ticks, at, n = 90, 20, 30
	for _, c := range []struct {
		name    string
		base    string
		in, out int
		uneven  bool
	}{
		{"walk", "Walk", 6, 9, false},
		{"stride", "Stride", 6, 9, false},
		{"cut", "Walk", 0, 0, false},
		{"overlapping fades", "Walk", 20, 25, false},
		{"uneven steps", "Walk", 6, 9, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := actionRun{base: c.base, loop: true, ticks: ticks, at: -1, n: n, in: c.in, out: c.out, uneven: c.uneven}
			base, _, _ := r.run(t)
			r.at = at
			got, eff, l := r.run(t)
			moved := 0
			for i := 0; i < ticks; i++ {
				if want := actionEnvelope(i, at, n, c.in, c.out); eff[i] != want {
					t.Fatalf("tick %d: layer weight %v, want %v", i, eff[i], want)
				}
				sameLower(t, i, got[i], base[i])
				if i < at || i >= at+n {
					if got[i] != base[i] {
						t.Fatalf("tick %d: outside the action the pose is not the base's: %+v, want %+v", i, got[i], base[i])
					}
				} else if got[i][lyArmL] != base[i][lyArmL] {
					moved++
				}
			}
			if eff[at+n-1] == 0 || eff[at+n] != 0 {
				t.Errorf("the action's last tick has weight %v and the tick after it %v", eff[at+n-1], eff[at+n])
			}
			if c.out == 9 && (eff[at+n-1] != float32(1)/9 || eff[at+5] != 1 || eff[at] != float32(1)/6) {
				t.Errorf("envelope: first tick %v, sixth %v, last %v", eff[at], eff[at+5], eff[at+n-1])
			}
			if moved != n {
				t.Errorf("the action moved the arm on %d ticks, want %d", moved, n)
			}
			if l.Acting() || l.Player().IsPlaying() || l.Player().Current() != "" {
				t.Error("the action is over and the layer still acts, plays or has a clip")
			}
			// The layer is free again: the next clip shows at its weight.
			if l.Player().Play("Point", PlayOpts{Loop: true}); l.Effective() != 1 {
				t.Errorf("a clip played after the action has a share of %v", l.Effective())
			}
		})
	}
}

// TestAnimLayerActionAfterBaseFinished: when the base clip does not loop
// and has ended, an action on a layer still plays over the held end pose
// and is gone on its tick, leaving that end pose bit for bit.
func TestAnimLayerActionAfterBaseFinished(t *testing.T) {
	const ticks, at, n, in, out = 130, 80, 30, 6, 9
	r := actionRun{base: "Walk", ticks: ticks, at: -1, n: n, in: in, out: out}
	base, _, _ := r.run(t)
	if base[70] != base[ticks-1] || base[30] == base[70] {
		t.Fatal("the base clip has not ended by tick 70")
	}
	r.at = at
	got, eff, _ := r.run(t)
	moved := 0
	for i := 0; i < ticks; i++ {
		if want := actionEnvelope(i, at, n, in, out); eff[i] != want {
			t.Fatalf("tick %d: layer weight %v, want %v", i, eff[i], want)
		}
		sameLower(t, i, got[i], base[i])
		if i < at || i >= at+n {
			if got[i] != base[i] {
				t.Fatalf("tick %d: outside the action the pose is not the base's", i)
			}
		} else if got[i][lyArmL] != base[i][lyArmL] {
			moved++
		}
	}
	if moved != n {
		t.Errorf("the action moved the arm on %d ticks after the base ended, want %d", moved, n)
	}
}

// TestAnimLayerOverRestPose: a player that never played a clip carries
// its layers over the rest pose, and the joints go back to it exactly.
func TestAnimLayerOverRestPose(t *testing.T) {
	m, clips := layerRig()
	rest := nodeTRS(m)
	p := NewAnimationPlayer(m, clips)
	l := mustLayer(t, p, "upper", upperMask(t, m))
	if err := l.PlayAction("Wave", 12, 3, 3); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		p.Advance(lyDT)
		got := nodeTRS(m)
		sameLower(t, i, got, rest)
		if (got[lyArmL] != rest[lyArmL]) != (i < 12) {
			t.Fatalf("tick %d: arm moved %v", i, got[lyArmL] != rest[lyArmL])
		}
	}
}

// TestAnimLayerPutsMatrixNodeBack: a node authored as a matrix that only a
// layer drives is the identity pose under the layer and is its matrix
// again, to the bit, once the layer has left.
func TestAnimLayerPutsMatrixNodeBack(t *testing.T) {
	m, clips := layerRig()
	shear := core.Mat4Identity()
	shear[4], shear[12] = 0.3, 2 // not a TRS
	m.nodes[lyArmL].Local, m.nodes[lyArmL].HasTRS = shear, false
	before := m.nodes[lyArmL]
	p := NewAnimationPlayer(m, clips)
	p.Play("Stride", PlayOpts{Loop: true})
	l := mustLayer(t, p, "upper", upperMask(t, m))
	if err := l.PlayAction("Wave", 10, 2, 2); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		p.Advance(lyDT)
		nd := m.nodes[lyArmL]
		if i < 10 {
			if !nd.HasTRS || nd.Local == shear {
				t.Fatalf("tick %d: the layer did not pose the matrix node", i)
			}
			continue
		}
		if nd.HasTRS || nd.Local != shear || nd.T != before.T || nd.R != before.R || nd.S != before.S {
			t.Fatalf("tick %d: the matrix node was not put back: %+v", i, nd)
		}
	}
}

// TestAnimLayerStopHoldsLayers: Stop on the base player holds the layers
// with it (their time and weights stand still), and after Resume the run
// goes on as if the stopped ticks had not been.
func TestAnimLayerStopHoldsLayers(t *testing.T) {
	const ticks, at, n, stop, pause = 80, 10, 40, 25, 17
	r := actionRun{base: "Walk", loop: true, ticks: ticks, at: at, n: n, in: 6, out: 9}
	free, freeEff, _ := r.run(t)
	r.stopAt, r.resumeAfter = stop, pause
	held, heldEff, _ := r.run(t)
	for i := 0; i < ticks; i++ {
		src := i
		switch {
		case i >= stop+pause:
			src = i - pause
		case i >= stop:
			src = stop - 1
		}
		if held[i] != free[src] || heldEff[i] != freeEff[src] {
			t.Fatalf("tick %d: the stopped run is not the free run's tick %d (weight %v, want %v)", i, src, heldEff[i], freeEff[src])
		}
	}
}

// TestAnimLayerStopHoldsLayersOfAHeldBase: Stop also holds the layers of a
// base whose clip has ended and of one that never played (a model
// animated by its layers alone can be frozen): while stopped no node,
// weight, action count or layer clip time moves, and after Resume the run
// goes on as the run that was never stopped.
func TestAnimLayerStopHoldsLayersOfAHeldBase(t *testing.T) {
	type state struct {
		pose             rigPose
		weight, eff, pos float32
		action           float32
		acting           bool
	}
	for _, ended := range []bool{true, false} {
		run := func(stopAt, pause int) []state {
			m, clips := layerRig()
			p := NewAnimationPlayer(m, clips)
			if ended {
				p.Play("Walk", PlayOpts{})
				for i := 0; i < 70; i++ {
					p.Advance(lyDT)
				}
				if !p.Finished() {
					t.Fatal("the base clip has not ended")
				}
			}
			l := mustLayer(t, p, "upper", upperMask(t, m))
			l.SetWeight(0.2)
			if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
				t.Fatal(err)
			}
			l.FadeTo(1, 30)
			arm, err := NewJointMask(m).Add("ArmR", 1)
			if err != nil {
				t.Fatal(err)
			}
			a := mustLayer(t, p, "action", arm)
			if err := a.PlayAction("Point", 25, 3, 5); err != nil {
				t.Fatal(err)
			}
			snap := func() state {
				return state{nodeTRS(m), l.Weight(), l.Effective(), l.Player().Position(), a.Effective(), a.Acting()}
			}
			var out []state
			for i := 0; i < 50; i++ {
				if i == stopAt {
					p.Stop()
					held := snap()
					for k := 0; k < pause; k++ {
						p.Advance(lyDT)
						if snap() != held {
							t.Fatalf("base ended %v: the layers moved on Advance %d of the stop", ended, k)
						}
					}
					p.Resume()
					if p.IsPlaying() {
						t.Fatalf("base ended %v: Resume started the base", ended)
					}
				}
				p.Advance(lyDT)
				out = append(out, snap())
			}
			return out
		}
		free, stopped := run(-1, 0), run(12, 9)
		if free[11] == free[12] || free[30].eff != 1 || free[24].acting == free[25].acting {
			t.Fatalf("base ended %v: the free run does not move as expected", ended)
		}
		for i := range free {
			if free[i] != stopped[i] {
				t.Fatalf("base ended %v, tick %d: the run that was stopped differs from the one that was not", ended, i)
			}
		}
	}
}

// TestAnimLayerFadeTo: FadeTo moves the weight in a straight line over a
// count of ticks, lands exactly on its target on the last of them, starts
// a new fade from the weight as it stands, and the pose follows: the arms
// are the mix at that weight, and once it is 0 the pose is the base's.
func TestAnimLayerFadeTo(t *testing.T) {
	const ticks = 100
	base, _, _, _ := runLayered(t, ticks, -1, 0)
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	l := mustLayer(t, p, "upper", upperMask(t, m))
	l.SetWeight(0)
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	// What the weight should be after each tick.
	want := make([]float32, ticks)
	ramp := func(from, to float32, start, n int) {
		for i := start; i < ticks; i++ {
			if k := i - start + 1; k < n {
				want[i] = from + (to-from)*float32(k)/float32(n)
			} else {
				want[i] = to
			}
		}
	}
	ramp(0, 1, 10, 8)        // full on tick 17
	ramp(1, 0.25, 40, 5)     // 0.25 on tick 44
	ramp(0.25, 0, 60, 12)    // would be out on tick 71,
	ramp(want[64], 1, 65, 4) // but is turned round on tick 65: full on 68
	ramp(1, 0, 80, 10)       // out on tick 89
	rest, wave := gltf.NewPose(m.nodes), gltf.NewPose(m.nodes)
	for i := 0; i < ticks; i++ {
		switch i {
		case 10:
			l.FadeTo(1, 8)
		case 40:
			l.FadeTo(0.25, 5)
		case 60:
			l.FadeTo(0, 12)
		case 65:
			l.FadeTo(1, 4)
		case 80:
			l.FadeTo(0, 10)
		}
		p.Advance(lyDT)
		got := nodeTRS(m)
		if l.Weight() != want[i] || l.Effective() != want[i] {
			t.Fatalf("tick %d: weight %v, want %v", i, l.Weight(), want[i])
		}
		sameLower(t, i, got, base[i])
		wave.Reset(rest)
		clips[1].SampleInto(l.Player().Position(), wave)
		for _, j := range lyUpper {
			b, w := base[i][j], want[i]
			mix := trs{b.T.Lerp(wave.T[j], w), b.R.Slerp(wave.R[j], w), b.S.Lerp(wave.S[j], w)}
			switch {
			case w == 0:
				mix = b
			case w == 1:
				mix = trs{wave.T[j], wave.R[j], wave.S[j]}
			}
			if got[j] != mix {
				t.Fatalf("tick %d joint %d at weight %v: %+v, want %+v", i, j, w, got[j], mix)
			}
		}
	}
	for tick, w := range map[int]float32{9: 0, 16: 0.875, 17: 1, 44: 0.25, 64: 0.25 * 7 / 12, 68: 1, 88: 0.1, 89: 0, 99: 0} {
		if d := want[tick] - w; d > 1e-6 || d < -1e-6 || (w == 0 || w == 1) && want[tick] != w {
			t.Errorf("tick %d: the expected weight is %v, not %v", tick, want[tick], w)
		}
	}
}

// layerTick is one tick of TestAnimLayerReplay's log.
type layerTick struct {
	Pose    rigPose
	Worlds  []core.Mat4
	State   string
	Upper   string
	Weights string
	Eff     [3]float32
	Events  []string
}

func layerScriptBase(t *testing.T, p *AnimationPlayer) *AnimStates {
	t.Helper()
	base, err := NewAnimStates(p, "stride",
		[]AnimState{{Name: "stride", Clip: "Stride", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
		[]AnimTransition{
			{From: "stride", To: "walk", Fade: 0.3, When: func(a AnimParams) bool { return a["speed"] > 0.5 }},
			{From: "walk", To: "stride", Fade: 0.3, When: func(a AnimParams) bool { return a["speed"] <= 0.5 }},
		})
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func layerScriptSpeed(tick int) float32 {
	if tick >= 30 && tick < 150 {
		return 1
	}
	return 0
}

// runLayerScript is the replay: a base machine (stride, walk), a layer
// with a machine of its own (wave, point), an action layer on one arm and
// an additive layer, all driven by the tick.
func runLayerScript(t *testing.T) []layerTick {
	t.Helper()
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	var events []string
	p.SetClipEvents("Walk", ClipMark{Time: 0.5, Name: "step"})
	p.OnEvent = func(e AnimEvent) { events = append(events, "base:"+e.Clip+"."+e.Name) }
	base := layerScriptBase(t, p)
	mask := upperMask(t, m)
	upper := mustLayer(t, p, "upper", mask)
	upper.SetWeight(0)
	upper.Player().SetClipEvents("Point", ClipMark{Time: 0.25, Name: "there"})
	upper.Player().OnEvent = func(e AnimEvent) { events = append(events, "upper:"+e.Clip+"."+e.Name) }
	gesture, err := upper.NewStates("wave",
		[]AnimState{{Name: "wave", Clip: "Wave", Loop: true}, {Name: "point", Clip: "Point", Loop: true}},
		[]AnimTransition{
			{From: "wave", To: "point", Fade: 0.2, When: func(a AnimParams) bool { return a["point"] > 0 }},
			{From: "point", To: "wave", Fade: 0.2, When: func(a AnimParams) bool { return a["point"] == 0 }},
		})
	if err != nil {
		t.Fatal(err)
	}
	arm, err := NewJointMask(m).Add("ArmR", 1)
	if err != nil {
		t.Fatal(err)
	}
	action := mustLayer(t, p, "action", arm)
	lean := mustLayer(t, p, "lean", mask)
	lean.Additive = true
	lean.SetWeight(0)
	if err := lean.SetReference("Point", 0); err != nil {
		t.Fatal(err)
	}
	if err := lean.Play("Point", PlayOpts{Loop: true, Speed: 0.5}); err != nil {
		t.Fatal(err)
	}
	var log []layerTick
	for tick := 0; tick < 240; tick++ {
		events = nil
		point := float32(0)
		if tick >= 70 && tick < 76 || tick >= 110 { // the first is interrupted mid-fade
			point = 1
		}
		switch tick {
		case 20:
			upper.FadeTo(1, 10)
		case 50:
			if err := action.PlayAction("Wave", 40, 5, 10); err != nil {
				t.Fatal(err)
			}
		case 100:
			lean.FadeTo(0.6, 15)
		case 180:
			upper.FadeTo(0, 20)
			lean.FadeTo(0, 20)
		}
		base.Set("speed", layerScriptSpeed(tick))
		gesture.Set("point", point)
		base.Step(lyDT)
		var ws []string
		for _, w := range p.Weights() {
			ws = append(ws, fmt.Sprintf("%s=%.4f", w.Clip, w.Weight))
		}
		for _, w := range upper.Player().Weights() {
			ws = append(ws, fmt.Sprintf("upper:%s=%.4f", w.Clip, w.Weight))
		}
		log = append(log, layerTick{Pose: nodeTRS(m), Worlds: append([]core.Mat4(nil), m.worlds...),
			State: base.State(), Upper: gesture.State(), Weights: strings.Join(ws, " "),
			Eff: [3]float32{upper.Effective(), action.Effective(), lean.Effective()}, Events: events})
	}
	return log
}

// TestAnimLayerReplay: a replay of the same tick-indexed inputs over a
// base machine and three layers (one with a machine of its own that is
// interrupted mid-crossfade, an action, an additive lean) reproduces every
// tick's pose, world matrices, states, weights and events, bit for bit;
// the lower body is the base machine's alone throughout; the layer's
// machine moves on the ticks its parameter says; and once every layer is
// out the pose is the base machine's.
func TestAnimLayerReplay(t *testing.T) {
	a, b := runLayerScript(t), runLayerScript(t)
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			t.Fatalf("two runs of the replay differ from tick %d", i)
		}
	}
	// The base machine alone, same inputs.
	m, clips := layerRig()
	base := layerScriptBase(t, NewAnimationPlayer(m, clips))
	var events []string
	for tick := range a {
		base.Set("speed", layerScriptSpeed(tick))
		base.Step(lyDT)
		alone := nodeTRS(m)
		sameLower(t, tick, a[tick].Pose, alone)
		if a[tick].State != base.State() {
			t.Fatalf("tick %d: base state %s under layers, %s alone", tick, a[tick].State, base.State())
		}
		layered := a[tick].Eff != [3]float32{}
		if !layered && a[tick].Pose != alone {
			t.Fatalf("tick %d: no layer has a share and the pose is not the base's", tick)
		}
		if layered != (tick >= 20 && tick < 199) {
			t.Fatalf("tick %d: layers have shares %v", tick, a[tick].Eff)
		}
		for _, e := range a[tick].Events {
			events = append(events, fmt.Sprintf("%d %s", tick, e))
		}
	}
	for tick, want := range map[int]string{69: "wave", 70: "point", 75: "point", 76: "wave", 109: "wave", 110: "point", 239: "point"} {
		if a[tick].Upper != want {
			t.Errorf("tick %d: the layer's machine is in %s, want %s", tick, a[tick].Upper, want)
		}
	}
	// Tick 76 interrupts the 12-tick fade into pointing after 6 ticks: the
	// layer's own crossfade goes on from the half-and-half pose.
	if w := a[75].Weights; !strings.Contains(w, "upper:Wave=0.5000 upper:Point=0.5000") {
		t.Errorf("tick 75 weights %q", w)
	}
	if w := a[76].Weights; !strings.Contains(w, "upper:Wave=0.5417 upper:Point=0.4583") {
		t.Errorf("tick 76 weights %q (the interrupted fade should go on from a half)", w)
	}
	if a[50].Eff[1] != 0.2 || a[89].Eff[1] != 0.1 || a[90].Eff[1] != 0 || a[114].Eff[2] != 0.6 || a[198].Eff[0] == 0 || a[199].Eff != [3]float32{} {
		t.Errorf("layer shares: tick 50 %v, 89 %v, 90 %v, 114 %v, 198 %v, 199 %v", a[50].Eff, a[89].Eff, a[90].Eff, a[114].Eff, a[198].Eff, a[199].Eff)
	}
	if len(events) < 6 || !strings.HasPrefix(events[0], "59 base:Walk.step") {
		t.Errorf("events %q", events)
	}
	upperEvents := 0
	for _, e := range events {
		if strings.Contains(e, "upper:Point.there") {
			upperEvents++
		}
	}
	if upperEvents < 4 {
		t.Errorf("the layer's clip events: %d of them in %q", upperEvents, events)
	}
}

// TestAnimLayerStates: a state machine on a layer at full weight gives
// the masked joints exactly the pose the same machine gives a model of its
// own, crossfades and an interruption included, and leaves the lower body
// to the base. The same when the layer is at weight 0 (and so not sampled)
// while its machine's crossfade is interrupted, and is turned on later.
func TestAnimLayerStates(t *testing.T) {
	states := []AnimState{{Name: "wave", Clip: "Wave", Loop: true}, {Name: "point", Clip: "Point", Loop: true, Speed: 1.5}}
	trans := []AnimTransition{
		{From: "wave", To: "point", Fade: 0.25, When: func(a AnimParams) bool { return a["point"] > 0 }},
		{From: "point", To: "wave", Fade: 0.25, When: func(a AnimParams) bool { return a["point"] == 0 }},
	}
	for _, on := range []int{0, 30} { // the tick the layer's weight goes from 0 to 1
		m, clips := layerRig()
		p := NewAnimationPlayer(m, clips)
		p.Play("Stride", PlayOpts{Loop: true})
		l := mustLayer(t, p, "upper", upperMask(t, m))
		if on > 0 {
			l.SetWeight(0)
		}
		layered, err := l.NewStates("wave", states, trans)
		if err != nil {
			t.Fatal(err)
		}
		if l.States() != layered {
			t.Fatal("States")
		}
		m2, _ := layerRig()
		alone, err := NewAnimStates(NewAnimationPlayer(m2, clips), "wave", states, trans)
		if err != nil {
			t.Fatal(err)
		}
		m3, _ := layerRig()
		lower := NewAnimationPlayer(m3, clips)
		lower.Play("Stride", PlayOpts{Loop: true})
		fades := 0
		for tick := 0; tick < 120; tick++ {
			point := float32(0)
			if tick >= 20 && tick < 27 || tick >= 60 && tick < 100 { // tick 27 interrupts the fade
				point = 1
			}
			if on > 0 && tick == on {
				l.SetWeight(1)
			}
			layered.Set("point", point)
			alone.Set("point", point)
			p.Advance(lyDT)
			alone.Step(lyDT)
			lower.Advance(lyDT)
			got, want, legs := nodeTRS(m), nodeTRS(m2), nodeTRS(m3)
			sameLower(t, tick, got, legs)
			if tick < on {
				want = legs // the layer is off: the base alone
			}
			for _, j := range lyUpper {
				if got[j] != want[j] {
					t.Fatalf("layer on from tick %d, tick %d joint %d: %+v under the layer's machine, %+v under the same machine alone", on, tick, j, got[j], want[j])
				}
			}
			if layered.State() != alone.State() {
				t.Fatalf("tick %d: states %s and %s", tick, layered.State(), alone.State())
			}
			if f, _ := l.Player().Fading(); f {
				fades++
			}
		}
		if fades < 30 {
			t.Errorf("the layer's machine was in a crossfade on %d ticks", fades)
		}
	}
}

// TestAnimLayersStackedAndIK: a second layer covers the first on the joint
// both mask and leaves the first alone elsewhere; an IK goal on a layered
// joint is solved after the layers (the joint aims at its target) and never
// writes the node pose, which stays the layered one.
func TestAnimLayersStackedAndIK(t *testing.T) {
	build := func(second, ik bool) (*Model, *AnimationPlayer) {
		m, clips := layerRig()
		p := NewAnimationPlayer(m, clips)
		p.Play("Walk", PlayOpts{Loop: true})
		l := mustLayer(t, p, "upper", upperMask(t, m))
		if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		if second {
			arm, _ := NewJointMask(m).Add("ArmL", 1)
			l2 := mustLayer(t, p, "arm", arm)
			// The same clip at another speed: another pose of the arm.
			if err := l2.Play("Wave", PlayOpts{Loop: true, Speed: 0.5}); err != nil {
				t.Fatal(err)
			}
		}
		if ik {
			g, err := m.IK().AddAim("ArmR")
			if err != nil {
				t.Fatal(err)
			}
			g.Target = core.V3(3, 2, 1)
		}
		return m, p
	}
	one, pOne := build(false, false)
	two, pTwo := build(true, false)
	aim, pAim := build(false, true)
	base, pBase := layerRig()
	bp := NewAnimationPlayer(base, pBase)
	bp.Play("Walk", PlayOpts{Loop: true})
	for i := 0; i < 90; i++ {
		pOne.Advance(lyDT)
		pTwo.Advance(lyDT)
		pAim.Advance(lyDT)
		bp.Advance(lyDT)
		a, b, c, w := nodeTRS(one), nodeTRS(two), nodeTRS(aim), nodeTRS(base)
		for j := 0; j < lyCount; j++ {
			if j != lyArmL && a[j] != b[j] {
				t.Fatalf("tick %d joint %d: the second layer moved a joint outside its mask", i, j)
			}
		}
		sameLower(t, i, b, w)
		if a[lyArmL] == b[lyArmL] {
			t.Fatalf("tick %d: the second layer did not cover the first on ArmL", i)
		}
		if c != a {
			t.Fatalf("tick %d: IK wrote the node pose", i)
		}
		at := matPos(aim.worlds[lyArmR])
		fwd := aim.worlds[lyArmR].MulDir(core.V3(0, 0, 1)).Normalize()
		if d := fwd.Dot(core.V3(3, 2, 1).Sub(at).Normalize()); d < 0.9999 {
			t.Fatalf("tick %d: the aimed arm is off its target (cos %v): IK did not run after the layers", i, d)
		}
		if one.worlds[lyArmR] == aim.worlds[lyArmR] {
			t.Fatalf("tick %d: the goal did not move the arm", i)
		}
		if aim.worlds[lyLegL] != base.worlds[lyLegL] {
			t.Fatalf("tick %d: a leg's world matrix moved", i)
		}
	}
}

// TestAnimLayerAdditive: an additive layer adds its clip's difference
// from the reference pose. Over a base that stands in that reference pose
// the result is the layer's clip; a layer standing in its own reference
// adds nothing; at half weight the translation is half the difference; and
// the lower body is never touched.
func TestAnimLayerAdditive(t *testing.T) {
	near := func(a, b trs, eps float32) bool {
		q := a.R.X*b.R.X + a.R.Y*b.R.Y + a.R.Z*b.R.Z + a.R.W*b.R.W
		return a.T.Sub(b.T).Length() <= eps && a.S.Sub(b.S).Length() <= eps && math32.Abs(q) >= 1-eps
	}
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Point", PlayOpts{}) // held at its first pose: the reference
	p.Stop()
	held := nodeTRS(m)
	l := mustLayer(t, p, "upper", upperMask(t, m))
	l.Additive = true
	if err := l.SetReference("Point", 0); err != nil {
		t.Fatal(err)
	}
	rest, wave := gltf.NewPose(m.nodes), gltf.NewPose(m.nodes)
	sample := func(clip int, at float32) {
		wave.Reset(rest)
		clips[clip].SampleInto(at, wave)
	}
	// 1. The base in the reference pose, the layer playing Wave: Wave.
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	for _, at := range []float32{0.1, 0.33, 0.6} {
		l.Player().Seek(at) // the base is stopped; a Seek on the layer re-poses
		got := nodeTRS(m)
		sameLower(t, 0, got, held)
		sample(1, at)
		for _, j := range lyUpper {
			if want := (trs{wave.T[j], wave.R[j], wave.S[j]}); !near(got[j], want, 1e-5) {
				t.Errorf("Wave at %v over its reference, joint %d: %+v, want %+v", at, j, got[j], want)
			}
		}
	}
	// 2. Half weight: half the translation difference, exactly.
	l.SetWeight(0.5)
	l.Player().Seek(0.33)
	got := nodeTRS(m)
	sample(1, 0.33)
	ref := gltf.NewPose(m.nodes)
	ref.Reset(rest)
	clips[3].SampleInto(0, ref)
	for _, j := range lyUpper {
		if want := held[j].T.Add(wave.T[j].Sub(ref.T[j]).Scale(0.5)); got[j].T != want {
			t.Errorf("half weight, joint %d: translation %v, want %v", j, got[j].T, want)
		}
		if got[j] == held[j] {
			t.Errorf("half weight, joint %d: nothing added", j)
		}
	}
	// 3. The layer standing in its reference over a walking base: nothing.
	m2, _ := layerRig()
	p2 := NewAnimationPlayer(m2, clips)
	p2.Play("Walk", PlayOpts{Loop: true})
	l2 := mustLayer(t, p2, "upper", upperMask(t, m2))
	l2.Additive = true
	if err := l2.SetReference("Wave", 0); err != nil {
		t.Fatal(err)
	}
	if err := l2.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	l2.Player().Stop() // stays at 0
	m3, _ := layerRig()
	p3 := NewAnimationPlayer(m3, clips)
	p3.Play("Walk", PlayOpts{Loop: true})
	for i := 0; i < 40; i++ {
		p2.Advance(lyDT)
		p3.Advance(lyDT)
		got, want := nodeTRS(m2), nodeTRS(m3)
		sameLower(t, i, got, want)
		for _, j := range lyUpper {
			if !near(got[j], want[j], 1e-6) {
				t.Fatalf("tick %d joint %d: a layer in its reference pose added %+v to %+v", i, j, got[j], want[j])
			}
		}
	}
	// 4. Without SetReference the reference is the rest pose.
	if err := l2.SetReference("", 0); err != nil {
		t.Fatal(err)
	}
	p2.Advance(lyDT)
	p3.Advance(lyDT)
	if got, want := nodeTRS(m2), nodeTRS(m3); near(got[lyArmL], want[lyArmL], 1e-3) {
		t.Error("against the rest pose the Wave clip's first pose adds nothing")
	}
}

// The cost of layers on the 60-joint rig, against BenchmarkAnimAdvanceRig60
// (the base alone) and BenchmarkAnimAdvanceRig60Fade (two whole clips).
func benchLayers(b *testing.B, masks [][2]int, weight float32, smooth bool) {
	m, clips := benchRig(60, 300, false, smooth, 1)
	_, other := benchRig(60, 300, false, smooth, 2)
	other[0].Name = "other"
	clips = append(clips, other[0])
	p := NewAnimationPlayer(m, clips)
	p.PlayIndex(0, PlayOpts{Loop: true})
	for i, r := range masks {
		mask := NewJointMask(m)
		for j := r[0]; j < r[1]; j++ {
			if _, err := mask.AddAt(j, 1); err != nil {
				b.Fatal(err)
			}
		}
		l, err := p.Layers().Add(fmt.Sprint("layer", i), mask)
		if err != nil {
			b.Fatal(err)
		}
		l.SetWeight(weight)
		if err := l.Play("other", PlayOpts{Loop: true}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Advance(lyDT)
	}
}

// One override layer on half the joints, at half weight (every masked
// joint is a slerp).
func BenchmarkAnimAdvanceRig60Layer(b *testing.B) { benchLayers(b, [][2]int{{30, 60}}, 0.5, false) }

// The same on the slow motion of a capture, against
// BenchmarkAnimAdvanceRig60Smooth.
func BenchmarkAnimAdvanceRig60SmoothLayer(b *testing.B) {
	benchLayers(b, [][2]int{{30, 60}}, 0.5, true)
}

// The same at full weight (a copy per joint).
func BenchmarkAnimAdvanceRig60LayerFull(b *testing.B) { benchLayers(b, [][2]int{{30, 60}}, 1, false) }

// One layer on ten joints: an arm.
func BenchmarkAnimAdvanceRig60Layer10(b *testing.B) { benchLayers(b, [][2]int{{50, 60}}, 0.5, false) }

// Two layers: half the joints, and ten of those again.
func BenchmarkAnimAdvanceRig60TwoLayers(b *testing.B) {
	benchLayers(b, [][2]int{{30, 60}, {50, 60}}, 0.5, false)
}

// A layer at weight 0: its time runs, nothing is sampled.
func BenchmarkAnimAdvanceRig60LayerOff(b *testing.B) { benchLayers(b, [][2]int{{30, 60}}, 0, false) }
