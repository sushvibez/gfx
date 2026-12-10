package gltf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// packGLB wraps a JSON document and its binary chunk as a .glb.
func packGLB(doc string, bin []byte) []byte {
	for len(doc)%4 != 0 {
		doc += " "
	}
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	var glb bytes.Buffer
	w32 := func(v uint32) { binary.Write(&glb, binary.LittleEndian, v) }
	glb.WriteString("glTF")
	w32(2)
	w32(uint32(12 + 8 + len(doc) + 8 + len(bin)))
	w32(uint32(len(doc)))
	glb.WriteString("JSON")
	glb.WriteString(doc)
	w32(uint32(len(bin)))
	glb.WriteString("BIN\x00")
	glb.Write(bin)
	return glb.Bytes()
}

// A quantized file (KHR_mesh_quantization, what gltfpack writes by
// default) keeps positions as plain uint16 scaled by the node, normals as
// normalized int8, UVs as normalized uint16 and indices as uint8, in
// buffer views with a stride wider than the element.
func TestParseQuantized(t *testing.T) {
	var bin bytes.Buffer
	le := binary.LittleEndian
	// positions: 3 x uint16 VEC3, stride 8, at 0
	for _, v := range [][3]uint16{{0, 0, 0}, {1000, 0, 0}, {0, 500, 65535}} {
		binary.Write(&bin, le, v)
		bin.Write([]byte{0xAA, 0xAA}) // padding the stride skips
	}
	// normals: 3 x int8 VEC3 normalized, stride 4, at 24
	for _, v := range [][3]int8{{0, 0, 127}, {-127, 0, 0}, {0, -128, 64}} {
		binary.Write(&bin, le, v)
		bin.WriteByte(0xAA)
	}
	// uvs: 3 x uint16 VEC2 normalized, at 36
	for _, v := range [][2]uint16{{0, 0}, {65535, 0}, {32768, 65535}} {
		binary.Write(&bin, le, v)
	}
	// indices: 3 x uint8, at 48
	bin.Write([]byte{0, 1, 2})

	doc := fmt.Sprintf(`{
"asset":{"version":"2.0"},
"extensionsUsed":["KHR_mesh_quantization"],
"extensionsRequired":["KHR_mesh_quantization"],
"scene":0,"scenes":[{"nodes":[0]}],
"nodes":[{"mesh":0,"scale":[0.001,0.001,0.001]}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3}]}],
"accessors":[
{"bufferView":0,"componentType":5123,"count":3,"type":"VEC3"},
{"bufferView":1,"componentType":5120,"normalized":true,"count":3,"type":"VEC3"},
{"bufferView":2,"componentType":5123,"normalized":true,"count":3,"type":"VEC2"},
{"bufferView":3,"componentType":5121,"count":3,"type":"SCALAR"}],
"bufferViews":[
{"buffer":0,"byteOffset":0,"byteLength":24,"byteStride":8},
{"buffer":0,"byteOffset":24,"byteLength":12,"byteStride":4},
{"buffer":0,"byteOffset":36,"byteLength":12},
{"buffer":0,"byteOffset":48,"byteLength":3}],
"buffers":[{"byteLength":%d}]
}`, bin.Len())

	d, err := Parse(packGLB(doc, bin.Bytes()), nil)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	p := d.Meshes[0].Primitives[0]
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }
	wantPos := []core.Vec3{{}, {X: 1000}, {Y: 500, Z: 65535}}
	for i, w := range wantPos {
		if p.Positions[i] != w {
			t.Errorf("position %d = %v, want the integer value %v (the node scales it)", i, p.Positions[i], w)
		}
	}
	wantN := []core.Vec3{{Z: 1}, {X: -1}, {Y: -1, Z: 64.0 / 127}}
	for i, w := range wantN {
		g := p.Normals[i]
		if !near(g.X, w.X) || !near(g.Y, w.Y) || !near(g.Z, w.Z) {
			t.Errorf("normal %d = %v, want %v (-128 clamps to -1)", i, g, w)
		}
	}
	wantUV := []core.Vec2{{}, {X: 1}, {X: 32768.0 / 65535, Y: 1}}
	for i, w := range wantUV {
		g := p.UVs[i]
		if !near(g.X, w.X) || !near(g.Y, w.Y) {
			t.Errorf("uv %d = %v, want %v", i, g, w)
		}
	}
	if len(p.Indices) != 3 || p.Indices[2] != 2 {
		t.Errorf("uint8 indices = %v", p.Indices)
	}
}

// A component type that cannot carry vertex data is still refused.
func TestParseQuantizedRejectsUint32Attribute(t *testing.T) {
	bin := make([]byte, 36)
	doc := `{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"mesh":0}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],
"accessors":[{"bufferView":0,"componentType":5125,"count":3,"type":"VEC3"}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":36}],
"buffers":[{"byteLength":36}]}`
	if _, err := Parse(packGLB(doc, bin), nil); err == nil {
		t.Fatal("uint32 positions parsed")
	}
}
