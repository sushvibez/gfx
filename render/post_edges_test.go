//go:build !js

package render

import (
	"github.com/sushvibez/gfx/core"
	"testing"
)

// A uniformly lit silhouette has two flat levels. Sharpening may steepen
// the transition, but should not draw a lighter or darker outline.
func TestPostSharpenSilhouetteRange(t *testing.T) {
	const w, h = 160, 120
	draw := func(sharpen float32) []byte {
		return logDepthScene(t, w, h, false, func(p *Post) { p.Settings.Sharpen = sharpen })
	}
	base, sharp := draw(0), draw(.25)
	worst := 0
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			for ch := 0; ch < 3; ch++ {
				lo, hi := 255, 0
				for j := -1; j <= 1; j++ {
					for i := -1; i <= 1; i++ {
						v := int(base[((y+j)*w+x+i)*4+ch])
						lo = min(lo, v)
						hi = max(hi, v)
					}
				}
				got := int(sharp[(y*w+x)*4+ch])
				worst = max(worst, got-hi, lo-got)
			}
		}
	}
	if worst > 1 {
		t.Fatalf("sharpened edge overshot its local range by %d display levels", worst)
	}
}

func TestPostJitterOnMotionTransitions(t *testing.T) {
	proj := core.Mat4Perspective(1, 1, .1, 100)
	still := core.Mat4LookAt(core.V3(0, 0, 0), core.V3(0, 0, -1), core.V3(0, 1, 0))
	p := &Post{w: 320, h: 320, View: still, Projection: proj}
	p.Settings.TAA = true
	p.motion.have = true
	p.motion.prevView, p.motion.prevProj = still, proj
	p.View = core.Mat4Translate(core.V3(-1, 0, 0))
	if x, y := p.Jitter(); x != 0 || y != 0 {
		t.Errorf("first moving frame jittered by %g, %g", x, y)
	}
	p.taa.moving = true
	p.motion.prevView = p.View
	if x, y := p.Jitter(); x == 0 && y == 0 {
		t.Error("first stationary frame missed its jitter sample")
	}
}

// A one-pixel stem on an odd column falls between the fog samples. Its
// clear foreground distance is the same as a broad surface at that depth.
func TestPostHazeThinSilhouette(t *testing.T) {
	const w, h = 160, 120
	proj := core.Mat4Perspective(.9, float32(w)/h, .1, 100)
	x := func(pixel float32) float32 { return (2*pixel/w - 1) * 4 / proj[0] }
	draw := func(left, right float32) float64 {
		var v []float32
		gridQuad(&v, 1)(core.V3(x(left), -1, -4), core.V3(x(right), -1, -4), core.V3(x(right), 1, -4), core.V3(x(left), 1, -4))
		pix := postFrames(t, w, h, false, 0, v, func(p *Post) {
			p.Atmosphere = Atmosphere{Shafts: .025, Falloff: 1000, MaxDistance: 80, Ambient: [3]float32{3, 3, 3}, SunDir: core.V3(0, -1, 0)}
		}, []core.Mat4{core.Mat4Identity()})
		return lumAt(pix, w, 81, 60)
	}
	stem, slab := draw(81.05, 81.95), draw(70, 94)
	if stem > slab+3 || stem < slab-3 {
		t.Fatalf("same-depth silhouettes under haze: thin %.1f, wide %.1f", stem, slab)
	}
}
