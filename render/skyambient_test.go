//go:build !js

package render

import "testing"

// SkyAmbient shapes the ambient light: the colour a level floor is lit with
// moves from Ambient's to the sky's, and 0 leaves the picture as it was.
func TestSkyAmbient(t *testing.T) {
	mean := func(k float32, top RGBA) (r, g, b float64) {
		pix := floorScene(t, &Material{Color: RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1}, Roughness: 1}, func(fs *FrameSettings) {
			fs.Ambient = RGBA{R: 0.2, G: 0.2, B: 0.2, A: 1}
			fs.SkyTop, fs.SkyHorizon, fs.SkyAmbient = top, top, k
		})
		const w = 256
		n := 0.0
		for y := 120; y < 150; y++ {
			for x := 80; x < 176; x++ {
				i := (y*w + x) * 4
				r, g, b, n = r+float64(pix[i]), g+float64(pix[i+1]), b+float64(pix[i+2]), n+1
			}
		}
		return r / n, g / n, b / n
	}
	blue := RGBA{R: 0.1, G: 0.2, B: 0.9, A: 1}
	r0, _, b0 := mean(0, blue)
	if d := b0 - r0; d > 3 || d < -3 {
		t.Errorf("SkyAmbient 0: the sky tints the floor (r %.0f, b %.0f)", r0, b0)
	}
	r1, g1, b1 := mean(1, blue)
	if b1 < r1+40 {
		t.Errorf("SkyAmbient 1 under a blue sky: floor r %.0f, b %.0f, want clearly blue", r1, b1)
	}
	// A floor faces the sky, which is brighter than the ground: it gains.
	r2, g2, _ := mean(1, RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1})
	if r2 <= r0 || g2 <= r0 {
		t.Errorf("under a grey sky the floor should brighten: %.0f to %.0f", r0, r2)
	}
	_ = g1
}
