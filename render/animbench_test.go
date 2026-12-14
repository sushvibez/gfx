package render

import (
	"math/rand"
	"os"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// The animation cost per actor per frame, without a GPU: sampling the clip,
// writing the pose into the nodes and the world-matrix pass. benchRig is the
// workload the chain fixture is too small to be: 60 joints in a spine with
// limbs, each with translation, rotation and scale tracks of 300 keys.

// benchRig builds a bare model (no meshes, so no device) of the given joint
// count and one clip of keys keys per channel on T, R and S, 30 keys a
// second. step makes every channel STEP. Random keys are a worst case for
// the rotation (every pair is a full slerp); smooth makes the keys a slow
// motion, as a 30 Hz capture is, where neighbouring rotations are close
// enough for the slerp's lerp branch.
func benchRig(joints, keys int, step, smooth bool, seed int64) (*Model, []gltf.Animation) {
	rng := rand.New(rand.NewSource(seed))
	nodes := make([]gltf.Node, joints)
	for i := range nodes {
		t := core.V3(rng.Float32()-0.5, rng.Float32(), rng.Float32()-0.5)
		nodes[i] = gltf.Node{Mesh: -1, Skin: -1, T: t, R: core.QuatIdentity(), S: core.V3(1, 1, 1), HasTRS: true}
		nodes[i].RecomputeLocal()
		if i == 0 {
			continue
		}
		// A spine of ten with limbs hanging off it: chains up to ~15 deep.
		parent := i - 1
		if i >= 10 && i%5 == 0 {
			parent = rng.Intn(10)
		}
		nodes[parent].Children = append(nodes[parent].Children, i)
	}
	clip := gltf.Animation{Name: "bench", Duration: float32(keys-1) / 30}
	for j := 0; j < joints; j++ {
		times := make([]float32, keys)
		for k := range times {
			times[k] = float32(k) / 30
		}
		tr := gltf.AnimChannel{Node: j, Path: gltf.PathTranslation, Times: times, Vec: make([]core.Vec3, keys), Step: step}
		sc := gltf.AnimChannel{Node: j, Path: gltf.PathScale, Times: times, Vec: make([]core.Vec3, keys), Step: step}
		ro := gltf.AnimChannel{Node: j, Path: gltf.PathRotation, Times: times, Rot: make([]core.Quat, keys), Step: step}
		for k := 0; k < keys; k++ {
			tr.Vec[k] = core.V3(rng.Float32()-0.5, rng.Float32(), rng.Float32()-0.5)
			sc.Vec[k] = core.V3(0.9+0.2*rng.Float32(), 0.9+0.2*rng.Float32(), 0.9+0.2*rng.Float32())
			ro.Rot[k] = core.Quat{X: rng.Float32() - 0.5, Y: rng.Float32() - 0.5, Z: rng.Float32() - 0.5, W: rng.Float32() + 0.2}.Normalize()
			if smooth {
				a := float32(k)*0.03 + float32(j)
				tr.Vec[k] = core.V3(0.3*math32.Sin(a), 0.5+0.2*math32.Cos(a), 0.1*math32.Sin(2*a))
				ro.Rot[k] = core.Quat{X: 0.3 * math32.Sin(a), Y: 0.2 * math32.Cos(0.7*a), Z: 0.1 * math32.Sin(1.3*a), W: 1}.Normalize()
			}
		}
		clip.Channels = append(clip.Channels, tr, ro, sc)
	}
	return &Model{nodes: nodes, roots: []int{0}}, []gltf.Animation{clip}
}

// benchChain is the chain fixture as a bare model.
func benchChain(tb testing.TB) (*Model, []gltf.Animation) {
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		tb.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		tb.Fatal(err)
	}
	return &Model{nodes: append([]gltf.Node(nil), doc.Nodes...), roots: doc.Roots}, doc.Animations
}

func benchAdvance(b *testing.B, m *Model, clips []gltf.Animation) {
	p := NewAnimationPlayer(m, clips)
	p.PlayIndex(0, PlayOpts{Loop: true})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Advance(1.0 / 60)
	}
}

// One actor's frame: Advance (sample, write, worlds).
func BenchmarkAnimAdvanceChain(b *testing.B) {
	m, clips := benchChain(b)
	benchAdvance(b, m, clips)
}

func BenchmarkAnimAdvanceRig60(b *testing.B) {
	m, clips := benchRig(60, 300, false, false, 1)
	benchAdvance(b, m, clips)
}

func BenchmarkAnimAdvanceRig60Smooth(b *testing.B) {
	m, clips := benchRig(60, 300, false, true, 1)
	benchAdvance(b, m, clips)
}

// The same frame in the middle of a crossfade that never ends: two clips
// sampled and blended.
func BenchmarkAnimAdvanceRig60Fade(b *testing.B) {
	m, clips := benchRig(60, 300, false, false, 1)
	_, other := benchRig(60, 300, false, false, 2)
	other[0].Name = "other"
	clips = append(clips, other[0])
	p := NewAnimationPlayer(m, clips)
	p.PlayIndex(0, PlayOpts{Loop: true})
	p.PlayIndex(1, PlayOpts{Loop: true, Fade: 1e9})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p.Advance(1.0 / 60)
	}
}

// The parts of that frame on the 60-joint rig.
func BenchmarkAnimPartsRig60(b *testing.B) {
	m, clips := benchRig(60, 300, false, false, 1)
	rest := gltf.NewPose(m.nodes)
	pose := gltf.NewPose(m.nodes)
	clip := &clips[0]
	b.Run("reset", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			pose.Reset(rest)
		}
	})
	b.Run("sample", func(b *testing.B) {
		t := float32(0)
		for i := 0; i < b.N; i++ {
			if t += 1.0 / 60; t >= clip.Duration {
				t -= clip.Duration
			}
			clip.SampleInto(t, pose)
		}
	})
	b.Run("write", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			pose.Write(m.nodes)
		}
	})
	b.Run("worlds", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			m.updateWorlds()
		}
	})
}
