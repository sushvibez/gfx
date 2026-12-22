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

// chainWithLean is the G3-02 chain fixture (a skinned column on Hips,
// Spine, Head; one clip, Bend) with a second clip, Lean: the same bend the
// other way, on the same joints.
func chainWithLean(t testing.TB) *gltf.Document {
	t.Helper()
	b, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	lean := gltf.Animation{Name: "Lean", Duration: doc.Animations[0].Duration}
	for _, ch := range doc.Animations[0].Channels {
		c := ch
		c.Rot = nil
		for _, q := range ch.Rot {
			c.Rot = append(c.Rot, core.Quat{X: q.X, Y: q.Y, Z: -q.Z, W: q.W}.Normalize())
		}
		lean.Channels = append(lean.Channels, c)
	}
	doc.Animations = append(doc.Animations, lean)
	return doc
}

// TestAnimLayerRenderedMask: the layered pose reaches the skinned picture,
// where the mask says and nowhere else. The column stands bent (Bend at
// its peak). A layer plays Lean, the bend the other way, on both joints of
// the clip:
//
//   - masked to the Head, the picture changes only above the Spine joint:
//     the column's tip is drawn where the layered Head puts it and no
//     longer where the base had it, every pixel from the Spine joint down
//     (the Hips segment) is the same byte, and so is everything outside
//     the box around the two upper segments;
//   - masked from the Spine down the hierarchy, the same clip at the same
//     weight does change the Hips segment (its upper ring follows the
//     Spine), so it is the mask that kept it still;
//   - at weight 0 the picture is the base's, byte for byte.
func TestAnimLayerRenderedMask(t *testing.T) {
	const w, h = 240, 200
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()
	doc := chainWithLean(t)
	m, err := r3.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Release()

	p := NewAnimationPlayer(m, doc.Animations)
	p.Play("Bend", PlayOpts{Loop: true})
	headMask, err := NewJointMask(m).Add("Head", 1)
	if err != nil {
		t.Fatal(err)
	}
	spineMask, err := NewJointMask(m).AddBelow("Spine", 1)
	if err != nil {
		t.Fatal(err)
	}
	head := mustLayer(t, p, "head", headMask)
	upper := mustLayer(t, p, "upper", spineMask)
	for _, l := range []*AnimLayer{head, upper} {
		l.SetWeight(0)
		if err := l.Play("Lean", PlayOpts{Loop: true}); err != nil {
			t.Fatal(err)
		}
		l.Player().Seek(0.5) // Lean's peak
	}
	// pose sets the two layers' weights and re-poses at Bend's peak.
	pose := func(headW, upperW float32) {
		head.SetWeight(headW)
		upper.SetWeight(upperW)
		p.Seek(0.5)
	}

	place := core.Mat4Translate(core.V3(0.3, 0, 0))
	eye := core.V3(-0.3, 1.5, 4.5)
	vp := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(eye, core.V3(-0.3, 1.5, 0), core.V3(0, 1, 0)))
	r3.SetRenderSize(w, h)
	pixel := func(model core.Vec3) (int, int) {
		c := vp.MulVec4(func() core.Vec4 { p := place.MulPoint(model); return core.V4(p.X, p.Y, p.Z, 1) }())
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
	lit := func(pix []byte, model core.Vec3) bool {
		x, y := pixel(model)
		if x < 1 || y < 1 || x >= w-1 || y >= h-1 {
			t.Fatalf("the point %v is off the picture at %d,%d", model, x, y)
		}
		return lumAt(pix, w, x, y) >= 2
	}
	joint := func(name string) core.Mat4 {
		jw, ok := m.JointWorld(name)
		if !ok {
			t.Fatalf("no joint %s", name)
		}
		return jw
	}
	// box grows a pixel box by the corners of a joint's segment of the
	// column (the column is 0.2 wide and a segment 1 long, up the joint's
	// own Y).
	x0, y0, x1, y1 := w, h, 0, 0
	box := func(jw core.Mat4) {
		for _, c := range [][3]float32{{-0.1, 0, -0.1}, {0.1, 0, -0.1}, {-0.1, 0, 0.1}, {0.1, 0, 0.1}, {-0.1, 1, -0.1}, {0.1, 1, -0.1}, {-0.1, 1, 0.1}, {0.1, 1, 0.1}} {
			x, y := pixel(jw.MulPoint(core.V3(c[0], c[1], c[2])))
			x0, y0, x1, y1 = min(x0, x-2), min(y0, y-2), max(x1, x+2), max(y1, y+2)
		}
	}

	pose(0, 0)
	base := shot()
	baseHead := joint("Head")
	baseTip := baseHead.MulPoint(core.V3(0, 0.85, 0))
	spine := joint("Spine")
	_, spineRow := pixel(matPos(spine))
	box(spine)
	box(baseHead)

	pose(1, 0)
	masked := shot()
	if joint("Spine") != spine {
		t.Fatal("the Head mask moved the Spine joint")
	}
	if matPos(joint("Head")) != matPos(baseHead) || joint("Head") == baseHead {
		t.Fatal("the Head layer should turn the Head joint where it stands")
	}
	maskedTip := joint("Head").MulPoint(core.V3(0, 0.85, 0))
	box(joint("Head"))

	// The tip of the column moved with the Head.
	if !lit(base, baseTip) || lit(base, maskedTip) {
		t.Fatalf("base picture: tip drawn %v at its own place, %v at the layered one", lit(base, baseTip), lit(base, maskedTip))
	}
	if !lit(masked, maskedTip) {
		t.Errorf("the column's tip is not drawn where the layered Head puts it")
	}
	if lit(masked, baseTip) {
		t.Errorf("the column's tip is still drawn where the base had it")
	}
	// Nothing else moved.
	changed, below, outside, hips := 0, 0, 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			if y > spineRow+2 && lumAt(base, w, x, y) >= 2 {
				hips++
			}
			if bytes.Equal(base[i:i+4], masked[i:i+4]) {
				continue
			}
			changed++
			if y > spineRow+2 {
				below++
			}
			if x < x0 || x > x1 || y < y0 || y > y1 {
				outside++
			}
		}
	}
	if changed < 300 {
		t.Errorf("the Head layer changed %d pixels", changed)
	}
	if hips < 200 {
		t.Errorf("only %d pixels of the Hips segment are drawn below the Spine joint: the check below it is empty", hips)
	}
	if below != 0 || outside != 0 {
		t.Errorf("the Head layer changed %d pixels below the Spine joint and %d outside the upper segments' box (%d,%d)-(%d,%d)", below, outside, x0, y0, x1, y1)
	}

	// The same clip masked from the Spine down does reach the Hips segment.
	pose(0, 1)
	wide := shot()
	if joint("Spine") == spine {
		t.Fatal("the Spine mask did not move the Spine joint")
	}
	wideBelow := 0
	for y := spineRow + 3; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y*w + x) * 4
			if !bytes.Equal(base[i:i+4], wide[i:i+4]) {
				wideBelow++
			}
		}
	}
	if wideBelow < 50 {
		t.Errorf("masked from the Spine, the layer changed %d pixels below the Spine joint", wideBelow)
	}

	// Weight 0: the base's picture.
	pose(0, 0)
	if n := diffPixels(base, shot()); n != 0 {
		t.Errorf("with both layers at weight 0 the picture differs from the base's in %d pixels", n)
	}

	if dir := os.Getenv("GFX_SKIN_PICS"); dir != "" {
		for name, pix := range map[string][]byte{"layer-base.png": base, "layer-head.png": masked, "layer-spine.png": wide} {
			var buf bytes.Buffer
			_ = png.Encode(&buf, &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)})
			_ = os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644)
		}
	}
	t.Logf("Head layer: %d pixels changed, none of the %d drawn below the Spine joint (row %d); Spine layer: %d changed below it", changed, hips, spineRow, wideBelow)
}

// TestAllocsFrame3DAnimatedLayers is TestAllocsFrame3DAnimated with layers
// on the player: an override layer on the Head whose weight ramps, and an
// additive one on the Spine and Head. The frame allocates no more.
func TestAllocsFrame3DAnimatedLayers(t *testing.T) {
	s := newAllocScene(t)
	doc := chainWithLean(t)
	m, err := s.r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Release)
	p := NewAnimationPlayer(m, doc.Animations)
	if !p.Play("Bend", PlayOpts{Loop: true}) {
		t.Fatal("the fixture's clip did not start")
	}
	headMask, err := NewJointMask(m).Add("Head", 1)
	if err != nil {
		t.Fatal(err)
	}
	head := mustLayer(t, p, "head", headMask)
	head.SetWeight(0.2)
	if err := head.Play("Lean", PlayOpts{Loop: true, Speed: 1.7}); err != nil {
		t.Fatal(err)
	}
	head.FadeTo(1, 1<<30)
	spineMask, err := NewJointMask(m).AddBelow("Spine", 0.5)
	if err != nil {
		t.Fatal(err)
	}
	sway := mustLayer(t, p, "sway", spineMask)
	sway.Additive = true
	if err := sway.Play("Lean", PlayOpts{Loop: true, Speed: 0.6}); err != nil {
		t.Fatal(err)
	}
	// The same player without layers, for the pose to differ from.
	plain := NewAnimationPlayer(m.Instance(s.r), doc.Animations)
	plain.Play("Bend", PlayOpts{Loop: true})
	t.Cleanup(plain.model.Release)
	var last core.Mat4
	moved, layered := 0, 0
	got := frameAllocs(func() {
		p.Advance(1.0 / 60)
		plain.Advance(1.0 / 60)
		s.begin()
		s.draws()
		m.Draw(s.r, core.Mat4Identity())
		s.render(t)
		w, _ := m.JointWorld("Head")
		if w != last {
			last, moved = w, moved+1
		}
		if b, _ := plain.model.JointWorld("Head"); b != w {
			layered++
		}
	})
	if moved < 20 || layered < 20 {
		t.Errorf("the pose changed in %d frames and differed from the base's in %d: the measure is not of a layered model", moved, layered)
	}
	t.Logf("3D frame, 200 draws and an animated model with two layers: %.0f allocs", got)
	if got > budget3DAnimated {
		t.Errorf("3D frame with a layered animated model: %.0f allocs, budget %d", got, budget3DAnimated)
	}
}
