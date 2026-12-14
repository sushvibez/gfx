//go:build !js

package render

import (
	"bytes"
	"slices"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// BuildModel with OptimizeModels: a skinned primitive and a static one come
// out as the same geometry (joints and weights still on their vertices) in
// a cache-friendly order, a blended one is left as it was, and the model
// draws the same picture to the byte.
func TestBuildModelOptimized(t *testing.T) {
	const w, h = 256, 256
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	r.SetShadowArea(core.V3(20, 0, 20), 60)
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()

	verts, idx, joints, weights := gridMesh(40, 3)
	prim := func(material int, skinned bool) gltf.Primitive {
		p := gltf.Primitive{Indices: idx, Material: material}
		for _, v := range verts {
			p.Positions = append(p.Positions, v.Pos)
			p.Normals = append(p.Normals, v.Normal)
			p.UVs = append(p.UVs, core.Vec2{X: v.U, Y: v.V})
			p.Tangents = append(p.Tangents, v.Tan)
		}
		if skinned {
			p.Joints, p.Weights = joints, weights
		}
		return p
	}
	ident := core.Mat4Identity()
	doc := &gltf.Document{
		Meshes: []gltf.Mesh{
			{Primitives: []gltf.Primitive{prim(0, true)}},
			{Primitives: []gltf.Primitive{prim(0, false), prim(1, false)}},
		},
		Materials: []gltf.Material{
			{BaseColor: [4]float32{0.8, 0.5, 0.3, 1}, Roughness: 0.7},
			{BaseColor: [4]float32{0.3, 0.5, 0.8, 0.5}, Roughness: 0.7, AlphaMode: "BLEND"},
		},
		Nodes: []gltf.Node{
			{Mesh: 0, Skin: 0, Local: ident},
			{Mesh: 1, Skin: -1, Local: core.Mat4Translate(core.V3(0, -3, 0))},
		},
		Roots: []int{0, 1},
		Skins: []gltf.Skin{{}},
	}
	for j := 0; j < 7; j++ {
		doc.Nodes = append(doc.Nodes, gltf.Node{Mesh: -1, Skin: -1, Local: ident})
		doc.Roots = append(doc.Roots, len(doc.Nodes)-1)
		doc.Skins[0].Joints = append(doc.Skins[0].Joints, len(doc.Nodes)-1)
		doc.Skins[0].InverseBind = append(doc.Skins[0].InverseBind, ident)
	}
	plain, err := r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	defer plain.Release()
	r.OptimizeModels = true
	opt, err := r.BuildModel(doc)
	r.OptimizeModels = false
	if err != nil {
		t.Fatal(err)
	}
	defer opt.Release()
	if !slices.Equal(doc.Meshes[0].Primitives[0].Indices, idx) || !slices.Equal(doc.Meshes[0].Primitives[0].Joints, joints) {
		t.Fatal("BuildModel wrote into the document")
	}

	expand := func(it *modelItem) [][3]corner {
		return triangleSet(it.mesh.idx, func(v uint32) corner {
			c := corner{v: it.mesh.verts[v]}
			if it.skin >= 0 {
				c.j, c.w = it.joints[v], it.weights[v]
			}
			return c
		}, compareCorner)
	}
	if len(opt.items) != 3 || len(plain.items) != 3 {
		t.Fatalf("%d and %d items, want 3", len(plain.items), len(opt.items))
	}
	for i := range opt.items {
		a, b := &plain.items[i], &opt.items[i]
		if !slices.Equal(expand(a), expand(b)) {
			t.Errorf("item %d: the geometry changed", i)
		}
		before := VertexCacheMissRatio(a.mesh.idx, len(a.mesh.verts), 16)
		after := VertexCacheMissRatio(b.mesh.idx, len(b.mesh.verts), 16)
		t.Logf("item %d (skin %d, blend %v): ACMR %.3f, optimized %.3f", i, a.skin, a.blend, before, after)
		switch {
		case a.blend:
			if !slices.Equal(a.mesh.idx, b.mesh.idx) {
				t.Errorf("item %d: a blended primitive was reordered", i)
			}
		case after > 0.75:
			t.Errorf("item %d: ACMR %.3f, want at most 0.75", i, after)
		}
	}
	if opt.items[0].skin != 0 || len(opt.items[0].joints) != len(verts) {
		t.Fatal("the skinned item lost its skin")
	}

	eye := core.V3(20, 45, 70)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 300).Mul(core.Mat4LookAt(eye, core.V3(20, 0, 20), core.V3(0, 1, 0)))
	shot := func(m *Model) []byte {
		r.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
		m.Draw(r, ident)
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
		pix, err := dev.ReadTexture(q, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	want, got := shot(plain), shot(opt)
	if !bytes.Equal(want, got) {
		dumpPNG(t, want, w, h, "meshopt-plain")
		dumpPNG(t, got, w, h, "meshopt-optimized")
		t.Error("the optimized model draws a different picture")
	}
	seen := map[[3]byte]bool{}
	for i := 0; i < len(want); i += 4 {
		seen[[3]byte{want[i] >> 4, want[i+1] >> 4, want[i+2] >> 4}] = true
	}
	if len(seen) < 8 {
		t.Errorf("only %d colours in the picture: the model did not draw", len(seen))
	}
}
