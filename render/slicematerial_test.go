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

// Roadmap G3-03: the slice draws through one material path (DrawMaterial
// and the model path that feeds it), opaque, alpha-masked and into an
// HDR target, and an imported glTF alpha cutoff decides what is drawn.

const sliceW = 64

// sliceFrame draws with draw into a sliceW×sliceW target of the given
// format (HDR: RGBA16Float and the HDR tone mode) and returns the pixel
// at the centre as linear RGBA.
func sliceFrame(t *testing.T, hdr bool, draw func(r *Renderer3D)) [4]float32 {
	t.Helper()
	dev, q := headlessDevice(t)
	format := gpu.TextureFormat(gpu.FormatRGBA8Unorm)
	if hdr {
		format = gpu.FormatRGBA16Float
	}
	r, err := New3D(dev, q, format)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	if hdr {
		fs := DefaultFrameSettings()
		fs.Tonemap = TonemapHDR
		r.SetFrameSettings(fs)
	}
	target := dev.CreateRenderTexture(sliceW, sliceW, format)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	depth := dev.CreateDepthTexture(sliceW, sliceW)
	defer depth.Release()
	dview := depth.CreateView()
	defer dview.Release()
	eye := core.V3(0, 0, 2)
	vp := core.Mat4Perspective(1, 1, 0.1, 10).Mul(core.Mat4LookAt(eye, core.Vec3{}, core.V3(0, 1, 0)))
	r.Begin(vp, core.V3(0, 0, -1), eye)
	draw(r)
	enc := dev.CreateCommandEncoder()
	if err := r.Render(enc, view, dview, gpu.Color{R: 0, G: 0, B: 1, A: 1}); err != nil {
		t.Fatal(err)
	}
	q.Submit(enc.Finish())
	pix, err := dev.ReadTexture(q, target, sliceW, sliceW)
	if err != nil {
		t.Fatal(err)
	}
	c := sliceW / 2
	var out [4]float32
	if hdr {
		i := (c*sliceW + c) * 8
		for k := 0; k < 4; k++ {
			out[k] = halfFloat(binary.LittleEndian.Uint16(pix[i+2*k:]))
		}
		return out
	}
	i := (c*sliceW + c) * 4
	for k := 0; k < 4; k++ {
		out[k] = float32(pix[i+k]) / 255
	}
	return out
}

func halfFloat(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := int32(h>>10) & 0x1f
	frac := uint32(h & 0x3ff)
	switch exp {
	case 0: // subnormal
		v := float32(frac) / 1024 * float32(math.Pow(2, -14))
		if sign != 0 {
			v = -v
		}
		return v
	case 31:
		return float32(math.Inf(1))
	}
	return math.Float32frombits(sign | uint32(exp-15+127)<<23 | frac<<13)
}

// sliceQuad is a unit quad facing the camera, UVs over its face.
func sliceQuad(r *Renderer3D) *Mesh {
	n := core.V3(0, 0, 1)
	return r.NewMesh([]Vertex3D{
		{Pos: core.V3(-0.5, -0.5, 0), Normal: n, U: 0, V: 1},
		{Pos: core.V3(0.5, -0.5, 0), Normal: n, U: 1, V: 1},
		{Pos: core.V3(0.5, 0.5, 0), Normal: n, U: 1, V: 0},
		{Pos: core.V3(-0.5, 0.5, 0), Normal: n, U: 0, V: 0},
	}, []uint32{0, 1, 2, 0, 2, 3})
}

// translucentTexel is a 2x2 white texture whose alpha is a (0..255).
func translucentTexel(r *Renderer3D, a byte) *Image3D {
	px := make([]byte, 16)
	for i := 0; i < 16; i += 4 {
		px[i], px[i+1], px[i+2], px[i+3] = 255, 255, 255, a
	}
	return r.NewImage3D(2, 2, px)
}

func isBackground(c [4]float32) bool { return c[2] > 0.9 && c[0] < 0.1 && c[1] < 0.1 }

// TestSliceMaterialOpaqueCutoutHDR: an opaque material draws whatever its
// alpha, a masked one cuts at its own threshold (the default 0.5, or the
// one set), and the same path writes linear radiance above 1 into an HDR
// target, masked there too.
func TestSliceMaterialOpaqueCutoutHDR(t *testing.T) {
	cases := []struct {
		name   string
		cutoff float32
		hdr    bool
		drawn  bool
	}{
		{"opaque (no mask)", -1, false, true},
		{"default mask 0.5", 0, false, false},
		{"mask 0.3", 0.3, false, true},
		{"mask 0.6", 0.6, false, false},
		{"HDR opaque", -1, true, true},
		{"HDR mask 0.6", 0.6, true, false},
	}
	for _, c := range cases {
		got := sliceFrame(t, c.hdr, func(r *Renderer3D) {
			m := &Material{Albedo: translucentTexel(r, 102), Unlit: true, Emission: 4, AlphaCutoff: c.cutoff} // alpha 0.4
			r.DrawMaterial(sliceQuad(r), core.Mat4Identity(), m)
		})
		if drawn := !isBackground(got); drawn != c.drawn {
			t.Errorf("%s: centre %v, drawn %v, want %v", c.name, got, drawn, c.drawn)
		}
		if c.hdr && c.drawn && got[0] <= 1.5 {
			t.Errorf("%s: HDR radiance %v, want above 1 (emission 4)", c.name, got[0])
		}
		if !c.hdr && c.drawn && got[0] < 0.9 {
			t.Errorf("%s: display colour %v, want white", c.name, got)
		}
	}
}

// TestSliceImportedAlphaCutoff: a glTF MASK material's alphaCutoff decides
// whether its texels draw through Model.Draw — 0.3 keeps an alpha-0.5
// texture, 0.7 cuts it — and is exposed on the model's primitives.
func TestSliceImportedAlphaCutoff(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 255, 255, 255, 128
	}
	doc := func(cutoff float32) *gltf.Document {
		return &gltf.Document{
			Meshes: []gltf.Mesh{{Primitives: []gltf.Primitive{{
				Positions: []core.Vec3{core.V3(-0.5, -0.5, 0), core.V3(0.5, -0.5, 0), core.V3(0.5, 0.5, 0), core.V3(-0.5, 0.5, 0)},
				Normals:   []core.Vec3{core.V3(0, 0, 1), core.V3(0, 0, 1), core.V3(0, 0, 1), core.V3(0, 0, 1)},
				UVs:       []core.Vec2{core.V2(0, 1), core.V2(1, 1), core.V2(1, 0), core.V2(0, 0)},
				Indices:   []uint32{0, 1, 2, 0, 2, 3},
				Material:  0,
			}}}},
			Materials: []gltf.Material{{BaseColor: [4]float32{1, 1, 1, 1}, Image: img, AlphaMode: "MASK", AlphaCutoff: cutoff, Roughness: 1}},
			Nodes:     []gltf.Node{{Mesh: 0, Skin: -1, Local: core.Mat4Identity(), S: core.V3(1, 1, 1), R: core.QuatIdentity(), HasTRS: true}},
			Roots:     []int{0},
		}
	}
	for _, c := range []struct {
		cutoff float32
		drawn  bool
	}{{0.3, true}, {0.7, false}} {
		var prims []ModelPrimitive
		got := sliceFrame(t, false, func(r *Renderer3D) {
			m, err := r.BuildModel(doc(c.cutoff))
			if err != nil {
				t.Fatal(err)
			}
			prims = m.Primitives()
			m.Draw(r, core.Mat4Identity())
		})
		if drawn := !isBackground(got); drawn != c.drawn {
			t.Errorf("cutoff %v: centre %v, drawn %v, want %v", c.cutoff, got, drawn, c.drawn)
		}
		if len(prims) != 1 || prims[0].AlphaCutoff != c.cutoff {
			t.Errorf("cutoff %v: primitives %+v", c.cutoff, prims)
		}
	}
}
