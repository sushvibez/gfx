package render

import (
	"fmt"
	"math"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Animation layers (roadmap G3-26): ordered layers above an
// AnimationPlayer's pose, each with a player of its own (a clip, a
// crossfade, a state machine), a weight and a joint mask.
//
//	upper, _ := render.NewJointMask(model).AddBelow("Spine", 1)
//	wave, _ := player.Layers().Add("wave", upper)
//	// an action: 48 ticks, 6 in, 9 out, gone exactly on the 49th
//	wave.PlayAction("Wave", 48, 6, 9)
//	// or something held, faded by hand:
//	wave.Play("Aim", render.PlayOpts{Loop: true})
//	wave.SetWeight(0)
//	wave.FadeTo(1, 12)
//	// each tick, as before:
//	player.Advance(dt) // or AnimStates.Step(dt) of the base machine
//
// The rules:
//
//   - The base is the player's own pose (clip, crossfade, state machine),
//     computed exactly as without layers. The layers are mixed over a copy
//     of it in the order they were added, so a later layer covers an
//     earlier one, and the result is what is written to the model; IK
//     goals are solved after that, as after any pose.
//   - One clock: the base player's Advance (or its machine's Step) moves
//     every layer too, after the base and in layer order: the layer's
//     player or machine first, then its weight. Nothing else may advance a
//     layer's player or step its machine. A player whose clip has ended,
//     or that never played, still carries its layers; Stop holds them with
//     the player in any state, until Resume or the next Play.
//   - A change made from a callback during the tick (a clip event, a
//     finished clip, a state change) reaches a layer that has not had its
//     turn yet in this tick, and the next tick for one that has: an action
//     started from the base's callbacks has this tick as its first, on
//     any layer.
//   - A layer's share of joint j is w = Effective() × the mask's weight of
//     j, where Effective is the layer's weight times its action envelope.
//     Override (the default): translation and scale lerp and the rotation
//     slerps along the short arc from what is below to the layer's value,
//     as a crossfade does (gltf.BlendPose); w = 1 is the layer's value.
//     Additive: the layer's difference from its reference pose, scaled by
//     w, goes on top of what is below.
//   - w = 0 leaves a joint alone: a joint outside the mask is bit for bit
//     the base's, and a layer whose Effective is 0 is not sampled at all
//     (its time still runs).
//   - A layer speaks only for the joints its clip drives; a masked joint
//     the clip has no channel for keeps what is below it. A layer holds
//     its pose like a player does (a clip that ended, a Stop): only its
//     weight takes it out.
//   - Weights move on ticks, an Advance being a tick: FadeTo and
//     PlayAction count Advance calls and never look at dt, so a fade ends
//     on the same tick in every run.
//
// A layer samples only the channels of its masked joints (the mask cuts
// the clips once and layers made from one mask share the cut), and mixes
// only those joints. Buffers are made when a layer is added, and a clip's
// key cursor the first time the layer samples it: after that a layered
// Advance allocates nothing.
//
// A joint the base's clip has no channel for stands as the base player
// last left it (it never writes such a joint). A layer that drives one
// mixes from that standing value and, when it leaves, the node is put back
// exactly so, a node authored as a matrix included (while the layer is on
// it, its matrix counts as the identity pose, as in a crossfade). So with
// every layer out the model is bit for bit what the base alone makes it.
//
// Limits: layers are not removed, only faded out; a state machine on a
// layer and PlayAction do not go together; nothing but the base player and
// its layers should write the nodes of a model while layers are on it.
type AnimLayers struct {
	p      *AnimationPlayer
	layers []*AnimLayer
	out    gltf.Pose

	// covered marks the joints whose node holds a pose with a layer in
	// it, and keep holds each as the base alone would have left it: what a
	// layer mixes from on a joint the base does not drive, and what the
	// node is put back to. at is the pose (stamp) a layer last mixed the
	// joint in. mixed is whether the last pose had a layer in it.
	covered    []bool
	keep       []heldNode
	at         []uint32
	stamp      uint32
	anyCovered bool
	mixed      bool
	advancing  bool
}

// heldNode is a node as the base player left it: a pose it wrote (posed),
// or the node as it stood before any layer wrote it.
type heldNode struct {
	T      core.Vec3
	R      core.Quat
	S      core.Vec3
	Local  core.Mat4
	HasTRS bool
	posed  bool
}

// AnimLayer is one layer.
type AnimLayer struct {
	// Name is the name the layer was added under, which AnimLayers.Layer
	// finds it by. Read it; do not change it after Add (names are checked
	// against each other only there).
	Name string
	// Additive adds the layer's difference from its reference pose (the
	// rest pose, or SetReference's) instead of overriding what is below.
	// It may be changed between ticks.
	Additive bool

	ls     *AnimLayers
	player *AnimationPlayer
	states *AnimStates
	joints []int32   // the masked nodes
	jw     []float32 // and their mask weights

	weight       float32
	from, to     float32 // FadeTo: the ramp's ends
	rampK, rampN int     // and its tick count; rampN 0: none

	env             float32 // the action's envelope (1 outside an action)
	k, n, fin, fout int     // the action's tick, length and fades; n 0: none

	ref gltf.Pose // additive reference; empty: the rest pose
}

// JointMask is a weight 0…1 for each node of a model; the zero weight (the
// default) leaves a joint out; weights are clamped to 0…1 and a NaN is 0.
// One mask serves every instance of its model (any model with the same
// node names and hierarchy) and any number of layers.
type JointMask struct {
	m *Model
	w []float32

	// The clips of one list cut down to the channels of the masked joints.
	cutFrom *gltf.Animation
	cutLen  int
	cut     []gltf.Animation
}

// NewJointMask makes an empty mask for the model's hierarchy.
func NewJointMask(m *Model) *JointMask {
	return &JointMask{m: m, w: make([]float32, len(m.nodes))}
}

// Add sets one joint's weight, the joint by node name as Model.JointIndex
// resolves it. A name the model does not have is an error.
func (k *JointMask) Add(joint string, weight float32) (*JointMask, error) {
	i, ok := k.m.JointIndex(joint)
	if !ok {
		return k, fmt.Errorf("render: joint mask: the model has no joint %q", joint)
	}
	return k.AddAt(i, weight)
}

// AddAt is Add by node index.
func (k *JointMask) AddAt(node int, weight float32) (*JointMask, error) {
	if node < 0 || node >= len(k.w) {
		return k, fmt.Errorf("render: joint mask: node %d out of range (%d nodes)", node, len(k.w))
	}
	k.w[node], k.cut = clamp01(weight), nil
	return k, nil
}

// AddBelow sets the weight of a joint and of everything below it in the
// hierarchy. Calls apply in order, so a spine can be given 0.5 after its
// subtree was given 1.
func (k *JointMask) AddBelow(joint string, weight float32) (*JointMask, error) {
	i, ok := k.m.JointIndex(joint)
	if !ok {
		return k, fmt.Errorf("render: joint mask: the model has no joint %q", joint)
	}
	return k.AddBelowAt(i, weight)
}

// AddBelowAt is AddBelow by node index.
func (k *JointMask) AddBelowAt(node int, weight float32) (*JointMask, error) {
	if node < 0 || node >= len(k.w) {
		return k, fmt.Errorf("render: joint mask: node %d out of range (%d nodes)", node, len(k.w))
	}
	weight, k.cut = clamp01(weight), nil
	seen := make([]bool, len(k.w)) // a malformed hierarchy must not loop
	var walk func(i int)
	walk = func(i int) {
		if i < 0 || i >= len(k.w) || seen[i] {
			return
		}
		seen[i] = true
		k.w[i] = weight
		for _, c := range k.m.nodes[i].Children {
			walk(c)
		}
	}
	walk(node)
	return k, nil
}

// Weight is a node's weight in the mask (0 outside it).
func (k *JointMask) Weight(node int) float32 {
	if node < 0 || node >= len(k.w) {
		return 0
	}
	return k.w[node]
}

// clipsFor is clips with only the channels of masked joints: the same
// names, lengths and key data (the keys are shared, not copied). The cut
// of the last list asked for is kept, so the layers of every instance
// that use this mask share it.
func (k *JointMask) clipsFor(clips []gltf.Animation) []gltf.Animation {
	if len(clips) == 0 {
		return nil
	}
	if k.cut != nil && k.cutFrom == &clips[0] && k.cutLen == len(clips) {
		return k.cut
	}
	cut := make([]gltf.Animation, len(clips))
	for i := range clips {
		cut[i] = gltf.Animation{Name: clips[i].Name, Duration: clips[i].Duration}
		for _, c := range clips[i].Channels {
			if c.Node >= 0 && c.Node < len(k.w) && k.w[c.Node] > 0 {
				cut[i].Channels = append(cut[i].Channels, c)
			}
		}
	}
	k.cutFrom, k.cutLen, k.cut = &clips[0], len(clips), cut
	return cut
}

// Layers returns the player's layers, making the (empty) set on first use.
func (p *AnimationPlayer) Layers() *AnimLayers {
	if p.layers == nil {
		p.layers = &AnimLayers{p: p}
	}
	return p.layers
}

// ClipTicks is how many Advance calls of dt seconds play the named clip
// through once at speed 1: the length to give PlayAction for the whole
// clip. It counts as the player does, adding dt in float32, so the clip
// reaches its end (Finished, OnFinished, a mark at the end) on exactly
// that tick: a 1 s clip at 60 Hz takes 61, because sixty additions of
// 1/60 stand a hair short of 1. At least 1; 0 for a clip the player does
// not have or a dt that is not positive.
func (p *AnimationPlayer) ClipTicks(clip string, dt float32) int {
	for i := range p.clips {
		if p.clips[i].Name == clip {
			d := p.clips[i].Duration
			if !(dt > 0) {
				return 0
			}
			est := math.Ceil(float64(d) / float64(dt))
			if est > 1<<22 { // too long to count: float32 time stops moving
				return int(min(est, math.MaxInt32))
			}
			n := 0
			for t := float32(0); t < d; n++ {
				t += dt
			}
			return max(n, 1)
		}
	}
	return 0
}

// clamp01 is w in 0…1, a NaN taken as 0.
func clamp01(w float32) float32 {
	switch {
	case !(w > 0):
		return 0
	case w > 1:
		return 1
	}
	return w
}

// sameSkeleton reports whether two node lists name the same joints in the
// same hierarchy, so that a node index means the same joint in both.
func sameSkeleton(a, b []gltf.Node) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || len(a[i].Children) != len(b[i].Children) {
			return false
		}
		for c := range a[i].Children {
			if a[i].Children[c] != b[i].Children[c] {
				return false
			}
		}
	}
	return true
}

// Add puts a new layer on top, at weight 1 and with no clip. The mask is
// read now (later changes to it do not reach the layer) and must have been
// made for the player's model, an instance of it, or a model of the same
// skeleton (the same node names and hierarchy): a mask of any other model
// is refused, also one with as many nodes.
func (ls *AnimLayers) Add(name string, mask *JointMask) (*AnimLayer, error) {
	base := ls.p
	switch {
	case base.layer != nil:
		return nil, fmt.Errorf("render: anim layer %q: a layer's player has no layers of its own", name)
	case base.model == nil:
		return nil, fmt.Errorf("render: anim layer %q: the player has no model", name)
	case mask == nil || len(mask.w) != len(base.model.nodes) ||
		mask.m != base.model && !sameSkeleton(mask.m.nodes, base.model.nodes):
		return nil, fmt.Errorf("render: anim layer %q: the mask is not of the player's model", name)
	case ls.Layer(name) != nil:
		return nil, fmt.Errorf("render: anim layer %q added twice", name)
	}
	base.fit()
	l := &AnimLayer{Name: name, ls: ls, weight: 1, env: 1}
	for j, w := range mask.w {
		if w > 0 {
			l.joints, l.jw = append(l.joints, int32(j)), append(l.jw, w)
		}
	}
	l.player = &AnimationPlayer{Loop: true, model: base.model, clips: mask.clipsFor(base.clips),
		current: -1, prev: -1, speed: 1, layer: l, rest: base.rest}
	l.player.poseCur = gltf.NewPose(base.model.nodes)
	l.player.posePrev = gltf.NewPose(base.model.nodes)
	l.player.poseOut = gltf.NewPose(base.model.nodes)
	if n := len(base.model.nodes); len(ls.covered) != n {
		ls.covered = make([]bool, n)
		ls.keep = make([]heldNode, n)
		ls.at = make([]uint32, n)
		ls.out = gltf.NewPose(base.model.nodes)
	}
	ls.layers = append(ls.layers, l)
	return l, nil
}

// Layer is the layer of that name, nil if there is none.
func (ls *AnimLayers) Layer(name string) *AnimLayer {
	for _, l := range ls.layers {
		if l.Name == name {
			return l
		}
	}
	return nil
}

// Len is the number of layers.
func (ls *AnimLayers) Len() int { return len(ls.layers) }

// Player is the layer's own player: the base player's clips (cut to the
// masked joints), with its own time, crossfades, clip events and
// callbacks. Play, Seek, Stop and the rest work as on any player and
// re-pose the model through the base; Advance belongs to the base player.
func (l *AnimLayer) Player() *AnimationPlayer { return l.player }

// Play starts a clip on the layer's player (opts as AnimationPlayer.Play:
// a Fade crossfades from the layer's previous clip, in seconds) and ends
// any action. The weight is left as it is. A clip the player does not have
// is an error.
func (l *AnimLayer) Play(clip string, opts PlayOpts) error {
	if !l.has(clip) {
		return fmt.Errorf("render: anim layer %q: the player has no clip %q", l.Name, clip)
	}
	l.n, l.env = 0, 1
	l.player.Play(clip, opts)
	return nil
}

func (l *AnimLayer) has(clip string) bool {
	for i := range l.player.clips {
		if l.player.clips[i].Name == clip {
			return true
		}
	}
	return false
}

// PlayAction plays a clip once as an action of exactly ticks ticks (the
// clip holds its end if it is shorter; ClipTicks gives its own length),
// fading in over the first fadeIn of them and out over the last fadeOut.
//
// With the call made before the Advance of tick T, the envelope on tick
// T+i is min(1, (i+1)/fadeIn, (ticks-i)/fadeOut) for 0 ≤ i < ticks: it
// reaches 1 on the fadeIn-th tick, is 1/fadeOut on the action's last tick
// T+ticks-1, and from tick T+ticks on the action is over: the layer's
// player has no clip, Effective is exactly 0 and the pose is that of the
// layers below alone. A fade of 0 is a cut, and so is starting an action
// over one that is running. The envelope is a ratio of tick counts and
// never reads dt. Effective is weight × envelope.
func (l *AnimLayer) PlayAction(clip string, ticks, fadeIn, fadeOut int) error {
	switch {
	case ticks <= 0 || fadeIn < 0 || fadeOut < 0:
		return fmt.Errorf("render: anim layer %q: an action of %d ticks with fades of %d and %d", l.Name, ticks, fadeIn, fadeOut)
	case l.states != nil:
		return fmt.Errorf("render: anim layer %q: its state machine plays its clips; an action needs a layer of its own", l.Name)
	case !l.has(clip):
		return fmt.Errorf("render: anim layer %q: the player has no clip %q", l.Name, clip)
	}
	l.k, l.n, l.fin, l.fout = 0, ticks, fadeIn, fadeOut
	l.env = l.envelope()
	l.player.Play(clip, PlayOpts{})
	return nil
}

// envelope is the action's envelope after its k-th Advance, k ≤ n.
func (l *AnimLayer) envelope() float32 {
	e := float32(1)
	if l.k < l.fin {
		e = float32(l.k) / float32(l.fin)
	}
	if left := l.n + 1 - l.k; left < l.fout {
		e = min(e, float32(left)/float32(l.fout))
	}
	return e
}

// Acting reports whether an action is running.
func (l *AnimLayer) Acting() bool { return l.n > 0 }

// NewStates builds a state machine on the layer's player and makes it the
// layer's source: the base player's Advance steps it each tick (do not
// call its Step). Set its parameters before the base advances.
func (l *AnimLayer) NewStates(start string, states []AnimState, transitions []AnimTransition) (*AnimStates, error) {
	if l.n > 0 {
		return nil, fmt.Errorf("render: anim layer %q: an action is running", l.Name)
	}
	m, err := NewAnimStates(l.player, start, states, transitions)
	if err != nil {
		return nil, err
	}
	l.states, l.env = m, 1
	return m, nil
}

// States is the layer's state machine, nil without one.
func (l *AnimLayer) States() *AnimStates { return l.states }

// Weight is the layer's weight, without the action envelope.
func (l *AnimLayer) Weight() float32 { return l.weight }

// SetWeight sets the layer's weight (clamped to 0…1, a NaN taken as 0),
// ending a FadeTo. Like every change to a weight it shows in the pose of
// the next tick.
func (l *AnimLayer) SetWeight(w float32) {
	l.weight, l.rampN = clamp01(w), 0
}

// FadeTo moves the weight in a straight line from what it is now to w over
// the next ticks Advance calls: after the k-th it is from + (w-from)·k/ticks,
// and exactly w after the last. w is clamped as SetWeight clamps it. ticks
// ≤ 0 is SetWeight. A new FadeTo starts from the weight as it stands.
func (l *AnimLayer) FadeTo(w float32, ticks int) {
	if ticks <= 0 {
		l.SetWeight(w)
		return
	}
	l.from, l.to = l.weight, clamp01(w)
	l.rampK, l.rampN = 0, ticks
}

// Effective is the layer's share of a fully masked joint now: its weight
// times its action envelope, 0 while its player has no clip (before the
// first Play, and after an action).
func (l *AnimLayer) Effective() float32 {
	if l.player.current < 0 {
		return 0
	}
	return l.weight * l.env
}

// SetReference makes the named clip's pose at time t the reference an
// additive layer's pose is measured from (the usual choice is the clip
// the layer plays, at 0). An empty clip name goes back to the rest pose.
func (l *AnimLayer) SetReference(clip string, t float32) error {
	if clip == "" {
		l.ref = gltf.Pose{}
		return nil
	}
	for i := range l.player.clips {
		if l.player.clips[i].Name == clip {
			if l.ref.Len() != len(l.player.model.nodes) {
				l.ref = gltf.NewPose(l.player.model.nodes)
			}
			l.ref.Reset(l.player.rest)
			l.player.clips[i].SampleInto(t, l.ref)
			return nil
		}
	}
	return fmt.Errorf("render: anim layer %q: the player has no clip %q", l.Name, clip)
}

// changed re-poses the model after the layer's player was moved between
// ticks (a Play, a Seek), as the base player's own Play and Seek do.
func (l *AnimLayer) changed() {
	if !l.ls.advancing {
		l.ls.p.apply()
	}
}

// advance is one tick of every layer: an action's count, the layer's
// machine or player, the weight ramp. It reports whether the model has to
// be posed again when the base player itself stands still.
func (ls *AnimLayers) advance(dt float32) (repose bool) {
	repose = ls.mixed
	ls.advancing = true
	for _, l := range ls.layers {
		if l.n > 0 {
			if l.k++; l.k > l.n {
				l.n, l.env = 0, 1
				l.player.unload()
			} else {
				l.env = l.envelope()
			}
		}
		if l.states != nil {
			l.states.Step(dt)
		} else {
			l.player.Advance(dt)
		}
		if l.rampN > 0 {
			if l.rampK++; l.rampK >= l.rampN {
				l.weight, l.rampN = l.to, 0
			} else {
				l.weight = l.from + (l.to-l.from)*float32(l.rampK)/float32(l.rampN)
			}
		}
		if l.Effective() > 0 {
			repose = true
		}
	}
	ls.advancing = false
	return repose
}

// under prepares joint j of out for a layer to mix into, and keeps what
// the base alone leaves in its node. A joint the base drives is already in
// out. One it does not drive stands as the base last left it: as its node
// has it, if no layer has written the node since, else as kept.
func (ls *AnimLayers) under(j int32, base, out gltf.Pose) {
	k := &ls.keep[j]
	first := ls.at[j] != ls.stamp // the first layer on the joint in this pose
	switch {
	case base.Touched[j]:
		if first { // Local is not kept: a pose the base wrote makes its own
			k.T, k.R, k.S, k.HasTRS, k.posed = base.T[j], base.R[j], base.S[j], true, true
		}
	default:
		if !ls.covered[j] {
			nd := &ls.p.model.nodes[j]
			*k = heldNode{T: nd.T, R: nd.R, S: nd.S, Local: nd.Local, HasTRS: nd.HasTRS}
		}
		if first && k.HasTRS {
			out.T[j], out.R[j], out.S[j] = k.T, k.R, k.S
		}
		out.Touched[j] = true
	}
	ls.at[j], ls.covered[j], ls.anyCovered = ls.stamp, true, true
}

// compose mixes the layers over base and returns the result: base itself
// when no layer has a share. base is not written. rest is the reference
// of an additive layer that has none of its own.
func (ls *AnimLayers) compose(base, rest gltf.Pose) gltf.Pose {
	out, n := base, base.Len()
	if ls.out.Len() != n || len(ls.p.model.nodes) != n {
		return base // the model changed under the layers
	}
	mixed := false
	for _, l := range ls.layers {
		eff := l.Effective()
		if eff <= 0 {
			continue
		}
		src := l.player.currentOutput()
		if src.Len() != n {
			continue
		}
		if !mixed {
			out, mixed = ls.out, true
			copy(out.T, base.T)
			copy(out.R, base.R)
			copy(out.S, base.S)
			copy(out.Touched, base.Touched)
			if ls.stamp++; ls.stamp == 0 {
				for j := range ls.at {
					ls.at[j] = 0
				}
				ls.stamp = 1
			}
		}
		ref := rest
		if l.ref.Len() == n {
			ref = l.ref
		}
		for i, j := range l.joints {
			if !src.Touched[j] {
				continue
			}
			ls.under(j, base, out)
			w := eff * l.jw[i]
			switch {
			case l.Additive:
				out.T[j] = out.T[j].Add(src.T[j].Sub(ref.T[j]).Scale(w))
				d := src.R[j].Mul(ref.R[j].Conjugate())
				out.R[j] = core.QuatIdentity().Slerp(d, w).Mul(out.R[j]).Normalize()
				out.S[j] = core.V3(out.S[j].X*mix(1, ratio(src.S[j].X, ref.S[j].X), w),
					out.S[j].Y*mix(1, ratio(src.S[j].Y, ref.S[j].Y), w),
					out.S[j].Z*mix(1, ratio(src.S[j].Z, ref.S[j].Z), w))
			case w >= 1:
				out.T[j], out.R[j], out.S[j] = src.T[j], src.R[j], src.S[j]
			default:
				out.T[j] = out.T[j].Lerp(src.T[j], w)
				out.S[j] = out.S[j].Lerp(src.S[j], w)
				out.R[j] = out.R[j].Slerp(src.R[j], w)
			}
		}
	}
	if ls.anyCovered {
		// The joints whose node has a layer in it: one a layer is on in
		// this pose stays so; one the base drives gets the base's value
		// from the write that follows; any other is put back as the base
		// left it.
		still := false
		nodes := ls.p.model.nodes
		for j, c := range ls.covered {
			switch {
			case !c:
				continue
			case mixed && ls.at[j] == ls.stamp:
				still = true
				continue
			case !base.Touched[j]:
				k, nd := &ls.keep[j], &nodes[j]
				nd.T, nd.R, nd.S, nd.HasTRS = k.T, k.R, k.S, k.HasTRS
				if k.posed {
					nd.RecomputeLocal()
				} else {
					nd.Local = k.Local
				}
			}
			ls.covered[j] = false
		}
		ls.anyCovered = still
	}
	ls.mixed = mixed
	return out
}

func mix(a, b, t float32) float32 { return a + (b-a)*t }

// ratio is a/b, 1 where b is 0 (a reference scale of nothing).
func ratio(a, b float32) float32 {
	if b == 0 {
		return 1
	}
	return a / b
}
