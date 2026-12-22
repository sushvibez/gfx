package render

import (
	"fmt"
	"math"
	"math/rand"
	"runtime"
	"strings"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Reviewer tests for roadmap G3-26 (animation layers with joint masks).
//
// The rig: legs and a tail under Hips, arms and a head under Spine, a Prop
// authored as a matrix under ArmR and a Hat under Head. No clip drives the
// Tail and no mask holds it. Only Nod drives the Hat.

const (
	rvRoot = iota
	rvHips
	rvLegL
	rvLegR
	rvSpine
	rvArmL
	rvArmR
	rvHead
	rvProp
	rvTail
	rvHat
	rvN
)

var rv326Names = [rvN]string{"Root", "Hips", "LegL", "LegR", "Spine", "ArmL", "ArmR", "Head", "Prop", "Tail", "Hat"}

// rv326Lower is everything outside the Spine's subtree.
var rv326Lower = []int{rvRoot, rvHips, rvLegL, rvLegR, rvTail}

func rv326Model() *Model {
	nodes := make([]gltf.Node, rvN)
	for i := range nodes {
		f := float32(i)
		nodes[i] = gltf.Node{Name: rv326Names[i], Mesh: -1, Skin: -1,
			T: core.V3(0.1*f, 0.4+0.03*f, -0.02*f),
			R: core.QuatAxisAngle(core.V3(0, 0, 1), 0.05*f),
			S: core.V3(1, 1+0.01*f, 1), HasTRS: true}
		nodes[i].RecomputeLocal()
	}
	nodes[rvProp] = gltf.Node{Name: "Prop", Mesh: -1, Skin: -1,
		Local: core.Mat4Translate(core.V3(0.3, 0.1, 0.2)).Mul(core.QuatAxisAngle(core.V3(0, 1, 0), 0.6).Mat4())}
	nodes[rvRoot].Children = []int{rvHips, rvSpine}
	nodes[rvHips].Children = []int{rvLegL, rvLegR, rvTail}
	nodes[rvSpine].Children = []int{rvArmL, rvArmR, rvHead}
	nodes[rvArmR].Children = []int{rvProp}
	nodes[rvHead].Children = []int{rvHat}
	m := &Model{nodes: nodes, roots: []int{rvRoot}}
	m.updateWorlds()
	return m
}

// rv326Track is a joint and which of its components ("t", "r", "s") a clip
// keys.
type rv326Track struct {
	node  int
	paths string
}

func rv326Clip(name string, d, seed float32, tracks ...rv326Track) gltf.Animation {
	a := gltf.Animation{Name: name, Duration: d}
	for _, tr := range tracks {
		keys := 4 + (tr.node+len(name))%5
		if d == 0 {
			keys = 1
		}
		times := make([]float32, keys)
		vt, vs := make([]core.Vec3, keys), make([]core.Vec3, keys)
		vr := make([]core.Quat, keys)
		for k := range times {
			ph := float32(0)
			if keys > 1 {
				ph = float32(k) / float32(keys-1)
			}
			times[k] = d * ph
			x := seed + 0.7*float32(tr.node) + 2*math32.Pi*ph
			vt[k] = core.V3(0.2*math32.Sin(x), 0.5+0.1*math32.Cos(x), 0.05*seed)
			vr[k] = core.Quat{X: 0.4 * math32.Sin(x), Y: 0.2 * math32.Cos(x), Z: 0.1 * seed, W: 1}.Normalize()
			vs[k] = core.V3(1+0.1*math32.Sin(x), 1+0.05*math32.Cos(x), 1+0.02*seed)
		}
		step := (tr.node+int(seed))%4 == 0
		for _, c := range tr.paths {
			switch c {
			case 't':
				a.Channels = append(a.Channels, gltf.AnimChannel{Node: tr.node, Path: gltf.PathTranslation, Times: times, Vec: vt, Step: step})
			case 'r':
				a.Channels = append(a.Channels, gltf.AnimChannel{Node: tr.node, Path: gltf.PathRotation, Times: times, Rot: vr, Step: step})
			case 's':
				a.Channels = append(a.Channels, gltf.AnimChannel{Node: tr.node, Path: gltf.PathScale, Times: times, Vec: vs, Step: step})
			}
		}
	}
	return a
}

// rv326Clips: Walk drives the body, Stride and Idle parts of it, Wave and
// Point the arms and the matrix Prop, Nod the Head and the Hat, Lean the
// Spine and (outside the upper mask) the Hips, Still is one key on ArmL in
// a clip of no length.
func rv326Clips() []gltf.Animation {
	all := func(paths string, nodes ...int) []rv326Track {
		out := make([]rv326Track, len(nodes))
		for i, n := range nodes {
			out[i] = rv326Track{n, paths}
		}
		return out
	}
	return []gltf.Animation{
		rv326Clip("Walk", 1, 0, all("trs", rvRoot, rvHips, rvLegL, rvLegR, rvSpine, rvArmL, rvArmR, rvHead)...),
		rv326Clip("Stride", 0.8, 1, all("trs", rvRoot, rvHips, rvLegL, rvLegR)...),
		rv326Clip("Idle", 1.3, 2, all("r", rvRoot, rvHips, rvSpine)...),
		rv326Clip("Wave", 0.7, 3, rv326Track{rvSpine, "trs"}, rv326Track{rvArmL, "trs"}, rv326Track{rvArmR, "trs"}, rv326Track{rvProp, "tr"}),
		rv326Clip("Point", 0.5, 4, rv326Track{rvArmR, "r"}, rv326Track{rvProp, "s"}),
		rv326Clip("Nod", 0.6, 5, rv326Track{rvHead, "r"}, rv326Track{rvHat, "trs"}),
		rv326Clip("Lean", 0.9, 6, rv326Track{rvSpine, "tr"}, rv326Track{rvHips, "r"}),
		rv326Clip("Still", 0, 7, rv326Track{rvArmL, "trs"}),
	}
}

var rv326BaseClips = []string{"Walk", "Stride", "Idle", "Lean", "Nod"}
var rv326AllClips = []string{"Walk", "Stride", "Idle", "Wave", "Point", "Nod", "Lean", "Still"}

type rv326TRS struct {
	T core.Vec3
	R core.Quat
	S core.Vec3
}

type rv326Node struct {
	rv326TRS
	Local  core.Mat4
	HasTRS bool
}

func rv326NodeOf(m *Model, j int) rv326Node {
	nd := &m.nodes[j]
	return rv326Node{rv326TRS{nd.T, nd.R, nd.S}, nd.Local, nd.HasTRS}
}

func rv326Snap(m *Model) (out [rvN]rv326Node) {
	for j := range out {
		out[j] = rv326NodeOf(m, j)
	}
	return out
}

// rv326Bits is a node as bits, so +0 and -0 differ and a NaN equals itself.
func rv326Bits(n rv326Node) (b [27]uint32) {
	f := [10]float32{n.T.X, n.T.Y, n.T.Z, n.R.X, n.R.Y, n.R.Z, n.R.W, n.S.X, n.S.Y, n.S.Z}
	for i, v := range f {
		b[i] = math.Float32bits(v)
	}
	for i, v := range n.Local {
		b[10+i] = math.Float32bits(v)
	}
	if n.HasTRS {
		b[26] = 1
	}
	return b
}

func rv326Same(a, b rv326Node) bool { return rv326Bits(a) == rv326Bits(b) }

func rv326MatBits(m core.Mat4) (b [16]uint32) {
	for i, v := range m {
		b[i] = math.Float32bits(v)
	}
	return b
}

func rv326Finite(n rv326Node) bool {
	f := [10]float32{n.T.X, n.T.Y, n.T.Z, n.R.X, n.R.Y, n.R.Z, n.R.W, n.S.X, n.S.Y, n.S.Z}
	for _, v := range f {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
	}
	for _, v := range n.Local {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
	}
	return true
}

func rv326Near(a, b rv326TRS, tol float32) bool {
	d := [10]float32{a.T.X - b.T.X, a.T.Y - b.T.Y, a.T.Z - b.T.Z, a.R.X - b.R.X, a.R.Y - b.R.Y, a.R.Z - b.R.Z, a.R.W - b.R.W,
		a.S.X - b.S.X, a.S.Y - b.S.Y, a.S.Z - b.S.Z}
	for _, v := range d {
		if !(math32.Abs(v) <= tol) {
			return false
		}
	}
	return true
}

// rv326FK is the world matrix of every node from the nodes' Local alone.
func rv326FK(m *Model) (out [rvN]core.Mat4) {
	var walk func(i int, parent core.Mat4)
	walk = func(i int, parent core.Mat4) {
		out[i] = parent.Mul(m.nodes[i].Local)
		for _, c := range m.nodes[i].Children {
			walk(c, out[i])
		}
	}
	for _, r := range m.roots {
		walk(r, core.Mat4Identity())
	}
	return out
}

func rv326Mask(t testing.TB, m *Model, build func(k *JointMask) error) *JointMask {
	t.Helper()
	k := NewJointMask(m)
	if err := build(k); err != nil {
		t.Fatal(err)
	}
	return k
}

// rv326Upper is the Spine and everything below it, all at weight 1.
func rv326Upper(t testing.TB, m *Model) *JointMask {
	t.Helper()
	return rv326Mask(t, m, func(k *JointMask) error { _, err := k.AddBelow("Spine", 1); return err })
}

func rv326Add(t testing.TB, p *AnimationPlayer, name string, mask *JointMask) *AnimLayer {
	t.Helper()
	l, err := p.Layers().Add(name, mask)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// rv326Env is the documented envelope of an action on its i-th tick
// (0 ≤ i < n): min(1, (i+1)/in, (n-i)/out), a fade of 0 being a cut.
func rv326Env(i, n, in, out int) float32 {
	e := float32(1)
	if in > 0 {
		e = min(e, float32(i+1)/float32(in))
	}
	if out > 0 {
		e = min(e, float32(n-i)/float32(out))
	}
	return e
}

var rv326DTs = []float32{1.0 / 60, 1.0 / 60, 1.0 / 30, 1.0 / 144, 0.11, 0, 1.0 / 60, 0.5, 1.0 / 90}

// --- the acceptance sentence -------------------------------------------

// An upper-body action over a walk, at uneven dt: every joint outside the
// mask is bit for bit the walker's without the layer on every tick (pose,
// Local and world matrix); the action's weight is the documented envelope
// on every tick; at full weight the masked joints are the action clip's
// own; and from the tick after its last the whole model is bit for bit the
// walker without the layer.
func TestReviewG326UpperActionKeepsLowerWalk(t *testing.T) {
	const at, n, in, out = 17, 23, 5, 7
	clips := rv326Clips()
	m, mr, mw := rv326Model(), rv326Model(), rv326Model()
	p, pr, pw := NewAnimationPlayer(m, clips), NewAnimationPlayer(mr, clips), NewAnimationPlayer(mw, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	pr.Play("Walk", PlayOpts{Loop: true})
	l := rv326Add(t, p, "upper", rv326Upper(t, m))
	full, moved := 0, 0
	for tick := 0; tick < 80; tick++ {
		if tick == at {
			if err := l.PlayAction("Wave", n, in, out); err != nil {
				t.Fatal(err)
			}
			pw.Play("Wave", PlayOpts{}) // the same clip alone, from the same tick
		}
		dt := rv326DTs[tick%len(rv326DTs)]
		p.Advance(dt)
		pr.Advance(dt)
		pw.Advance(dt)
		got, base := rv326Snap(m), rv326Snap(mr)
		for _, j := range rv326Lower {
			if !rv326Same(got[j], base[j]) {
				t.Fatalf("tick %d: %s is not the walker's: %+v, alone %+v", tick, rv326Names[j], got[j], base[j])
			}
			if rv326MatBits(m.worlds[j]) != rv326MatBits(mr.worlds[j]) {
				t.Fatalf("tick %d: the world matrix of %s is not the walker's", tick, rv326Names[j])
			}
		}
		i := tick - at
		acting := i >= 0 && i < n
		want := float32(0)
		if acting {
			want = rv326Env(i, n, in, out)
		}
		if e := l.Effective(); e != want {
			t.Fatalf("tick %d (action tick %d): Effective %v, want %v", tick, i, e, want)
		}
		if l.Acting() != acting {
			t.Fatalf("tick %d: Acting %v", tick, l.Acting())
		}
		if !acting {
			for j := range got {
				if !rv326Same(got[j], base[j]) {
					t.Fatalf("tick %d (action tick %d): no action, yet %s is %+v and the walker's is %+v", tick, i, rv326Names[j], got[j], base[j])
				}
			}
			if m.worlds[rvProp] != mr.worlds[rvProp] || m.worlds[rvHat] != mr.worlds[rvHat] {
				t.Fatalf("tick %d: no action, yet the world matrices differ from the walker's", tick)
			}
			if i >= n && l.Player().Current() != "" {
				t.Fatalf("tick %d: the action is over and the layer still has clip %q", tick, l.Player().Current())
			}
			continue
		}
		if !rv326Same(got[rvArmL], base[rvArmL]) {
			moved++
		}
		if want == 1 {
			full++
			wave := rv326Snap(mw)
			for _, j := range []int{rvSpine, rvArmL, rvArmR} {
				if got[j].rv326TRS != wave[j].rv326TRS {
					t.Fatalf("tick %d: at full weight %s is %+v, the Wave clip alone gives %+v", tick, rv326Names[j], got[j].rv326TRS, wave[j].rv326TRS)
				}
			}
			// The Head is in the mask but Wave has no channel for it: the walk's.
			if !rv326Same(got[rvHead], base[rvHead]) {
				t.Fatalf("tick %d: Wave has no Head channel, yet the Head is not the walker's", tick)
			}
		}
	}
	if wantFull := n - (in - 1) - (out - 1); full != wantFull {
		t.Errorf("the action was at full weight on %d ticks, want %d", full, wantFull)
	}
	if moved != n {
		t.Errorf("the action moved the arm on %d of its %d ticks", moved, n)
	}
}

// --- the rules, held against random scripts ----------------------------

// rv326Shadow is the reviewer's own model of one layer, from the rules in
// the documentation: tick counts for the weight, and a plain player on a
// model of its own for the clip.
type rv326Shadow struct {
	l               *AnimLayer
	mask            [rvN]float32
	weight          float32
	from, to        float32
	rampK, rampN    int
	n, k, fin, fout int
	loaded          bool
	refClip         int
	refT            float32
	m               *Model
	p               *AnimationPlayer
}

func (s *rv326Shadow) eff() float32 {
	if !s.loaded {
		return 0
	}
	if s.n > 0 {
		return s.weight * rv326Env(s.k-1, s.n, s.fin, s.fout)
	}
	return s.weight
}

type rv326Sim struct {
	t     testing.TB
	seed  int64
	rng   *rand.Rand
	clips []gltf.Animation
	m, mr *Model // with layers, and the base alone
	p, pr *AnimationPlayer
	rest  gltf.Pose
	ref   gltf.Pose
	ls    []*rv326Shadow
	log   []string
	tick  int
	trace []uint32

	// What the script reached, so a pass is not an empty one.
	stats                rv326Stats
	wasMixed, propWasMix bool

	// stopped is whether Stop holds the base: set by the base's Stop,
	// cleared by its Resume and its Play. (Review round 1, finding 4: Stop
	// holds the layers of a base whose clip has ended or that never
	// played too, so the script can no longer read "held" off the base
	// player's IsPlaying, Finished and Current, as it first did.)
	stopped bool
}

// rv326Stats counts the ticks of a script on which a case came up.
type rv326Stats struct {
	ticks     int // Advances that were ticks
	held      int // Advances of a stopped base
	mixed     int // a layer had a share of some joint
	unled     int // ... of a joint the base's pose does not drive
	stacked   int // two layers or more had a share of one joint
	additive  int // an additive layer had a share
	partial   int // a share strictly between 0 and 1
	allOut    int // the tick on which the last layer left
	propBack  int // the tick on which the matrix Prop was put back
	baseFade  int // the base was in a crossfade under a layer
	baseEnded int // the base's clip had ended under a layer
}

func (a *rv326Stats) add(b rv326Stats) {
	a.ticks, a.held, a.mixed, a.unled = a.ticks+b.ticks, a.held+b.held, a.mixed+b.mixed, a.unled+b.unled
	a.stacked, a.additive, a.partial = a.stacked+b.stacked, a.additive+b.additive, a.partial+b.partial
	a.allOut, a.propBack, a.baseFade, a.baseEnded = a.allOut+b.allOut, a.propBack+b.propBack, a.baseFade+b.baseFade, a.baseEnded+b.baseEnded
}

func rv326NewSim(t testing.TB, seed int64) *rv326Sim {
	s := &rv326Sim{t: t, seed: seed, rng: rand.New(rand.NewSource(seed)), clips: rv326Clips(), m: rv326Model(), mr: rv326Model()}
	s.p, s.pr = NewAnimationPlayer(s.m, s.clips), NewAnimationPlayer(s.mr, s.clips)
	fresh := rv326Model()
	s.rest, s.ref = gltf.NewPose(fresh.nodes), gltf.NewPose(fresh.nodes)
	masks := []*JointMask{
		rv326Mask(t, s.m, func(k *JointMask) error {
			if _, err := k.AddBelow("Spine", 1); err != nil {
				return err
			}
			_, err := k.Add("Spine", 0.5)
			return err
		}),
		rv326Mask(t, s.m, func(k *JointMask) error { _, err := k.AddBelow("ArmR", 1); return err }),
		rv326Mask(t, s.m, func(k *JointMask) error {
			if _, err := k.Add("Head", 0.75); err != nil {
				return err
			}
			_, err := k.Add("Hat", 1)
			return err
		}),
	}
	for i, k := range masks {
		sh := &rv326Shadow{l: rv326Add(t, s.p, fmt.Sprintf("layer%d", i), k), weight: 1, refClip: -1}
		for j := range sh.mask {
			sh.mask[j] = k.Weight(j)
		}
		sh.m = rv326Model()
		sh.p = NewAnimationPlayer(sh.m, s.clips)
		s.ls = append(s.ls, sh)
	}
	return s
}

func (s *rv326Sim) note(format string, args ...any) {
	s.log = append(s.log, fmt.Sprintf("tick %d: ", s.tick)+fmt.Sprintf(format, args...))
}

func (s *rv326Sim) fail(format string, args ...any) {
	s.t.Helper()
	from := max(len(s.log)-25, 0)
	s.t.Fatalf("seed %d tick %d: %s\nthe script's last steps:\n  %s", s.seed, s.tick, fmt.Sprintf(format, args...), strings.Join(s.log[from:], "\n  "))
}

func rv326Clamp(w float32) float32 { return min(max(w, 0), 1) }

func (s *rv326Sim) baseOp() {
	r := s.rng
	switch r.Intn(9) {
	case 0, 1:
		c, o := rv326BaseClips[r.Intn(len(rv326BaseClips))], PlayOpts{Loop: r.Intn(4) != 0}
		s.note("base Play %s %+v", c, o)
		s.p.Play(c, o)
		s.pr.Play(c, o)
		s.stopped = false
	case 2, 3, 4:
		c := rv326BaseClips[r.Intn(len(rv326BaseClips))]
		o := PlayOpts{Loop: r.Intn(4) != 0, Fade: 0.03 + 0.4*r.Float32(), Speed: []float32{0, 0.5, 2}[r.Intn(3)]}
		s.note("base Play %s %+v", c, o)
		s.p.Play(c, o)
		s.pr.Play(c, o)
		s.stopped = false
	case 5:
		s.note("base Stop")
		s.p.Stop()
		s.pr.Stop()
		s.stopped = true
	case 6, 7:
		s.note("base Resume")
		s.p.Resume()
		s.pr.Resume()
		s.stopped = false
	case 8:
		at := 1.4 * r.Float32()
		s.note("base Seek %v", at)
		s.p.Seek(at)
		s.pr.Seek(at)
	}
}

func (s *rv326Sim) layerOp(i int) {
	r, sh := s.rng, s.ls[i]
	clip := rv326AllClips[r.Intn(len(rv326AllClips))]
	switch r.Intn(13) {
	case 0, 1:
		o := PlayOpts{Loop: r.Intn(3) != 0}
		if r.Intn(2) == 0 {
			o.Fade = 0.03 + 0.3*r.Float32()
		}
		s.note("layer%d Play %s %+v", i, clip, o)
		if err := sh.l.Play(clip, o); err != nil {
			s.fail("%v", err)
		}
		sh.n, sh.loaded = 0, true
		sh.p.Play(clip, o)
	case 2, 3, 4:
		n, in, out := 1+r.Intn(14), r.Intn(8), r.Intn(10)
		s.note("layer%d PlayAction %s %d %d %d", i, clip, n, in, out)
		if err := sh.l.PlayAction(clip, n, in, out); err != nil {
			s.fail("%v", err)
		}
		sh.k, sh.n, sh.fin, sh.fout, sh.loaded = 0, n, in, out, true
		sh.p.Play(clip, PlayOpts{})
	case 5:
		w := []float32{0, 1, 0.5, r.Float32(), -0.3, 1.7}[r.Intn(6)]
		s.note("layer%d SetWeight %v", i, w)
		sh.l.SetWeight(w)
		sh.weight, sh.rampN = rv326Clamp(w), 0
	case 6, 7:
		w, n := []float32{0, 1, r.Float32(), 2}[r.Intn(4)], r.Intn(10)
		s.note("layer%d FadeTo %v %d", i, w, n)
		sh.l.FadeTo(w, n)
		if n <= 0 {
			sh.weight, sh.rampN = rv326Clamp(w), 0
		} else {
			sh.from, sh.to, sh.rampK, sh.rampN = sh.weight, rv326Clamp(w), 0, n
		}
	case 8:
		sh.l.Additive = !sh.l.Additive
		s.note("layer%d Additive %v", i, sh.l.Additive)
	case 9:
		if r.Intn(3) == 0 {
			s.note("layer%d SetReference rest", i)
			if err := sh.l.SetReference("", 0); err != nil {
				s.fail("%v", err)
			}
			sh.refClip = -1
			break
		}
		c, at := r.Intn(len(s.clips)), r.Float32()
		s.note("layer%d SetReference %s %v", i, s.clips[c].Name, at)
		if err := sh.l.SetReference(s.clips[c].Name, at); err != nil {
			s.fail("%v", err)
		}
		sh.refClip, sh.refT = c, at
	case 10:
		switch r.Intn(3) {
		case 0:
			s.note("layer%d player Stop", i)
			sh.l.Player().Stop()
			sh.p.Stop()
		case 1:
			s.note("layer%d player Resume", i)
			sh.l.Player().Resume()
			sh.p.Resume()
		default:
			at := r.Float32()
			s.note("layer%d player Seek %v", i, at)
			sh.l.Player().Seek(at)
			sh.p.Seek(at)
		}
	}
}

// step is one tick of the script: maybe a change to the base, maybe one to
// each layer, an Advance, and the checks.
func (s *rv326Sim) step() {
	if s.rng.Intn(7) == 0 {
		s.baseOp()
	}
	for i := range s.ls {
		if s.rng.Intn(4) == 0 {
			s.layerOp(i)
		}
	}
	dt := rv326DTs[s.rng.Intn(len(rv326DTs))]
	// A tick: the base advances, or has ended, or never played. A base
	// that Stop holds holds its layers, in any of those states.
	ticked := !s.stopped
	before := rv326Snap(s.m)
	s.note("Advance %v (ticked %v)", dt, ticked)
	s.p.Advance(dt)
	s.pr.Advance(dt)
	got := rv326Snap(s.m)
	for j := range got {
		bits := rv326Bits(got[j])
		s.trace = append(s.trace, bits[:]...)
	}
	if !ticked {
		for j := range got {
			if !rv326Same(got[j], before[j]) {
				s.fail("the base is stopped, yet Advance moved %s", rv326Names[j])
			}
		}
		s.stats.held++
		s.tick++
		return
	}
	for _, sh := range s.ls {
		if sh.n > 0 {
			if sh.k++; sh.k > sh.n {
				sh.n, sh.loaded = 0, false
				sh.m = rv326Model()
				sh.p = NewAnimationPlayer(sh.m, s.clips)
			}
		}
		sh.p.Advance(dt)
		if sh.rampN > 0 {
			if sh.rampK++; sh.rampK >= sh.rampN {
				sh.weight, sh.rampN = sh.to, 0
			} else {
				sh.weight = sh.from + (sh.to-sh.from)*float32(sh.rampK)/float32(sh.rampN)
			}
		}
	}
	s.check(got)
	s.tick++
}

func (s *rv326Sim) check(got [rvN]rv326Node) {
	base := rv326Snap(s.mr)
	var want [rvN]rv326TRS
	var written [rvN]bool
	var shares [rvN]int
	s.stats.ticks++
	led := s.pr.currentOutput().Touched
	additive, partial := false, false
	for j := range want {
		want[j] = rv326TRS{core.Vec3{}, core.QuatIdentity(), core.V3(1, 1, 1)}
		if base[j].HasTRS {
			want[j] = base[j].rv326TRS
		}
	}
	for i, sh := range s.ls {
		e := sh.eff()
		if g := sh.l.Effective(); g != e {
			s.fail("layer%d: Effective %v, the rules give %v (weight %v, action tick %d of %d, fades %d and %d)", i, g, e, sh.weight, sh.k, sh.n, sh.fin, sh.fout)
		}
		if g := sh.l.Weight(); g != sh.weight {
			s.fail("layer%d: Weight %v, the rules give %v", i, g, sh.weight)
		}
		if sh.l.Acting() != (sh.n > 0) {
			s.fail("layer%d: Acting %v with %d ticks of action", i, sh.l.Acting(), sh.n)
		}
		if e <= 0 {
			continue
		}
		src := sh.p.currentOutput()
		ref := s.rest
		if sh.refClip >= 0 {
			s.ref.Reset(s.rest)
			s.clips[sh.refClip].SampleInto(sh.refT, s.ref)
			ref = s.ref
		}
		for j := range want {
			if sh.mask[j] <= 0 || !src.Touched[j] {
				continue
			}
			w, b := e*sh.mask[j], want[j]
			switch {
			case sh.l.Additive:
				d := src.R[j].Mul(ref.R[j].Conjugate())
				ratio := func(a, b float32) float32 {
					if b == 0 {
						return 1
					}
					return a / b
				}
				want[j] = rv326TRS{
					T: b.T.Add(src.T[j].Sub(ref.T[j]).Scale(w)),
					R: core.QuatIdentity().Slerp(d, w).Mul(b.R).Normalize(),
					S: core.V3(b.S.X*(1+(ratio(src.S[j].X, ref.S[j].X)-1)*w), b.S.Y*(1+(ratio(src.S[j].Y, ref.S[j].Y)-1)*w), b.S.Z*(1+(ratio(src.S[j].Z, ref.S[j].Z)-1)*w)),
				}
			case w >= 1:
				want[j] = rv326TRS{src.T[j], src.R[j], src.S[j]}
			default:
				want[j] = rv326TRS{b.T.Lerp(src.T[j], w), b.R.Slerp(src.R[j], w), b.S.Lerp(src.S[j], w)}
			}
			written[j] = true
			shares[j]++
			additive = additive || sh.l.Additive
			partial = partial || w < 1
		}
	}
	mixed, unled, stacked := false, false, false
	for j := range shares {
		mixed = mixed || shares[j] > 0
		unled = unled || shares[j] > 0 && !led[j]
		stacked = stacked || shares[j] > 1
	}
	count := func(n *int, yes bool) {
		if yes {
			*n++
		}
	}
	fading, _ := s.pr.Fading()
	count(&s.stats.mixed, mixed)
	count(&s.stats.unled, unled)
	count(&s.stats.stacked, stacked)
	count(&s.stats.additive, additive)
	count(&s.stats.partial, partial)
	count(&s.stats.allOut, s.wasMixed && !mixed)
	count(&s.stats.propBack, s.propWasMix && !written[rvProp])
	count(&s.stats.baseFade, mixed && fading)
	count(&s.stats.baseEnded, mixed && s.pr.Finished())
	s.wasMixed, s.propWasMix = mixed, written[rvProp]
	for j := range got {
		if !rv326Finite(got[j]) {
			s.fail("%s is not finite: %+v", rv326Names[j], got[j])
		}
		if !written[j] {
			// No layer has a share of this joint: bit for bit the base alone.
			if !rv326Same(got[j], base[j]) {
				s.fail("no layer has a share of %s, yet it is\n  %+v\nand the base alone leaves\n  %+v", rv326Names[j], got[j], base[j])
			}
			continue
		}
		if !rv326Near(got[j].rv326TRS, want[j], 2e-5) {
			s.fail("%s is %+v, the rules give %+v", rv326Names[j], got[j].rv326TRS, want[j])
		}
		nd := gltf.Node{T: got[j].T, R: got[j].R, S: got[j].S, HasTRS: true}
		nd.RecomputeLocal()
		if !got[j].HasTRS || got[j].Local != nd.Local {
			s.fail("%s: Local is not its pose's matrix", rv326Names[j])
		}
	}
	fk := rv326FK(s.m)
	for j := range fk {
		if fk[j] != s.m.worlds[j] {
			s.fail("the world matrix of %s is not that of the pose in the nodes", rv326Names[j])
		}
	}
}

// Random scripts (base Play with and without crossfades onto clips that
// drive different joints, Stop, Resume, Seek; on three stacked layers Play,
// PlayAction, SetWeight, FadeTo, Additive, SetReference and the layer
// player's Stop, Resume and Seek; uneven dt) held on every tick against the
// rules as the documentation states them: Effective and Weight are the tick
// counts' exactly; a joint no layer has a share of (outside every mask, or
// with every layer on it at 0, or not driven by the layers' clips) is bit
// for bit what the base alone leaves in a second model, matrix node
// included; a joint with a share is the documented mix, in layer order.
func TestReviewG326ScriptsFollowTheRules(t *testing.T) {
	var total rv326Stats
	for seed := int64(1); seed <= 60; seed++ {
		s := rv326NewSim(t, seed)
		for i := 0; i < 400; i++ {
			s.step()
		}
		total.add(s.stats)
	}
	t.Logf("what the scripts reached, in ticks: %+v", total)
	for name, n := range map[string]int{"ticks": total.ticks, "held": total.held, "mixed": total.mixed, "unled": total.unled, "stacked": total.stacked,
		"additive": total.additive, "partial": total.partial, "allOut": total.allOut, "propBack": total.propBack, "baseFade": total.baseFade, "baseEnded": total.baseEnded} {
		if n < 100 {
			t.Errorf("the scripts reached the case %q on %d ticks only: the pass says little about it", name, n)
		}
	}
}

// Two runs of one script give the same bits in every node on every tick.
func TestReviewG326Replay(t *testing.T) {
	for seed := int64(100); seed < 104; seed++ {
		a, b := rv326NewSim(t, seed), rv326NewSim(t, seed)
		for i := 0; i < 300; i++ {
			a.step()
			b.step()
		}
		if len(a.trace) != len(b.trace) || len(a.trace) == 0 {
			t.Fatalf("seed %d: traces of %d and %d words", seed, len(a.trace), len(b.trace))
		}
		for i := range a.trace {
			if a.trace[i] != b.trace[i] {
				t.Fatalf("seed %d: the replay differs at tick %d", seed, i/(27*rvN))
			}
		}
	}
}

// --- the action's ticks -------------------------------------------------

// The envelope and the tick an action is gone on, over the edge cases:
// no fades, fades longer than the action, one tick, an action started over
// one that is fading out, two back to back. dt is uneven throughout.
func TestReviewG326ActionTicks(t *testing.T) {
	cases := []struct{ n, in, out int }{
		{12, 0, 0}, {12, 3, 4}, {1, 0, 0}, {1, 3, 5}, {5, 9, 0}, {5, 0, 9}, {4, 9, 11}, {6, 6, 6}, {7, 1, 1}, {3, 2, 2},
	}
	for _, c := range cases {
		clips := rv326Clips()
		m, mr := rv326Model(), rv326Model()
		p, pr := NewAnimationPlayer(m, clips), NewAnimationPlayer(mr, clips)
		p.Play("Walk", PlayOpts{Loop: true})
		pr.Play("Walk", PlayOpts{Loop: true})
		l := rv326Add(t, p, "upper", rv326Upper(t, m))
		tick := 0
		advance := func() {
			dt := rv326DTs[tick%len(rv326DTs)]
			p.Advance(dt)
			pr.Advance(dt)
			tick++
		}
		same := func() bool {
			a, b := rv326Snap(m), rv326Snap(mr)
			for j := range a {
				if !rv326Same(a[j], b[j]) {
					return false
				}
			}
			return true
		}
		for range 3 {
			advance()
		}
		// Two actions back to back: the second starts on the tick the first
		// is gone.
		for round := 0; round < 2; round++ {
			if err := l.PlayAction("Wave", c.n, c.in, c.out); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < c.n; i++ {
				advance()
				want := rv326Env(i, c.n, c.in, c.out)
				if want <= 0 {
					t.Fatalf("%+v: the documented envelope is %v on tick %d", c, want, i)
				}
				if e := l.Effective(); e != want {
					t.Fatalf("%+v round %d tick %d: Effective %v, want %v", c, round, i, e, want)
				}
				if same() {
					t.Fatalf("%+v round %d tick %d: the action has weight %v and moved nothing", c, round, i, want)
				}
			}
			if !l.Acting() {
				t.Fatalf("%+v: Acting is false after the action's last tick, before the tick it is gone on", c)
			}
			advance()
			if l.Effective() != 0 || l.Acting() || !same() {
				t.Fatalf("%+v round %d: on the tick after its last the action has weight %v (Acting %v) and the model is the walker's: %v", c, round, l.Effective(), l.Acting(), same())
			}
		}
		// An action started over one that is fading out: a cut to its own
		// fade in, and its own count.
		if err := l.PlayAction("Wave", 10, 0, 8); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 6; i++ {
			advance()
		}
		if e := l.Effective(); e != rv326Env(5, 10, 0, 8) || e >= 1 {
			t.Fatalf("%+v: six ticks into a 10-tick action fading out over 8, Effective %v", c, e)
		}
		if err := l.PlayAction("Point", c.n, c.in, c.out); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < c.n; i++ {
			advance()
			if e, want := l.Effective(), rv326Env(i, c.n, c.in, c.out); e != want {
				t.Fatalf("%+v restarted, tick %d: Effective %v, want %v", c, i, e, want)
			}
		}
		advance()
		if l.Effective() != 0 || !same() {
			t.Fatalf("%+v restarted: not gone on its tick (Effective %v)", c, l.Effective())
		}
		// A call that is refused leaves a running action as it was.
		if err := l.PlayAction("Wave", 9, 2, 2); err != nil {
			t.Fatal(err)
		}
		advance()
		advance()
		for _, bad := range []error{l.PlayAction("Wave", 0, 1, 1), l.PlayAction("Wave", 4, -1, 0), l.PlayAction("Wave", 4, 0, -1), l.PlayAction("Nope", 4, 1, 1), l.Play("Nope", PlayOpts{})} {
			if bad == nil {
				t.Fatalf("%+v: a bad call was accepted", c)
			}
		}
		if _, err := l.NewStates("a", []AnimState{{Name: "a", Clip: "Wave", Loop: true}}, nil); err == nil {
			t.Fatalf("%+v: a state machine was put on a layer whose action is running", c)
		}
		for i := 2; i < 9; i++ {
			advance()
			if e, want := l.Effective(), rv326Env(i, 9, 2, 2); e != want {
				t.Fatalf("%+v after refused calls, tick %d: Effective %v, want %v", c, i, e, want)
			}
		}
		advance()
		if l.Effective() != 0 || !same() {
			t.Fatalf("%+v after refused calls: not gone on its tick", c)
		}
	}
}

// FadeTo over n ticks: from + (w-from)·k/n after the k-th, exactly w after
// the n-th whatever dt was; 0 ticks is SetWeight; a new FadeTo starts from
// the weight as it stands; SetWeight ends one; weights clamp to 0…1. With
// the weight back at exactly 0 the model is the base's bit for bit.
func TestReviewG326FadeToTicks(t *testing.T) {
	clips := rv326Clips()
	m, mr := rv326Model(), rv326Model()
	p, pr := NewAnimationPlayer(m, clips), NewAnimationPlayer(mr, clips)
	p.Play("Stride", PlayOpts{Loop: true}) // the base drives the lower body only
	pr.Play("Stride", PlayOpts{Loop: true})
	l := rv326Add(t, p, "upper", rv326Upper(t, m))
	if l.Weight() != 1 || l.Effective() != 0 {
		t.Fatalf("a new layer: weight %v, Effective %v; want 1 and 0 (no clip)", l.Weight(), l.Effective())
	}
	l.SetWeight(0)
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	tick := 0
	advance := func() {
		dt := rv326DTs[(tick*5)%len(rv326DTs)]
		p.Advance(dt)
		pr.Advance(dt)
		tick++
	}
	same := func() bool {
		a, b := rv326Snap(m), rv326Snap(mr)
		for j := range a {
			if !rv326Same(a[j], b[j]) {
				return false
			}
		}
		return [rvN]core.Mat4(m.worlds) == [rvN]core.Mat4(mr.worlds)
	}
	advance()
	if !same() {
		t.Fatal("a layer at weight 0 changed the model")
	}
	l.FadeTo(0.8, 5)
	for k := 1; k <= 5; k++ {
		advance()
		want := float32(0) + (0.8-0)*float32(k)/5
		if k == 5 {
			want = 0.8
		}
		if l.Weight() != want || l.Effective() != want {
			t.Fatalf("FadeTo(0.8, 5) after tick %d: weight %v, Effective %v, want %v", k, l.Weight(), l.Effective(), want)
		}
		if same() {
			t.Fatalf("FadeTo: at weight %v the layer moved nothing", want)
		}
	}
	advance()
	if l.Weight() != 0.8 {
		t.Fatalf("the weight moved after its fade: %v", l.Weight())
	}
	// A new FadeTo mid-way starts from the weight as it stands.
	l.FadeTo(0, 4)
	advance()
	if w := l.Weight(); w != 0.8+(0-0.8)*1/4 {
		t.Fatalf("FadeTo(0, 4) after one tick: %v", w)
	}
	from := l.Weight()
	l.FadeTo(1, 3)
	for k := 1; k <= 3; k++ {
		advance()
		want := from + (1-from)*float32(k)/3
		if k == 3 {
			want = 1
		}
		if l.Weight() != want {
			t.Fatalf("second FadeTo after tick %d: %v, want %v", k, l.Weight(), want)
		}
	}
	// SetWeight ends a fade; 0 ticks is SetWeight; values clamp.
	l.FadeTo(0, 6)
	advance()
	l.SetWeight(0.4)
	advance()
	advance()
	if l.Weight() != 0.4 {
		t.Fatalf("SetWeight did not end the fade: %v", l.Weight())
	}
	l.FadeTo(7, 0)
	if l.Weight() != 1 {
		t.Fatalf("FadeTo(7, 0): weight %v, want 1 at once", l.Weight())
	}
	l.FadeTo(-3, -2)
	if l.Weight() != 0 {
		t.Fatalf("FadeTo(-3, -2): weight %v, want 0 at once", l.Weight())
	}
	l.SetWeight(1)
	advance()
	if same() {
		t.Fatal("the layer at weight 1 moved nothing")
	}
	// Out over 7 ticks: on the 7th the model is the base's to the bit, the
	// matrix Prop and the joints the base does not drive included.
	l.FadeTo(0, 7)
	for k := 1; k <= 7; k++ {
		advance()
		if k < 7 && same() {
			t.Fatalf("fading out, tick %d: the layer is gone early", k)
		}
	}
	if l.Weight() != 0 || !same() {
		t.Fatalf("after FadeTo(0, 7): weight %v, model the base's: %v", l.Weight(), same())
	}
	if m.nodes[rvProp].HasTRS {
		t.Fatal("the Prop was authored as a matrix and is left with a pose")
	}
}

// --- masks ---------------------------------------------------------------

func TestReviewG326MaskRules(t *testing.T) {
	m := rv326Model()
	k := NewJointMask(m)
	if _, err := k.AddBelow("Spine", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Add("Spine", 0.5); err != nil {
		t.Fatal(err)
	}
	want := [rvN]float32{rvSpine: 0.5, rvArmL: 1, rvArmR: 1, rvHead: 1, rvProp: 1, rvHat: 1}
	for j := range want {
		if k.Weight(j) != want[j] {
			t.Errorf("%s: mask weight %v, want %v", rv326Names[j], k.Weight(j), want[j])
		}
	}
	if k.Weight(-1) != 0 || k.Weight(rvN) != 0 {
		t.Error("a node outside the model has a weight")
	}
	for _, err := range []error{
		func() error { _, err := k.Add("Wing", 1); return err }(),
		func() error { _, err := k.AddBelow("Wing", 1); return err }(),
		func() error { _, err := k.AddAt(rvN, 1); return err }(),
		func() error { _, err := k.AddAt(-1, 1); return err }(),
		func() error { _, err := k.AddBelowAt(rvN, 1); return err }(),
	} {
		if err == nil {
			t.Error("a joint the model does not have was accepted")
		}
	}
	for j := range want {
		if k.Weight(j) != want[j] {
			t.Errorf("after refused calls, %s: mask weight %v, want %v", rv326Names[j], k.Weight(j), want[j])
		}
	}
	if _, err := k.AddAt(rvArmL, 3); err != nil || k.Weight(rvArmL) != 1 {
		t.Errorf("a weight of 3 is %v, want 1", k.Weight(rvArmL))
	}
	if _, err := k.AddAt(rvArmL, -2); err != nil || k.Weight(rvArmL) != 0 {
		t.Errorf("a weight of -2 is %v, want 0", k.Weight(rvArmL))
	}

	// The mask is read when the layer is added: a later change to it does
	// not reach the layer, and reaches the next layer made from it.
	clips := rv326Clips()
	mr := rv326Model()
	p, pr := NewAnimationPlayer(m, clips), NewAnimationPlayer(mr, clips)
	p.Play("Stride", PlayOpts{Loop: true})
	pr.Play("Stride", PlayOpts{Loop: true})
	first := rv326Add(t, p, "first", k) // ArmL is out of it (weight 0 above)
	if _, err := k.AddBelow("Hips", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Add("ArmL", 1); err != nil {
		t.Fatal(err)
	}
	if err := first.Play("Walk", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		p.Advance(1.0 / 60)
		pr.Advance(1.0 / 60)
		a, b := rv326Snap(m), rv326Snap(mr)
		for _, j := range append([]int{rvArmL}, rv326Lower...) {
			if !rv326Same(a[j], b[j]) {
				t.Fatalf("tick %d: %s was put in the mask after the layer was added, and the layer moves it", i, rv326Names[j])
			}
		}
		if rv326Same(a[rvArmR], b[rvArmR]) {
			t.Fatalf("tick %d: the layer does not move ArmR", i)
		}
	}
	first.SetWeight(0)
	second := rv326Add(t, p, "second", k)
	if err := second.Play("Walk", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	p.Advance(1.0 / 60)
	pr.Advance(1.0 / 60)
	if a, b := rv326Snap(m), rv326Snap(mr); rv326Same(a[rvLegL], b[rvLegL]) || rv326Same(a[rvArmL], b[rvArmL]) {
		t.Fatal("a layer made after the mask grew does not move the joints added to it")
	}
	if _, err := p.Layers().Add("second", k); err == nil {
		t.Error("two layers of one name were accepted")
	}
	if p.Layers().Len() != 2 || p.Layers().Layer("first") != first || p.Layers().Layer("third") != nil {
		t.Error("Len or Layer is wrong")
	}
}

// A mask is of one model (and its instances). One made for another model
// must be refused by Add, also when that model happens to have as many
// nodes: accepted, it would silently mask other joints.
func TestReviewG326MaskOfAnotherModel(t *testing.T) {
	clips := rv326Clips()
	m := rv326Model()
	p := NewAnimationPlayer(m, clips)

	t.Run("other node count", func(t *testing.T) {
		small := &Model{nodes: append([]gltf.Node(nil), rv326Model().nodes[:rvN-1]...), roots: []int{0}}
		k := NewJointMask(small)
		if _, err := k.AddAt(rvSpine, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Layers().Add("small", k); err == nil {
			t.Error("a mask of a model with fewer nodes was accepted")
		}
		if _, err := p.Layers().Add("nil", nil); err == nil {
			t.Error("a nil mask was accepted")
		}
	})

	t.Run("same node count, another skeleton", func(t *testing.T) {
		// The same number of nodes under other names and another hierarchy:
		// a chain, in which node 4 is "Bone4" and has six nodes below it.
		other := &Model{roots: []int{0}}
		for i := 0; i < rvN; i++ {
			nd := gltf.Node{Name: fmt.Sprintf("Bone%d", i), Mesh: -1, Skin: -1, R: core.QuatIdentity(), S: core.V3(1, 1, 1), HasTRS: true}
			if i+1 < rvN {
				nd.Children = []int{i + 1}
			}
			nd.RecomputeLocal()
			other.nodes = append(other.nodes, nd)
		}
		k := NewJointMask(other)
		if _, err := k.AddBelow("Bone9", 1); err != nil { // on the walker, nodes 9 and 10: the Tail and the Hat
			t.Fatal(err)
		}
		if _, err := p.Layers().Add("foreign", k); err == nil {
			t.Error("a mask made for another model (as many nodes, other joints) was accepted: it masks the walker's Tail and Hat as that model's Bone9 and Bone10")
		}
	})

	t.Run("an instance of the model", func(t *testing.T) {
		inst := m.Instance(nil)
		k := rv326Upper(t, m)
		pi := NewAnimationPlayer(inst, clips)
		if _, err := pi.Layers().Add("upper", k); err != nil {
			t.Errorf("a mask of the model was refused on its instance: %v", err)
		}
		ki := rv326Upper(t, inst)
		if _, err := p.Layers().Add("upper", ki); err != nil {
			t.Errorf("a mask of an instance was refused on the model: %v", err)
		}
	})
}

// --- weights that are not numbers -----------------------------------------

// SetWeight and FadeTo say they clamp to 0…1. A NaN (0/0 in the caller's
// blend arithmetic) must not reach the pose: once it does, every masked
// joint and every world matrix below it is NaN.
func TestReviewG326WeightNaN(t *testing.T) {
	nan := float32(math.NaN())
	run := func(t *testing.T, set func(l *AnimLayer)) {
		clips := rv326Clips()
		m := rv326Model()
		p := NewAnimationPlayer(m, clips)
		p.Play("Walk", PlayOpts{Loop: true})
		l := rv326Add(t, p, "upper", rv326Upper(t, m))
		if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		set(l)
		for i := 0; i < 4; i++ {
			p.Advance(1.0 / 60)
		}
		if w := l.Weight(); !(w >= 0 && w <= 1) {
			t.Errorf("the weight is %v, outside 0…1", w)
		}
		if e := l.Effective(); !(e >= 0 && e <= 1) {
			t.Errorf("Effective is %v, outside 0…1", e)
		}
		for j, n := range rv326Snap(m) {
			if !rv326Finite(n) {
				t.Errorf("%s is not finite: T %v R %v S %v", rv326Names[j], n.T, n.R, n.S)
				break
			}
		}
		for j, w := range m.worlds {
			if !rv326Finite(rv326Node{Local: w}) {
				t.Errorf("the world matrix of %s is not finite", rv326Names[j])
				break
			}
		}
	}
	t.Run("SetWeight", func(t *testing.T) { run(t, func(l *AnimLayer) { l.SetWeight(nan) }) })
	t.Run("FadeTo", func(t *testing.T) { run(t, func(l *AnimLayer) { l.FadeTo(nan, 2) }) })
	t.Run("FadeTo at once", func(t *testing.T) { run(t, func(l *AnimLayer) { l.FadeTo(nan, 0) }) })
	t.Run("infinite", func(t *testing.T) {
		run(t, func(l *AnimLayer) { l.SetWeight(float32(math.Inf(1))) })
		run(t, func(l *AnimLayer) { l.SetWeight(float32(math.Inf(-1))) })
	})
	t.Run("mask weight", func(t *testing.T) {
		m := rv326Model()
		k := NewJointMask(m)
		if _, err := k.AddAt(rvArmL, nan); err != nil {
			t.Fatal(err)
		}
		if w := k.Weight(rvArmL); !(w >= 0 && w <= 1) {
			t.Errorf("a mask weight of NaN is kept as %v, outside 0…1", w)
		}
	})
}

// --- Stop and Resume -----------------------------------------------------

// Stop on a playing base holds its layers: over the Advances that follow,
// no node moves and no weight, action count or layer clip time runs; after
// Resume the run goes on as the same run without the pause does.
func TestReviewG326StopHoldsLayers(t *testing.T) {
	type state struct {
		nodes       [rvN]rv326Node
		eff, weight [2]float32
		pos         [2]float32
		acting      bool
	}
	run := func(pauseAt, pause int) []state {
		clips := rv326Clips()
		m := rv326Model()
		p := NewAnimationPlayer(m, clips)
		p.Play("Walk", PlayOpts{Loop: true})
		a := rv326Add(t, p, "upper", rv326Upper(t, m))
		b := rv326Add(t, p, "head", rv326Mask(t, m, func(k *JointMask) error { _, err := k.Add("Head", 1); return err }))
		if err := a.PlayAction("Wave", 20, 4, 6); err != nil {
			t.Fatal(err)
		}
		b.SetWeight(0)
		if err := b.Play("Nod", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		b.FadeTo(1, 15)
		var out []state
		snap := func() state {
			return state{rv326Snap(m), [2]float32{a.Effective(), b.Effective()}, [2]float32{a.Weight(), b.Weight()},
				[2]float32{a.Player().Position(), b.Player().Position()}, a.Acting()}
		}
		for i := 0; i < 30; i++ {
			if i == pauseAt {
				p.Stop()
				held := snap()
				for k := 0; k < pause; k++ {
					p.Advance(rv326DTs[k%len(rv326DTs)])
					if got := snap(); got != held {
						t.Fatalf("a stopped base: its layers moved on Advance %d of the pause", k)
					}
				}
				p.Resume()
			}
			p.Advance(rv326DTs[i%len(rv326DTs)])
			out = append(out, snap())
		}
		return out
	}
	straight, paused := run(-1, 0), run(7, 9)
	for i := range straight {
		if straight[i] != paused[i] {
			t.Fatalf("tick %d: the run that was stopped for nine Advances differs from the one that was not", i)
		}
	}
}

// What Stop does to the layers of a base whose clip has ended, or that
// never played, is logged here; it was not judged when this was written
// (see the review: the documentation said both that Stop holds the layers
// and that such a base carries them). Since the fix of finding 4 Stop
// holds them, which TestAnimLayerStopHoldsLayersOfAHeldBase asserts.
func TestReviewG326StopOnEndedBaseProbe(t *testing.T) {
	clips := rv326Clips()
	for _, never := range []bool{false, true} {
		m := rv326Model()
		p := NewAnimationPlayer(m, clips)
		if !never {
			p.Play("Stride", PlayOpts{Loop: false})
			for i := 0; i < 60 && !p.Finished(); i++ {
				p.Advance(1.0 / 30)
			}
			if !p.Finished() {
				t.Fatal("the base clip did not end")
			}
		}
		l := rv326Add(t, p, "upper", rv326Upper(t, m))
		if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		p.Advance(1.0 / 60)
		p.Stop()
		at := l.Player().Position()
		p.Advance(1.0 / 60)
		t.Logf("base never played: %v. After Stop, one Advance moved the layer's clip from %v to %v (held: %v)", never, at, l.Player().Position(), at == l.Player().Position())
	}
}

// --- a player without layers, or with layers that are out ---------------

// The base's own pose is computed exactly as without layers: a player
// whose layer set is empty, one whose layer never played, and one whose
// layer plays at weight 0 give the same bits in every node and world
// matrix, the same clip weights, positions and events as a plain player
// over random Play, crossfade, interrupted crossfade, Stop, Resume and
// Seek.
func TestReviewG326BaseUnchanged(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		clips := rv326Clips()
		const variants = 4
		var ms [variants]*Model
		var ps [variants]*AnimationPlayer
		var events [variants][]string
		for v := range ms {
			ms[v] = rv326Model()
			ps[v] = NewAnimationPlayer(ms[v], clips)
			ps[v].SetClipEvents("Walk", ClipMark{Time: 0.25, Name: "l"}, ClipMark{Time: 0.75, Name: "r"}, ClipMark{Time: 1, Name: "end"})
			ps[v].SetClipEvents("Stride", ClipMark{Time: 0, Name: "start"}, ClipMark{Time: 0.4, Name: "mid"})
			ps[v].OnEvent = func(e AnimEvent) { events[v] = append(events[v], e.Clip+"/"+e.Name) }
			ps[v].SetClipCallbacks(func(n string) { events[v] = append(events[v], "finished "+n) }, func(n string) { events[v] = append(events[v], "looped "+n) })
		}
		ps[1].Layers()
		rv326Add(t, ps[2], "idle", rv326Upper(t, ms[2]))
		off := rv326Add(t, ps[3], "off", rv326Upper(t, ms[3]))
		off.SetWeight(0)
		if err := off.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewSource(seed))
		for tick := 0; tick < 500; tick++ {
			if rng.Intn(6) == 0 {
				c := rv326BaseClips[rng.Intn(len(rv326BaseClips))]
				o := PlayOpts{Loop: rng.Intn(3) != 0}
				if rng.Intn(2) == 0 {
					o.Fade = 0.05 + 0.5*rng.Float32()
				}
				op, at := rng.Intn(8), 1.2*rng.Float32()
				for _, p := range ps {
					switch op {
					case 0:
						p.Stop()
					case 1:
						p.Resume()
					case 2:
						p.Seek(at)
					case 3:
						p.Play(c)
					default:
						p.Play(c, o)
					}
				}
			}
			dt := rv326DTs[rng.Intn(len(rv326DTs))]
			for _, p := range ps {
				p.Advance(dt)
			}
			want, wantFK := rv326Snap(ms[0]), ms[0].worlds
			for v := 1; v < variants; v++ {
				got := rv326Snap(ms[v])
				for j := range got {
					if !rv326Same(got[j], want[j]) {
						t.Fatalf("seed %d tick %d variant %d: %s differs from the plain player's", seed, tick, v, rv326Names[j])
					}
					if rv326MatBits(ms[v].worlds[j]) != rv326MatBits(wantFK[j]) {
						t.Fatalf("seed %d tick %d variant %d: the world matrix of %s differs from the plain player's", seed, tick, v, rv326Names[j])
					}
				}
				if fmt.Sprint(ps[v].Weights()) != fmt.Sprint(ps[0].Weights()) || ps[v].Position() != ps[0].Position() ||
					ps[v].Playing() != ps[0].Playing() || ps[v].Finished() != ps[0].Finished() {
					t.Fatalf("seed %d tick %d variant %d: the player's state differs from the plain player's", seed, tick, v)
				}
			}
		}
		for v := 1; v < variants; v++ {
			if strings.Join(events[v], ",") != strings.Join(events[0], ",") {
				t.Fatalf("seed %d variant %d: %d clip events and callbacks, the plain player had %d", seed, v, len(events[v]), len(events[0]))
			}
		}
		if len(events[0]) == 0 {
			t.Fatalf("seed %d: the script fired no events", seed)
		}
	}
}

// --- layers added late, and on a player that never played ----------------

func TestReviewG326LayerAddedLate(t *testing.T) {
	clips := rv326Clips()
	// A player that never played: the action goes over the model as it
	// stands, and leaves it so to the bit.
	m := rv326Model()
	stood := rv326Snap(m)
	p := NewAnimationPlayer(m, clips)
	l := rv326Add(t, p, "upper", rv326Upper(t, m))
	p.Advance(1.0 / 60)
	if rv326Snap(m) != stood {
		t.Fatal("an idle layer on a player that never played moved the model")
	}
	if err := l.PlayAction("Wave", 10, 2, 3); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		p.Advance(rv326DTs[i%len(rv326DTs)])
		got := rv326Snap(m)
		for _, j := range rv326Lower {
			if !rv326Same(got[j], stood[j]) {
				t.Fatalf("tick %d: %s moved", i, rv326Names[j])
			}
		}
		if rv326Same(got[rvArmL], stood[rvArmL]) || !got[rvProp].HasTRS {
			t.Fatalf("tick %d: the action does not show on a player that never played", i)
		}
		if p.Current() != "" || p.Playing() != "" {
			t.Fatalf("tick %d: the base reports a clip", i)
		}
	}
	p.Advance(1.0 / 60)
	if got := rv326Snap(m); got != stood {
		for j := range got {
			if !rv326Same(got[j], stood[j]) {
				t.Fatalf("the action is over and %s is not as it stood:\n  %+v\n  %+v", rv326Names[j], got[j], stood[j])
			}
		}
	}
	if rv326FK(m) != [rvN]core.Mat4(m.worlds) {
		t.Fatal("the world matrices were not put back with the nodes")
	}

	// A layer added while the base is playing and another layer is on.
	mr := rv326Model()
	pr := NewAnimationPlayer(mr, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	pr.Play("Walk", PlayOpts{Loop: true})
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 7; i++ {
		p.Advance(1.0 / 60)
		pr.Advance(1.0 / 60)
	}
	before := rv326Snap(m)
	head := rv326Add(t, p, "head", rv326Mask(t, m, func(k *JointMask) error { _, err := k.AddBelow("Head", 1); return err }))
	if rv326Snap(m) != before {
		t.Fatal("adding a layer moved the model")
	}
	if err := head.PlayAction("Nod", 6, 0, 0); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		p.Advance(1.0 / 60)
		pr.Advance(1.0 / 60)
		got, base := rv326Snap(m), rv326Snap(mr)
		for _, j := range rv326Lower {
			if !rv326Same(got[j], base[j]) {
				t.Fatalf("tick %d: %s is not the walker's", i, rv326Names[j])
			}
		}
		if rv326Same(got[rvHead], base[rvHead]) || rv326Same(got[rvHat], base[rvHat]) || rv326Same(got[rvArmL], base[rvArmL]) {
			t.Fatalf("tick %d: the late layer or the one below it does not show", i)
		}
	}
	l.SetWeight(0)
	p.Advance(1.0 / 60)
	pr.Advance(1.0 / 60)
	got, base := rv326Snap(m), rv326Snap(mr)
	for j := range got {
		if !rv326Same(got[j], base[j]) {
			t.Fatalf("both layers out: %s is not the walker's", rv326Names[j])
		}
	}
}

// --- IK after the layers ---------------------------------------------------

// An aim goal on the Head is solved on the layered pose, once, after the
// layers: Sampled is where the layered pose (the nodes) has the Head, the
// solved world matrices are those of a second model given the same nodes
// and goal, and the layer has moved the place the goal samples. Also while
// the base clip has ended and only the layer moves.
func TestReviewG326IKAfterLayers(t *testing.T) {
	clips := rv326Clips()
	m, mr := rv326Model(), rv326Model()
	p, pr := NewAnimationPlayer(m, clips), NewAnimationPlayer(mr, clips)
	goal := func(m *Model) *IKGoal {
		g, err := m.IK().AddAim("Head")
		if err != nil {
			t.Fatal(err)
		}
		g.Target = core.V3(2, 3, 1)
		return g
	}
	g, gr := goal(m), goal(mr)
	p.Play("Stride", PlayOpts{Loop: false})
	pr.Play("Stride", PlayOpts{Loop: false})
	l := rv326Add(t, p, "upper", rv326Upper(t, m))
	if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
		t.Fatal(err)
	}
	moved, afterEnd := 0, 0
	var last core.Vec3
	for i := 0; i < 90; i++ {
		p.Advance(1.0 / 60)
		pr.Advance(1.0 / 60)
		fk := rv326FK(m)
		if g.Sampled() != matPos(fk[rvHead]) {
			t.Fatalf("tick %d: the goal sampled %v, the layered pose has the Head at %v", i, g.Sampled(), matPos(fk[rvHead]))
		}
		if m.worlds[rvHead] == fk[rvHead] {
			t.Fatalf("tick %d: the aim did not turn the Head", i)
		}
		copyOf := rv326Model()
		for j := range copyOf.nodes {
			nd := m.nodes[j]
			copyOf.nodes[j].T, copyOf.nodes[j].R, copyOf.nodes[j].S = nd.T, nd.R, nd.S
			copyOf.nodes[j].Local, copyOf.nodes[j].HasTRS = nd.Local, nd.HasTRS
		}
		goal(copyOf)
		copyOf.IK().Solve()
		for j := range copyOf.worlds {
			if rv326MatBits(copyOf.worlds[j]) != rv326MatBits(m.worlds[j]) {
				t.Fatalf("tick %d: the world matrix of %s is not the goal solved on the layered pose", i, rv326Names[j])
			}
		}
		if g.Sampled() != gr.Sampled() {
			moved++
		}
		if p.Finished() {
			if afterEnd > 0 && g.Sampled() == last {
				t.Fatalf("tick %d: the base clip has ended and the goal no longer follows the layer", i)
			}
			afterEnd++
		}
		last = g.Sampled()
	}
	if moved < 80 || afterEnd < 20 {
		t.Fatalf("the layer moved the goal's sample on %d ticks; %d ticks ran after the base clip ended", moved, afterEnd)
	}
}

// --- shared data -----------------------------------------------------------

// Layers made from one mask share the clips it cut. Whatever one layer's
// player does (events, plays, seeks, interrupted crossfades, a state
// machine), another player's layer from the same mask runs as if alone;
// the base's clips are not changed by the cut; and a mask that changes
// later does not change the clips of the layers already made from it.
func TestReviewG326SharedCutIsNotCorrupted(t *testing.T) {
	clips := rv326Clips()
	var channels []int
	for i := range clips {
		channels = append(channels, len(clips[i].Channels))
	}
	script := func(tick int, l *AnimLayer) {
		switch tick {
		case 0:
			l.Play("Wave", PlayOpts{Loop: true})
		case 9:
			l.Play("Lean", PlayOpts{Loop: true, Fade: 0.2})
		case 14:
			l.Play("Nod", PlayOpts{Loop: true, Fade: 0.2}) // interrupts the fade
		case 30:
			l.PlayAction("Point", 12, 3, 3)
		case 50:
			l.Play("Walk", PlayOpts{Loop: true, Fade: 0.1})
		}
	}
	run := func(mask *JointMask, m *Model, noise func(tick int)) (trace [][rvN]rv326Node, l *AnimLayer) {
		p := NewAnimationPlayer(m, clips)
		p.Play("Stride", PlayOpts{Loop: true})
		l = rv326Add(t, p, "upper", mask)
		for tick := 0; tick < 70; tick++ {
			script(tick, l)
			if noise != nil {
				noise(tick)
			}
			p.Advance(rv326DTs[tick%len(rv326DTs)])
			trace = append(trace, rv326Snap(m))
		}
		return trace, l
	}
	mAlone := rv326Model()
	alone, _ := run(rv326Upper(t, mAlone), mAlone, nil)

	mA, mB := rv326Model(), rv326Model()
	mask := rv326Upper(t, mA)
	pA := NewAnimationPlayer(mA, clips)
	pA.Play("Walk", PlayOpts{Loop: true})
	lA := rv326Add(t, pA, "upper", mask)
	fired := 0
	lA.Player().OnEvent = func(AnimEvent) { fired++ }
	for _, c := range rv326AllClips {
		lA.Player().SetClipEvents(c, ClipMark{Time: 0, Name: "start"})
	}
	rng := rand.New(rand.NewSource(7))
	var lA2 *AnimLayer
	shared, lB := run(mask, mB, func(tick int) {
		c := rv326AllClips[rng.Intn(len(rv326AllClips))]
		switch rng.Intn(6) {
		case 0:
			lA.Player().SetClipEvents(c, ClipMark{Time: 0, Name: "start"}, ClipMark{Time: 0.1, Name: "x"}, ClipMark{Time: 0.3, Name: "y"})
		case 1:
			lA.Play(c, PlayOpts{Loop: true, Fade: 0.3 * rng.Float32()})
		case 2:
			lA.Player().Seek(rng.Float32())
		case 3:
			lA.PlayAction(c, 1+rng.Intn(9), rng.Intn(4), rng.Intn(4))
		case 4:
			lA.SetReference(c, rng.Float32())
			lA.Additive = !lA.Additive
		}
		if tick == 20 {
			// The mask grows after both layers were made, and a third layer
			// is made from it.
			if _, err := mask.AddBelow("Hips", 1); err != nil {
				t.Fatal(err)
			}
			lA2 = rv326Add(t, pA, "all", mask)
			lA2.Play("Walk", PlayOpts{Loop: true})
		}
		pA.Advance(rv326DTs[(tick*3)%len(rv326DTs)])
	})
	if &lA.Player().clips[0] != &lB.Player().clips[0] {
		t.Error("two layers made from one mask and one clip list do not share the cut clips, as the documentation says they do")
	}
	if lA2 == nil {
		t.Fatal("the third layer was never made")
	}
	if after, before := len(lA2.Player().clips[1].Channels), len(lB.Player().clips[1].Channels); after == 0 || before != 0 {
		t.Errorf("Stride (lower body only): the layer made after the mask grew has %d channels of it, the one made before %d; want some and none", after, before)
	}
	if fired == 0 {
		t.Error("the other layer's clip events never fired")
	}
	for tick := range alone {
		if alone[tick] != shared[tick] {
			for j := range alone[tick] {
				if !rv326Same(alone[tick][j], shared[tick][j]) {
					t.Fatalf("tick %d: %s differs between the layer alone and the layer sharing its mask's clips with a busy one", tick, rv326Names[j])
				}
			}
		}
	}
	for i := range clips {
		if len(clips[i].Channels) != channels[i] {
			t.Errorf("the cut changed the base's clip %s: %d channels, was %d", clips[i].Name, len(clips[i].Channels), channels[i])
		}
	}
}

// --- allocation ------------------------------------------------------------

// A layered tick allocates nothing more than the same tick without layers:
// a base state machine that crossfades, an override layer in a weight
// ramp, an additive layer with a reference clip, a layer with a state
// machine that crossfades, and a layer whose action is started again every
// 20 ticks (the PlayAction call included).
func TestReviewG326NoAllocs(t *testing.T) {
	build := func(layers bool) func() {
		clips := rv326Clips()
		m := rv326Model()
		p := NewAnimationPlayer(m, clips)
		base, err := NewAnimStates(p, "idle",
			[]AnimState{{Name: "idle", Clip: "Idle", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
			[]AnimTransition{
				{From: "idle", To: "walk", Fade: 0.2, When: func(p AnimParams) bool { return p["go"] > 0 }},
				{From: "walk", To: "idle", Fade: 0.2, When: func(p AnimParams) bool { return p["go"] == 0 }},
			})
		if err != nil {
			t.Fatal(err)
		}
		var ramp, act *AnimLayer
		var arm *AnimStates
		if layers {
			upper := rv326Mask(t, m, func(k *JointMask) error {
				if _, err := k.AddBelow("Spine", 1); err != nil {
					return err
				}
				_, err := k.Add("Spine", 0.5)
				return err
			})
			ramp = rv326Add(t, p, "ramp", upper)
			ramp.Play("Wave", PlayOpts{Loop: true})
			add := rv326Add(t, p, "add", upper)
			add.Additive = true
			add.SetReference("Lean", 0)
			add.Play("Lean", PlayOpts{Loop: true})
			add.SetWeight(0.7)
			machine := rv326Add(t, p, "machine", rv326Mask(t, m, func(k *JointMask) error { _, err := k.AddBelow("ArmR", 1); return err }))
			if arm, err = machine.NewStates("wave",
				[]AnimState{{Name: "wave", Clip: "Wave", Loop: true}, {Name: "point", Clip: "Point", Loop: true}},
				[]AnimTransition{
					{From: "wave", To: "point", Fade: 0.15, When: func(p AnimParams) bool { return p["point"] > 0 }},
					{From: "point", To: "wave", Fade: 0.15, When: func(p AnimParams) bool { return p["point"] == 0 }},
				}); err != nil {
				t.Fatal(err)
			}
			act = rv326Add(t, p, "act", rv326Mask(t, m, func(k *JointMask) error { _, err := k.AddBelow("Head", 1); return err }))
		}
		tick := 0
		return func() {
			if tick%40 == 0 {
				base.Set("go", float32(tick/40%2))
			}
			if layers {
				if tick%30 == 0 {
					arm.Set("point", float32(tick/30%2))
				}
				if tick%20 == 0 {
					if err := act.PlayAction("Nod", 14, 3, 5); err != nil {
						t.Fatal(err)
					}
				}
				if tick%25 == 0 {
					ramp.FadeTo(float32(tick/25%2), 11)
				}
			}
			base.Step(1.0 / 60)
			tick++
		}
	}
	plain, layered := build(false), build(true)
	for i := 0; i < 400; i++ {
		plain()
		layered()
	}
	a, b := testing.AllocsPerRun(1200, plain), testing.AllocsPerRun(1200, layered)
	t.Logf("allocations per tick: %v without layers, %v with four layers", a, b)
	if b > a {
		t.Errorf("a tick with layers allocates %v, without them %v", b, a)
	}
	if a != 0 {
		t.Logf("the tick without layers allocates %v (not this ticket's)", a)
	}

	// Logged, not judged: the first tick on which a layer shows a clip
	// makes that clip's key cursor, as a plain player's first sample does.
	clips := rv326Clips()
	m := rv326Model()
	p := NewAnimationPlayer(m, clips)
	p.Play("Walk", PlayOpts{Loop: true})
	l := rv326Add(t, p, "upper", rv326Upper(t, m))
	for i := 0; i < 5; i++ {
		p.Advance(1.0 / 60)
	}
	if err := l.PlayAction("Wave", 10, 3, 3); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	p.Advance(1.0 / 60)
	runtime.ReadMemStats(&after)
	t.Logf("the first Advance of a layer's first action (fade in 3): %d allocations", after.Mallocs-before.Mallocs)
}

// --- ClipTicks ---------------------------------------------------------------

// ClipTicks(clip, dt) is the number of Advances of dt that play the clip
// through once: an action of that many ticks has its layer's player at the
// clip's end (Finished) on its last tick and not on the tick before, so
// the whole clip was shown and its end callback fired.
func TestReviewG326ClipTicksPlaysTheClipThrough(t *testing.T) {
	var short, long, exact int
	var firstShort string
	var shorts []string
	for _, d := range []float32{0.7, 0.5, 0.6, 1, 1.3, 0.8, 0.9, 0.35, 2.0 / 3, 1.25, 0.1, 3} {
		for _, hz := range []float32{60, 30, 50, 120, 144, 24, 90} {
			dt := 1 / hz
			clips := []gltf.Animation{rv326Clip("Walk", 1, 0, rv326Track{rvHips, "trs"}), rv326Clip("Act", d, 3, rv326Track{rvArmL, "trs"})}
			m := rv326Model()
			p := NewAnimationPlayer(m, clips)
			p.Play("Walk", PlayOpts{Loop: true})
			l := rv326Add(t, p, "upper", rv326Upper(t, m))
			n := p.ClipTicks("Act", dt)
			if n < 1 {
				t.Fatalf("ClipTicks(%v s, %v Hz) = %d", d, hz, n)
			}
			finished := 0
			l.Player().OnFinished = func(string) { finished++ }
			if err := l.PlayAction("Act", n, 0, 0); err != nil {
				t.Fatal(err)
			}
			at := -1
			for i := 1; i <= n; i++ {
				p.Advance(dt)
				if at < 0 && l.Player().Finished() {
					at = i
				}
			}
			switch {
			case at == n && finished == 1:
				exact++
			case at < 0:
				short++
				shorts = append(shorts, fmt.Sprintf("%vs@%vHz", d, hz))
				if firstShort == "" {
					firstShort = fmt.Sprintf("a %v s clip at %v Hz: ClipTicks %d, and after %d Advances the layer's clip is at %v of %v, not finished", d, hz, n, n, l.Player().Position(), d)
				}
			default:
				long++
				t.Logf("a %v s clip at %v Hz: ClipTicks %d, the clip ended on tick %d", d, hz, n, at)
			}
			p.Advance(dt)
			if l.Effective() != 0 || l.Player().Current() != "" {
				t.Fatalf("a %v s clip at %v Hz: the action is not gone after its %d ticks", d, hz, n)
			}
		}
	}
	t.Logf("ClipTicks: %d of %d (length, rate) pairs end the clip on the action's last tick, %d a tick or more early, %d never", exact, exact+short+long, long, short)
	if p := NewAnimationPlayer(rv326Model(), rv326Clips()); p.ClipTicks("Nope", 1.0/60) != 0 || p.ClipTicks("Walk", 0) != 0 || p.ClipTicks("Still", 1.0/60) != 1 {
		t.Errorf("ClipTicks of an unknown clip, of dt 0, of a clip of no length: %d, %d, %d; want 0, 0, 1",
			p.ClipTicks("Nope", 1.0/60), p.ClipTicks("Walk", 0), p.ClipTicks("Still", 1.0/60))
	}
	if short > 0 {
		t.Logf("never: %s", strings.Join(shorts, " "))
		t.Errorf("in %d pairs an action of ClipTicks ticks is gone before its clip reached the end: the layer player's OnFinished and an end mark never fire. The first: %s", short, firstShort)
	}
}

// --- a layer at weight 0 -----------------------------------------------------

// A layer whose Effective is 0 changes nothing and its time still runs:
// its clip position moves and its clip events fire as at any weight.
func TestReviewG326WeightZeroTimeRuns(t *testing.T) {
	clips := rv326Clips()
	run := func(w float32) (pos []float32, events int) {
		m := rv326Model()
		p := NewAnimationPlayer(m, clips)
		p.Play("Walk", PlayOpts{Loop: true})
		l := rv326Add(t, p, "upper", rv326Upper(t, m))
		l.SetWeight(w)
		l.Player().SetClipEvents("Wave", ClipMark{Time: 0.2, Name: "a"}, ClipMark{Time: 0.5, Name: "b"})
		l.Player().OnEvent = func(AnimEvent) { events++ }
		if err := l.Play("Wave", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 100; i++ {
			p.Advance(rv326DTs[i%len(rv326DTs)])
			pos = append(pos, l.Player().Position())
		}
		return pos, events
	}
	off, offEvents := run(0)
	on, onEvents := run(1)
	if fmt.Sprint(off) != fmt.Sprint(on) || offEvents != onEvents || offEvents == 0 {
		t.Fatalf("a layer at weight 0: %d events and another clock than at weight 1 (%d events)", offEvents, onEvents)
	}
}

// --- a state machine on a layer -------------------------------------------

// A layer's machine is an AnimStates like any other: with the layer at
// weight 1 over a full mask, the joints its clips drive are bit for bit
// those of the same machine on a plain player given the same parameters
// and dt, through transitions that interrupt a crossfade, also when the
// interruption came while the layer was at weight 0 (when it samples
// nothing); its state changes are the plain machine's.
func TestReviewG326LayerMachineIsAPlainMachine(t *testing.T) {
	clips := rv326Clips()
	states := []AnimState{{Name: "wave", Clip: "Wave", Loop: true}, {Name: "point", Clip: "Point", Loop: true}, {Name: "lean", Clip: "Lean", Loop: false}}
	transitions := func() []AnimTransition {
		return []AnimTransition{
			{From: "", To: "lean", Fade: 0.3, When: func(p AnimParams) bool { return p["mode"] == 2 }},
			{From: "", To: "point", Fade: 0.25, When: func(p AnimParams) bool { return p["mode"] == 1 }},
			{From: "", To: "wave", Fade: 0.2, When: func(p AnimParams) bool { return p["mode"] == 0 }},
		}
	}
	for seed := int64(1); seed <= 8; seed++ {
		m, ms := rv326Model(), rv326Model()
		p, ps := NewAnimationPlayer(m, clips), NewAnimationPlayer(ms, clips)
		p.Play("Stride", PlayOpts{Loop: true})
		l := rv326Add(t, p, "upper", rv326Upper(t, m))
		lm, err := l.NewStates("wave", states, transitions())
		if err != nil {
			t.Fatal(err)
		}
		if l.States() != lm {
			t.Fatal("States is not the machine NewStates made")
		}
		if err := l.PlayAction("Wave", 5, 1, 1); err == nil {
			t.Fatal("an action was started on a layer that has a state machine")
		}
		plain, err := NewAnimStates(ps, "wave", states, transitions())
		if err != nil {
			t.Fatal(err)
		}
		var got, want []string
		lm.OnState = func(from, to string) { got = append(got, from+">"+to) }
		plain.OnState = func(from, to string) { want = append(want, from+">"+to) }
		rng := rand.New(rand.NewSource(seed))
		shown, hidden := 0, 0
		for tick := 0; tick < 600; tick++ {
			if rng.Intn(5) == 0 {
				mode := float32(rng.Intn(3))
				lm.Set("mode", mode)
				plain.Set("mode", mode)
			}
			if rng.Intn(9) == 0 {
				l.SetWeight(float32(rng.Intn(2)))
			}
			dt := rv326DTs[rng.Intn(len(rv326DTs))]
			p.Advance(dt)
			plain.Step(dt)
			if lm.State() != plain.State() || fmt.Sprint(l.Player().Weights()) != fmt.Sprint(ps.Weights()) {
				t.Fatalf("seed %d tick %d: the layer's machine is in %s with %v, the plain one in %s with %v", seed, tick, lm.State(), l.Player().Weights(), plain.State(), ps.Weights())
			}
			if l.Weight() != 1 {
				hidden++
				continue
			}
			shown++
			src := ps.currentOutput()
			for _, j := range []int{rvSpine, rvArmL, rvArmR, rvHead, rvProp, rvHat} {
				if !src.Touched[j] {
					continue
				}
				nd := rv326NodeOf(m, j)
				if nd.rv326TRS != (rv326TRS{src.T[j], src.R[j], src.S[j]}) {
					t.Fatalf("seed %d tick %d: %s on the layer is %+v, the same machine on a plain player has %+v", seed, tick, rv326Names[j], nd.rv326TRS, rv326TRS{src.T[j], src.R[j], src.S[j]})
				}
			}
		}
		if strings.Join(got, ",") != strings.Join(want, ",") || len(got) < 20 || shown < 100 || hidden < 100 {
			t.Fatalf("seed %d: %d state changes on the layer, %d on the plain machine; shown on %d ticks, hidden on %d", seed, len(got), len(want), shown, hidden)
		}
	}
}

// --- an action started from a callback of the base ---------------------------

// The slice starts its action from the base machine's OnState, which runs
// inside Step before the Advance: that Advance is the action's first tick.
// The same from the base's OnEvent, which runs inside Advance.
func TestReviewG326ActionFromBaseCallbacks(t *testing.T) {
	clips := rv326Clips()
	for _, from := range []string{"OnState", "OnEvent"} {
		m, mr := rv326Model(), rv326Model()
		p, pr := NewAnimationPlayer(m, clips), NewAnimationPlayer(mr, clips)
		mk := func(p *AnimationPlayer) *AnimStates {
			s, err := NewAnimStates(p, "idle",
				[]AnimState{{Name: "idle", Clip: "Idle", Loop: true}, {Name: "walk", Clip: "Walk", Loop: true}},
				[]AnimTransition{{From: "idle", To: "walk", Fade: 0.2, When: func(p AnimParams) bool { return p["go"] > 0 }}})
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		base, plain := mk(p), mk(pr)
		l := rv326Add(t, p, "upper", rv326Upper(t, m))
		const n, in, out = 9, 3, 4
		started := -1
		tick := 0
		start := func() {
			if started >= 0 {
				return
			}
			if err := l.PlayAction("Wave", n, in, out); err != nil {
				t.Fatal(err)
			}
			started = tick
		}
		if from == "OnState" {
			base.OnState = func(_, to string) { start() }
		} else {
			p.SetClipEvents("Walk", ClipMark{Time: 0.1, Name: "step"})
			p.OnEvent = func(AnimEvent) { start() }
		}
		for ; tick < 60; tick++ {
			if tick == 10 {
				base.Set("go", 1)
				plain.Set("go", 1)
			}
			base.Step(1.0 / 60)
			plain.Step(1.0 / 60)
			want := float32(0)
			if i := tick - started; started >= 0 && i < n {
				want = rv326Env(i, n, in, out)
			}
			if e := l.Effective(); e != want {
				t.Fatalf("%s, tick %d (action started in tick %d): Effective %v, want %v", from, tick, started, e, want)
			}
			a, b := rv326Snap(m), rv326Snap(mr)
			for j := range a {
				lower := j == rvRoot || j == rvHips || j == rvLegL || j == rvLegR || j == rvTail
				if (lower || want == 0) && !rv326Same(a[j], b[j]) {
					t.Fatalf("%s, tick %d: %s is not the base machine's", from, tick, rv326Names[j])
				}
			}
		}
		if started < 10 {
			t.Fatalf("%s: the action never started", from)
		}
	}
}
