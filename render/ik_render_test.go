//go:build !js

package render

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// The solved pose reaches the picture. The chain fixture is a skinned
// column on three joints (Hips, Spine, Head), which runs on past the Head
// joint for the length of the head. A two-bone goal in world space takes
// the Head joint to a target beside the column and stands the head upright
// there, so the column is drawn through the target's pixel and its tip is
// straight above the target. Without the goal those pixels are background.
func TestIKRenderedTip(t *testing.T) {
	const w, h = 240, 200
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	base, err := r3.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Release()
	m := base.Instance(r3) // the rig is the instance's own
	defer m.Release()
	player := NewAnimationPlayer(m, doc.Animations)
	player.Play(doc.Animations[0].Name, PlayOpts{Loop: true})
	player.Stop() // the clip's first pose, held: the column upright

	place := core.Mat4Translate(core.V3(-0.6, 0.2, 0)).Mul(core.Mat4RotateY(0.5)).Mul(core.Mat4Scale(core.V3(1.3, 1.3, 1.3)))
	eye := core.V3(0, 1.5, 7)
	vp := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 1.5, 0), core.V3(0, 1, 0)))
	r3.SetRenderSize(w, h)
	pixel := func(p core.Vec3) (int, int) {
		c := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
		return int((c.X/c.W*0.5 + 0.5) * w), int((0.5 - c.Y/c.W*0.5) * h)
	}
	shot := func() []byte {
		r3.Begin(vp, core.V3(-0.3, -1, -0.4), eye)
		m.Draw(r3, place)
		enc := dev.CreateCommandEncoder()
		if err := r3.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	lit := func(pix []byte, p core.Vec3) bool {
		x, y := pixel(p)
		if x < 1 || y < 1 || x >= w-1 || y >= h-1 {
			t.Fatalf("the point %v is off the picture at %d,%d", p, x, y)
		}
		return lumAt(pix, w, x, y) >= 2
	}

	// The target, in world space: to the side of the column and within
	// reach of its two bones.
	_, top := base.Bounds()
	headLen := (top.Y - 2) * 1.3 // from the Head joint to the tip, as drawn
	if headLen < 0.5 {
		t.Fatalf("the fixture's column ends %.2f past its Head joint", headLen)
	}
	goal := place.MulPoint(core.V3(1.1, 1.2, 0.3))
	tip := goal.Add(core.V3(0, headLen, 0))
	inside, outside := tip.Sub(core.V3(0, 0.15, 0)), tip.Add(core.V3(0, 0.15, 0))
	rig := m.IK()
	reach, err := rig.AddTwoBone("Hips", "Spine", "Head")
	if err != nil {
		t.Fatal(err)
	}
	reach.Space, reach.Target = IKWorld, goal
	reach.PoleMode, reach.Pole = IKPoleDir, core.V3(0, 1, 0)
	reach.End, reach.Rotation = IKEndTarget, core.QuatIdentity()

	reach.Weight = 0
	rig.SetTransform(place)
	rig.Solve()
	before := shot()
	for _, p := range []core.Vec3{goal, inside, outside} {
		if lit(before, p) {
			t.Fatalf("the column is drawn at %v before the goal is on", p)
		}
	}

	reach.Weight = 1
	rig.Solve()
	after := shot()
	head, _ := m.JointWorld("Head")
	if d := place.MulPoint(matPos(head)).Sub(goal).Length(); d > 2e-3 {
		t.Fatalf("the Head joint is %.3g from the target", d)
	}
	if !lit(after, goal) {
		t.Errorf("the column is not drawn at the target's pixel")
	}
	if !lit(after, inside) {
		t.Errorf("the column's tip is not drawn above the target")
	}
	if lit(after, outside) {
		t.Errorf("the column is drawn past where its tip should be")
	}
	if n := diffPixels(before, after); n < 500 {
		t.Errorf("the goal changed %d pixels", n)
	}
	if dir := os.Getenv("GFX_SKIN_PICS"); dir != "" {
		for name, pix := range map[string][]byte{"ik-tip-off.png": before, "ik-tip.png": after} {
			x, y := pixel(goal)
			out := append([]byte(nil), pix...)
			copy(out[(y*w+x)*4:], []byte{255, 0, 0, 255}) // the target
			var buf bytes.Buffer
			_ = png.Encode(&buf, &image.RGBA{Pix: out, Stride: w * 4, Rect: image.Rect(0, 0, w, h)})
			_ = os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644)
		}
	}
}
