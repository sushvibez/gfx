//go:build !js

package render

import (
	"image"
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// checkerRGBA is an n by n image of one-texel black and white cells: the
// highest frequency a texture can carry.
func checkerRGBA(n int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			v := byte(255)
			if (x+y)%2 == 0 {
				v = 0
			}
			i := y*im.Stride + x*4
			im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = v, v, v, 255
		}
	}
	return im
}

// quadDoc is a document of one quad per material, each on its own node.
func quadDoc(size, uvTiles float32, mats ...gltf.Material) *gltf.Document {
	doc := &gltf.Document{Materials: mats}
	h := size / 2
	for i := range mats {
		doc.Meshes = append(doc.Meshes, gltf.Mesh{Primitives: []gltf.Primitive{{
			Positions: []core.Vec3{core.V3(-h, 0, h), core.V3(h, 0, h), core.V3(h, 0, -h), core.V3(-h, 0, -h)},
			Normals:   []core.Vec3{core.V3(0, 1, 0), core.V3(0, 1, 0), core.V3(0, 1, 0), core.V3(0, 1, 0)},
			UVs:       []core.Vec2{core.V2(0, uvTiles), core.V2(uvTiles, uvTiles), core.V2(uvTiles, 0), core.V2(0, 0)},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
			Material:  i,
		}}})
		doc.Nodes = append(doc.Nodes, gltf.Node{Mesh: i, Skin: -1, Local: core.Mat4Identity(), S: core.V3(1, 1, 1), R: core.QuatIdentity(), HasTRS: true})
		doc.Roots = append(doc.Roots, i)
	}
	return doc
}

// TestBuildModelSharesTextures: an image read by several materials, or by
// several slots of one, is uploaded once; an ORM map (the same image as
// metallic-roughness and occlusion) is used as it is rather than repacked;
// every map carries a mip chain; and the model holds each texture once, so
// Release frees each once.
func TestBuildModelSharesTextures(t *testing.T) {
	device, queue := headlessDevice(t)
	r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New3D: %v", err)
	}
	defer r.Release()

	albedo, orm, mr, occ := checkerRGBA(8), checkerRGBA(8), checkerRGBA(8), checkerRGBA(8)
	white := [4]float32{1, 1, 1, 1}
	doc := quadDoc(1, 1,
		gltf.Material{BaseColor: white, Image: albedo},
		gltf.Material{BaseColor: white, Image: albedo},
		gltf.Material{BaseColor: white, Image: albedo, MetallicRoughnessImage: orm, OcclusionImage: orm, OcclusionStrength: 1},
		gltf.Material{BaseColor: white, MetallicRoughnessImage: orm, OcclusionImage: orm, OcclusionStrength: 1},
		// Separate maps have to be packed, once for the two materials.
		gltf.Material{BaseColor: white, MetallicRoughnessImage: mr, OcclusionImage: occ, OcclusionStrength: 1},
		gltf.Material{BaseColor: white, MetallicRoughnessImage: mr, OcclusionImage: occ, OcclusionStrength: 1},
		// A different strength is a different packed image.
		gltf.Material{BaseColor: white, MetallicRoughnessImage: mr, OcclusionImage: occ, OcclusionStrength: 0.5},
	)
	if got := armImage(orm, orm, 1); got != orm {
		t.Error("armImage repacked an ORM map")
	}

	m, err := r.BuildModel(doc)
	if err != nil {
		t.Fatalf("BuildModel: %v", err)
	}
	// albedo, the ORM map, and the two packed ARM images.
	if len(m.images) != 4 {
		t.Errorf("model uploaded %d textures, want 4", len(m.images))
	}
	seen := map[*Image3D]bool{}
	for _, img := range m.images {
		if seen[img] {
			t.Error("a texture is listed twice: Release would free it twice")
		}
		seen[img] = true
		if want := gpu.MipLevels(8, 8); img.levels != want {
			t.Errorf("texture has %d mip levels, want %d", img.levels, want)
		}
	}
	it := m.items
	if len(it) != 7 {
		t.Fatalf("items = %d, want 7", len(it))
	}
	if it[0].img == nil || it[0].img != it[1].img || it[0].img != it[2].img {
		t.Error("materials on one base-colour image got separate textures")
	}
	if it[2].arm == nil || it[2].arm != it[3].arm {
		t.Error("materials on one ORM image got separate textures")
	}
	if it[4].arm == nil || it[4].arm != it[5].arm {
		t.Error("the same metallic-roughness and occlusion pair was packed twice")
	}
	if it[6].arm == it[4].arm || it[4].arm == it[2].arm {
		t.Error("different ARM contents share a texture")
	}
	for i := range it {
		for _, img := range []*Image3D{it[i].img, it[i].normal, it[i].arm, it[i].emissive} {
			if img != nil && !seen[img] {
				t.Errorf("item %d draws a texture the model does not own", i)
			}
		}
	}
	// Drawn through the material path (the ARM maps) so the cached
	// materials hold bind groups when the model is released.
	r.Begin(core.Mat4Identity(), core.V3(0, -1, 0), core.V3(0, 1, 0))
	m.Draw(r, core.Mat4Identity())
	inst := m.Instance(r)
	inst.Release()
	m.Release()
}

// TestModelTextureMinified: a model's base colour seen far smaller than its
// texels comes out as the texture's average, not as aliasing noise, in both
// the base pipeline (a material with a base colour only) and the material
// pipeline (one with further maps).
func TestModelTextureMinified(t *testing.T) {
	const W, H = 256, 256
	frame := func(mat gltf.Material) []byte {
		device, queue := headlessDevice(t)
		target := device.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
		defer target.Release()
		view := target.CreateView()
		defer view.Release()
		depthTex := device.CreateDepthTexture(W, H)
		defer depthTex.Release()
		depthView := depthTex.CreateView()
		defer depthView.Release()
		r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatalf("New3D: %v", err)
		}
		defer r.Release()
		m, err := r.BuildModel(quadDoc(40, 37, mat))
		if err != nil {
			t.Fatalf("BuildModel: %v", err)
		}
		defer m.Release()
		// Straight down from far above: every pixel covers several texels.
		cam := core.V3(0, 30, 0)
		vp := core.Mat4Perspective(math.Pi/3, 1, 0.1, 200).Mul(core.Mat4LookAt(cam, core.V3(0, 0, 0), core.V3(0, 0, -1)))
		r.Begin(vp, core.V3(0, -1, 0), cam)
		m.Draw(r, core.Mat4Identity())
		enc := device.CreateCommandEncoder()
		if err := r.Render(enc, view, depthView, gpu.Color{A: 1}); err != nil {
			t.Fatalf("Render: %v", err)
		}
		queue.Submit(enc.Finish())
		pix, err := device.ReadTexture(queue, target, W, H)
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		return pix
	}
	white := [4]float32{1, 1, 1, 1}
	flat := image.NewRGBA(image.Rect(0, 0, 1, 1))
	flat.Pix = []byte{255, 255, 255, 255}
	for _, c := range []struct {
		name string
		mat  gltf.Material
	}{
		{"base", gltf.Material{BaseColor: white, Image: checkerRGBA(64), Roughness: 1}},
		{"material", gltf.Material{BaseColor: white, Image: checkerRGBA(64), Roughness: 1, MetallicRoughnessImage: flat, OcclusionImage: flat, OcclusionStrength: 1}},
	} {
		pix := frame(c.mat)
		// The middle of the quad: spread of the red channel.
		lo, hi := 255, 0
		for y := 96; y < 160; y++ {
			for x := 96; x < 160; x++ {
				v := int(pix[(y*W+x)*4])
				lo, hi = min(lo, v), max(hi, v)
			}
		}
		t.Logf("%s: red in [%d, %d]", c.name, lo, hi)
		if hi-lo > 24 {
			dumpPNG(t, pix, W, H, "model-minified-"+c.name)
			t.Errorf("%s pipeline: minified checker spans %d..%d, want a flat average", c.name, lo, hi)
		}
		if hi < 20 {
			t.Errorf("%s pipeline: quad not drawn (max red %d)", c.name, hi)
		}
	}
}
