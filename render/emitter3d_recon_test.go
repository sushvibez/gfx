//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

// A GPU emitter under a View3D that reconstructs its output size is in the
// picture from the first frame it has particles, as it is when the scene is
// stretched: View3D leaves Post's AfterLight hook out of a reconstructed
// frame with nothing to draw after the lit picture (the hook costs a pass
// that brings the depth to the output size), and an emitter is drawn
// there, so it has to count (Renderer3D.drawsAfterLight). Hidden, it is not
// drawn and the frame is the one without it.
func TestEmitter3DUnderReconstruction(t *testing.T) {
	const w, h, first = 320, 240, 6
	at := core.V3(-1.2, 1, 0) // in the open, left of the view's box
	for _, c := range []struct {
		name  string
		scale float32
		recon bool
	}{{"scale 0.5 stretched", 0.5, false}, {"scale 0.5 reconstructed", 0.5, true}, {"scale 1, Reconstruct set", 1, true}} {
		run := func(emit, hidden bool) []byte {
			g := newReviewView(t, w, h)
			g.v.RenderScale, g.v.Reconstruct = c.scale, c.recon
			var e *Emitter3D
			if emit {
				var err error
				if e, err = g.r3.NewEmitter(dot(1, [3]float32{at.X, at.Y, at.Z}, [3]float32{1, 1, 1}, 1, true)); err != nil {
					t.Fatal(err)
				}
				defer e.Release()
				e.Hidden = hidden
			}
			var pix []byte
			for i := 0; i <= first; i++ {
				if e != nil && i == first {
					e.Step(1) // the burst: born in this frame's Render
				}
				g.frame(false)
				if i == first {
					pix = g.read()
				}
			}
			return pix
		}
		with, hid, without := run(true, false), run(true, true), run(false, false)
		vp := core.Mat4Perspective(0.8, float32(w)/float32(h), 0.1, 100).Mul(core.Mat4LookAt(reviewEye, core.V3(0, 1, 0), core.V3(0, 1, 0)))
		u, v := velUV(vp, at)
		x, y := int(u*w), int(v*h)
		gain := func(a, b []byte) float64 {
			var s float64
			for j := y - 5; j <= y+5; j++ {
				for k := x - 5; k <= x+5; k++ {
					s += lumAt(a, w, k, j) - lumAt(b, w, k, j)
				}
			}
			return s / 121
		}
		shown, hiddenGain := gain(with, without), gain(hid, without)
		t.Logf("%s: an emitter's first dot adds %.1f of 255 where it stands in the frame it is born; hidden %.1f", c.name, shown, hiddenGain)
		if shown < 25 {
			t.Errorf("%s: an emitter's first dot adds %.1f of 255 to the frame it is born in: it is not drawn", c.name, shown)
		}
		if hiddenGain > 2 || hiddenGain < -2 {
			t.Errorf("%s: a hidden emitter changes the picture by %.1f of 255 where its dot would stand", c.name, hiddenGain)
		}
	}
}
