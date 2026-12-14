//go:build !js

package render

import (
	"encoding/binary"
	"image"
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// screenQuadDoc is a glTF document of one quad that fills the view when it
// is drawn with an identity camera: its UVs run from (0, 0) at the top left
// of the picture to (1, 1) at the bottom right, glTF's own orientation, so
// pixel (x, y) of a w by h picture reads UV ((x+0.5)/w, (y+0.5)/h).
func screenQuadDoc(mat gltf.Material) *gltf.Document {
	n := core.V3(0, 0, 1)
	return &gltf.Document{
		Meshes: []gltf.Mesh{{Primitives: []gltf.Primitive{{
			Positions: []core.Vec3{core.V3(-1, 1, 0.5), core.V3(1, 1, 0.5), core.V3(1, -1, 0.5), core.V3(-1, -1, 0.5)},
			Normals:   []core.Vec3{n, n, n, n},
			UVs:       []core.Vec2{core.V2(0, 0), core.V2(1, 0), core.V2(1, 1), core.V2(0, 1)},
			Indices:   []uint32{0, 2, 1, 0, 3, 2},
			Material:  0,
		}}}},
		Materials: []gltf.Material{mat},
		Nodes:     []gltf.Node{{Mesh: 0, Skin: -1, Local: core.Mat4Identity()}},
		Roots:     []int{0},
	}
}

// modelPicture builds doc, draws it once with an identity camera into a
// testW-square target of the given format and returns the target's bytes.
func modelPicture(t *testing.T, doc *gltf.Document, format gpu.TextureFormat, fs FrameSettings) []byte {
	t.Helper()
	matLibPath = wgpuLib(t)
	device, queue := matDevice()
	if device == nil {
		t.Skip("no headless device")
	}
	before := gpu.ErrorCount()
	const W, H = testW, testW
	target := device.CreateRenderTexture(W, H, format)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	depthTex := device.CreateDepthTexture(W, H)
	defer depthTex.Release()
	depthView := depthTex.CreateView()
	defer depthView.Release()

	r, err := New3D(device, queue, format)
	if err != nil {
		t.Fatalf("New3D: %v", err)
	}
	defer r.Release()
	r.SetFrameSettings(fs)
	model, err := r.BuildModel(doc)
	if err != nil {
		t.Fatalf("BuildModel: %v", err)
	}
	defer model.Release()

	r.Begin(core.Mat4Identity(), core.V3(0, -0.3, -1), core.V3(0, 0, 5))
	model.Draw(r, core.Mat4Identity())
	enc := device.CreateCommandEncoder()
	if err := r.Render(enc, view, depthView, gpu.Color{A: 1}); err != nil {
		t.Fatalf("Render: %v", err)
	}
	queue.Submit(enc.Finish())
	out, err := device.ReadTexture(queue, target, W, H)
	if err != nil {
		t.Fatalf("ReadTexture: %v", err)
	}
	if n := gpu.ErrorCount(); n != before {
		t.Fatalf("%d GPU errors", n-before)
	}
	return out
}

// quadrantImage is a 64-pixel square in four flat colours: red top left,
// green top right, blue bottom left, yellow bottom right. The colours are
// told apart by which channels are lit, which shading does not change.
func quadrantImage() *image.RGBA {
	const n = 64
	img := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			c := quadrantColors[2*(2*y/n)+2*x/n]
			i := y*img.Stride + x*4
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c[0], c[1], c[2], 255
		}
	}
	return img
}

var quadrantColors = [4][3]byte{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {255, 255, 0}}
var quadrantNames = [4]string{"red", "green", "blue", "yellow"}

// quadrantOf is the quadrant whose colour a shaded pixel shows, -1 when it
// is none of them (a blend across a boundary).
func quadrantOf(pix []byte, x, y int) int {
	i := (y*testW + x) * 4
	hi := max(pix[i], pix[i+1], pix[i+2])
	if hi < 24 {
		return -1
	}
	var lit [3]bool
	for k := range 3 {
		v := float64(pix[i+k]) / float64(hi)
		if v > 0.3 && v < 0.7 {
			return -1
		}
		lit[k] = v >= 0.7
	}
	for q, c := range quadrantColors {
		if lit == [3]bool{c[0] > 0, c[1] > 0, c[2] > 0} {
			return q
		}
	}
	return -1
}

// TestGLTFTextureTransform: a base colour texture under KHR_texture_transform
// lands where the extension's maths puts it. The picture's pixels are
// compared, over a grid, with the quadrant the transformed UV falls in.
//
// The maths assumed (see gltf.TextureTransform.Matrix and its test): uv' =
// T * R * S * uv about the UV origin (top left, v down), the rotation turning
// the UVs counter-clockwise as shown, i.e.
//
//	u' =  cos*Sx*u + sin*Sy*v + Ox
//	v' = -sin*Sx*u + cos*Sy*v + Oy
//
// written out again here rather than taken from the loader. The texture
// repeats, so a UV outside 0…1 reads its fractional part.
func TestGLTFTextureTransform(t *testing.T) {
	type xf = gltf.TextureTransform
	expect := func(x xf, u, v float64) (q int, clear bool) {
		s, c := math.Sincos(float64(x.Rotation))
		su, sv := u*float64(x.Scale[0]), v*float64(x.Scale[1])
		tu := c*su + s*sv + float64(x.Offset[0])
		tv := -s*su + c*sv + float64(x.Offset[1])
		fu, fv := tu-math.Floor(tu), tv-math.Floor(tv)
		// Clear of the quadrants' edges (at 0 and 0.5), where the filter
		// blends two colours.
		const margin = 0.05
		for _, f := range []float64{fu, fv} {
			if f < margin || f > 1-margin || math.Abs(f-0.5) < margin {
				return 0, false
			}
		}
		q = 0
		if fu > 0.5 {
			q++
		}
		if fv > 0.5 {
			q += 2
		}
		return q, true
	}
	cases := []struct {
		name string
		x    xf
	}{
		{"offset", xf{Offset: [2]float32{0.25, 0.6}, Scale: [2]float32{1, 1}}},
		{"scale", xf{Scale: [2]float32{2, 3}}},
		{"quarter turn", xf{Rotation: math.Pi / 2, Scale: [2]float32{1, 1}}},
		{"rotation", xf{Rotation: 0.5, Scale: [2]float32{1, 1}}},
		{"offset rotation scale", xf{Offset: [2]float32{0.3, -0.2}, Rotation: 0.7, Scale: [2]float32{1.5, 2}}},
	}
	mat := func(x *xf) gltf.Material {
		m := gltf.Material{Name: "quadrants", BaseColor: [4]float32{1, 1, 1, 1}, Image: quadrantImage(),
			Roughness: 1, DoubleSided: true, AlphaMode: "OPAQUE"}
		m.Textures[gltf.SlotBaseColor] = gltf.TextureInfo{Used: true, Transform: gltf.IdentityTransform()}
		if x != nil {
			m.Textures[gltf.SlotBaseColor].HasTransform = true
			m.Textures[gltf.SlotBaseColor].Transform = *x
		}
		return m
	}
	check := func(name string, pix []byte, x xf) (seen [4]int) {
		t.Helper()
		bad, n := 0, 0
		for y := 6; y < testW; y += 9 {
			for px := 6; px < testW; px += 9 {
				want, clear := expect(x, (float64(px)+0.5)/testW, (float64(y)+0.5)/testW)
				if !clear {
					continue
				}
				n++
				seen[want]++
				if got := quadrantOf(pix, px, y); got != want {
					if bad < 5 {
						i := (y*testW + px) * 4
						t.Errorf("%s: pixel (%d, %d) is %v, want %s", name, px, y, pix[i:i+3], quadrantNames[want])
					}
					bad++
				}
			}
		}
		if bad > 0 {
			dumpPNG(t, pix, testW, testW, "gltf-texture-transform")
			t.Errorf("%s: %d of %d sampled pixels show the wrong quadrant", name, bad, n)
		}
		if n < 200 {
			t.Errorf("%s: only %d pixels compared", name, n)
		}
		return seen
	}

	// Without the extension the image lies as the UVs say: the frame of
	// reference for the rest.
	plain := modelPicture(t, screenQuadDoc(mat(nil)), gpu.FormatRGBA8Unorm, DefaultFrameSettings())
	check("no transform", plain, gltf.IdentityTransform())
	for _, c := range cases {
		pix := modelPicture(t, screenQuadDoc(mat(&c.x)), gpu.FormatRGBA8Unorm, DefaultFrameSettings())
		seen := check(c.name, pix, c.x)
		for q, k := range seen {
			if k < 10 {
				t.Errorf("%s: only %d of the compared pixels are %s", c.name, k, quadrantNames[q])
			}
		}
		// The comparison must be able to fail: the same picture against
		// the transform left out, and against the turn made the other way.
		differs := func(other xf) int {
			k := 0
			for y := 6; y < testW; y += 9 {
				for px := 6; px < testW; px += 9 {
					a, ok1 := expect(c.x, (float64(px)+0.5)/testW, (float64(y)+0.5)/testW)
					b, ok2 := expect(other, (float64(px)+0.5)/testW, (float64(y)+0.5)/testW)
					if ok1 && ok2 && a != b {
						k++
					}
				}
			}
			return k
		}
		if k := differs(gltf.IdentityTransform()); k < 50 {
			t.Errorf("%s: the transform moves only %d of the sampled pixels to another quadrant", c.name, k)
		}
		if c.x.Rotation != 0 {
			back := c.x
			back.Rotation = -back.Rotation
			if k := differs(back); k < 50 {
				t.Errorf("%s: the turn's direction decides only %d of the sampled pixels", c.name, k)
			}
		}
	}
}

// halfAt is channel ch of pixel (x, y) in an RGBA16Float readback.
func halfAt(pix []byte, x, y, ch int) float64 {
	h := binary.LittleEndian.Uint16(pix[((y*testW+x)*4+ch)*2:])
	sign, exp, man := 1.0, int(h>>10)&31, float64(h&1023)
	if h&0x8000 != 0 {
		sign = -1
	}
	switch exp {
	case 0:
		return sign * math.Ldexp(man, -24)
	case 31:
		return sign * math.Inf(1)
	}
	return sign * math.Ldexp(1024+man, exp-25)
}

// TestGLTFEmissiveStrength: KHR_materials_emissive_strength scales what a
// material emits, past 1: under an HDR camera the scene-linear radiance
// that reaches render.Post (which blooms what is above its threshold) is
// the strength times what the material emits without it.
func TestGLTFEmissiveStrength(t *testing.T) {
	white := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range white.Pix {
		white.Pix[i] = 255
	}
	fs := DefaultFrameSettings()
	fs.Tonemap = TonemapHDR
	fs.Exposure = 1
	radiance := func(strength float32) float64 {
		// A black surface: all it sends to the eye is what it emits.
		m := gltf.Material{Name: "lamp", BaseColor: [4]float32{0, 0, 0, 1}, Roughness: 1, DoubleSided: true,
			EmissiveImage: white, EmissiveFactor: [3]float32{1, 1, 1}, EmissiveStrength: strength}
		pix := modelPicture(t, screenQuadDoc(m), gpu.FormatRGBA16Float, fs)
		if len(pix) != testW*testW*8 {
			t.Fatalf("readback of %d bytes, want 16-bit float RGBA", len(pix))
		}
		return halfAt(pix, testW/2, testW/2, 1)
	}
	unset, one, eight := radiance(0), radiance(1), radiance(8)
	t.Logf("green radiance at the centre: strength unset %.4f, 1 %.4f, 8 %.4f", unset, one, eight)
	if unset != one {
		t.Errorf("a material without the extension emits %.4f, with strength 1 %.4f: they must be the same", unset, one)
	}
	if one < 0.9 || one > 1.2 {
		t.Errorf("strength 1 gives %.4f, want about 1 (a white emissive map, factor 1)", one)
	}
	if eight < 7.5 {
		t.Errorf("strength 8 gives %.4f: the radiance is clamped or the strength is lost", eight)
	}
	// The surface's own reflected light is the same in both, so the
	// difference is seven times the emission.
	if d := eight - one; math.Abs(d-7) > 0.05 {
		t.Errorf("strength 8 adds %.4f over strength 1, want 7", d)
	}
}

// TestMaterialUVTransformNeutral: a material without a UV transform reads
// its maps exactly as before there was one. Each scene is rendered through
// the plain path and, with matForceUVTransform, through the transformed one
// with the identity (which also swaps a normal map's tangent frame for the
// derivative one, so the scenes with a normal map are compared within a
// tolerance and the rest byte for byte).
func TestMaterialUVTransformNeutral(t *testing.T) {
	tex := func(r *Renderer3D, holes bool) *Image3D {
		const n = 8
		pix := make([]byte, n*n*4)
		for y := range n {
			for x := range n {
				i := (y*n + x) * 4
				a := byte(255)
				if holes && (x+y)%3 == 0 {
					a = 0
				}
				pix[i], pix[i+1], pix[i+2], pix[i+3] = byte(90+x*18), byte(40+y*25), byte(30+((x+y)%2)*150), a
			}
		}
		img := r.NewImage3DMipmapped(n, n, pix)
		t.Cleanup(img.Release)
		return img
	}
	flat := core.Mat4Identity()
	tilted := core.Mat4RotateZ(0.5).Mul(core.Mat4RotateX(0.6))
	cases := []struct {
		name  string
		model core.Mat4
		tol   int
		set   func(r *Renderer3D, m *Material)
	}{
		{"albedo", flat, 0, func(r *Renderer3D, m *Material) {}},
		{"arm emissive", flat, 0, func(r *Renderer3D, m *Material) { m.ARM, m.Emissive, m.Emission = tex(r, false), tex(r, false), 0.7 }},
		{"anti-tile", flat, 0, func(r *Renderer3D, m *Material) { m.AntiTile = true }},
		{"mask", core.Mat4Translate(core.V3(0, 1, 0)), 0, func(r *Renderer3D, m *Material) { m.Albedo, m.AlphaCutoff = tex(r, true), 0.4 }},
		{"splat", tilted, 0, func(r *Renderer3D, m *Material) {
			m.Splat = &SplatLayer{Color: RGBA{R: 1, G: 0.3, B: 0.2, A: 1}, Roughness: 0.6}
		}},
		{"unlit", flat, 0, func(r *Renderer3D, m *Material) { m.Unlit = true }},
		{"normal map", flat, 12, func(r *Renderer3D, m *Material) { m.Normal = r.flatNormal }},
	}
	for _, c := range cases {
		render := func(force bool) []byte {
			matForceUVTransform = force
			defer func() { matForceUVTransform = false }()
			return materialScene(t, func(r *Renderer3D) {}, func(r *Renderer3D, ground *Mesh, m *Material) {
				c.set(r, m)
				if int(m.resolve().flags)&matUVTransform != 0 != force {
					t.Fatalf("%s: matUVTransform does not follow matForceUVTransform", c.name)
				}
				r.DrawMaterial(ground, flat, m)
				r.DrawMaterial(ground, c.model, m)
			})
		}
		plain, moved := render(false), render(true)
		worst, differ, lo, hi := 0, 0, 255, 0
		for j := range plain {
			d := int(plain[j]) - int(moved[j])
			if d < 0 {
				d = -d
			}
			if d > 0 {
				differ++
			}
			worst = max(worst, d)
			if j%4 == 0 {
				lo, hi = min(lo, int(plain[j])), max(hi, int(plain[j]))
			}
		}
		t.Logf("%-14s max difference %d/255, %d bytes differ", c.name, worst, differ)
		if worst > c.tol {
			dumpPNG(t, plain, testW, testW, "uvxform-plain")
			dumpPNG(t, moved, testW, testW, "uvxform-identity")
			t.Errorf("%s: the plain and the identity-transformed pictures differ by up to %d/255 in %d bytes", c.name, worst, differ)
		}
		if hi-lo < 20 {
			t.Errorf("%s: the picture is flat (%d..%d), it proves nothing", c.name, lo, hi)
		}
	}

	// And a transform that is not the identity does move the map.
	plain := materialScene(t, func(r *Renderer3D) {}, func(r *Renderer3D, ground *Mesh, m *Material) {
		r.DrawMaterial(ground, flat, m)
	})
	moved := materialScene(t, func(r *Renderer3D) {}, func(r *Renderer3D, ground *Mesh, m *Material) {
		m.UVTransform = gltf.TextureTransform{Offset: [2]float32{0.02, 0}, Rotation: 0.6, Scale: [2]float32{1, 1}}.Matrix()
		r.DrawMaterial(ground, flat, m)
	})
	n := 0
	for j := range plain {
		if plain[j] != moved[j] {
			n++
		}
	}
	if n < 2000 {
		t.Errorf("a UV transform changed only %d bytes of the picture", n)
	}
}
