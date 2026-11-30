//go:build linux || windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The slice's meshes are generated (every byte from this file, so the
// repository holds their rights): two props, a crate and a lamp post,
// as cubes with normals and UVs, and the walker — a column skinned to a
// three-joint chain with two clips, Idle (a slight sway) and Walk (a
// bend and back), the G3-02 character made two-clip. The level, the
// settings and the route are hand-written JSON beside them.
//
//	go test ./slice -run TestSliceContentUpToDate -update-content

var updateContent = flag.Bool("update-content", false, "rewrite the generated meshes under content/")

// gltfOut assembles a .gltf (JSON) and its .bin from accessors.
type gltfOut struct {
	bin   bytes.Buffer
	views []map[string]any
	accs  []map[string]any
}

func (g *gltfOut) add(data any, comp, count int, typ string, minmax ...[]float32) int {
	for g.bin.Len()%4 != 0 {
		g.bin.WriteByte(0)
	}
	off := g.bin.Len()
	_ = binary.Write(&g.bin, binary.LittleEndian, data)
	g.views = append(g.views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": g.bin.Len() - off})
	a := map[string]any{"bufferView": len(g.views) - 1, "componentType": comp, "count": count, "type": typ}
	if len(minmax) == 2 {
		a["min"], a["max"] = minmax[0], minmax[1]
	}
	g.accs = append(g.accs, a)
	return len(g.accs) - 1
}

func (g *gltfOut) files(doc map[string]any, bin string) (js, b []byte) {
	for g.bin.Len()%4 != 0 {
		g.bin.WriteByte(0)
	}
	doc["asset"] = map[string]any{"version": "2.0", "generator": "gfx examples/slice gen_test.go"}
	doc["accessors"], doc["bufferViews"] = g.accs, g.views
	doc["buffers"] = []any{map[string]any{"byteLength": g.bin.Len(), "uri": bin}}
	js, _ = json.MarshalIndent(doc, "", " ")
	return append(js, '\n'), g.bin.Bytes()
}

// cube is a unit cube's faces: positions, normals, UVs, indices.
func cube() (pos, nrm, uv []float32, idx []uint16) {
	faces := [][3][3]float32{ // normal, u axis, v axis
		{{0, 0, 1}, {1, 0, 0}, {0, 1, 0}}, {{0, 0, -1}, {-1, 0, 0}, {0, 1, 0}},
		{{1, 0, 0}, {0, 0, -1}, {0, 1, 0}}, {{-1, 0, 0}, {0, 0, 1}, {0, 1, 0}},
		{{0, 1, 0}, {1, 0, 0}, {0, 0, -1}}, {{0, -1, 0}, {1, 0, 0}, {0, 0, 1}},
	}
	for f, fc := range faces {
		n, u, v := fc[0], fc[1], fc[2]
		for _, c := range [][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
			for k := 0; k < 3; k++ {
				pos = append(pos, 0.5*(n[k]+c[0]*u[k]+c[1]*v[k]))
			}
			nrm = append(nrm, n[:]...)
			uv = append(uv, (c[0]+1)/2, (1-c[1])/2)
		}
		b := uint16(f * 4)
		idx = append(idx, b, b+1, b+2, b, b+2, b+3)
	}
	return
}

func propFiles(name string, color [4]float32) (js, bin []byte) {
	g := &gltfOut{}
	pos, nrm, uv, idx := cube()
	ap := g.add(pos, 5126, 24, "VEC3", []float32{-0.5, -0.5, -0.5}, []float32{0.5, 0.5, 0.5})
	an := g.add(nrm, 5126, 24, "VEC3")
	au := g.add(uv, 5126, 24, "VEC2")
	ai := g.add(idx, 5123, len(idx), "SCALAR")
	zero := 0
	doc := map[string]any{
		"scene": 0, "scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"name": name, "mesh": &zero}},
		"meshes": []any{map[string]any{"name": name, "primitives": []any{map[string]any{"attributes": map[string]int{"POSITION": ap, "NORMAL": an, "TEXCOORD_0": au}, "indices": ai, "material": 0}}}},
		"materials": []any{map[string]any{"name": name, "pbrMetallicRoughness": map[string]any{
			"baseColorFactor": color, "metallicFactor": 0, "roughnessFactor": 0.7}}},
	}
	return g.files(doc, name+".bin")
}

// walkerFiles is the G3-02 column on a Hips → Spine → Head chain with
// two clips.
func walkerFiles() (js, bin []byte) {
	g := &gltfOut{}
	var pos, nrm []float32
	var joints []uint16
	var weights []float32
	corners := [][2]float32{{-0.1, -0.1}, {0.1, -0.1}, {0.1, 0.1}, {-0.1, 0.1}}
	for ring := 0; ring < 4; ring++ {
		for _, c := range corners {
			pos = append(pos, c[0], float32(ring)*0.5, c[1])
			l := float32(math.Hypot(float64(c[0]), float64(c[1])))
			nrm = append(nrm, c[0]/l, 0, c[1]/l)
			var j [4]uint16
			var w [4]float32
			switch ring {
			case 0:
				j, w = [4]uint16{0}, [4]float32{1}
			case 1:
				j, w = [4]uint16{0, 1}, [4]float32{0.5, 0.5}
			case 2:
				j, w = [4]uint16{1, 2}, [4]float32{0.5, 0.5}
			default:
				j, w = [4]uint16{2}, [4]float32{1}
			}
			joints, weights = append(joints, j[:]...), append(weights, w[:]...)
		}
	}
	var idx []uint16
	for ring := 0; ring < 3; ring++ {
		for k := 0; k < 4; k++ {
			a, b := uint16(ring*4+k), uint16(ring*4+(k+1)%4)
			idx = append(idx, a, b, b+4, a, b+4, a+4)
		}
	}
	ap := g.add(pos, 5126, 16, "VEC3", []float32{-0.1, 0, -0.1}, []float32{0.1, 1.5, 0.1})
	an := g.add(nrm, 5126, 16, "VEC3")
	aj := g.add(joints, 5123, 16, "VEC4")
	aw := g.add(weights, 5126, 16, "VEC4")
	ai := g.add(idx, 5123, len(idx), "SCALAR")
	var ibm []float32
	for j := 0; j < 3; j++ {
		ibm = append(ibm, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, -float32(j)*0.5, 0, 1)
	}
	aIBM := g.add(ibm, 5126, 3, "MAT4")
	quatZ := func(deg float64) []float32 {
		h := deg * math.Pi / 360
		return []float32{0, 0, float32(math.Sin(h)), float32(math.Cos(h))}
	}
	clip := func(name string, dur float32, spine, head []float64) map[string]any {
		times := []float32{0, dur / 2, dur}
		at := g.add(times, 5126, 3, "SCALAR", []float32{0}, []float32{dur})
		var s, h []float32
		for i := range times {
			s, h = append(s, quatZ(spine[i])...), append(h, quatZ(head[i])...)
		}
		as, ah := g.add(s, 5126, 3, "VEC4"), g.add(h, 5126, 3, "VEC4")
		return map[string]any{"name": name,
			"samplers": []any{map[string]int{"input": at, "output": as}, map[string]int{"input": at, "output": ah}},
			"channels": []any{
				map[string]any{"sampler": 0, "target": map[string]any{"node": 2, "path": "rotation"}},
				map[string]any{"sampler": 1, "target": map[string]any{"node": 3, "path": "rotation"}}}}
	}
	idle := clip("Idle", 2, []float64{0, 4, 0}, []float64{0, -3, 0})
	walk := clip("Walk", 1, []float64{0, 25, 0}, []float64{0, 15, 0})
	zero := 0
	doc := map[string]any{
		"scene": 0, "scenes": []any{map[string]any{"nodes": []int{0, 1}}},
		"nodes": []any{
			map[string]any{"name": "Walker", "mesh": &zero, "skin": &zero},
			map[string]any{"name": "Hips", "children": []int{2}, "translation": []float32{0, 0, 0}},
			map[string]any{"name": "Spine", "children": []int{3}, "translation": []float32{0, 0.5, 0}},
			map[string]any{"name": "Head", "translation": []float32{0, 0.5, 0}},
		},
		"meshes": []any{map[string]any{"name": "Walker", "primitives": []any{map[string]any{
			"attributes": map[string]int{"POSITION": ap, "NORMAL": an, "JOINTS_0": aj, "WEIGHTS_0": aw}, "indices": ai, "material": 0}}}},
		"materials": []any{map[string]any{"name": "Walker", "pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{0.85, 0.75, 0.3, 1}, "metallicFactor": 0, "roughnessFactor": 0.6}}},
		"skins":      []any{map[string]any{"joints": []int{1, 2, 3}, "inverseBindMatrices": aIBM}},
		"animations": []any{idle, walk},
	}
	return g.files(doc, "walker.bin")
}

// crateColor is the crate's colour in the checked-in content; the
// workflow test changes it.
var crateColor = [4]float32{0.6, 0.38, 0.2, 1}

func generatedContent() map[string][]byte {
	out := map[string][]byte{}
	out["props/crate.gltf"], out["props/crate.bin"] = propFiles("crate", crateColor)
	out["props/lamp.gltf"], out["props/lamp.bin"] = propFiles("lamp", [4]float32{0.25, 0.4, 0.75, 1})
	out["chars/walker.gltf"], out["chars/walker.bin"] = walkerFiles()
	return out
}

// TestSliceContentUpToDate: the checked-in meshes are what the generator
// writes.
func TestSliceContentUpToDate(t *testing.T) {
	for name, want := range generatedContent() {
		p := filepath.Join("content", filepath.FromSlash(name))
		if *updateContent {
			if err := os.WriteFile(p, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("%v (generate with -update-content)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from the generator (-update-content)", p)
		}
	}
}
