//go:build !js

package render

import (
	"bytes"
	"image"
	"testing"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// usedVertices counts the different vertices an index list names.
func usedVertices(idx []uint32) int {
	seen := map[uint32]bool{}
	for _, v := range idx {
		seen[v] = true
	}
	return len(seen)
}

// A cube with hard normals has 24 vertices at 8 positions: its shadow
// indices name 8. Skinned, vertices merge only when their joints and
// weights agree as well.
func TestShadowIndices(t *testing.T) {
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	cube := r.CubeMesh()
	idx, before, unique := shadowIndices(cube.verts, cube.idx, nil, nil)
	t.Logf("cube: %d vertices named, %d by the shadow indices; +%d bytes of index buffer", before, unique, len(idx)*4)
	if before != 24 || unique != 8 || usedVertices(idx) != 8 || usedVertices(cube.idx) != 24 {
		t.Errorf("cube: %d -> %d vertices (%d counted), want 24 -> 8", before, unique, usedVertices(idx))
	}
	if len(idx) != len(cube.idx) {
		t.Fatalf("%d indices, want %d", len(idx), len(cube.idx))
	}
	for i, v := range idx {
		if cube.verts[v].Pos != cube.verts[cube.idx[i]].Pos {
			t.Fatalf("index %d moved to another position", i)
		}
	}
	if cube.sbuf == nil {
		t.Error("the cube has no shadow index buffer")
	}
	for name, m := range map[string]*Mesh{"sphere": r.SphereMesh(), "cylinder": r.CylinderMesh(), "cone": r.ConeMesh(), "plane": r.PlaneMesh()} {
		_, before, unique := shadowIndices(m.verts, m.idx, nil, nil)
		t.Logf("%s: %d vertices named, %d by the shadow indices, buffer %v", name, before, unique, m.sbuf != nil)
		if (m.sbuf != nil) != (unique < before) {
			t.Errorf("%s: shadow buffer %v with %d -> %d vertices", name, m.sbuf != nil, before, unique)
		}
	}

	// Four vertices at one position: 1 has 0's skin, 2 another joint, 3
	// another weight. An index out of range stays.
	verts := make([]Vertex3D, 5)
	verts[4].Pos = core.V3(1, 0, 0)
	joints := [][4]uint16{{1, 2}, {1, 2}, {1, 3}, {1, 2}, {0, 0}}
	weights := [][4]float32{{0.5, 0.5}, {0.5, 0.5}, {0.5, 0.5}, {0.25, 0.75}, {1, 0}}
	in := []uint32{0, 1, 4, 2, 3, 4, 1, 0, 9}
	idx, before, unique = shadowIndices(verts, in, joints, weights)
	if want := []uint32{0, 0, 4, 2, 3, 4, 0, 0, 9}; !bytes.Equal(u32Bytes(idx), u32Bytes(want)) || before != 5 || unique != 4 {
		t.Errorf("skinned: %v, %d -> %d; want %v, 5 -> 4", idx, before, unique, want)
	}
	idx, _, unique = shadowIndices(verts, in, nil, nil)
	if want := []uint32{0, 0, 4, 0, 0, 4, 0, 0, 9}; !bytes.Equal(u32Bytes(idx), u32Bytes(want)) || unique != 2 {
		t.Errorf("static: %v, %d unique; want %v, 2", idx, unique, want)
	}
	// Minus zero is not zero to the bit: kept apart.
	verts[1].Pos.X = float32(negZero())
	if _, _, unique = shadowIndices(verts, in, nil, nil); unique != 3 {
		t.Errorf("-0 and +0: %d unique, want 3", unique)
	}
}

func negZero() float64 { z := 0.0; return -z }

func u32Bytes(s []uint32) []byte {
	if len(s) == 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(&s[0])), len(s)*4)
}

// skinnedBox is a model of one skinned box with hard normals (24 vertices,
// 8 positions; the top four on joint 1, the bottom four on joint 0),
// through the legacy pipeline or, with a normal map, the material one.
func skinnedBox(t *testing.T, r *Renderer3D, mapped bool) *Model {
	t.Helper()
	cube := r.CubeMesh()
	p := gltf.Primitive{Indices: cube.idx, Material: 0}
	for _, v := range cube.verts {
		p.Positions = append(p.Positions, v.Pos)
		p.Normals = append(p.Normals, v.Normal)
		p.UVs = append(p.UVs, core.Vec2{X: v.Pos.X + 0.5, Y: v.Pos.Z + 0.5})
		j := uint16(0)
		if v.Pos.Y > 0 {
			j = 1
		}
		p.Joints = append(p.Joints, [4]uint16{j, 0, 0, 0})
		p.Weights = append(p.Weights, [4]float32{1, 0, 0, 0})
	}
	mat := gltf.Material{BaseColor: [4]float32{0.9, 0.6, 0.2, 1}, Roughness: 0.6}
	if mapped {
		n := image.NewRGBA(image.Rect(0, 0, 2, 2))
		for i := 0; i < 4; i++ {
			copy(n.Pix[i*4:], []byte{128, 128, 255, 255})
		}
		mat.NormalImage, mat.NormalScale = n, 1
	}
	ident := core.Mat4Identity()
	doc := &gltf.Document{
		Meshes:    []gltf.Mesh{{Primitives: []gltf.Primitive{p}}},
		Materials: []gltf.Material{mat},
		Nodes: []gltf.Node{
			{Mesh: 0, Skin: 0, Local: ident},
			{Mesh: -1, Skin: -1, Local: ident},
			// The upper joint leans the top of the box over.
			{Mesh: -1, Skin: -1, Local: core.Mat4Translate(core.V3(0.5, 0.4, 0.2))},
		},
		Roots: []int{0, 1, 2},
		Skins: []gltf.Skin{{Joints: []int{1, 2}, InverseBind: []core.Mat4{ident, ident}}},
	}
	m, err := r.BuildModel(doc)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A scene of cubes and spheres (material and legacy draws, a masked cube,
// two skinned boxes) under the sun, a shadow-casting spot and the sky map
// is the same picture to the byte with the shadow index buffers as without
// them; and a mesh whose shadow indices are emptied loses its shadow, so
// the depth passes do read them.
func TestShadowIndexSamePicture(t *testing.T) {
	const w, h = 320, 320
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	fs := DefaultFrameSettings()
	fs.Wetness = 0.4 // the sky map's depth pass
	r.SetFrameSettings(fs)
	r.SetShadowArea(core.V3(0, 0, 0), 16)
	r.SetSpotLights([]SpotLight{{Pos: core.V3(3, 9, 4), Dir: core.V3(-0.25, -1, -0.35), Color: RGBA{R: 1, G: 0.9, B: 0.7, A: 1},
		Energy: 120, Range: 40, Angle: 0.9, Shadow: true}})
	target, view, dview, release := drawTargets(dev, w, h)
	defer release()

	const tw = 8
	tex := make([]byte, tw*tw*4)
	for i := 0; i < tw*tw; i++ {
		a := byte(255)
		if (i%tw+i/tw)%2 == 0 {
			a = 0
		}
		copy(tex[i*4:], []byte{220, 200, 90, a})
	}
	holes := r.NewImage3D(tw, tw, tex)
	defer holes.Release()
	red := &Material{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.8}
	blue := &Material{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 1}, Roughness: 0.3, Metallic: 0.5}
	masked := &Material{Albedo: holes, Roughness: 0.7, DoubleSided: true}
	floor := &Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}, Roughness: 0.9}
	for _, m := range []*Material{red, blue, masked, floor} {
		defer m.Release()
	}
	own := r.buildCubeMesh() // a cube of the test's own, for the control below
	defer own.Release()
	legacyBox, mappedBox := skinnedBox(t, r, false), skinnedBox(t, r, true)
	defer legacyBox.Release()
	defer mappedBox.Release()
	if !GPUSkinning {
		t.Log("GFX_CPU_SKIN is set: the skinned boxes are skinned on the CPU")
	}
	for name, m := range map[string]*Mesh{"cube": r.CubeMesh(), "sphere": r.SphereMesh(), "skinned box": legacyBox.items[0].mesh} {
		if m.sbuf == nil {
			t.Fatalf("the %s has no shadow index buffer: the comparison would prove nothing", name)
		}
	}
	if _, before, unique := shadowIndices(legacyBox.items[0].mesh.verts, legacyBox.items[0].mesh.idx,
		legacyBox.items[0].joints, legacyBox.items[0].weights); before != 24 || unique != 8 {
		t.Errorf("skinned box: %d -> %d vertices, want 24 -> 8", before, unique)
	}

	eye := core.V3(5, 8, 11)
	vp := core.Mat4Perspective(0.9, 1, 0.5, 100).Mul(core.Mat4LookAt(eye, core.V3(0, 0.5, 0), core.V3(0, 1, 0)))
	at := func(x, y, z, s float32) core.Mat4 {
		return core.Mat4Translate(core.V3(x, y, z)).Mul(core.Mat4RotateY(x*0.3 + z*0.2)).Mul(core.Mat4Scale(core.V3(s, s, s)))
	}
	shot := func(plain bool) []byte {
		r.noShadowIndex = plain
		defer func() { r.noShadowIndex = false }()
		r.Begin(vp, core.V3(-0.4, -1, -0.3), eye)
		r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(30, 1, 30))), floor)
		r.DrawMaterial(r.CubeMesh(), at(-3, 0.8, -1, 1.6), red)
		r.DrawMaterial(r.SphereMesh(), at(0, 1, -2, 2), blue)
		r.DrawMaterial(r.CubeMesh(), at(3, 1.2, -1, 1.5), masked)
		r.DrawMaterial(own, at(1.5, 0.6, 2.5, 1.2), blue)
		r.Draw(r.CubeMesh(), at(-2, 0.7, 2, 1.4), RGBA{R: 0.6, G: 0.6, B: 0.9, A: 1})
		r.Draw(r.SphereMesh(), at(3.5, 0.9, 2, 1.8), RGBA{R: 0.5, G: 0.8, B: 0.5, A: 1})
		r.DrawInstanced(r.CubeMesh(), []core.Mat4{at(-4.5, 0.4, 3.5, 0.8), at(-0.5, 0.4, 4, 0.8)}, red)
		legacyBox.Draw(r, at(-5, 0.9, -3.5, 1.5))
		mappedBox.Draw(r, at(5, 0.9, -3.5, 1.5))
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
	differing := func(a, b []byte) int {
		n := 0
		for i := 0; i < len(a); i += 4 {
			if !bytes.Equal(a[i:i+4], b[i:i+4]) {
				n++
			}
		}
		return n
	}
	want := shot(true)
	got := shot(false)
	again := shot(true)
	if !bytes.Equal(want, again) {
		t.Fatal("the same frame drawn twice the same way differs: the comparison proves nothing")
	}
	if !bytes.Equal(want, got) {
		dumpPNG(t, want, w, h, "shadowindex-before")
		dumpPNG(t, got, w, h, "shadowindex-after")
		t.Errorf("%d of %d pixels differ with the shadow index buffers", differing(want, got), w*h)
	}
	seen := map[[3]byte]bool{}
	for i := 0; i < len(want); i += 4 {
		seen[[3]byte{want[i] >> 4, want[i+1] >> 4, want[i+2] >> 4}] = true
	}
	if len(seen) < 40 {
		t.Errorf("only %d colours in the picture: the scene did not draw", len(seen))
	}

	// The control: the test's own cube with shadow indices that draw
	// nothing casts no shadow, with the switch on it casts one again.
	zero := make([]byte, len(own.idx)*4)
	q.WriteBuffer(own.sbuf, 0, zero)
	without := shot(false)
	if n := differing(want, without); n < 50 {
		dumpPNG(t, without, w, h, "shadowindex-control")
		t.Errorf("emptying a cube's shadow indices changed %d pixels: the depth passes do not read them", n)
	} else {
		t.Logf("control: a cube without shadow indices changes %d pixels", n)
	}
	if !bytes.Equal(want, shot(true)) {
		t.Error("with the switch off the emptied shadow indices are still read")
	}
	// A dissolved mesh falls back to its own indices.
	own.shadowStale = true
	if !bytes.Equal(want, shot(false)) {
		t.Error("a stale mesh still draws its shadow with the shadow indices")
	}
}

func BenchmarkShadowIndices(b *testing.B) {
	verts, idx, _, _ := gridMesh(200, 1)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		shadowIndices(verts, idx, nil, nil)
	}
}
