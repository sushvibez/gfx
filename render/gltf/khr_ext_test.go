package gltf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
)

// extFixture is a one-triangle .glb with a 2x2 PNG behind three textures
// (0 and 1 read the same image, 2 another copy of it) and the given
// materials array, top-level extension lists included by the caller.
func extFixture(t *testing.T, head, materials string) []byte {
	t.Helper()
	var bin bytes.Buffer
	// positions (3 x float VEC3), then uvs (3 x float VEC2).
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		var b [4]byte
		bits := math.Float32bits(f)
		b[0], b[1], b[2], b[3] = byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24)
		bin.Write(b[:])
	}
	for _, f := range []float32{0, 0, 1, 0, 0, 1} {
		var b [4]byte
		bits := math.Float32bits(f)
		b[0], b[1], b[2], b[3] = byte(bits), byte(bits>>8), byte(bits>>16), byte(bits>>24)
		bin.Write(b[:])
	}
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	img.Set(1, 0, color.RGBA{0, 255, 0, 255})
	img.Set(0, 1, color.RGBA{0, 0, 255, 255})
	img.Set(1, 1, color.RGBA{255, 255, 0, 255})
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, img); err != nil {
		t.Fatal(err)
	}
	at := bin.Len() // 60
	bin.Write(pngBytes.Bytes())

	doc := fmt.Sprintf(`{
"asset":{"version":"2.0"},%s
"scene":0,"scenes":[{"nodes":[0]}],
"nodes":[{"mesh":0}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0,"TEXCOORD_0":1},"material":0}]}],
"materials":%s,
"textures":[{"source":0},{"source":0},{"source":1}],
"images":[{"bufferView":2,"mimeType":"image/png"},{"bufferView":2,"mimeType":"image/png"}],
"accessors":[
{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"},
{"bufferView":1,"componentType":5126,"count":3,"type":"VEC2"}],
"bufferViews":[
{"buffer":0,"byteOffset":0,"byteLength":36},
{"buffer":0,"byteOffset":36,"byteLength":24},
{"buffer":0,"byteOffset":%d,"byteLength":%d}],
"buffers":[{"byteLength":%d}]
}`, head, materials, at, pngBytes.Len(), bin.Len())
	return packGLB(doc, bin.Bytes())
}

// KHR_materials_emissive_strength: the strength is kept beside the factor
// (the radiance is their product), 1 without the extension, and the file
// may list the extension as required.
func TestEmissiveStrength(t *testing.T) {
	d, err := Parse(extFixture(t,
		`"extensionsUsed":["KHR_materials_emissive_strength"],"extensionsRequired":["KHR_materials_emissive_strength"],`,
		`[
{"name":"lamp","emissiveFactor":[1,0.5,0.25],"emissiveTexture":{"index":0},
 "extensions":{"KHR_materials_emissive_strength":{"emissiveStrength":12.5}}},
{"name":"plain","emissiveFactor":[1,0.5,0.25]},
{"name":"default","emissiveFactor":[1,1,1],"extensions":{"KHR_materials_emissive_strength":{}}},
{"name":"off","emissiveFactor":[1,1,1],"extensions":{"KHR_materials_emissive_strength":{"emissiveStrength":0}}}
]`), nil)
	if err != nil {
		t.Fatalf("Parse (the extension is listed as required): %v", err)
	}
	lamp := d.Materials[0]
	if lamp.EmissiveStrength != 12.5 || lamp.EmissiveFactor != [3]float32{1, 0.5, 0.25} || lamp.EmissiveImage == nil {
		t.Errorf("lamp: strength %v, factor %v, image %v; want 12.5 beside the file's factor and its texture",
			lamp.EmissiveStrength, lamp.EmissiveFactor, lamp.EmissiveImage != nil)
	}
	if got := d.Materials[1].EmissiveStrength; got != 1 {
		t.Errorf("without the extension the strength is %v, want 1", got)
	}
	if got := d.Materials[2].EmissiveStrength; got != 1 {
		t.Errorf("the extension without a value gives %v, want its default 1", got)
	}
	// A strength of 0 emits nothing; the zero value of the field means
	// "unset", so it is the factor that carries it.
	if off := d.Materials[3]; off.EmissiveFactor != [3]float32{} || off.EmissiveStrength != 1 {
		t.Errorf("strength 0: factor %v strength %v, want a zero factor", off.EmissiveFactor, off.EmissiveStrength)
	}
}

// KHR_texture_transform on each slot: offset, rotation, scale and the UV
// set it puts in the slot's place, with the extension required.
func TestTextureTransformParse(t *testing.T) {
	d, err := Parse(extFixture(t,
		`"extensionsUsed":["KHR_texture_transform"],"extensionsRequired":["KHR_texture_transform"],`,
		`[
{"name":"all",
 "pbrMetallicRoughness":{
  "baseColorTexture":{"index":0,"extensions":{"KHR_texture_transform":{"offset":[0.25,0.5],"rotation":0.3,"scale":[2,3]}}},
  "metallicRoughnessTexture":{"index":1,"texCoord":1,"extensions":{"KHR_texture_transform":{"scale":[4,4],"texCoord":0}}}},
 "normalTexture":{"index":0,"scale":0.5,"extensions":{"KHR_texture_transform":{"rotation":1.5}}},
 "occlusionTexture":{"index":0,"texCoord":0,"extensions":{"KHR_texture_transform":{"offset":[1,2],"texCoord":1}}},
 "emissiveTexture":{"index":0,"texCoord":1}},
{"name":"none","pbrMetallicRoughness":{"baseColorTexture":{"index":0}}},
{"name":"specgloss","extensions":{"KHR_materials_pbrSpecularGlossiness":{
  "diffuseTexture":{"index":0,"extensions":{"KHR_texture_transform":{"offset":[0.5,0]}}}}}}
]`), nil)
	if err != nil {
		t.Fatalf("Parse (the extension is listed as required): %v", err)
	}
	m := d.Materials[0]
	want := [SlotCount]TextureInfo{
		SlotBaseColor:         {Used: true, HasTransform: true, Transform: TextureTransform{Offset: [2]float32{0.25, 0.5}, Rotation: 0.3, Scale: [2]float32{2, 3}}},
		SlotMetallicRoughness: {Used: true, HasTransform: true, Transform: TextureTransform{Scale: [2]float32{4, 4}}},
		SlotNormal:            {Used: true, HasTransform: true, Transform: TextureTransform{Rotation: 1.5, Scale: [2]float32{1, 1}}},
		SlotOcclusion:         {Used: true, TexCoord: 1, HasTransform: true, Transform: TextureTransform{Offset: [2]float32{1, 2}, Scale: [2]float32{1, 1}}},
		SlotEmissive:          {Used: true, TexCoord: 1, Transform: IdentityTransform()},
	}
	for slot, w := range want {
		if got := m.Textures[slot]; got != w {
			t.Errorf("%s slot: %+v\nwant %+v", slotNames[slot], got, w)
		}
	}
	if m.NormalScale != 0.5 {
		t.Errorf("normal scale %v, want 0.5 (the slot's own fields still load)", m.NormalScale)
	}
	none := d.Materials[1].Textures
	if b := none[SlotBaseColor]; !b.Used || b.HasTransform || !b.Transform.IsIdentity() || b.TexCoord != 0 {
		t.Errorf("a slot without the extension: %+v, want used, the identity, set 0", b)
	}
	if none[SlotNormal].Used {
		t.Errorf("a slot the material does not have is marked used")
	}
	if sg := d.Materials[2].Textures[SlotBaseColor]; !sg.HasTransform || sg.Transform.Offset != [2]float32{0.5, 0} {
		t.Errorf("specular-glossiness diffuse texture: %+v, want its transform in the base colour slot", sg)
	}
}

// The matrix is translation * rotation * scale about the UV origin.
//
// Assumption, written from memory of the extension's README and not read
// again here: its prose is "rotate the UVs by this many radians
// counter-clockwise around the origin; this is equivalent to a similar
// rotation of the image clockwise", and the matrix is translation *
// rotation * scale applied to vec3(Uv, 1). The UV origin is the image's top
// left with v pointing down, so counter-clockwise takes (1, 0) to (0, -1):
//
//	u' =  cos*Sx*u + sin*Sy*v + Ox
//	v' = -sin*Sx*u + cos*Sy*v + Oy
//
// which is the rotation three.js (Matrix3.setUvTransform) and the Khronos
// sample viewer (rotation columns (c, -s, 0), (s, c, 0)) build, as
// remembered. The other reading, u' = cos*u - sin*v, turns the image the
// other way; the tests below pin the one above.
func TestTextureTransformMatrix(t *testing.T) {
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-6 }
	apply := func(x TextureTransform, u, v float32) (float32, float32) {
		m := x.Matrix()
		return m[0]*u + m[2]*v + m[4], m[1]*u + m[3]*v + m[5]
	}
	if u, v := apply(IdentityTransform(), 0.3, 0.7); u != 0.3 || v != 0.7 {
		t.Errorf("identity moved (0.3, 0.7) to (%v, %v)", u, v)
	}
	// A quarter turn: (1, 0) goes to (0, -1), up the image as it is shown
	// (v is down), which is counter-clockwise; (0, 1) goes to (1, 0).
	quarter := TextureTransform{Rotation: math.Pi / 2, Scale: [2]float32{1, 1}}
	if u, v := apply(quarter, 1, 0); !near(u, 0) || !near(v, -1) {
		t.Errorf("quarter turn of (1, 0) = (%v, %v), want (0, -1)", u, v)
	}
	if u, v := apply(quarter, 0, 1); !near(u, 1) || !near(v, 0) {
		t.Errorf("quarter turn of (0, 1) = (%v, %v), want (1, 0)", u, v)
	}
	// Scale first, then the turn, then the offset: T * R * S.
	x := TextureTransform{Offset: [2]float32{0.5, 0.25}, Rotation: math.Pi / 2, Scale: [2]float32{2, 3}}
	if u, v := apply(x, 1, 1); !near(u, 3+0.5) || !near(v, -2+0.25) {
		t.Errorf("T*R*S of (1, 1) = (%v, %v), want (3.5, -1.75): scaled to (2, 3), turned to (3, -2), moved", u, v)
	}
	// Against the three matrices multiplied out, at an angle with no
	// symmetry to hide a transposition.
	x = TextureTransform{Offset: [2]float32{-0.2, 0.7}, Rotation: 0.4, Scale: [2]float32{1.5, 0.5}}
	s, c := float32(math.Sin(0.4)), float32(math.Cos(0.4))
	su, sv := float32(0.3)*1.5, float32(0.9)*0.5
	wu, wv := c*su+s*sv-0.2, -s*su+c*sv+0.7
	if u, v := apply(x, 0.3, 0.9); !near(u, wu) || !near(v, wv) {
		t.Errorf("T*R*S of (0.3, 0.9) = (%v, %v), want (%v, %v)", u, v, wu, wv)
	}
}

// UVTransform is what a renderer with one UV transform per material uses:
// exact when every textured slot agrees, the base colour's with a warning
// when they do not, and a warning for a second UV set.
func TestMaterialUVTransform(t *testing.T) {
	x := `{"KHR_texture_transform":{"offset":[0.25,0.5],"rotation":0.3,"scale":[2,3]}}`
	d, err := Parse(extFixture(t, `"extensionsUsed":["KHR_texture_transform"],`, `[
{"name":"same",
 "pbrMetallicRoughness":{"baseColorTexture":{"index":0,"extensions":`+x+`},
  "metallicRoughnessTexture":{"index":1,"extensions":`+x+`}},
 "normalTexture":{"index":2,"extensions":`+x+`}},
{"name":"mixed",
 "pbrMetallicRoughness":{"baseColorTexture":{"index":0,"extensions":`+x+`}},
 "normalTexture":{"index":2,"extensions":{"KHR_texture_transform":{"scale":[8,8]}}},
 "emissiveTexture":{"index":0}},
{"name":"second set",
 "pbrMetallicRoughness":{"baseColorTexture":{"index":0}},
 "occlusionTexture":{"index":0,"texCoord":1}},
{"name":"override",
 "pbrMetallicRoughness":{"baseColorTexture":{"index":0,"extensions":{"KHR_texture_transform":{"offset":[0.5,0],"texCoord":2}}}}},
{"name":"plain","pbrMetallicRoughness":{"baseColorTexture":{"index":0}},"normalTexture":{"index":2}},
{"name":"untextured","pbrMetallicRoughness":{"baseColorFactor":[1,0,0,1]}},
{"name":"normal only","normalTexture":{"index":2,"extensions":`+x+`}}
]`), nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := TextureTransform{Offset: [2]float32{0.25, 0.5}, Rotation: 0.3, Scale: [2]float32{2, 3}}

	if xf, warn := d.Materials[0].UVTransform(); xf != want || warn != "" {
		t.Errorf("same on every slot: %+v, warning %q; want the transform and no warning", xf, warn)
	}
	xf, warn := d.Materials[1].UVTransform()
	if xf != want {
		t.Errorf("mixed: %+v, want the base colour slot's %+v", xf, want)
	}
	if !strings.Contains(warn, "normal") || !strings.Contains(warn, "emissive") || strings.Contains(warn, "TEXCOORD") {
		t.Errorf("mixed: warning %q, want one naming the normal and emissive maps", warn)
	}
	if xf, warn := d.Materials[2].UVTransform(); !xf.IsIdentity() || !strings.Contains(warn, "occlusion (TEXCOORD_1)") {
		t.Errorf("second UV set: %+v, warning %q; want the identity and a warning naming occlusion's set", xf, warn)
	}
	if xf, warn := d.Materials[3].UVTransform(); xf.Offset != [2]float32{0.5, 0} || !strings.Contains(warn, "base colour (TEXCOORD_2)") {
		t.Errorf("texCoord override: %+v, warning %q; want the offset and a warning naming the set", xf, warn)
	}
	for _, i := range []int{4, 5} {
		if xf, warn := d.Materials[i].UVTransform(); !xf.IsIdentity() || warn != "" {
			t.Errorf("%s: %+v, warning %q; want the identity and no warning", d.Materials[i].Name, xf, warn)
		}
	}
	if xf, warn := d.Materials[6].UVTransform(); xf != want || warn != "" {
		t.Errorf("normal map only: %+v, warning %q; want its transform (the first textured slot's)", xf, warn)
	}
}
