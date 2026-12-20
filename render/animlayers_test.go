package render

import (
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Roadmap G3-26: a walker of two branches, legs under Hips and arms under
// Spine, with a Walk clip on every joint and a Wave clip on the upper body.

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
	walk := clip("Walk", 1, 0, lyRoot, lyHips, lyLegL, lyLegR, lySpine, lyArmL, lyArmR)
	wave := clip("Wave", 0.7, 2, lySpine, lyArmL, lyArmR)
	return &Model{nodes: nodes, roots: []int{lyRoot}}, []gltf.Animation{walk, wave}
}

type trs struct {
	T core.Vec3
	R core.Quat
	S core.Vec3
}

func nodeTRS(m *Model) [lyCount]trs {
	var out [lyCount]trs
	for i := range out {
		out[i] = trs{m.nodes[i].T, m.nodes[i].R, m.nodes[i].S}
	}
	return out
}

// runLayered walks for ticks ticks with an upper-body Wave layer at the
// given weight (no layer at all for weight < 0) and returns the pose and the
// worlds of every tick, and the layer's clip time.
func runLayered(t *testing.T, ticks int, weight float32, spine float32) (poses [][lyCount]trs, worlds [][]core.Mat4, waveT []float32) {
	t.Helper()
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	var l *AnimLayer
	if weight >= 0 {
		mask, err := NewJointMask(m).AddBelow("Spine", 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = mask.Add("Spine", spine); err != nil {
			t.Fatal(err)
		}
		if l, err = p.Layers().Add("upper", mask); err != nil {
			t.Fatal(err)
		}
		l.SetWeight(weight)
		if err = l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < ticks; i++ {
		p.Advance(1.0 / 60)
		poses = append(poses, nodeTRS(m))
		worlds = append(worlds, append([]core.Mat4(nil), m.worlds...))
		if l != nil {
			waveT = append(waveT, l.Position())
		}
	}
	return
}

// TestAnimLayerMask: with a Wave layer on the upper body, every tick's
// lower-body joints are bit for bit the base-only run's, the arms are the
// Wave clip's own sample at full weight, the spine (mask weight 0.5) is the
// mix a crossfade would make, and a layer at weight 0 changes nothing.
func TestAnimLayerMask(t *testing.T) {
	const ticks = 150
	base, baseWorlds, _ := runLayered(t, ticks, -1, 0)
	full, _, waveT := runLayered(t, ticks, 1, 0.5)
	zero, zeroWorlds, _ := runLayered(t, ticks, 0, 0.5)
	half, _, _ := runLayered(t, ticks, 0.5, 1)

	m, clips := layerRig()
	rest, want := gltf.NewPose(m.nodes), gltf.NewPose(m.nodes)
	differs := false
	for i := 0; i < ticks; i++ {
		for _, j := range []int{lyRoot, lyHips, lyLegL, lyLegR} {
			if full[i][j] != base[i][j] || half[i][j] != base[i][j] {
				t.Fatalf("tick %d joint %d: lower body moved by the layer: %+v, base %+v", i, j, full[i][j], base[i][j])
			}
		}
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
}

// TestAnimLayerErrors: a mask naming a joint the model does not have, a
// layer clip the player does not have, a mask of another model and a layer
// name used twice are errors.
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
	mask, _ := NewJointMask(m).AddBelow("Spine", 1)
	for j, want := range []float32{0, 0, 0, 0, 1, 1, 1} {
		if mask.Weight(j) != want {
			t.Errorf("mask weight of joint %d: %v, want %v", j, mask.Weight(j), want)
		}
	}
	l, err := p.Layers().Add("upper", mask)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Play("Dance", PlayOpts{}); err == nil {
		t.Error("Play of an unknown clip: no error")
	}
	if _, err := p.Layers().Add("upper", mask); err == nil {
		t.Error("a second layer of the same name: no error")
	}
	other, _ := benchRig(3, 2, false, false, 1)
	if _, err := p.Layers().Add("other", NewJointMask(other)); err == nil {
		t.Error("a mask of another model: no error")
	}
}

// TestAnimLayerNoAllocs: a layered Advance allocates nothing once warm.
func TestAnimLayerNoAllocs(t *testing.T) {
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	mask, _ := NewJointMask(m).AddBelow("Spine", 1)
	l, _ := p.Layers().Add("upper", mask)
	l.SetWeight(0.5)
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	p.Advance(1.0 / 60)
	if n := testing.AllocsPerRun(200, func() { p.Advance(1.0 / 60) }); n != 0 {
		t.Errorf("a layered Advance allocates %v times", n)
	}
}

// runAction walks for ticks ticks and, if at >= 0, starts a Wave action of
// n ticks (fades in, out) on the upper body before the Advance of tick at.
func runAction(t *testing.T, ticks, at, n, in, out int) (poses [][lyCount]trs, eff []float32) {
	t.Helper()
	m, clips := layerRig()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	mask, _ := NewJointMask(m).AddBelow("Spine", 1)
	l, err := p.Layers().Add("upper", mask)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < ticks; i++ {
		if i == at {
			if err := l.PlayAction("Wave", n, in, out); err != nil {
				t.Fatal(err)
			}
		}
		p.Advance(1.0 / 60)
		poses = append(poses, nodeTRS(m))
		eff = append(eff, l.Effective())
	}
	return
}

// TestAnimLayerActionBlendsOutOnTick (the G3-26 acceptance): an upper-body
// action started at tick 20, 30 ticks long with a 6-tick fade in and a
// 9-tick fade out, leaves the legs bit for bit the base-only walk on every
// tick, has the documented envelope on every tick, and is exactly gone on
// tick 49 (its 30th): from there the whole pose is the base-only run's. A
// replay gives the same poses.
func TestAnimLayerActionBlendsOutOnTick(t *testing.T) {
	const ticks, at, n, in, out = 90, 20, 30, 6, 9
	base, _ := runAction(t, ticks, -1, n, in, out)
	got, eff := runAction(t, ticks, at, n, in, out)
	again, eff2 := runAction(t, ticks, at, n, in, out)
	moved := 0
	for i := 0; i < ticks; i++ {
		if got[i] != again[i] || eff[i] != eff2[i] {
			t.Fatalf("tick %d: the replay differs", i)
		}
		want := float32(0)
		if k := i - at + 1; k >= 1 && k < n {
			want = min(1, float32(k)/in, float32(n-k)/out)
		}
		if eff[i] != want {
			t.Fatalf("tick %d: layer weight %v, want %v", i, eff[i], want)
		}
		for _, j := range []int{lyRoot, lyHips, lyLegL, lyLegR} {
			if got[i][j] != base[i][j] {
				t.Fatalf("tick %d joint %d: the action moved the lower body", i, j)
			}
		}
		if i < at || i >= at+n-1 {
			if got[i] != base[i] {
				t.Fatalf("tick %d: outside the action the pose is not the base's", i)
			}
		} else if got[i][lyArmL] != base[i][lyArmL] {
			moved++
		}
	}
	if eff[at+n-2] != float32(1)/out || eff[at+n-1] != 0 || eff[at+in-1] != 1 {
		t.Errorf("envelope ends: last tick %v, after %v, fade-in done %v", eff[at+n-2], eff[at+n-1], eff[at+in-1])
	}
	if moved != n-1 {
		t.Errorf("the action moved the arm on %d ticks, want %d", moved, n-1)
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
		upper, _ := NewJointMask(m).AddBelow("Spine", 1)
		l, err := p.Layers().Add("upper", upper)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		if second {
			arm, _ := NewJointMask(m).Add("ArmL", 1)
			l2, err := p.Layers().Add("arm", arm)
			if err != nil {
				t.Fatal(err)
			}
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
		pOne.Advance(1.0 / 60)
		pTwo.Advance(1.0 / 60)
		pAim.Advance(1.0 / 60)
		bp.Advance(1.0 / 60)
		a, b, c, w := nodeTRS(one), nodeTRS(two), nodeTRS(aim), nodeTRS(base)
		for j := 0; j < lyCount; j++ {
			if j != lyArmL && a[j] != b[j] {
				t.Fatalf("tick %d joint %d: the second layer moved a joint outside its mask", i, j)
			}
			if j < lySpine && b[j] != w[j] {
				t.Fatalf("tick %d joint %d: lower body moved under two layers", i, j)
			}
		}
		if i > 0 && a[lyArmL] == b[lyArmL] {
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
		if aim.worlds[lyLegL] != base.worlds[lyLegL] {
			t.Fatalf("tick %d: a leg's world matrix moved", i)
		}
	}
}

// One actor's frame on the 60-joint rig with an override layer on the
// joints from 30 up, against BenchmarkAnimAdvanceRig60.
func BenchmarkAnimAdvanceRig60Layer(b *testing.B) {
	m, clips := benchRig(60, 300, false, false, 1)
	_, other := benchRig(60, 300, false, false, 2)
	other[0].Name = "other"
	clips = append(clips, other[0])
	p := NewAnimationPlayer(m, clips)
	p.PlayIndex(0, PlayOpts{Loop: true})
	mask := NewJointMask(m)
	for j := 30; j < 60; j++ {
		mask.AddAt(j, 0.5)
	}
	l, err := p.Layers().Add("upper", mask)
	if err != nil {
		b.Fatal(err)
	}
	if err := l.Play("other", PlayOpts{Loop: true}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Advance(1.0 / 60)
	}
}

// TestAnimLayerActionAfterBaseFinished: when the base clip does not loop
// and has ended, an action on a layer still plays over the held end pose
// and is gone on its tick, leaving that end pose bit for bit.
func TestAnimLayerActionAfterBaseFinished(t *testing.T) {
	const ticks, at, n, in, out = 130, 80, 30, 6, 9
	run := func(action bool) (poses [][lyCount]trs, eff []float32) {
		m, clips := layerRig()
		p := NewAnimationPlayer(m, clips)
		p.Play("Walk", PlayOpts{}) // 1 s, once
		mask, _ := NewJointMask(m).AddBelow("Spine", 1)
		l, err := p.Layers().Add("upper", mask)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < ticks; i++ {
			if action && i == at {
				if !p.Finished() {
					t.Fatalf("tick %d: the base clip has not finished", i)
				}
				if err := l.PlayAction("Wave", n, in, out); err != nil {
					t.Fatal(err)
				}
			}
			p.Advance(1.0 / 60)
			poses = append(poses, nodeTRS(m))
			eff = append(eff, l.Effective())
		}
		return
	}
	base, _ := run(false)
	got, eff := run(true)
	moved := 0
	for i := 0; i < ticks; i++ {
		want := float32(0)
		if k := i - at + 1; k >= 1 && k < n {
			want = min(1, float32(k)/in, float32(n-k)/out)
		}
		if eff[i] != want {
			t.Fatalf("tick %d: layer weight %v, want %v", i, eff[i], want)
		}
		for _, j := range []int{lyRoot, lyHips, lyLegL, lyLegR} {
			if got[i][j] != base[i][j] {
				t.Fatalf("tick %d joint %d: the action moved the lower body", i, j)
			}
		}
		if i < at || i >= at+n-1 {
			if got[i] != base[i] {
				t.Fatalf("tick %d: outside the action the pose is not the base's", i)
			}
		} else if got[i][lyArmL] != base[i][lyArmL] {
			moved++
		}
	}
	if moved != n-1 {
		t.Errorf("the action moved the arm on %d ticks after the base ended, want %d", moved, n-1)
	}
}
