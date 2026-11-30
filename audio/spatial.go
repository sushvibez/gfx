package audio

import "github.com/sushvibez/gfx/core"

// Spatial audio (roadmap G3-20): a voice placed in 3D relative to a
// listener, as volume and pan over the stereo mixer.
//
// The rules:
//
//   - Distance attenuation is inverse-distance clamped (OpenAL's
//     default model): gain = Ref / (Ref + Rolloff·(d − Ref)) with d held
//     within [Ref, Max]; nearer than Ref is full volume, beyond Max it
//     stops falling. Rolloff 0 means no attenuation.
//   - Pan is the source's direction from the listener projected on the
//     listener's right (Forward × Up): straight ahead or behind is
//     centred, fully to the side is fully that side. A source at the
//     listener is centred.
//   - Place sets a voice's volume and pan from these; call it again as
//     the source or the listener moves.

// Listener is where sound is heard from.
type Listener struct {
	Pos, Forward, Up core.Vec3
}

// Attenuation is a distance model.
type Attenuation struct {
	Ref, Max, Rolloff float32
}

// DefaultAttenuation is full volume within 1 unit, halving by 2 units,
// no further fall past 100.
var DefaultAttenuation = Attenuation{Ref: 1, Max: 100, Rolloff: 1}

// Gain is the attenuation at a distance.
func (a Attenuation) Gain(d float32) float32 {
	if a.Rolloff <= 0 || a.Ref <= 0 {
		return 1
	}
	d = max(a.Ref, min(d, max(a.Max, a.Ref)))
	return a.Ref / (a.Ref + a.Rolloff*(d-a.Ref))
}

// Spatialize is the volume and pan of a source at pos.
func Spatialize(l Listener, pos core.Vec3, a Attenuation) (vol, pan float32) {
	d := pos.Sub(l.Pos)
	dist := d.Length()
	vol = a.Gain(dist)
	if dist < 1e-6 {
		return vol, 0
	}
	right := l.Forward.Cross(l.Up)
	if rl := right.Length(); rl > 0 {
		pan = d.Scale(1 / dist).Dot(right.Scale(1 / rl))
	}
	return vol, max(-1, min(1, pan))
}

// Place sets the voice's volume and pan for a source at pos heard by l,
// scaled by gain (the source's own loudness, 0..1).
func (v *Voice) Place(l Listener, pos core.Vec3, a Attenuation, gain float32) {
	vol, pan := Spatialize(l, pos, a)
	d := v.dev()
	d.mu.Lock()
	v.vol, v.pan = clamp01(vol*gain), pan
	d.mu.Unlock()
}
