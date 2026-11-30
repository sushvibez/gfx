//go:build !js

package render

import (
	"os"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// TestAnimInterruptionNoPop: on a built model (the G3-02 chain fixture),
// interrupting a crossfade half way moves the head joint by no more than
// a tick's ordinary motion — the fade starts from the blended pose, not
// from the outgoing clip alone (which would jump it half the way).
func TestAnimInterruptionNoPop(t *testing.T) {
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A second clip: the same bend the other way, held.
	lean := gltf.Animation{Name: "Lean", Duration: 1}
	for _, ch := range doc.Animations[0].Channels {
		c := ch
		c.Rot = nil
		for _, q := range ch.Rot {
			c.Rot = append(c.Rot, core.Quat{X: q.X, Y: q.Y, Z: -q.Z, W: q.W}.Normalize())
		}
		lean.Channels = append(lean.Channels, c)
	}
	doc.Animations = append(doc.Animations, lean)
	m, err := r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	p := NewAnimationPlayer(m, doc.Animations)
	head := func() core.Vec3 {
		w, ok := m.JointWorld("Head")
		if !ok {
			t.Fatal("no Head")
		}
		return core.V3(w[12], w[13], w[14])
	}
	const dt = float32(1) / 60
	p.Play("Bend", PlayOpts{Loop: true})
	for i := 0; i < 30; i++ { // to the 30° peak
		p.Advance(dt)
	}
	p.Play("Lean", PlayOpts{Loop: true, Fade: 0.3})
	for i := 0; i < 9; i++ {
		p.Advance(dt)
	}
	before := head()
	p.Play("Bend", PlayOpts{Loop: true, Fade: 0.3}) // interrupt half way
	p.Advance(dt)
	jump := head().Sub(before).Length()
	// Ordinary motion in one tick of this fade is a few hundredths of a
	// unit; falling back to Lean's pose alone would move the head ~0.5.
	if jump > 0.08 {
		t.Errorf("the interruption moved the head %.3f in one tick", jump)
	}
}
