package render

import (
	"math"
	"math/rand"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// referencePose is what apply should have written for the player's state,
// worked out with the binary-search sampler (gltf's SampleInto) instead of
// the player's key cursors.
func referencePose(p *AnimationPlayer, cur, prev, out gltf.Pose) gltf.Pose {
	cur.Reset(p.rest)
	p.clips[p.current].SampleInto(p.t, cur)
	switch {
	case p.fading && p.frozen && p.fadeLen > 0 && p.poseFrom.Len() == out.Len():
		gltf.BlendPose(out, p.poseFrom, cur, p.fadeT/p.fadeLen)
		return out
	case p.fading && p.prev >= 0 && p.prev < len(p.clips) && p.fadeLen > 0:
		prev.Reset(p.rest)
		p.clips[p.prev].SampleInto(p.prevT, prev)
		gltf.BlendPose(out, prev, cur, p.fadeT/p.fadeLen)
		return out
	}
	return cur
}

// A player driven every way a game drives one (frames at several rates,
// loops wrapping, reverse playback, seeks, clip switches with and without a
// crossfade, a clip restarted over itself with a fade, a fade interrupted,
// a clip run to its end) writes, after every call, exactly the pose the
// binary search gives: the same bits in the pose and in the model's nodes.
func TestPlayerCursorMatchesSearch(t *testing.T) {
	const joints = 14
	m, clips := benchRig(joints, 90, false, false, 11)
	_, b := benchRig(joints, 47, true, false, 12)
	_, c := benchRig(joints, 200, false, true, 13)
	b[0].Name, c[0].Name = "b", "c"
	c[0].Channels = c[0].Channels[:len(c[0].Channels)-9] // drives fewer joints
	clips = append(clips, b[0], c[0])
	p := NewAnimationPlayer(m, clips)
	shadow := append([]gltf.Node(nil), m.nodes...)
	cur, prev, out := gltf.NewPose(m.nodes), gltf.NewPose(m.nodes), gltf.NewPose(m.nodes)

	bits := math.Float32bits
	sameV3 := func(a, b core.Vec3) bool {
		return bits(a.X) == bits(b.X) && bits(a.Y) == bits(b.Y) && bits(a.Z) == bits(b.Z)
	}
	check := func(step int, what string) {
		t.Helper()
		want := referencePose(p, cur, prev, out)
		got := p.currentOutput()
		for i := 0; i < want.Len(); i++ {
			w, g := want.R[i], got.R[i]
			if !sameV3(want.T[i], got.T[i]) || !sameV3(want.S[i], got.S[i]) || want.Touched[i] != got.Touched[i] ||
				bits(w.X) != bits(g.X) || bits(w.Y) != bits(g.Y) || bits(w.Z) != bits(g.Z) || bits(w.W) != bits(g.W) {
				t.Fatalf("step %d (%s): joint %d pose T %v R %v S %v, want T %v R %v S %v",
					step, what, i, got.T[i], got.R[i], got.S[i], want.T[i], want.R[i], want.S[i])
			}
		}
		want.Write(shadow)
		for i := range shadow {
			if shadow[i].Local != m.nodes[i].Local {
				t.Fatalf("step %d (%s): node %d local differs", step, what, i)
			}
		}
	}

	rng := rand.New(rand.NewSource(7))
	p.PlayIndex(0, PlayOpts{Loop: true})
	check(-1, "play")
	counts := map[string]int{}
	for step := 0; step < 30000; step++ {
		what := "advance"
		switch r := rng.Intn(1000); {
		case r < 6:
			what = "play"
			p.PlayIndex(rng.Intn(3), PlayOpts{Loop: rng.Intn(4) > 0})
		case r < 16:
			what = "play, fading" // sometimes onto itself, sometimes mid-fade
			p.PlayIndex(rng.Intn(3), PlayOpts{Loop: rng.Intn(4) > 0, Fade: 0.1 + rng.Float32(), Speed: 0.5 + rng.Float32()})
		case r < 26:
			what = "seek"
			p.Seek(rng.Float32()*p.Duration()*1.2 - 0.1)
		case r < 32:
			what = "speed"
			p.SetSpeed([]float32{1, -1, 2.5, -0.3, 0.1}[rng.Intn(5)])
		default:
			p.Advance([]float32{1.0 / 60, 1.0 / 144, 1.0 / 20, 0.4}[rng.Intn(4)])
		}
		counts[what]++
		if fading, _ := p.Fading(); fading && what == "advance" {
			counts["advance, fading"]++
		}
		if p.Finished() && rng.Intn(20) == 0 {
			p.PlayIndex(rng.Intn(3), PlayOpts{Loop: true, Fade: 0.3})
		}
		check(step, what)
	}
	t.Log(counts)
	if counts["advance, fading"] < 1000 {
		t.Fatalf("only %d frames of crossfade were checked", counts["advance, fading"])
	}
}
