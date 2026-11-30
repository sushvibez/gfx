package fbx

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
)

// The checked-in slice fixtures (roadmap G3-02): testdata/chain.fbx and
// testdata/chain.glb are written by this file — every byte comes from the
// code below, so the repository holds their rights (testdata/README.md).
// Both describe one character: a four-sided column skinned to a chain of
// three joints (Hips, Spine, Head), a textured material (a 4x4 red and
// white checker, embedded), and one clip, "Bend", turning Spine and Head
// about Z and back over a second.
//
//	go test ./render/fbx -run TestSliceFixturesUpToDate -update-fixtures

var updateFixtures = flag.Bool("update-fixtures", false, "rewrite testdata/chain.fbx and testdata/chain.glb")

type chainJoint struct {
	name   string
	parent int // -1: root
	local  core.Vec3
}

var chainJoints = []chainJoint{
	{"Hips", -1, core.V3(0, 0, 0)},
	{"Spine", 0, core.V3(0, 1, 0)},
	{"Head", 1, core.V3(0, 1, 0)},
}

// chainKey is a keyframe: degrees about Z for Spine and Head.
type chainKey struct {
	t           float64
	spine, head float64
}

var chainKeys = []chainKey{{0, 0, 0}, {0.5, 30, 20}, {1, 0, 0}}

// The column: four rings of four control points at y = 0..3.
func chainPoints() (pts []core.Vec3, uvs []core.Vec2) {
	corners := [][2]float32{{-0.1, -0.1}, {0.1, -0.1}, {0.1, 0.1}, {-0.1, 0.1}}
	for ring := 0; ring < 4; ring++ {
		for k, c := range corners {
			pts = append(pts, core.V3(c[0], float32(ring), c[1]))
			uvs = append(uvs, core.V2(float32(k)/4, float32(ring)/3))
		}
	}
	return
}

// chainQuads are the side faces between rings, counter-clockwise outside.
func chainQuads() [][4]int {
	var q [][4]int
	for ring := 0; ring < 3; ring++ {
		for k := 0; k < 4; k++ {
			a, b := ring*4+k, ring*4+(k+1)%4
			q = append(q, [4]int{a, b, b + 4, a + 4})
		}
	}
	return q
}

// chainWeights is each control point's (joint, weight) pairs by ring.
func chainWeights(cp int) [][2]float64 {
	switch cp / 4 {
	case 0:
		return [][2]float64{{0, 1}}
	case 1:
		return [][2]float64{{0, 0.5}, {1, 0.5}}
	case 2:
		return [][2]float64{{1, 0.5}, {2, 0.5}}
	}
	return [][2]float64{{2, 1}}
}

// jointWorld is a joint's bind world position.
func jointWorld(j int) core.Vec3 {
	var p core.Vec3
	for ; j >= 0; j = chainJoints[j].parent {
		p = p.Add(chainJoints[j].local)
	}
	return p
}

func checkerPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if (x+y)%2 == 0 {
				c = color.RGBA{220, 30, 30, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// ---- FBX ----

func sP(s string) Prop            { return Prop{Kind: 'S', S: s} }
func lP(v int64) Prop             { return Prop{Kind: 'L', I: v} }
func iP(v int64) Prop             { return Prop{Kind: 'I', I: v} }
func dP(v float64) Prop           { return Prop{Kind: 'D', F: v} }
func aP(k byte, v []float64) Prop { return Prop{Kind: k, Arr: v} }

func nd(name string, props []Prop, kids ...*Node) *Node {
	return &Node{Name: name, Props: props, Children: kids}
}

func p70(entries ...*Node) *Node { return nd("Properties70", nil, entries...) }

func vec3P(name string, v core.Vec3) *Node {
	return nd("P", []Prop{sP(name), sP("Lcl " + name[4:]), sP(""), sP("A"), dP(float64(v.X)), dP(float64(v.Y)), dP(float64(v.Z))})
}

func translate(p core.Vec3) []float64 {
	return []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, float64(p.X), float64(p.Y), float64(p.Z), 1}
}

func chainFBXDoc() *Doc {
	const (
		geoID, meshID           = 100, 200
		jointID                 = 300 // + joint index
		matID, texID, videoID   = 400, 500, 600
		skinID, clusterID       = 700, 701 // + joint index
		stackID, layerID        = 800, 801
		curveNodeID, curveID    = 810, 820 // + joint index
		ktimePerSecond          = 46186158000
		objName                 = "\x00\x01"
		spineIndex, headIndex   = 1, 2
		uvLayer, materialLayer  = "LayerElementUV", "LayerElementMaterial"
		mappingPV, directMapped = "ByControlPoint", "Direct"
	)
	pts, uvs := chainPoints()
	var verts, polys, uvData []float64
	for _, p := range pts {
		verts = append(verts, float64(p.X), float64(p.Y), float64(p.Z))
	}
	for _, uv := range uvs {
		uvData = append(uvData, float64(uv.X), float64(uv.Y))
	}
	for _, q := range chainQuads() {
		polys = append(polys, float64(q[0]), float64(q[1]), float64(q[2]), float64(^q[3]))
	}
	objs := nd("Objects", nil,
		nd("Geometry", []Prop{lP(geoID), sP("Column" + objName + "Geometry"), sP("Mesh")},
			nd("Vertices", []Prop{aP('d', verts)}),
			nd("PolygonVertexIndex", []Prop{aP('i', polys)}),
			nd(uvLayer, []Prop{iP(0)},
				nd("MappingInformationType", []Prop{sP(mappingPV)}),
				nd("ReferenceInformationType", []Prop{sP(directMapped)}),
				nd("UV", []Prop{aP('d', uvData)})),
			nd(materialLayer, []Prop{iP(0)},
				nd("MappingInformationType", []Prop{sP("AllSame")}),
				nd("ReferenceInformationType", []Prop{sP("IndexToDirect")}),
				nd("Materials", []Prop{aP('i', []float64{0})}))),
		nd("Model", []Prop{lP(meshID), sP("Column" + objName + "Model"), sP("Mesh")}, p70()),
	)
	for j, jt := range chainJoints {
		objs.Children = append(objs.Children, nd("Model",
			[]Prop{lP(jointID + int64(j)), sP(jt.name + objName + "Model"), sP("LimbNode")},
			p70(vec3P("Lcl Translation", jt.local))))
	}
	objs.Children = append(objs.Children,
		nd("Material", []Prop{lP(matID), sP("Checker" + objName + "Material"), sP("")},
			p70(nd("P", []Prop{sP("DiffuseColor"), sP("Color"), sP(""), sP("A"), dP(1), dP(1), dP(1)}))),
		nd("Texture", []Prop{lP(texID), sP("Checker" + objName + "Texture"), sP("")},
			nd("RelativeFilename", []Prop{sP("checker.png")})),
		nd("Video", []Prop{lP(videoID), sP("Checker" + objName + "Video"), sP("Clip")},
			nd("Content", []Prop{{Kind: 'R', Raw: checkerPNG()}})),
		nd("Deformer", []Prop{lP(skinID), sP("Column" + objName + "Deformer"), sP("Skin")}),
	)
	for j := range chainJoints {
		var idx, wts []float64
		for cp := range pts {
			for _, w := range chainWeights(cp) {
				if int(w[0]) == j {
					idx, wts = append(idx, float64(cp)), append(wts, w[1])
				}
			}
		}
		link := translate(jointWorld(j))
		inv := translate(jointWorld(j).Scale(-1))
		objs.Children = append(objs.Children, nd("Deformer",
			[]Prop{lP(clusterID + int64(j)), sP(chainJoints[j].name + objName + "SubDeformer"), sP("Cluster")},
			nd("Indexes", []Prop{aP('i', idx)}),
			nd("Weights", []Prop{aP('d', wts)}),
			nd("Transform", []Prop{aP('d', inv)}),
			nd("TransformLink", []Prop{aP('d', link)})))
	}
	objs.Children = append(objs.Children,
		nd("AnimationStack", []Prop{lP(stackID), sP("Bend" + objName + "AnimStack"), sP("")}),
		nd("AnimationLayer", []Prop{lP(layerID), sP("BaseLayer" + objName + "AnimLayer"), sP("")}))
	for _, j := range []int{spineIndex, headIndex} {
		var kt, kv []float64
		for _, k := range chainKeys {
			kt = append(kt, math.Round(k.t*ktimePerSecond))
			if j == spineIndex {
				kv = append(kv, k.spine)
			} else {
				kv = append(kv, k.head)
			}
		}
		objs.Children = append(objs.Children,
			nd("AnimationCurveNode", []Prop{lP(curveNodeID + int64(j)), sP("R" + objName + "AnimCurveNode"), sP("")}),
			nd("AnimationCurve", []Prop{lP(curveID + int64(j)), sP(objName + "AnimCurve"), sP("")},
				nd("KeyTime", []Prop{aP('l', kt)}),
				nd("KeyValueFloat", []Prop{aP('f', kv)})))
	}
	oo := func(c, p int64) *Node { return nd("C", []Prop{sP("OO"), lP(c), lP(p)}) }
	op := func(c, p int64, prop string) *Node { return nd("C", []Prop{sP("OP"), lP(c), lP(p), sP(prop)}) }
	conns := nd("Connections", nil,
		oo(meshID, 0), oo(jointID, 0), oo(jointID+1, jointID), oo(jointID+2, jointID+1),
		oo(geoID, meshID), oo(matID, meshID), op(texID, matID, "DiffuseColor"), oo(videoID, texID),
		oo(skinID, geoID),
		oo(layerID, stackID),
	)
	for j := range chainJoints {
		conns.Children = append(conns.Children, oo(clusterID+int64(j), skinID), oo(jointID+int64(j), clusterID+int64(j)))
	}
	for _, j := range []int64{spineIndex, headIndex} {
		conns.Children = append(conns.Children,
			oo(curveNodeID+j, layerID), op(curveNodeID+j, jointID+j, "Lcl Rotation"), op(curveID+j, curveNodeID+j, "d|Z"))
	}
	return &Doc{Version: 7400, Root: nd("<root>", nil,
		nd("FBXHeaderExtension", nil, nd("FBXVersion", []Prop{iP(7400)}), nd("Creator", []Prop{sP("gfx render/fbx fixture_test.go")})),
		objs, conns)}
}

// ---- GLB ----

func chainGLB() []byte {
	var bin bytes.Buffer
	type view struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
	}
	var views []view
	type accessor struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	var accs []accessor
	add := func(data any, comp, count int, typ string) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		off := bin.Len()
		_ = binary.Write(&bin, binary.LittleEndian, data)
		views = append(views, view{0, off, bin.Len() - off})
		if typ == "" {
			return len(views) - 1
		}
		accs = append(accs, accessor{BufferView: len(views) - 1, ComponentType: comp, Count: count, Type: typ})
		return len(accs) - 1
	}
	pts, uvs := chainPoints()
	var pos, tex []float32
	var joints []uint16
	var weights []float32
	lo, hi := []float32{1e9, 1e9, 1e9}, []float32{-1e9, -1e9, -1e9}
	for i, p := range pts {
		pos = append(pos, p.X, p.Y, p.Z)
		for k, v := range []float32{p.X, p.Y, p.Z} {
			lo[k], hi[k] = min(lo[k], v), max(hi[k], v)
		}
		tex = append(tex, uvs[i].X, uvs[i].Y)
		var jw [4]uint16
		var ww [4]float32
		for k, w := range chainWeights(i) {
			jw[k], ww[k] = uint16(w[0]), float32(w[1])
		}
		joints = append(joints, jw[:]...)
		weights = append(weights, ww[:]...)
	}
	var idx []uint16
	for _, q := range chainQuads() {
		idx = append(idx, uint16(q[0]), uint16(q[1]), uint16(q[2]), uint16(q[0]), uint16(q[2]), uint16(q[3]))
	}
	aPos := add(pos, 5126, len(pts), "VEC3")
	accs[aPos].Min, accs[aPos].Max = lo, hi
	aUV := add(tex, 5126, len(pts), "VEC2")
	aJ := add(joints, 5123, len(pts), "VEC4")
	aW := add(weights, 5126, len(pts), "VEC4")
	aIdx := add(idx, 5123, len(idx), "SCALAR")
	var ibm []float32
	for j := range chainJoints {
		for _, v := range translate(jointWorld(j).Scale(-1)) {
			ibm = append(ibm, float32(v))
		}
	}
	aIBM := add(ibm, 5126, len(chainJoints), "MAT4")
	var times []float32
	var spine, head []float32
	quatZ := func(deg float64) []float32 {
		h := deg * math.Pi / 360
		return []float32{0, 0, float32(math.Sin(h)), float32(math.Cos(h))}
	}
	for _, k := range chainKeys {
		times = append(times, float32(k.t))
		spine = append(spine, quatZ(k.spine)...)
		head = append(head, quatZ(k.head)...)
	}
	aT := add(times, 5126, len(times), "SCALAR")
	accs[aT].Min, accs[aT].Max = []float32{times[0]}, []float32{times[len(times)-1]}
	aSpine := add(spine, 5126, len(times), "VEC4")
	aHead := add(head, 5126, len(times), "VEC4")
	imgView := add(checkerPNG(), 0, 0, "")
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	type node struct {
		Name        string     `json:"name"`
		Mesh        *int       `json:"mesh,omitempty"`
		Skin        *int       `json:"skin,omitempty"`
		Children    []int      `json:"children,omitempty"`
		Translation [3]float32 `json:"translation"`
	}
	zero := 0
	nodes := []node{{Name: "Column", Mesh: &zero, Skin: &zero}}
	for j, jt := range chainJoints {
		n := node{Name: jt.name, Translation: [3]float32{jt.local.X, jt.local.Y, jt.local.Z}}
		if j+1 < len(chainJoints) {
			n.Children = []int{j + 2}
		}
		nodes = append(nodes, n)
	}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "gfx render/fbx fixture_test.go"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0, 1}}},
		"nodes":  nodes,
		"meshes": []any{map[string]any{"name": "Column", "primitives": []any{map[string]any{
			"attributes": map[string]int{"POSITION": aPos, "TEXCOORD_0": aUV, "JOINTS_0": aJ, "WEIGHTS_0": aW},
			"indices":    aIdx, "material": 0}}}},
		"materials": []any{map[string]any{"name": "Checker", "pbrMetallicRoughness": map[string]any{
			"baseColorTexture": map[string]int{"index": 0}, "metallicFactor": 0}}},
		"textures": []any{map[string]int{"source": 0}},
		"images":   []any{map[string]any{"bufferView": imgView, "mimeType": "image/png"}},
		"skins":    []any{map[string]any{"joints": []int{1, 2, 3}, "inverseBindMatrices": aIBM}},
		"animations": []any{map[string]any{"name": "Bend",
			"samplers": []any{map[string]int{"input": aT, "output": aSpine}, map[string]int{"input": aT, "output": aHead}},
			"channels": []any{
				map[string]any{"sampler": 0, "target": map[string]any{"node": 2, "path": "rotation"}},
				map[string]any{"sampler": 1, "target": map[string]any{"node": 3, "path": "rotation"}}}}},
		"accessors":   accs,
		"bufferViews": views,
		"buffers":     []any{map[string]int{"byteLength": bin.Len()}},
	}
	js, _ := json.Marshal(doc)
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	var out bytes.Buffer
	le := binary.LittleEndian
	out.WriteString("glTF")
	_ = binary.Write(&out, le, uint32(2))
	_ = binary.Write(&out, le, uint32(12+8+len(js)+8+bin.Len()))
	_ = binary.Write(&out, le, uint32(len(js)))
	out.WriteString("JSON")
	out.Write(js)
	_ = binary.Write(&out, le, uint32(bin.Len()))
	out.WriteString("BIN\x00")
	out.Write(bin.Bytes())
	return out.Bytes()
}

// TestSliceFixturesUpToDate: the checked-in fixtures are exactly what the
// generator writes (rewrite them with -update-fixtures).
func TestSliceFixturesUpToDate(t *testing.T) {
	fbxBytes, err := chainFBXDoc().Encode()
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{"chain.fbx": fbxBytes, "chain.glb": chainGLB()} {
		path := filepath.Join("testdata", name)
		if *updateFixtures {
			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (generate with -update-fixtures)", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s differs from what the generator writes (-update-fixtures)", path)
		}
	}
}
