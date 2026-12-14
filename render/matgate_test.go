//go:build !js

package render

import (
	"testing"

	"github.com/sushvibez/gfx/core"
)

// TestMaterialARMGateNeutral: the fragment stage reads the ARM maps only
// when the material binds one. Every combination of the flags that gate
// touches is rendered twice, gated and with matForceSamples (the reads made
// regardless, as before), and the two pictures must be the same.
func TestMaterialARMGateNeutral(t *testing.T) {
	// An ARM map that is nowhere near white, so a read that went missing
	// where it is needed would show.
	armOf := func(r *Renderer3D) *Image3D {
		const n = 8
		pix := make([]byte, n*n*4)
		for y := range n {
			for x := range n {
				i := (y*n + x) * 4
				pix[i], pix[i+1], pix[i+2], pix[i+3] = byte(90+x*18), byte(40+y*25), byte(30+((x+y)%2)*150), 255
			}
		}
		img := r.NewImage3DMipmapped(n, n, pix)
		t.Cleanup(img.Release)
		return img
	}
	flat := core.Mat4Identity()
	// Tilted so the normal has a share on all three axes: triplanar reads
	// three planes and the splat's slope weight is between its ends.
	tilted := core.Mat4RotateZ(0.5).Mul(core.Mat4RotateX(0.6))

	cases := []struct {
		name  string
		model core.Mat4
		set   func(r *Renderer3D, m *Material)
	}{
		{"no maps", flat, func(r *Renderer3D, m *Material) {}},
		{"arm", flat, func(r *Renderer3D, m *Material) { m.ARM = armOf(r) }},
		{"roughness map", flat, func(r *Renderer3D, m *Material) { m.RoughnessMap, m.RoughnessChannel = armOf(r), 1 }},
		{"anti-tile", flat, func(r *Renderer3D, m *Material) { m.AntiTile = true }},
		{"anti-tile arm", flat, func(r *Renderer3D, m *Material) { m.AntiTile, m.ARM = true, armOf(r) }},
		{"triplanar", tilted, func(r *Renderer3D, m *Material) { m.Triplanar, m.UVScale = true, 0.5 }},
		{"triplanar arm", tilted, func(r *Renderer3D, m *Material) { m.Triplanar, m.UVScale, m.ARM = true, 0.5, armOf(r) }},
		{"triplanar anti-tile", tilted, func(r *Renderer3D, m *Material) { m.Triplanar, m.UVScale, m.AntiTile = true, 0.5, true }},
		{"triplanar anti-tile roughness map", tilted, func(r *Renderer3D, m *Material) {
			m.Triplanar, m.UVScale, m.AntiTile, m.RoughnessMap = true, 0.5, true, armOf(r)
		}},
		{"unlit", flat, func(r *Renderer3D, m *Material) { m.Unlit = true }},
		{"macro", flat, func(r *Renderer3D, m *Material) { m.Macro = 0.5 }},
		{"splat", tilted, func(r *Renderer3D, m *Material) {
			m.Splat = &SplatLayer{Color: RGBA{R: 1, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
		}},
		{"splat arm", tilted, func(r *Renderer3D, m *Material) {
			m.Splat = &SplatLayer{Color: RGBA{R: 1, G: 0.3, B: 0.2, A: 1}, ARM: armOf(r)}
		}},
		{"splat triplanar anti-tile", tilted, func(r *Renderer3D, m *Material) {
			m.Triplanar, m.UVScale, m.AntiTile = true, 0.5, true
			m.Splat = &SplatLayer{Color: RGBA{R: 1, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
		}},
	}
	render := func(i int, force bool) []byte {
		matForceSamples = force
		defer func() { matForceSamples = false }()
		c := cases[i]
		return materialScene(t, func(r *Renderer3D) {}, func(r *Renderer3D, ground *Mesh, m *Material) {
			c.set(r, m)
			if int(m.resolve().flags)&matSampleAll != 0 != force {
				t.Fatalf("%s: matSampleAll does not follow matForceSamples", c.name)
			}
			r.DrawMaterial(ground, c.model, m)
		})
	}
	pics := map[string][]byte{}
	for i, c := range cases {
		gated, all := render(i, false), render(i, true)
		pics[c.name] = gated
		worst, differ, lo, hi := 0, 0, 255, 0
		for j := range gated {
			d := int(gated[j]) - int(all[j])
			if d < 0 {
				d = -d
			}
			if d > 0 {
				differ++
			}
			worst = max(worst, d)
			if j%4 == 0 {
				lo, hi = min(lo, int(gated[j])), max(hi, int(gated[j]))
			}
		}
		t.Logf("%-36s max difference %d/255, %d bytes differ", c.name, worst, differ)
		if worst > 0 {
			dumpPNG(t, gated, testW, testW, "matgate-gated")
			dumpPNG(t, all, testW, testW, "matgate-all")
			t.Errorf("%s: gated and ungated pictures differ by up to %d/255 in %d bytes", c.name, worst, differ)
		}
		if hi-lo < 20 {
			t.Errorf("%s: the picture is flat (%d..%d), it proves nothing", c.name, lo, hi)
		}
	}
	// The gate must not have taken the read from where it is needed.
	for _, p := range [][2]string{{"no maps", "arm"}, {"no maps", "roughness map"}, {"triplanar", "triplanar arm"},
		{"triplanar anti-tile", "triplanar anti-tile roughness map"}, {"splat", "splat arm"}} {
		a, b := pics[p[0]], pics[p[1]]
		n := 0
		for j := range a {
			if a[j] != b[j] {
				n++
			}
		}
		if n < 500 {
			t.Errorf("%q and %q differ in only %d bytes: the bound map is not read", p[0], p[1], n)
		}
	}
}
