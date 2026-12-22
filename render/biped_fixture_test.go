package render

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render/gltf"
)

// The legged locomotion fixture (roadmap G3-28): testdata/biped.glb is
// written by this file, every byte from the code below, so the repository
// holds its rights (testdata/README.md). It is the idle/walk walker of
// examples/slice given legs: Hips, Spine and Head, and under the hips two
// legs of thigh, shin and foot (LeftUpLeg, LeftLeg, LeftFoot and the
// right ones), each joint with a box skinned to it, and two clips, Idle
// and Walk, made for flat ground at y = 0.
//
//	go test ./render -run TestBipedFixtureUpToDate -update-biped

var updateBiped = flag.Bool("update-biped", false, "rewrite testdata/biped.glb")

// The biped's measures, in metres. It faces +Z, its left is +X.
const (
	bipedThigh   = 0.40 // hip joint to knee
	bipedShin    = 0.40 // knee to the foot joint
	bipedAnkle   = 0.06 // the foot joint above the sole
	bipedHipX    = 0.10 // a hip joint from the middle
	bipedBindHip = bipedThigh + bipedShin + bipedAnkle
	bipedHipY    = 0.80 // the hips in the clips: the knees a little bent

	// The walk: one cycle a second at bipedSpeed, each foot planted for
	// bipedStance of it and moving back under the body by bipedStride
	// meanwhile (so the ground stands still under it), then lifted
	// bipedLift over the swing. The feet fall bipedSpeed/2 apart.
	bipedSpeed  = 0.6
	bipedStance = 0.6
	bipedStride = bipedSpeed * bipedStance
	bipedLift   = 0.10
)

// Node indices of the biped.
const (
	bpMesh = iota
	bpHips
	bpSpine
	bpHead
	bpThighL
	bpShinL
	bpFootL
	bpThighR
	bpShinR
	bpFootR
	bpNodes
)

type bipedJoint struct {
	name   string
	parent int // a node index, -1: a root
	local  core.Vec3
}

var bipedJoints = [bpNodes]bipedJoint{
	bpHips:   {"Hips", -1, core.V3(0, bipedBindHip, 0)},
	bpSpine:  {"Spine", bpHips, core.V3(0, 0.12, 0)},
	bpHead:   {"Head", bpSpine, core.V3(0, 0.42, 0)},
	bpThighL: {"LeftUpLeg", bpHips, core.V3(bipedHipX, 0, 0)},
	bpShinL:  {"LeftLeg", bpThighL, core.V3(0, -bipedThigh, 0)},
	bpFootL:  {"LeftFoot", bpShinL, core.V3(0, -bipedShin, 0)},
	bpThighR: {"RightUpLeg", bpHips, core.V3(-bipedHipX, 0, 0)},
	bpShinR:  {"RightLeg", bpThighR, core.V3(0, -bipedThigh, 0)},
	bpFootR:  {"RightFoot", bpShinR, core.V3(0, -bipedShin, 0)},
}

// bipedBoxes are the body: a box per joint, in the bind pose.
var bipedBoxes = []struct {
	joint        int
	centre, half core.Vec3
}{
	{bpHips, core.V3(0, 0.90, 0), core.V3(0.15, 0.08, 0.09)},
	{bpSpine, core.V3(0, 1.18, 0), core.V3(0.16, 0.19, 0.10)},
	{bpHead, core.V3(0, 1.52, 0), core.V3(0.09, 0.11, 0.10)},
	{bpThighL, core.V3(bipedHipX, 0.66, 0), core.V3(0.06, 0.20, 0.06)},
	{bpShinL, core.V3(bipedHipX, 0.26, 0), core.V3(0.05, 0.20, 0.05)},
	{bpFootL, core.V3(bipedHipX, 0.03, 0.05), core.V3(0.05, 0.03, 0.12)},
	{bpThighR, core.V3(-bipedHipX, 0.66, 0), core.V3(0.06, 0.20, 0.06)},
	{bpShinR, core.V3(-bipedHipX, 0.26, 0), core.V3(0.05, 0.20, 0.05)},
	{bpFootR, core.V3(-bipedHipX, 0.03, 0.05), core.V3(0.05, 0.03, 0.12)},
}

func bipedBind(j int) core.Vec3 {
	var p core.Vec3
	for ; j >= 0; j = bipedJoints[j].parent {
		p = p.Add(bipedJoints[j].local)
	}
	return p
}

// bipedFoot is where the walk has a foot joint at phase ph of the cycle
// (0: it lands), as height and distance ahead of the hips.
func bipedFoot(ph float64) (y, z float64) {
	ph -= math.Floor(ph)
	if ph < bipedStance {
		return bipedAnkle, bipedStride/2 - bipedStride*ph/bipedStance
	}
	u := (ph - bipedStance) / (1 - bipedStance)
	// Forward early, so the foot comes down over the place it lands on.
	s := math.Sin(math.Pi * u)
	return bipedAnkle + bipedLift*s*s, -bipedStride/2 + bipedStride*(1-(1-u)*(1-u))
}

// bipedLeg solves a leg in its own plane: the angles about X of the
// thigh, the shin (from the thigh) and the foot (from the shin, keeping
// the sole level) that put the foot joint at height y and z ahead of a hip
// at height hipY, the knee forward.
func bipedLeg(hipY, y, z float64) (thigh, shin, foot float64) {
	dy, dz := y-hipY, z
	d := math.Hypot(dy, dz)
	// A bone hanging at angle a about X points along (-cos a, -sin a) in
	// (y, z): a positive angle swings it back.
	line := math.Atan2(-dz, -dy)
	inner := math.Acos((bipedThigh*bipedThigh + d*d - bipedShin*bipedShin) / (2 * bipedThigh * d))
	thigh = line - inner
	ky, kz := hipY-bipedThigh*math.Cos(thigh), -bipedThigh*math.Sin(thigh)
	world := math.Atan2(-(z - kz), -(y - ky))
	return thigh, world - thigh, -world
}

// bipedPose is one key: the hips' height and lean, and the legs' angles.
type bipedPose struct {
	hipY, spine float64
	legL, legR  [3]float64
}

func bipedWalkPose(t float64) bipedPose {
	p := bipedPose{hipY: bipedHipY - 0.01*math.Cos(4*math.Pi*t), spine: 0.05 + 0.02*math.Sin(2*math.Pi*t)}
	ly, lz := bipedFoot(t)
	ry, rz := bipedFoot(t + 0.5)
	p.legL[0], p.legL[1], p.legL[2] = bipedLeg(p.hipY, ly, lz)
	p.legR[0], p.legR[1], p.legR[2] = bipedLeg(p.hipY, ry, rz)
	return p
}

func bipedIdlePose(t float64) bipedPose {
	p := bipedPose{hipY: bipedHipY + 0.004*math.Sin(math.Pi*t), spine: 0.015 * math.Sin(math.Pi*t)}
	p.legL[0], p.legL[1], p.legL[2] = bipedLeg(p.hipY, bipedAnkle, 0)
	p.legR = p.legL
	return p
}

// r6 rounds to six decimals, so the last bits of a platform's trigonometry
// do not reach the file.
func r6(v float64) float32 { return float32(math.Round(v*1e6) / 1e6) }

func bipedGLB() []byte {
	var bin bytes.Buffer
	var views, accs []map[string]any
	add := func(data any, comp, count int, typ string, minmax ...[]float32) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		off := bin.Len()
		_ = binary.Write(&bin, binary.LittleEndian, data)
		views = append(views, map[string]any{"buffer": 0, "byteOffset": off, "byteLength": bin.Len() - off})
		a := map[string]any{"bufferView": len(views) - 1, "componentType": comp, "count": count, "type": typ}
		if len(minmax) == 2 {
			a["min"], a["max"] = minmax[0], minmax[1]
		}
		accs = append(accs, a)
		return len(accs) - 1
	}

	// The mesh: every box's six faces, skinned whole to its joint. The
	// skin's joints are the nodes 1.., so a joint's index is its node's
	// less one.
	var pos, nrm []float32
	var joints []uint16
	var weights []float32
	var idx []uint16
	lo, hi := []float32{1e9, 1e9, 1e9}, []float32{-1e9, -1e9, -1e9}
	faces := [][3][3]float32{ // normal, u axis, v axis
		{{0, 0, 1}, {1, 0, 0}, {0, 1, 0}}, {{0, 0, -1}, {-1, 0, 0}, {0, 1, 0}},
		{{1, 0, 0}, {0, 0, -1}, {0, 1, 0}}, {{-1, 0, 0}, {0, 0, 1}, {0, 1, 0}},
		{{0, 1, 0}, {1, 0, 0}, {0, 0, -1}}, {{0, -1, 0}, {1, 0, 0}, {0, 0, 1}},
	}
	for _, b := range bipedBoxes {
		c, h := [3]float32{b.centre.X, b.centre.Y, b.centre.Z}, [3]float32{b.half.X, b.half.Y, b.half.Z}
		for _, fc := range faces {
			base := uint16(len(pos) / 3)
			for _, corner := range [][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
				for k := 0; k < 3; k++ {
					v := c[k] + h[k]*(fc[0][k]+corner[0]*fc[1][k]+corner[1]*fc[2][k])
					pos = append(pos, v)
					lo[k], hi[k] = min(lo[k], v), max(hi[k], v)
				}
				nrm = append(nrm, fc[0][:]...)
				joints = append(joints, uint16(b.joint-1), 0, 0, 0)
				weights = append(weights, 1, 0, 0, 0)
			}
			idx = append(idx, base, base+1, base+2, base, base+2, base+3)
		}
	}
	nv := len(pos) / 3
	aPos := add(pos, 5126, nv, "VEC3", lo, hi)
	aNrm := add(nrm, 5126, nv, "VEC3")
	aJ := add(joints, 5123, nv, "VEC4")
	aW := add(weights, 5126, nv, "VEC4")
	aIdx := add(idx, 5123, len(idx), "SCALAR")
	var ibm []float32
	var skinJoints []int
	for j := bpHips; j < bpNodes; j++ {
		p := bipedBind(j)
		ibm = append(ibm, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -p.X, -p.Y, -p.Z, 1)
		skinJoints = append(skinJoints, j)
	}
	aIBM := add(ibm, 5126, len(skinJoints), "MAT4")

	// The clips: the hips' translation and a rotation about X for the
	// spine and each leg joint, keyed on the 60 Hz tick (Walk) or every
	// fourth (Idle).
	quatX := func(a float64) []float32 { return []float32{r6(math.Sin(a / 2)), 0, 0, r6(math.Cos(a / 2))} }
	clip := func(name string, dur float64, keys int, at func(t float64) bipedPose) map[string]any {
		var times, hips []float32
		rot := make([][]float32, 7)
		for i := 0; i <= keys; i++ {
			t := dur * float64(i) / float64(keys)
			p := at(t)
			times = append(times, r6(t))
			hips = append(hips, 0, r6(p.hipY), 0)
			for c, a := range []float64{p.spine, p.legL[0], p.legL[1], p.legL[2], p.legR[0], p.legR[1], p.legR[2]} {
				rot[c] = append(rot[c], quatX(a)...)
			}
		}
		aT := add(times, 5126, len(times), "SCALAR", []float32{0}, []float32{r6(dur)})
		samplers := []any{map[string]int{"input": aT, "output": add(hips, 5126, len(times), "VEC3")}}
		channels := []any{map[string]any{"sampler": 0, "target": map[string]any{"node": bpHips, "path": "translation"}}}
		for c, node := range []int{bpSpine, bpThighL, bpShinL, bpFootL, bpThighR, bpShinR, bpFootR} {
			samplers = append(samplers, map[string]int{"input": aT, "output": add(rot[c], 5126, len(times), "VEC4")})
			channels = append(channels, map[string]any{"sampler": c + 1, "target": map[string]any{"node": node, "path": "rotation"}})
		}
		return map[string]any{"name": name, "samplers": samplers, "channels": channels}
	}
	idle := clip("Idle", 2, 30, bipedIdlePose)
	walk := clip("Walk", 1, 60, bipedWalkPose)
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	zero := 0
	nodes := []map[string]any{{"name": "Biped", "mesh": &zero, "skin": &zero}}
	for j := bpHips; j < bpNodes; j++ {
		jt := bipedJoints[j]
		n := map[string]any{"name": jt.name, "translation": []float32{jt.local.X, jt.local.Y, jt.local.Z}}
		var children []int
		for c := bpHips; c < bpNodes; c++ {
			if bipedJoints[c].parent == j {
				children = append(children, c)
			}
		}
		if children != nil {
			n["children"] = children
		}
		nodes = append(nodes, n)
	}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0", "generator": "gfx render biped_fixture_test.go"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{bpMesh, bpHips}}},
		"nodes":  nodes,
		"meshes": []any{map[string]any{"name": "Biped", "primitives": []any{map[string]any{
			"attributes": map[string]int{"POSITION": aPos, "NORMAL": aNrm, "JOINTS_0": aJ, "WEIGHTS_0": aW},
			"indices":    aIdx, "material": 0}}}},
		"materials": []any{map[string]any{"name": "Biped", "pbrMetallicRoughness": map[string]any{
			"baseColorFactor": []float32{0.85, 0.75, 0.3, 1}, "metallicFactor": 0, "roughnessFactor": 0.6}}},
		"skins":       []any{map[string]any{"joints": skinJoints, "inverseBindMatrices": aIBM}},
		"animations":  []any{idle, walk},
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

// TestBipedFixtureUpToDate: the checked-in fixture is exactly what the
// generator writes (rewrite it with -update-biped).
func TestBipedFixtureUpToDate(t *testing.T) {
	want := bipedGLB()
	path := filepath.Join("testdata", "biped.glb")
	if *updateBiped {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (generate with -update-biped)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from what the generator writes (-update-biped)", path)
	}
}

// bipedDoc parses the checked-in fixture.
func bipedDoc(t testing.TB) *gltf.Document {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "biped.glb"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// bipedBare is the fixture's skeleton as a model without meshes, which
// needs no device: what the pose tests run on.
func bipedBare(doc *gltf.Document) *Model {
	m := &Model{nodes: append([]gltf.Node(nil), doc.Nodes...), roots: append([]int(nil), doc.Roots...)}
	m.updateWorlds()
	return m
}

// TestBipedFixtureClips: the fixture is what the tests take it for. Its
// bind pose stands on y = 0 with the foot joints bipedAnkle above it; in
// Walk, sampled on the tick, a planted foot stays at that height and moves
// back under the body at exactly the walking speed, so the ground stands
// still under it; in Idle both feet stay planted where they are.
func TestBipedFixtureClips(t *testing.T) {
	doc := bipedDoc(t)
	m := bipedBare(doc)
	for _, j := range []int{bpFootL, bpFootR} {
		if y := m.at(j).Y; math.Abs(float64(y-bipedAnkle)) > 1e-6 {
			t.Fatalf("bind pose: %s is %.4f above the ground, want %.2f", doc.Nodes[j].Name, y, bipedAnkle)
		}
	}
	p := NewAnimationPlayer(m, doc.Animations)
	const dt = float32(1) / 60
	p.Play("Walk", PlayOpts{Loop: true})
	var prev [2]core.Vec3
	planted, swung := 0, 0
	for tick := 0; tick < 120; tick++ {
		for i, j := range []int{bpFootL, bpFootR} {
			at := m.at(j)
			ph := float64(tick)/60 + 0.5*float64(i)
			ph -= math.Floor(ph)
			wy, wz := bipedFoot(ph)
			if d := dist(at, core.V3(bipedBind(j).X, float32(wy), float32(wz))); d > 2e-5 {
				t.Fatalf("tick %d %s: %v, the generator put it at y %.4f z %.4f", tick, doc.Nodes[j].Name, at, wy, wz)
			}
			if tick > 0 && ph > 1e-9 && ph < bipedStance+1e-9 {
				planted++
				slide := float64(at.Z-prev[i].Z) + bipedSpeed/60
				if math.Abs(slide) > 2e-5 || math.Abs(float64(at.Y-bipedAnkle)) > 2e-5 {
					t.Fatalf("tick %d %s planted: slides %.6f, height %.6f", tick, doc.Nodes[j].Name, slide, at.Y)
				}
			} else if at.Y > bipedAnkle+0.05 {
				swung++
			}
			prev[i] = at
		}
		p.Advance(dt)
	}
	if planted < 130 || swung < 30 {
		t.Fatalf("%d planted and %d lifted foot ticks in two cycles", planted, swung)
	}
	p.Play("Idle", PlayOpts{Loop: true})
	for tick := 0; tick < 120; tick++ {
		for _, j := range []int{bpFootL, bpFootR} {
			at := m.at(j)
			if d := dist(at, core.V3(at.X, bipedAnkle, 0)); d > 2e-5 {
				t.Fatalf("idle tick %d: %s at %v", tick, doc.Nodes[j].Name, at)
			}
		}
		p.Advance(dt)
	}
}
