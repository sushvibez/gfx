// Package gltf loads glTF 2.0 assets (.glb binary and .gltf JSON) into
// renderer-agnostic CPU data: indexed triangle primitives, materials with
// decoded base-color images, and the node hierarchy with local transforms.
// The render package turns a Document into GPU meshes; this package only
// parses.
//
// Scope: triangle primitives with position/normal/texcoord/tangent
// attributes and uint16/uint32 indices, the metallic-roughness material
// with its maps (PNG/JPEG), node TRS or matrix transforms, skins (skin.go)
// and keyframed TRS animations (anim.go). Morph targets, cameras, lights
// and sparse accessors are not read. Vertex and animation data may be float
// or integer (KHR_mesh_quantization, normalized or not); floats converts.
//
// An asset is untrusted input: every index and byte range it names is
// checked before use, and a malformed one is an error from Parse.
package gltf

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"strings"

	"github.com/sushvibez/gfx/core"
)

// Document is a parsed asset.
type Document struct {
	Meshes     []Mesh
	Materials  []Material
	Nodes      []Node
	Roots      []int // root node indices of the default scene
	Animations []Animation
	Skins      []Skin

	Asset Asset
	// SceneName and SceneExtras describe the default scene.
	SceneName   string
	SceneExtras json.RawMessage
	// Extras is the document's top-level extras.
	Extras json.RawMessage
}

// Asset is the glTF asset header.
type Asset struct {
	Generator string
	Version   string
	Copyright string
	Extras    json.RawMessage
}

// Mesh is a named group of primitives.
type Mesh struct {
	Name       string
	Primitives []Primitive
	Extras     json.RawMessage // the mesh's extras, verbatim (nil if none)
}

// Primitive is one indexed triangle list.
type Primitive struct {
	Positions []core.Vec3
	Normals   []core.Vec3  // empty if the asset has none
	UVs       []core.Vec2  // empty if the asset has none
	Tangents  []core.Vec4  // TANGENT (xyz + handedness in w), empty if the asset has none
	Joints    [][4]uint16  // JOINTS_0, empty when unskinned
	Weights   [][4]float32 // WEIGHTS_0, normalized quads
	Indices   []uint32
	Material  int // -1 if none
}

// Material is the glTF metallic-roughness material: the factors and the
// decoded textures. Every image is nil when the material has none (or the
// texture could not be decoded). An image the file uses more than once is
// decoded once: every material and slot that reads it holds the same
// pointer (an ORM map is MetallicRoughnessImage == OcclusionImage), so the
// pixels are shared and read-only.
type Material struct {
	Name      string
	BaseColor [4]float32  // factor (defaults to 1,1,1,1)
	Image     *image.RGBA // decoded base color texture, nil if none
	Metallic  float32
	Roughness float32

	// NormalImage is the tangent-space normal map (glTF: OpenGL +Y
	// convention, the one render.Material expects) and NormalScale its
	// strength (default 1).
	NormalImage *image.RGBA
	NormalScale float32
	// MetallicRoughnessImage packs roughness in G and metallic in B, the
	// same layout as render.Material's ARM. OcclusionImage carries
	// ambient occlusion in R — often the very same image (an ORM map).
	MetallicRoughnessImage *image.RGBA
	OcclusionImage         *image.RGBA
	OcclusionStrength      float32 // default 1
	// EmissiveImage is sRGB-encoded emission; EmissiveFactor scales it
	// (glTF's default is 0,0,0: a texture without a factor emits nothing).
	EmissiveImage  *image.RGBA
	EmissiveFactor [3]float32
	// EmissiveStrength is KHR_materials_emissive_strength: a scalar on
	// EmissiveFactor, 1 without the extension. The emitted radiance is
	// texture * EmissiveFactor * EmissiveStrength, and a strength above 1
	// is how a file says "brighter than white". Zero reads as 1, for a
	// Material built by hand: a file whose strength is 0 (or negative)
	// parses to an EmissiveFactor of 0,0,0 and a strength of 1.
	EmissiveStrength float32

	// Textures is what each texture slot says about its coordinates: the
	// UV set it reads and its KHR_texture_transform. Index it by the Slot
	// constants. A slot the material does not use is the zero value.
	Textures [SlotCount]TextureInfo

	DoubleSided bool
	AlphaMode   string  // "OPAQUE" (default), "MASK" or "BLEND"
	AlphaCutoff float32 // MASK threshold (default 0.5)
	Extras      json.RawMessage
}

// The texture slots of a Material, the indices of Material.Textures.
const (
	SlotBaseColor = iota
	SlotMetallicRoughness
	SlotNormal
	SlotOcclusion
	SlotEmissive
	SlotCount
)

var slotNames = [SlotCount]string{"base colour", "metallic-roughness", "normal", "occlusion", "emissive"}

// TextureInfo is one texture slot's coordinate source.
type TextureInfo struct {
	// Used is set when the material names a texture in this slot (whether
	// or not its image could be decoded).
	Used bool
	// TexCoord is the UV set the slot reads (TEXCOORD_n): the slot's own
	// texCoord, or the one KHR_texture_transform puts in its place. Only
	// set 0 is loaded (Primitive.UVs).
	TexCoord int
	// HasTransform is set when the slot carries KHR_texture_transform, and
	// Transform is then what it says; without one Transform is the identity.
	HasTransform bool
	Transform    TextureTransform
}

// TextureTransform is KHR_texture_transform: uv' = T(Offset) * R(Rotation) *
// S(Scale) * uv, about the UV origin (glTF's: the image's top left, v down).
type TextureTransform struct {
	Offset   [2]float32
	Rotation float32    // radians; see Matrix for the direction
	Scale    [2]float32 // 1,1 when the file gives none
}

// IdentityTransform is the transform of a slot without the extension.
func IdentityTransform() TextureTransform {
	return TextureTransform{Scale: [2]float32{1, 1}}
}

// Matrix is the transform as the 3x2 matrix translation * rotation * scale,
// by columns:
//
//	u' = m[0]*u + m[2]*v + m[4]
//	v' = m[1]*u + m[3]*v + m[5]
//
// with (c, s the cosine and sine of Rotation)
//
//	m = [ c*Sx, -s*Sx,  s*Sy, c*Sy,  Ox, Oy ]
//
// that is u' = c*Sx*u + s*Sy*v + Ox and v' = -s*Sx*u + c*Sy*v + Oy: the UVs
// turn counter-clockwise as seen with v pointing down (the extension's
// wording), so the image turns clockwise on the surface. It is the rotation
// three.js (Matrix3.setUvTransform) and the Khronos sample viewer build.
func (t TextureTransform) Matrix() [6]float32 {
	s, c := math.Sincos(float64(t.Rotation))
	sn, cs := float32(s), float32(c)
	return [6]float32{
		cs * t.Scale[0], -sn * t.Scale[0],
		sn * t.Scale[1], cs * t.Scale[1],
		t.Offset[0], t.Offset[1],
	}
}

// IsIdentity reports whether the transform leaves every UV where it was.
func (t TextureTransform) IsIdentity() bool {
	return sameMatrix(t.Matrix(), [6]float32{1, 0, 0, 1, 0, 0})
}

func sameMatrix(a, b [6]float32) bool {
	for i := range a {
		if d := a[i] - b[i]; d > 1e-6 || d < -1e-6 {
			return false
		}
	}
	return true
}

// slotImage is the decoded image of a slot, nil when it has none.
func (m *Material) slotImage(slot int) *image.RGBA {
	switch slot {
	case SlotBaseColor:
		return m.Image
	case SlotMetallicRoughness:
		return m.MetallicRoughnessImage
	case SlotNormal:
		return m.NormalImage
	case SlotOcclusion:
		return m.OcclusionImage
	case SlotEmissive:
		return m.EmissiveImage
	}
	return nil
}

// UVTransform reduces the slots' texture transforms to the one a renderer
// with a single UV transform per material applies to every map: the base
// colour slot's (the first textured slot's when there is no base colour
// texture). Only slots with a decoded image count. warning is empty when
// that is exact, and otherwise says what is lost: slots whose transform
// differs from the one returned, and slots that ask for a UV set other than
// TEXCOORD_0 (which is what they are sampled with).
func (m *Material) UVTransform() (xf TextureTransform, warning string) {
	xf = IdentityTransform()
	ref := -1
	for slot := 0; slot < SlotCount; slot++ {
		if m.slotImage(slot) != nil {
			ref = slot
			break
		}
	}
	if ref < 0 {
		return xf, ""
	}
	if m.Textures[ref].HasTransform {
		xf = m.Textures[ref].Transform
	}
	var differ, sets []string
	want := xf.Matrix()
	for slot := 0; slot < SlotCount; slot++ {
		if m.slotImage(slot) == nil {
			continue
		}
		ti := m.Textures[slot]
		got := [6]float32{1, 0, 0, 1, 0, 0}
		if ti.HasTransform {
			got = ti.Transform.Matrix()
		}
		if !sameMatrix(got, want) {
			differ = append(differ, slotNames[slot])
		}
		if ti.TexCoord != 0 {
			sets = append(sets, fmt.Sprintf("%s (TEXCOORD_%d)", slotNames[slot], ti.TexCoord))
		}
	}
	var parts []string
	if len(differ) > 0 {
		parts = append(parts, fmt.Sprintf("the %s texture's transform is applied to every map, and the %s map has a different one",
			slotNames[ref], strings.Join(differ, ", ")))
	}
	if len(sets) > 0 {
		parts = append(parts, "only TEXCOORD_0 is loaded, and it is what these maps are sampled with: "+strings.Join(sets, ", "))
	}
	return xf, strings.Join(parts, "; ")
}

// Node mirrors the glTF node hierarchy. Local is the composed matrix; the
// decomposed pose (T/R/S, HasTRS) is retained for animation — channels write
// it and RecomputeLocal refreshes Local. Matrix-only nodes have HasTRS false
// until an animation adopts them.
type Node struct {
	Name     string
	Mesh     int // -1 if none
	Skin     int // -1 if none (index into Document.Skins)
	Children []int
	Local    core.Mat4
	// Extras is the node's application metadata (glTF "extras", which
	// Blender fills from custom properties), verbatim JSON; nil if none.
	Extras json.RawMessage

	T      core.Vec3
	R      core.Quat
	S      core.Vec3
	HasTRS bool
}

// RecomputeLocal rebuilds Local from the decomposed pose.
func (n *Node) RecomputeLocal() {
	if !n.HasTRS {
		return
	}
	m := core.Mat4Scale(n.S)
	m = n.R.Mat4().Mul(m)
	n.Local = core.Mat4Translate(n.T).Mul(m)
}

// ---- raw JSON schema (the subset we read) ----

type jsonDoc struct {
	ExtensionsRequired []string `json:"extensionsRequired"`

	Scene *int `json:"scene"`
	Asset struct {
		Generator string          `json:"generator"`
		Version   string          `json:"version"`
		Copyright string          `json:"copyright"`
		Extras    json.RawMessage `json:"extras"`
	} `json:"asset"`
	Extras json.RawMessage `json:"extras"`
	Scenes []struct {
		Name   string          `json:"name"`
		Nodes  []int           `json:"nodes"`
		Extras json.RawMessage `json:"extras"`
	} `json:"scenes"`
	Nodes []struct {
		Name        string          `json:"name"`
		Extras      json.RawMessage `json:"extras"`
		Mesh        *int            `json:"mesh"`
		Skin        *int            `json:"skin"`
		Children    []int           `json:"children"`
		Matrix      *[16]float32    `json:"matrix"`
		Translation *[3]float32     `json:"translation"`
		Rotation    *[4]float32     `json:"rotation"`
		Scale       *[3]float32     `json:"scale"`
		Extensions  struct {
			Instancing *struct{} `json:"EXT_mesh_gpu_instancing"`
		} `json:"extensions"`
	} `json:"nodes"`
	Animations []struct {
		Name     string `json:"name"`
		Channels []struct {
			Sampler int `json:"sampler"`
			Target  struct {
				Node int    `json:"node"`
				Path string `json:"path"`
			} `json:"target"`
		} `json:"channels"`
		Samplers []struct {
			Input         int    `json:"input"`
			Output        int    `json:"output"`
			Interpolation string `json:"interpolation"`
		} `json:"samplers"`
	} `json:"animations"`
	Skins []struct {
		Joints              []int  `json:"joints"`
		InverseBindMatrices *int   `json:"inverseBindMatrices"`
		Skeleton            *int   `json:"skeleton"`
		Name                string `json:"name"`
	} `json:"skins"`
	Meshes []struct {
		Name       string          `json:"name"`
		Extras     json.RawMessage `json:"extras"`
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    *int           `json:"indices"`
			Material   *int           `json:"material"`
			Mode       *int           `json:"mode"`
			Targets    []struct{}     `json:"targets"`
		} `json:"primitives"`
	} `json:"meshes"`
	Accessors []struct {
		BufferView    *int   `json:"bufferView"`
		ByteOffset    int    `json:"byteOffset"`
		ComponentType int    `json:"componentType"`
		Normalized    bool   `json:"normalized"`
		Count         int    `json:"count"`
		Type          string `json:"type"`

		Sparse *struct{} `json:"sparse"`
	} `json:"accessors"`
	BufferViews []struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
	Buffers []struct {
		ByteLength int    `json:"byteLength"`
		URI        string `json:"uri"`
	} `json:"buffers"`
	Materials []struct {
		Name        string          `json:"name"`
		Extras      json.RawMessage `json:"extras"`
		DoubleSided bool            `json:"doubleSided"`
		AlphaMode   string          `json:"alphaMode"`
		AlphaCutoff *float32        `json:"alphaCutoff"`
		PBR         *struct {
			BaseColorFactor          *[4]float32  `json:"baseColorFactor"`
			BaseColorTexture         *jsonTexture `json:"baseColorTexture"`
			MetallicFactor           *float32     `json:"metallicFactor"`
			RoughnessFactor          *float32     `json:"roughnessFactor"`
			MetallicRoughnessTexture *jsonTexture `json:"metallicRoughnessTexture"`
		} `json:"pbrMetallicRoughness"`
		NormalTexture    *jsonTexture `json:"normalTexture"`
		OcclusionTexture *jsonTexture `json:"occlusionTexture"`
		EmissiveTexture  *jsonTexture `json:"emissiveTexture"`
		EmissiveFactor   *[3]float32  `json:"emissiveFactor"`
		// KHR_materials_pbrSpecularGlossiness (deprecated but common in
		// older Sketchfab exports): its diffuse stands in for base colour.
		Extensions *struct {
			SpecGloss *struct {
				DiffuseFactor  *[4]float32  `json:"diffuseFactor"`
				DiffuseTexture *jsonTexture `json:"diffuseTexture"`
			} `json:"KHR_materials_pbrSpecularGlossiness"`
			EmissiveStrength *struct {
				Strength *float32 `json:"emissiveStrength"`
			} `json:"KHR_materials_emissive_strength"`
		} `json:"extensions"`
	} `json:"materials"`
	Textures []struct {
		Source *int `json:"source"`
	} `json:"textures"`
	Images []struct {
		URI        string `json:"uri"`
		BufferView *int   `json:"bufferView"`
	} `json:"images"`
}

// jsonTexture is a textureInfo (and normalTextureInfo, occlusionTextureInfo:
// Scale and Strength are theirs), with KHR_texture_transform.
type jsonTexture struct {
	Index      int      `json:"index"`
	TexCoord   int      `json:"texCoord"`
	Scale      *float32 `json:"scale"`
	Strength   *float32 `json:"strength"`
	Extensions *struct {
		Transform *struct {
			Offset   *[2]float32 `json:"offset"`
			Rotation float32     `json:"rotation"`
			Scale    *[2]float32 `json:"scale"`
			TexCoord *int        `json:"texCoord"`
		} `json:"KHR_texture_transform"`
	} `json:"extensions"`
}

// info is the slot's coordinate source: its UV set and transform.
func (t *jsonTexture) info() TextureInfo {
	ti := TextureInfo{Used: true, TexCoord: t.TexCoord, Transform: IdentityTransform()}
	if t.Extensions == nil || t.Extensions.Transform == nil {
		return ti
	}
	x := t.Extensions.Transform
	ti.HasTransform = true
	ti.Transform.Rotation = x.Rotation
	if x.Offset != nil {
		ti.Transform.Offset = *x.Offset
	}
	if x.Scale != nil {
		ti.Transform.Scale = *x.Scale
	}
	if x.TexCoord != nil {
		ti.TexCoord = *x.TexCoord // the extension's set replaces the slot's
	}
	return ti
}

const (
	compInt8   = 5120
	compUint8  = 5121
	compInt16  = 5122
	compUint16 = 5123
	compUint32 = 5125
	compFloat  = 5126
)

// Parse loads a .glb or .gltf asset. resolve fetches external resources
// (.bin buffers, image files) referenced by URI; pass nil for
// self-contained .glb files.
func Parse(data []byte, resolve func(uri string) ([]byte, error)) (*Document, error) {
	p, err := open(data, resolve, false)
	if err != nil {
		return nil, err
	}
	return p.document()
}

// open reads an asset's JSON and its buffers. careful is for one from outside:
// it gives up with ErrLarge or ErrCompressed where that is the reason.
func open(data []byte, resolve func(uri string) ([]byte, error), careful bool) (*parser, error) {
	var jsonBytes, bin []byte
	if len(data) >= 12 && string(data[:4]) == "glTF" {
		var err error
		jsonBytes, bin, err = parseGLB(data)
		if err != nil {
			return nil, err
		}
	} else {
		jsonBytes = data
	}

	// A few bytes of JSON can ask for much more memory.
	if careful && (bytes.Count(jsonBytes, []byte{'{'}) > maxObjects || bytes.Count(jsonBytes, []byte{','}) > maxValues) {
		return nil, ErrLarge
	}
	var j jsonDoc
	if err := json.Unmarshal(jsonBytes, &j); err != nil {
		return nil, fmt.Errorf("gltf: %w", err)
	}
	if careful {
		for _, name := range j.ExtensionsRequired {
			if name == "KHR_draco_mesh_compression" || strings.HasSuffix(name, "_meshopt_compression") {
				return nil, ErrCompressed
			}
		}
	}

	// Load buffers: index 0 may be the GLB BIN chunk; others via resolve.
	buffers := make([][]byte, len(j.Buffers))
	for i, b := range j.Buffers {
		switch {
		case b.URI == "" && i == 0 && bin != nil:
			buffers[i] = bin
		case strings.HasPrefix(b.URI, "data:"):
			// Embedded base64 buffer ("data:application/octet-stream;base64,…"),
			// the form .gltf exporters use for self-contained files.
			comma := strings.IndexByte(b.URI, ',')
			if comma < 0 || !strings.Contains(b.URI[:comma], "base64") {
				return nil, fmt.Errorf("gltf: buffer %d: unsupported data: URI encoding", i)
			}
			d, err := base64.StdEncoding.DecodeString(b.URI[comma+1:])
			if err != nil {
				return nil, fmt.Errorf("gltf: buffer %d: %w", i, err)
			}
			buffers[i] = d
		case b.URI != "":
			if resolve == nil {
				return nil, fmt.Errorf("gltf: buffer %d needs external %q but no resolver given", i, b.URI)
			}
			d, err := resolve(b.URI)
			if err != nil {
				return nil, fmt.Errorf("gltf: buffer %q: %w", b.URI, err)
			}
			buffers[i] = d
		default:
			return nil, fmt.Errorf("gltf: buffer %d has no source", i)
		}
	}

	return &parser{j: &j, buffers: buffers, resolve: resolve}, nil
}

func parseGLB(data []byte) (jsonChunk, binChunk []byte, err error) {
	if binary.LittleEndian.Uint32(data[4:]) != 2 {
		return nil, nil, fmt.Errorf("gltf: unsupported GLB version")
	}
	off := 12
	for off+8 <= len(data) {
		clen := int(binary.LittleEndian.Uint32(data[off:]))
		ctype := string(data[off+4 : off+8])
		off += 8
		if clen < 0 || clen > len(data)-off {
			return nil, nil, fmt.Errorf("gltf: truncated GLB chunk")
		}
		switch ctype {
		case "JSON":
			jsonChunk = data[off : off+clen]
		case "BIN\x00":
			binChunk = data[off : off+clen]
		}
		off += clen
	}
	if jsonChunk == nil {
		return nil, nil, fmt.Errorf("gltf: GLB has no JSON chunk")
	}
	return jsonChunk, binChunk, nil
}

type parser struct {
	j       *jsonDoc
	buffers [][]byte
	resolve func(string) ([]byte, error)
	// images holds each glTF image's decode (or its failure), by image
	// index, so an image read by several textures, materials or slots is
	// decoded once and every reference gets the same pointer.
	images map[int]decodedImage
}

type decodedImage struct {
	rgba *image.RGBA
	err  error
}

// viewBytes returns the bytes of buffer view i, with the view's range
// checked against its buffer.
func (p *parser) viewBytes(i int) (data []byte, stride int, err error) {
	if i < 0 || i >= len(p.j.BufferViews) {
		return nil, 0, fmt.Errorf("gltf: buffer view %d out of range", i)
	}
	bv := p.j.BufferViews[i]
	if bv.Buffer < 0 || bv.Buffer >= len(p.buffers) {
		return nil, 0, fmt.Errorf("gltf: buffer view %d: buffer %d out of range", i, bv.Buffer)
	}
	buf := p.buffers[bv.Buffer]
	// Compared by subtraction, so a huge offset or length cannot wrap.
	if bv.ByteOffset < 0 || bv.ByteLength < 0 || bv.ByteStride < 0 ||
		bv.ByteOffset > len(buf) || bv.ByteLength > len(buf)-bv.ByteOffset {
		return nil, 0, fmt.Errorf("gltf: buffer view %d overruns buffer %d", i, bv.Buffer)
	}
	return buf[bv.ByteOffset : bv.ByteOffset+bv.ByteLength], bv.ByteStride, nil
}

// accessor returns the raw bytes of accessor i plus its element stride.
// Element e starts at e*stride and the bytes hold count whole elements, so
// readers index without further checks.
func (p *parser) accessor(i int) (data []byte, stride, count, compType int, typ string, err error) {
	fail := func(format string, args ...any) ([]byte, int, int, int, string, error) {
		return nil, 0, 0, 0, "", fmt.Errorf("gltf: accessor %d: %s", i, fmt.Sprintf(format, args...))
	}
	if i < 0 || i >= len(p.j.Accessors) {
		return nil, 0, 0, 0, "", fmt.Errorf("gltf: accessor %d out of range", i)
	}
	a := p.j.Accessors[i]
	if a.BufferView == nil {
		return nil, 0, 0, 0, "", fmt.Errorf("gltf: sparse accessors not supported")
	}
	view, stride, err := p.viewBytes(*a.BufferView)
	if err != nil {
		return fail("%v", err)
	}
	elem := componentSize(a.ComponentType) * typeComponents(a.Type)
	if elem == 0 {
		return fail("unsupported type %s/%d", a.Type, a.ComponentType)
	}
	if stride == 0 {
		stride = elem
	}
	if a.Count < 0 || a.ByteOffset < 0 || a.ByteOffset > len(view) {
		return fail("count %d at offset %d is outside its buffer view", a.Count, a.ByteOffset)
	}
	if a.Count == 0 {
		return nil, stride, 0, a.ComponentType, a.Type, nil
	}
	// The last element needs elem bytes, the ones before it a stride each;
	// divided rather than multiplied, so a huge count cannot wrap.
	room := len(view) - a.ByteOffset
	if room < elem || a.Count-1 > (room-elem)/stride {
		return fail("%d elements overrun its buffer view", a.Count)
	}
	end := a.ByteOffset + (a.Count-1)*stride + elem
	return view[a.ByteOffset:end], stride, a.Count, a.ComponentType, a.Type, nil
}

// componentSize is the byte size of a glTF component type, 0 for one the
// format does not define.
func componentSize(t int) int {
	switch t {
	case compInt8, compUint8:
		return 1
	case compInt16, compUint16:
		return 2
	case compUint32, compFloat:
		return 4
	}
	return 0
}

// typeComponents is the component count of a glTF accessor type, 0 for
// one the format does not define.
func typeComponents(t string) int {
	switch t {
	case "SCALAR":
		return 1
	case "VEC2":
		return 2
	case "VEC3":
		return 3
	case "VEC4", "MAT2":
		return 4
	case "MAT3":
		return 9
	case "MAT4":
		return 16
	}
	return 0
}

// floats reads an accessor of comps components per element as float32.
// Float data is taken as it is. Integer data (KHR_mesh_quantization, and
// the core format's normalized weights, colours and rotations) converts by
// the format's rule: a normalized component maps onto 0..1 or -1..1, any
// other keeps its integer value, which the node's transform then scales.
func (p *parser) floats(i, comps int) ([]float32, error) {
	data, stride, count, ct, typ, err := p.accessor(i)
	if err != nil {
		return nil, err
	}
	if typeComponents(typ) != comps {
		return nil, fmt.Errorf("gltf: accessor %d: want %d components, got type %s", i, comps, typ)
	}
	norm := p.j.Accessors[i].Normalized
	out := make([]float32, count*comps)
	switch ct {
	case compFloat:
		for e := range count {
			base := e * stride
			for c := range comps {
				out[e*comps+c] = math.Float32frombits(binary.LittleEndian.Uint32(data[base+c*4:]))
			}
		}
	case compInt8:
		for e := range count {
			for c := range comps {
				v := float32(int8(data[e*stride+c]))
				if norm {
					v = max(v/127, -1)
				}
				out[e*comps+c] = v
			}
		}
	case compUint8:
		for e := range count {
			for c := range comps {
				v := float32(data[e*stride+c])
				if norm {
					v /= 255
				}
				out[e*comps+c] = v
			}
		}
	case compInt16:
		for e := range count {
			for c := range comps {
				v := float32(int16(binary.LittleEndian.Uint16(data[e*stride+c*2:])))
				if norm {
					v = max(v/32767, -1)
				}
				out[e*comps+c] = v
			}
		}
	case compUint16:
		for e := range count {
			for c := range comps {
				v := float32(binary.LittleEndian.Uint16(data[e*stride+c*2:]))
				if norm {
					v /= 65535
				}
				out[e*comps+c] = v
			}
		}
	default:
		return nil, fmt.Errorf("gltf: accessor %d: component type %d cannot be read as floats", i, ct)
	}
	return out, nil
}

func (p *parser) indices(i int) ([]uint32, error) {
	data, stride, count, ct, _, err := p.accessor(i)
	if err != nil {
		return nil, err
	}
	out := make([]uint32, count)
	for e := range count {
		base := e * stride
		switch ct {
		case compUint8:
			out[e] = uint32(data[base])
		case compUint16:
			out[e] = uint32(binary.LittleEndian.Uint16(data[base:]))
		case compUint32:
			out[e] = binary.LittleEndian.Uint32(data[base:])
		default:
			return nil, fmt.Errorf("gltf: unsupported index component type %d", ct)
		}
	}
	return out, nil
}

func (p *parser) document() (*Document, error) {
	doc := &Document{}

	for mi, m := range p.j.Meshes {
		mesh := Mesh{Name: m.Name, Extras: m.Extras}
		for pi, prim := range m.Primitives {
			if prim.Mode != nil && *prim.Mode != 4 {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d: only triangles supported", mi, pi)
			}
			out := Primitive{Material: -1}
			if prim.Material != nil {
				out.Material = *prim.Material
			}
			posIdx, ok := prim.Attributes["POSITION"]
			if !ok {
				return nil, fmt.Errorf("gltf: mesh %d primitive %d has no POSITION", mi, pi)
			}
			pos, err := p.floats(posIdx, 3)
			if err != nil {
				return nil, err
			}
			out.Positions = vec3s(pos)
			if ni, ok := prim.Attributes["NORMAL"]; ok {
				n, err := p.floats(ni, 3)
				if err != nil {
					return nil, err
				}
				out.Normals = vec3s(n)
			}
			if ti, ok := prim.Attributes["TEXCOORD_0"]; ok {
				uv, err := p.floats(ti, 2)
				if err != nil {
					return nil, err
				}
				out.UVs = make([]core.Vec2, len(uv)/2)
				for k := range out.UVs {
					out.UVs[k] = core.V2(uv[k*2], uv[k*2+1])
				}
			}
			if ti, ok := prim.Attributes["TANGENT"]; ok {
				tn, err := p.floats(ti, 4)
				if err != nil {
					return nil, err
				}
				out.Tangents = make([]core.Vec4, len(tn)/4)
				for k := range out.Tangents {
					out.Tangents[k] = core.Vec4{X: tn[k*4], Y: tn[k*4+1], Z: tn[k*4+2], W: tn[k*4+3]}
				}
			}
			if ji, ok := prim.Attributes["JOINTS_0"]; ok {
				j, err := p.joints4(ji)
				if err != nil {
					return nil, err
				}
				out.Joints = j
			}
			if wi, ok := prim.Attributes["WEIGHTS_0"]; ok {
				w, err := p.weights4(wi)
				if err != nil {
					return nil, err
				}
				out.Weights = w
			}
			if prim.Indices != nil {
				idx, err := p.indices(*prim.Indices)
				if err != nil {
					return nil, err
				}
				out.Indices = idx
			} else {
				out.Indices = make([]uint32, len(out.Positions))
				for k := range out.Indices {
					out.Indices[k] = uint32(k)
				}
			}
			mesh.Primitives = append(mesh.Primitives, out)
		}
		doc.Meshes = append(doc.Meshes, mesh)
	}

	for _, m := range p.j.Materials {
		mat := Material{Name: m.Name, BaseColor: [4]float32{1, 1, 1, 1}, Metallic: 1, Roughness: 1, NormalScale: 1, OcclusionStrength: 1, EmissiveStrength: 1,
			DoubleSided: m.DoubleSided, AlphaMode: m.AlphaMode, AlphaCutoff: 0.5, Extras: m.Extras}
		if mat.AlphaMode == "" {
			mat.AlphaMode = "OPAQUE"
		}
		if m.AlphaCutoff != nil {
			mat.AlphaCutoff = *m.AlphaCutoff
		}
		if m.PBR != nil {
			if m.PBR.BaseColorFactor != nil {
				mat.BaseColor = *m.PBR.BaseColorFactor
			}
			if m.PBR.MetallicFactor != nil {
				mat.Metallic = *m.PBR.MetallicFactor
			}
			if m.PBR.RoughnessFactor != nil {
				mat.Roughness = *m.PBR.RoughnessFactor
			}
			if m.PBR.BaseColorTexture != nil {
				// A texture we cannot decode (a source only in an extension
				// such as EXT_texture_webp, or an unsupported codec) leaves
				// the material with its base-colour factor rather than
				// failing the whole asset.
				if img, err := p.textureImage(m.PBR.BaseColorTexture.Index); err == nil {
					mat.Image = img
				}
				mat.Textures[SlotBaseColor] = m.PBR.BaseColorTexture.info()
			}
			if m.PBR.MetallicRoughnessTexture != nil {
				if img, err := p.textureImage(m.PBR.MetallicRoughnessTexture.Index); err == nil {
					mat.MetallicRoughnessImage = img
				}
				mat.Textures[SlotMetallicRoughness] = m.PBR.MetallicRoughnessTexture.info()
			}
		}
		if m.NormalTexture != nil {
			if img, err := p.textureImage(m.NormalTexture.Index); err == nil {
				mat.NormalImage = img
			}
			mat.Textures[SlotNormal] = m.NormalTexture.info()
			if m.NormalTexture.Scale != nil {
				mat.NormalScale = *m.NormalTexture.Scale
			}
		}
		if m.OcclusionTexture != nil {
			if img, err := p.textureImage(m.OcclusionTexture.Index); err == nil {
				mat.OcclusionImage = img
			}
			mat.Textures[SlotOcclusion] = m.OcclusionTexture.info()
			if m.OcclusionTexture.Strength != nil {
				mat.OcclusionStrength = *m.OcclusionTexture.Strength
			}
		}
		if m.EmissiveTexture != nil {
			if img, err := p.textureImage(m.EmissiveTexture.Index); err == nil {
				mat.EmissiveImage = img
			}
			mat.Textures[SlotEmissive] = m.EmissiveTexture.info()
		}
		if m.EmissiveFactor != nil {
			mat.EmissiveFactor = *m.EmissiveFactor
		}
		if x := m.Extensions; x != nil && x.EmissiveStrength != nil && x.EmissiveStrength.Strength != nil {
			if s := *x.EmissiveStrength.Strength; s > 0 {
				mat.EmissiveStrength = s
			} else {
				mat.EmissiveFactor = [3]float32{} // emits nothing
			}
		}
		if m.PBR == nil && m.Extensions != nil && m.Extensions.SpecGloss != nil {
			sg := m.Extensions.SpecGloss
			if sg.DiffuseFactor != nil {
				mat.BaseColor = *sg.DiffuseFactor
			}
			if sg.DiffuseTexture != nil {
				if img, err := p.textureImage(sg.DiffuseTexture.Index); err == nil {
					mat.Image = img
				}
				mat.Textures[SlotBaseColor] = sg.DiffuseTexture.info()
			}
			mat.Metallic, mat.Roughness = 0, 0.6
		}
		doc.Materials = append(doc.Materials, mat)
	}

	if err := p.nodes(doc); err != nil {
		return nil, err
	}
	a := p.j.Asset
	doc.Asset = Asset{Generator: a.Generator, Version: a.Version, Copyright: a.Copyright, Extras: a.Extras}
	doc.Extras = p.j.Extras
	var err error
	if doc.Animations, err = p.parseAnimations(); err != nil {
		return nil, err
	}
	if doc.Skins, err = p.parseSkins(); err != nil {
		return nil, err
	}
	return doc, nil
}

// nodes reads the nodes and the scene that shows, and checks their
// hierarchy.
func (p *parser) nodes(doc *Document) error {
	for _, n := range p.j.Nodes {
		node := Node{Name: n.Name, Mesh: -1, Skin: -1, Children: n.Children, Local: nodeMatrix(n.Matrix, n.Translation, n.Rotation, n.Scale), Extras: n.Extras}
		if n.Mesh != nil {
			node.Mesh = *n.Mesh
		}
		if n.Skin != nil {
			node.Skin = *n.Skin
		}
		// Retain the decomposed pose for animation (matrix-only nodes stay
		// HasTRS=false until a channel adopts them).
		if n.Matrix == nil {
			node.T, node.R, node.S, node.HasTRS = core.Vec3{}, core.QuatIdentity(), core.V3(1, 1, 1), true
			if n.Translation != nil {
				node.T = core.V3(n.Translation[0], n.Translation[1], n.Translation[2])
			}
			if n.Rotation != nil {
				node.R = core.Quat{X: n.Rotation[0], Y: n.Rotation[1], Z: n.Rotation[2], W: n.Rotation[3]}
			}
			if n.Scale != nil {
				node.S = core.V3(n.Scale[0], n.Scale[1], n.Scale[2])
			}
		}
		doc.Nodes = append(doc.Nodes, node)
	}

	sceneIdx := 0
	if p.j.Scene != nil {
		sceneIdx = *p.j.Scene
	}
	// A scene the file names must exist. A file that names none uses its
	// first, and one with no scenes at all has no roots (a library of
	// meshes, which glTF allows).
	if p.j.Scene != nil && (sceneIdx < 0 || sceneIdx >= len(p.j.Scenes)) {
		return fmt.Errorf("gltf: scene %d out of range (%d scenes)", sceneIdx, len(p.j.Scenes))
	}
	if sceneIdx < len(p.j.Scenes) {
		sc := p.j.Scenes[sceneIdx]
		doc.Roots = sc.Nodes
		doc.SceneName, doc.SceneExtras = sc.Name, sc.Extras
	}
	return doc.CheckHierarchy()
}

func vec3s(f []float32) []core.Vec3 {
	out := make([]core.Vec3, len(f)/3)
	for i := range out {
		out[i] = core.V3(f[i*3], f[i*3+1], f[i*3+2])
	}
	return out
}

func nodeMatrix(m *[16]float32, t *[3]float32, r *[4]float32, s *[3]float32) core.Mat4 {
	if m != nil {
		return core.Mat4(*m) // glTF matrices are column-major, like ours
	}
	out := core.Mat4Identity()
	if s != nil {
		out = core.Mat4Scale(core.V3(s[0], s[1], s[2]))
	}
	if r != nil {
		q := core.Quat{X: r[0], Y: r[1], Z: r[2], W: r[3]}
		out = q.Mat4().Mul(out)
	}
	if t != nil {
		out = core.Mat4Translate(core.V3(t[0], t[1], t[2])).Mul(out)
	}
	return out
}

// textureImage returns the decoded image behind a texture. Textures that
// read the same image share one decode and one *image.RGBA: the renderer
// uploads by pointer, and recognises an ORM map (metallic-roughness and
// occlusion in one image) by it. The pixels are therefore shared between
// materials and must be treated as read-only.
func (p *parser) textureImage(texIdx int) (*image.RGBA, error) {
	if texIdx < 0 || texIdx >= len(p.j.Textures) || p.j.Textures[texIdx].Source == nil {
		return nil, fmt.Errorf("gltf: texture %d has no source", texIdx)
	}
	src := *p.j.Textures[texIdx].Source
	if src < 0 || src >= len(p.j.Images) {
		return nil, fmt.Errorf("gltf: texture %d: image %d out of range", texIdx, src)
	}
	if d, ok := p.images[src]; ok {
		return d.rgba, d.err
	}
	rgba, err := p.decodeImage(src)
	if p.images == nil {
		p.images = map[int]decodedImage{}
	}
	p.images[src] = decodedImage{rgba, err}
	return rgba, err
}

// decodeImage reads and decodes image src (in range) to RGBA.
func (p *parser) decodeImage(src int) (*image.RGBA, error) {
	img := p.j.Images[src]
	var raw []byte
	switch {
	case img.BufferView != nil:
		view, _, err := p.viewBytes(*img.BufferView)
		if err != nil {
			return nil, err
		}
		raw = view
	case img.URI != "":
		if p.resolve == nil {
			return nil, fmt.Errorf("gltf: image %q needs a resolver", img.URI)
		}
		d, err := p.resolve(img.URI)
		if err != nil {
			return nil, err
		}
		raw = d
	default:
		return nil, fmt.Errorf("gltf: image has no source")
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("gltf: decoding image: %w", err)
	}
	rgba := image.NewRGBA(decoded.Bounds())
	draw.Draw(rgba, rgba.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
	return rgba, nil
}
