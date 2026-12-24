//go:build !js

package render

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// Foot placement in the picture (roadmap G3-28): the skinned fixture drawn
// on the acceptance course's first staircase, seen from its side. The
// stairs are plain blue boxes, the biped is its own yellow.

// fkStairs queues the course's first staircase: a box under every tread,
// from a metre before the first riser to two after the last.
func fkStairs(r3 *Renderer3D, c *fkCourse) {
	edges := []float32{c.risers[0].z - 1}
	for _, r := range c.risers[:5] {
		edges = append(edges, r.z)
	}
	edges = append(edges, c.risers[4].z+2)
	const floor = -0.6
	for i := 0; i+1 < len(edges); i++ {
		z0, z1 := edges[i], edges[i+1]
		top, _ := c.ground((z0 + z1) / 2)
		box := core.Mat4Translate(core.V3(0, (top+floor)/2, (z0+z1)/2)).Mul(core.Mat4Scale(core.V3(1.2, top-floor, z1-z0)))
		r3.DrawUnlit(r3.CubeMesh(), box, RGBA{R: 0.1, G: 0.2, B: 0.9, A: 1})
	}
}

// What a pixel shows: the biped is yellow, also where it is in its own
// shadow; the stairs are a blue nothing else has.
func fkIsBiped(pix []byte, w, x, y int) bool {
	r, b := int(pix[(y*w+x)*4]), int(pix[(y*w+x)*4+2])
	return r > 40 && r > b+20
}

func fkIsStairs(pix []byte, w, x, y int) bool {
	r, b := int(pix[(y*w+x)*4]), int(pix[(y*w+x)*4+2])
	return b > 100 && b > r+50
}

func fkSavePics(pics map[string][]byte, w, h int) {
	dir := os.Getenv("GFX_SKIN_PICS")
	if dir == "" {
		return
	}
	for name, pix := range pics {
		var buf bytes.Buffer
		_ = png.Encode(&buf, &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)})
		_ = os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644)
	}
}

// fkOnTwoTreads reports whether both of a run's feet are in contact, on
// the first staircase, a rise apart.
func fkOnTwoTreads(r *fkRun) bool {
	if r.legs[0].Contact() < 1 || r.legs[1].Contact() < 1 {
		return false
	}
	z0, z1 := r.along(r.sole(0)), r.along(r.sole(1))
	y0, _ := r.c.ground(z0)
	y1, _ := r.c.ground(z1)
	return min(z0, z1) > r.c.risers[1].z && max(z0, z1) < r.c.risers[4].z && math32.Abs(math32.Abs(y0-y1)-fkRise) < 1e-5
}

// fkFeetShown checks a picture for a run's two contact feet. Ahead of
// each foot joint, where only the foot's box is, the biped is drawn just
// above the tread's top; and with below set (a camera level with the
// stairs, which sees their side) the tread just below it. It returns how
// many of the places are as they should be, and says which are not.
func fkFeetShown(r *fkRun, pix []byte, w, h int, vp core.Mat4, below bool) (ok int, wrong []string) {
	pixel := func(p core.Vec3) (int, int) {
		c := vp.MulVec4(core.V4(p.X, p.Y, p.Z, 1))
		return int((c.X/c.W*0.5 + 0.5) * float32(w)), int((0.5 - c.Y/c.W*0.5) * float32(h))
	}
	type place struct {
		name  string
		dy    float32
		biped bool
	}
	places := []place{{"above", 0.03, true}}
	if below {
		places = append(places, place{"below", -0.03, false})
	}
	for leg := 0; leg < 2; leg++ {
		// The sole where foot placement puts it: on the ground under
		// the foot joint. The toes are 12 cm ahead.
		s := r.sole(leg)
		y, _ := r.c.ground(r.along(s))
		s.Y = y
		for _, at := range places {
			x, yy := pixel(s.Add(core.V3(0, at.dy, 0.12)))
			if x < 0 || yy < 0 || x >= w || yy >= h {
				wrong = append(wrong, "a foot is off the picture")
				continue
			}
			if at.biped && fkIsBiped(pix, w, x, yy) || !at.biped && fkIsStairs(pix, w, x, yy) {
				ok++
				continue
			}
			i := (yy*w + x) * 4
			wrong = append(wrong, fmt.Sprintf("%s foot, 3 cm %s its tread: %s at pixel %d,%d (red %d, blue %d)",
				[]string{"left", "right"}[leg], at.name, map[bool]string{true: "no biped", false: "no tread"}[at.biped], x, yy, pix[i], pix[i+2]))
		}
	}
	return ok, wrong
}

// TestFootIKRenderedOnSteps: the skinned legged fixture is drawn with its
// feet on the steps. In mid stride on the staircase, one foot a tread
// above the other, the picture has each foot's box standing on its tread:
// the biped's colour just above the tread's top under each foot joint, the
// tread's just below. The same pose without foot placement has its feet
// on the character's ramp, one sunk in a tread and one in the air, and the
// picture shows that too.
func TestFootIKRenderedOnSteps(t *testing.T) {
	const w, h = 480, 360
	dev, q := headlessDevice(t)
	r3, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Ambient = RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1} // the feet stand in the body's shadow
	r3.SetFrameSettings(fs)
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()
	doc := bipedDoc(t)
	base, err := r3.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Release()
	c := fkAcceptCourse(t, doc)
	on, off := base.Instance(r3), base.Instance(r3)
	defer on.Release()
	defer off.Release()
	a, b := newFkRunOn(t, on, doc, c, true), newFkRunOn(t, off, doc, c, false)
	tick := 0
	for ; !fkOnTwoTreads(a); tick++ {
		if tick > 400 {
			t.Fatal("the walker never stood on two treads")
		}
		a.step(fkWalk.speed(tick))
		b.step(fkWalk.speed(tick))
	}

	// From the side: +X looking back at the walker, 3.2 m by 2.4 m.
	mid := core.V3(0, c.charY(a.z)+0.7, a.z)
	eye := mid.Add(core.V3(6, 0, 0))
	vp := core.Mat4Ortho(-1.6, 1.6, -1.2, 1.2, 0.1, 20).Mul(core.Mat4LookAt(eye, mid, core.V3(0, 1, 0)))
	r3.SetRenderSize(w, h)
	shot := func(r *fkRun) []byte {
		r3.Begin(vp, core.V3(-0.6, -0.7, -0.3), eye)
		fkStairs(r3, c)
		r.m.Draw(r3, r.place)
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
	with, without := shot(a), shot(b)
	fkSavePics(map[string][]byte{"footik-steps.png": with, "footik-steps-off.png": without}, w, h)

	biped := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if fkIsBiped(with, w, x, y) {
				biped++
			}
		}
	}
	if biped < 4000 {
		t.Fatalf("the biped covers %d pixels", biped)
	}
	if ok, wrong := fkFeetShown(a, with, w, h, vp, true); ok != 4 {
		t.Errorf("tick %d, with foot placement: %v", tick, wrong)
	}
	// Without: judged at the same places, where the feet should be.
	ok, wrong := fkFeetShown(a, without, w, h, vp, true)
	t.Logf("tick %d: without foot placement %d of the 4 places are right (%v); the soles are %.3f and %.3f from the ground, with it %.4f and %.4f",
		tick, ok, wrong, b.off(0), b.off(1), a.off(0), a.off(1))
	if ok > 2 {
		t.Errorf("without foot placement the picture still has the feet on the treads (%d of 4 places)", ok)
	}
	if n := diffPixels(with, without); n < 300 {
		t.Errorf("foot placement changed %d pixels", n)
	}
}

// TestFootIKCameraCut: nothing about the camera or what was drawn enters
// the feet. Three runs of the same ticks: one that draws nothing (a bare
// skeleton, no device), one drawn every tick through Post with temporal
// anti-aliasing and motion vectors from one camera, and one that cuts to
// another camera at a tick (a new view, Post.ResetHistory). Their poses
// and the placer's state are the same bit for bit at every tick, so the
// cut leaves no mark on the pose; and the first frame after the cut shows
// the feet on their treads.
func TestFootIKCameraCut(t *testing.T) {
	const w, h = 480, 360
	const ticks = 200
	doc := bipedDoc(t)
	c := fkAcceptCourse(t, doc)

	// The run without a device, and the tick of the cut: the first time
	// after tick 120 both feet stand on two treads.
	bare := &fkSnapshot{}
	cutAt := -1
	ref := newFkRun(t, doc, c, true)
	for tick := 0; tick < ticks; tick++ {
		ref.step(fkWalk.speed(tick))
		bare.add(ref)
		if cutAt < 0 && tick > 120 && fkOnTwoTreads(ref) {
			cutAt = tick
		}
	}
	if cutAt < 0 {
		t.Fatal("the walker never stood on two treads")
	}

	drawn := func(cut bool) (*fkSnapshot, []byte, core.Mat4) {
		dev, q := headlessDevice(t)
		r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
		if err != nil {
			t.Fatal(err)
		}
		defer r3.Release()
		fs := DefaultFrameSettings()
		fs.Tonemap = TonemapHDR
		fs.Ambient = RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1} // the second camera sees the unlit side
		r3.SetFrameSettings(fs)
		post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { r3.setPostViews(nil, nil); post.Release() }()
		post.Settings = DefaultPostSettings()
		s := &post.Settings
		s.AutoExposure, s.Bloom, s.Grain, s.ChromaticAberration, s.Vignette, s.AO = 0, 0, 0, 0, 0, 0
		s.TAA = true
		target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
		tview := target.CreateView()
		defer func() { tview.Release(); target.Release() }()
		base, err := r3.BuildModel(doc)
		if err != nil {
			t.Fatal(err)
		}
		defer base.Release()
		inst := base.Instance(r3)
		defer inst.Release()
		r := newFkRunOn(t, inst, doc, c, true)
		snap := &fkSnapshot{}
		proj := core.Mat4Perspective(0.7, float32(w)/float32(h), 0.1, 100)
		var atCut []byte
		var vpCut core.Mat4
		for tick := 0; tick < ticks; tick++ {
			r.step(fkWalk.speed(tick))
			snap.add(r)
			// The first camera follows from the side; the second looks
			// up the stairs from behind and above, on the other side.
			mid := core.V3(0, c.charY(r.z)+0.7, r.z)
			eye := mid.Add(core.V3(5, 0.5, 0))
			if cut && tick >= cutAt {
				eye = mid.Add(core.V3(-3.5, 1.2, -3))
			}
			view := core.Mat4LookAt(eye, mid, core.V3(0, 1, 0))
			if cut && tick == cutAt {
				post.ResetHistory()
			}
			post.Resize(w, h)
			r3.SetRenderSize(w, h)
			r3.setPostViews(nil, post.SheenView())
			post.Projection, post.View, post.DeltaTime = proj, view, fkDT
			r3.Begin(proj.Mul(view), core.V3(-0.6, -0.7, -0.3), eye)
			fkStairs(r3, c)
			r.m.Draw(r3, r.place)
			post.UseShadow(r3)
			post.UseVelocity(r3)
			if dx, dy := post.Jitter(); dx != 0 || dy != 0 {
				r3.Jitter(dx, dy)
			}
			r3.KeepDepth = true
			enc := dev.CreateCommandEncoder()
			if err := r3.Render(enc, post.SceneView(), post.DepthView(), gpu.Color{A: 1}); err != nil {
				t.Fatal(err)
			}
			post.Render(enc, tview)
			q.Submit(enc.Finish())
			if tick == cutAt {
				pix, err := dev.ReadTexture(q, target, w, h)
				if err != nil {
					t.Fatal(err)
				}
				atCut, vpCut = pix, proj.Mul(view)
			}
		}
		return snap, atCut, vpCut
	}
	one, picOne, _ := drawn(false)
	two, picTwo, vp := drawn(true)
	fkSavePics(map[string][]byte{"footik-cut-before.png": picOne, "footik-cut.png": picTwo}, w, h)
	if tick, ok := bare.same(one, bpNodes); !ok {
		t.Errorf("drawing the run changed its poses at tick %d", tick)
	}
	if tick, ok := bare.same(two, bpNodes); !ok {
		t.Errorf("the camera cut at tick %d changed the run's poses at tick %d", cutAt, tick)
	}
	if n := diffPixels(picOne, picTwo); n < 5000 {
		t.Fatalf("the cut changed %d pixels of the picture: it is no cut", n)
	}
	// The pose at the cut, which all three runs share.
	atCut := newFkRun(t, doc, c, true)
	for tick := 0; tick <= cutAt; tick++ {
		atCut.step(fkWalk.speed(tick))
	}
	if ok, wrong := fkFeetShown(atCut, picTwo, w, h, vp, false); ok != 2 {
		t.Errorf("the first frame after the cut (tick %d): %v", cutAt, wrong)
	}
}
