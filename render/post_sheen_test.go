//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// sheenScene draws a rough floor seen toward a low sun, with a roof slab
// 3 m up over the left half (x < 0) from 2 m ahead onward, through a View3D
// and its Post, and returns the floor's luminance under the roof's front
// and on the open right, as the last of a few frames shows them.
func sheenScene(t *testing.T, sheen, trace float32) (roofed, open float64) {
	t.Helper()
	const w, h = 256, 160
	dev, q := headlessDevice(t)
	r2, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Release()
	r3, err := New3D(dev, q, gpu.FormatRGBA16Float)
	if err != nil {
		t.Fatal(err)
	}
	defer r3.Release()
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Sun = RGBA{R: 1, G: 1, B: 1, A: 1}
	fs.Ambient = RGBA{R: 0.05, G: 0.05, B: 0.05, A: 1}
	fs.SkyReflection, fs.SkySheen, fs.SkySheenTrace = 1, sheen, trace
	r3.SetFrameSettings(fs)
	post, err := NewPost(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer post.Release()
	s := &post.Settings
	s.AutoExposure, s.Bloom, s.Grain, s.Vignette, s.ChromaticAberration, s.AO, s.FXAA = 0, 0, 0, 0, 0, 0, false
	s.TAA = false
	v := NewView3D(dev, r2, gpu.FormatRGBA8Unorm)
	defer v.release()
	v.Post = post
	v.Clear = gpu.Color{A: 1}
	v.Resize(w, h)
	eye := core.V3(0, 1.4, 10)
	proj := core.Mat4Perspective(0.9, float32(w)/float32(h), 0.1, 200)
	view := core.Mat4LookAt(eye, core.V3(0, 0, -10), core.V3(0, 1, 0))
	sun := core.V3(0.2, -0.35, 1).Normalize() // the light travels toward the eye: the sun low ahead
	grey := &Material{Color: RGBA{R: 0.3, G: 0.3, B: 0.3, A: 1}, Roughness: 0.9}
	for i := 0; i < 3; i++ {
		post.Projection, post.View = proj, view
		r3.Begin(proj.Mul(view), sun, eye)
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(200, 1, 200))), grey)
		r3.DrawMaterial(r3.CubeMesh(), core.Mat4Translate(core.V3(-20, 3.2, -22)).Mul(core.Mat4Scale(core.V3(40, 0.4, 40))), grey)
		enc := dev.CreateCommandEncoder()
		if err := v.Render(enc, r3); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
	}
	target := dev.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	tv := target.CreateView()
	defer func() { tv.Release(); target.Release() }()
	enc := dev.CreateCommandEncoder()
	post.Render(enc, tv)
	q.Submit(enc.Finish())
	pix, err := dev.ReadTexture(q, target, w, h)
	if err != nil {
		t.Fatal(err)
	}
	vp := proj.Mul(view)
	mean := func(p core.Vec3) float64 {
		x, y := pixelOf(vp, p, w, h)
		var sum float64
		for dy := -2; dy <= 2; dy++ {
			for dx := -3; dx <= 3; dx++ {
				sum += lumAt(pix, w, x+dx, y+dy)
			}
		}
		return sum / 35
	}
	return mean(core.V3(-2.5, 0, 0)), mean(core.V3(2.5, 0, 0))
}

// SkySheenTrace hides the sheen where the march toward the glow meets the
// roof: the floor in front of the roof loses a good part of what the sheen
// gave it (the low sky under the roof's edge stays open to it), the open
// floor beside it keeps nearly all of it.
func TestSkySheenTrace(t *testing.T) {
	r0, o0 := sheenScene(t, 0, 0)
	r1, o1 := sheenScene(t, 3, 0)
	r2, o2 := sheenScene(t, 3, 30)
	t.Logf("no sheen: roofed %.1f open %.1f; sheen: %.1f %.1f; traced: %.1f %.1f", r0, o0, r1, o1, r2, o2)
	if r1 < r0+8 || o1 < o0+8 {
		t.Fatalf("the sheen should brighten the floor seen toward the sun: roofed %.1f to %.1f, open %.1f to %.1f", r0, r1, o0, o1)
	}
	if r2 > r1-(r1-r0)*0.25 {
		t.Errorf("SkySheenTrace should hide the sheen in front of the roof: %.1f, untraced %.1f, none %.1f", r2, r1, r0)
	}
	if o2-o0 < (o1-o0)*0.8 {
		t.Errorf("SkySheenTrace should keep the sheen on the open floor: %.1f, untraced %.1f, none %.1f", o2, o1, o0)
	}
}
