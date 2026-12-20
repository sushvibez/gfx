package render

import (
	"fmt"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// Animation layers (roadmap G3-26): ordered layers above an
// AnimationPlayer's pose, each playing a clip of its own on the joints its
// mask names.
//
//	upper, _ := render.NewJointMask(model).AddBelow("Spine", 1)
//	wave, _ := player.Layers().Add("wave", upper)
//	wave.Play("Wave", render.PlayOpts{})
//	// each tick, as before:
//	player.Advance(dt) // or AnimStates.Step(dt): the layers advance with it
//
// The rules:
//
//   - The base is the player's own pose (clip, crossfade, state machine),
//     computed exactly as without layers. The layers are then mixed over a
//     copy of it in the order they were added, so a later layer covers an
//     earlier one.
//   - Blending is override: on joint j the layer's share is
//     w = layer weight × mask weight of j. Translation and scale lerp and
//     the rotation slerps along the short arc, as a crossfade does
//     (gltf.BlendPose). w = 1 copies the layer's value, and w = 0 leaves the
//     joint alone: a joint outside the mask is bit for bit the base's.
//   - A layer only speaks for the joints its clip drives; a masked joint the
//     clip has no channel for keeps what is below it.
//   - A layer that is not playing, or whose weight is 0, is skipped: its
//     clip is not sampled.
//
// Buffers are made when a layer is added, so a layered Advance allocates
// nothing.
type AnimLayers struct {
	p      *AnimationPlayer
	layers []*AnimLayer
	out    gltf.Pose
}

// AnimLayer is one layer: a clip, a weight and a joint mask.
type AnimLayer struct {
	Name string

	p      *AnimationPlayer
	mask   []float32
	weight float32

	clip    int
	t       float32
	speed   float32
	loop    bool
	playing bool

	// An action's envelope (PlayAction), counted in Advance calls so it
	// lands on exact ticks: env multiplies the weight.
	env                    float32
	tick, ticks, fin, fout int

	pose   gltf.Pose
	cursor gltf.KeyCursor
}

// JointMask is a weight 0…1 for each node of a model; the zero weight (the
// default) leaves a joint out.
type JointMask struct {
	m *Model
	w []float32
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
	k.w[node] = min(max(weight, 0), 1)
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
	weight = min(max(weight, 0), 1)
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

// Layers returns the player's layers, making the (empty) set on first use.
func (p *AnimationPlayer) Layers() *AnimLayers {
	if p.layers == nil {
		p.layers = &AnimLayers{p: p}
	}
	return p.layers
}

// Add puts a new layer on top, at weight 1 and playing nothing. The mask is
// copied, and must have been made for the player's model.
func (ls *AnimLayers) Add(name string, mask *JointMask) (*AnimLayer, error) {
	if ls.p.model == nil {
		return nil, fmt.Errorf("render: anim layer %q: the player has no model", name)
	}
	if mask == nil || len(mask.w) != len(ls.p.model.nodes) {
		return nil, fmt.Errorf("render: anim layer %q: the mask is not of the player's model", name)
	}
	for _, l := range ls.layers {
		if l.Name == name {
			return nil, fmt.Errorf("render: anim layer %q added twice", name)
		}
	}
	l := &AnimLayer{Name: name, p: ls.p, mask: append([]float32(nil), mask.w...), weight: 1, env: 1, clip: -1, speed: 1,
		pose: gltf.NewPose(ls.p.model.nodes)}
	ls.layers = append(ls.layers, l)
	return l, nil
}

// Play starts a clip of the player's on the layer from t=0 and re-poses the
// model. opts.Fade is not used yet. A clip the player does not have is an
// error.
func (l *AnimLayer) Play(clip string, opts PlayOpts) error {
	for i := range l.p.clips {
		if l.p.clips[i].Name == clip {
			if opts.Speed == 0 {
				opts.Speed = 1
			}
			l.clip, l.t, l.speed, l.loop, l.playing = i, 0, opts.Speed, opts.Loop, true
			l.env, l.tick, l.ticks = 1, 0, 0
			l.p.apply()
			return nil
		}
	}
	return fmt.Errorf("render: anim layer %q: the player has no clip %q", l.Name, clip)
}

// PlayAction plays a clip (looping if it is shorter) as an action of exactly
// ticks Advance calls, fading in over the first fadeIn of them and out over
// the last fadeOut. Counting the Advance after the call as tick 1, the
// envelope after tick k is min(1, k/fadeIn, (ticks-k)/fadeOut): it is
// exactly 0 after tick ticks, when the layer stops, so from that tick on
// the pose is the layers below alone. The envelope depends only on the
// count of Advance calls, never on their dt. Effective is weight × envelope.
func (l *AnimLayer) PlayAction(clip string, ticks, fadeIn, fadeOut int) error {
	if ticks <= 0 || fadeIn < 0 || fadeOut < 0 {
		return fmt.Errorf("render: anim layer %q: an action of %d ticks (fades %d, %d)", l.Name, ticks, fadeIn, fadeOut)
	}
	if err := l.Play(clip, PlayOpts{Loop: true}); err != nil {
		return err
	}
	l.tick, l.ticks, l.fin, l.fout = 0, ticks, fadeIn, fadeOut
	l.env = l.envelope()
	l.p.apply()
	return nil
}

func (l *AnimLayer) envelope() float32 {
	e := float32(1)
	if l.tick < l.fin {
		e = float32(l.tick) / float32(l.fin)
	}
	if left := l.ticks - l.tick; left < l.fout {
		e = min(e, float32(left)/float32(l.fout))
	}
	if l.tick >= l.ticks {
		e = 0
	}
	return e
}

// Effective is the layer's share of a fully masked joint now: its weight
// times its action envelope, 0 when it is not playing.
func (l *AnimLayer) Effective() float32 {
	if !l.playing {
		return 0
	}
	return l.weight * l.env
}

// Stop takes the layer out of the pose.
func (l *AnimLayer) Stop() { l.playing = false; l.p.apply() }

// Playing reports whether the layer has a clip in the pose.
func (l *AnimLayer) Playing() bool { return l.playing }

// Position is the layer's clip time in seconds.
func (l *AnimLayer) Position() float32 { return l.t }

// Weight is the layer's weight.
func (l *AnimLayer) Weight() float32 { return l.weight }

// SetWeight sets the layer's weight (clamped to 0…1); it shows at the next
// Advance.
func (l *AnimLayer) SetWeight(w float32) { l.weight = min(max(w, 0), 1) }

// advance moves every playing layer by dt and reports whether there was
// one. A non-looping clip that reaches its end leaves the pose.
func (ls *AnimLayers) advance(dt float32) (any bool) {
	for _, l := range ls.layers {
		if !l.playing || l.clip < 0 {
			continue
		}
		any = true
		var done bool
		l.t, done = advanceClip(l.t, dt*l.speed, ls.p.clips[l.clip].Duration, l.loop)
		if done && !l.loop {
			l.playing = false
		}
		if l.ticks > 0 {
			l.tick++
			if l.env = l.envelope(); l.tick >= l.ticks {
				l.playing, l.ticks = false, 0
			}
		}
	}
	return any
}

// compose mixes the layers over base and returns the result (base itself
// when no layer contributes). base is not written.
func (ls *AnimLayers) compose(base, rest gltf.Pose) gltf.Pose {
	out, n := base, base.Len()
	for _, l := range ls.layers {
		if !l.playing || l.clip < 0 || l.weight*l.env <= 0 || l.pose.Len() != n {
			continue
		}
		if out.T == nil || &out.T[0] == &base.T[0] {
			if ls.out.Len() != n {
				ls.out = gltf.Pose{T: make([]core.Vec3, n), R: make([]core.Quat, n), S: make([]core.Vec3, n), Touched: make([]bool, n)}
			}
			copy(ls.out.T, base.T)
			copy(ls.out.R, base.R)
			copy(ls.out.S, base.S)
			copy(ls.out.Touched, base.Touched)
			out = ls.out
		}
		l.pose.Reset(rest)
		ls.p.clips[l.clip].SampleCursor(l.t, l.pose, &l.cursor)
		for j := 0; j < n; j++ {
			w := l.weight * l.env * l.mask[j]
			if w <= 0 || !l.pose.Touched[j] {
				continue
			}
			if w >= 1 {
				out.T[j], out.R[j], out.S[j] = l.pose.T[j], l.pose.R[j], l.pose.S[j]
			} else {
				out.T[j] = out.T[j].Lerp(l.pose.T[j], w)
				out.S[j] = out.S[j].Lerp(l.pose.S[j], w)
				out.R[j] = out.R[j].Slerp(l.pose.R[j], w)
			}
			out.Touched[j] = true
		}
	}
	return out
}
