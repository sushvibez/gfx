package render

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
)

// sphereGLB writes a UV sphere of radius 1 (seg×seg/2 quads) as a .glb.
func sphereGLB(seg int) []byte {
	var pos, nrm []float32
	var uv []float32
	var idx []uint32
	rows := seg / 2
	for r := 0; r <= rows; r++ {
		th := math.Pi * float64(r) / float64(rows)
		for s := 0; s <= seg; s++ {
			ph := 2 * math.Pi * float64(s) / float64(seg)
			x, y, z := float32(math.Sin(th)*math.Cos(ph)), float32(math.Cos(th)), float32(math.Sin(th)*math.Sin(ph))
			pos = append(pos, x, y, z)
			nrm = append(nrm, x, y, z)
			uv = append(uv, float32(s)/float32(seg), float32(r)/float32(rows))
		}
	}
	for r := 0; r < rows; r++ {
		for s := 0; s < seg; s++ {
			a := uint32(r*(seg+1) + s)
			b := a + uint32(seg+1)
			idx = append(idx, a, b, a+1, a+1, b, b+1)
		}
	}
	var bin bytes.Buffer
	binary.Write(&bin, binary.LittleEndian, pos)
	binary.Write(&bin, binary.LittleEndian, nrm)
	binary.Write(&bin, binary.LittleEndian, uv)
	binary.Write(&bin, binary.LittleEndian, idx)
	nv := len(pos) / 3
	off := []int{0, nv * 12, nv * 24, nv*24 + nv*8}
	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"mesh": 0}},
		"meshes": []any{map[string]any{"primitives": []any{map[string]any{
			"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2}, "indices": 3}}}},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": off[0], "byteLength": nv * 12},
			map[string]any{"buffer": 0, "byteOffset": off[1], "byteLength": nv * 12},
			map[string]any{"buffer": 0, "byteOffset": off[2], "byteLength": nv * 8},
			map[string]any{"buffer": 0, "byteOffset": off[3], "byteLength": len(idx) * 4},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": nv, "type": "VEC3", "min": []float32{-1, -1, -1}, "max": []float32{1, 1, 1}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": nv, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": nv, "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5125, "count": len(idx), "type": "SCALAR"},
		},
	}
	js, _ := json.Marshal(doc)
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}
	var out bytes.Buffer
	w := func(v any) { binary.Write(&out, binary.LittleEndian, v) }
	w(uint32(0x46546C67))
	w(uint32(2))
	w(uint32(12 + 8 + len(js) + 8 + bin.Len()))
	w(uint32(len(js)))
	w(uint32(0x4E4F534A))
	out.Write(js)
	w(uint32(bin.Len()))
	w(uint32(0x004E4942))
	out.Write(bin.Bytes())
	return out.Bytes()
}

// TestLODCook (roadmap G3-09): cooking a .glb makes lods.bin with level 0
// the mesh and each further level within its triangle budget, smaller
// than the one before, the shape kept (bounds within a few percent); two
// cooks give the same bytes.
func TestLODCook(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "rock.glb"), sphereGLB(96), 0o644); err != nil {
		t.Fatal(err)
	}
	cook := func() []byte {
		out := t.TempDir()
		m, err := content.Cook(src, out, content.Options{NoMetaWrite: true, Cookers: []content.Cooker{LODCooker{}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Entries) != 1 || m.Entries[0].Kind != "mesh-lods" {
			t.Fatalf("manifest %+v", m.Entries)
		}
		b, err := os.ReadFile(filepath.Join(out, m.Entries[0].Outputs[0].Path))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := cook()
	if !bytes.Equal(b, cook()) {
		t.Error("two cooks differ")
	}
	levels, err := DecodeLODs(b)
	if err != nil {
		t.Fatal(err)
	}
	base := levels[0].Tris()
	if len(levels) != 4 || base != 96*48*2 {
		t.Fatalf("%d levels, level 0 %d triangles", len(levels), base)
	}
	for i, r := range []float32{0.5, 0.25, 0.1} {
		l := levels[i+1]
		if l.Tris() > int(float32(base)*r) || l.Tris() >= levels[i].Tris() || l.Tris() < 20 {
			t.Errorf("level %d: %d triangles, budget %d", i+1, l.Tris(), int(float32(base)*r))
		}
		var far float32
		for _, v := range l.Verts {
			far = max(far, v.Pos.Length())
		}
		if far > 1.001 || far < 0.9 {
			t.Errorf("level %d reaches %.3f from the centre, want about 1", i+1, far)
		}
		t.Logf("level %d: %d triangles (%.0f%% of level 0)", i+1, l.Tris(), 100*float32(l.Tris())/float32(base))
	}
	if _, err := DecodeLODs(b[:len(b)/2]); err == nil {
		t.Error("a truncated lods.bin decoded")
	}
}

// TestLODHysteresis: sizes wandering inside a threshold's band keep the
// level; leaving the band below goes coarser, above goes finer; a jump
// skips levels.
func TestLODHysteresis(t *testing.T) {
	s := &LODSet{Thresholds: []float32{200, 100, 50}, Hysteresis: 0.15}
	l := 0
	for _, px := range []float32{205, 190, 175, 195, 210, 172} { // 200·(1−0.15) = 170
		if l = s.SelectBySize(l, px); l != 0 {
			t.Fatalf("at %v px inside the band: level %d", px, l)
		}
	}
	if l = s.SelectBySize(l, 169); l != 1 {
		t.Fatalf("below the band: level %d", l)
	}
	for _, px := range []float32{175, 200, 229, 180} { // back up needs > 230
		if l = s.SelectBySize(l, px); l != 1 {
			t.Fatalf("at %v px inside the band from below: level %d", px, l)
		}
	}
	if l = s.SelectBySize(l, 231); l != 0 {
		t.Fatalf("above the band: level %d", l)
	}
	if l = s.SelectBySize(0, 10); l != 3 {
		t.Errorf("a jump to 10 px: level %d, want 3", l)
	}
	if l = s.SelectBySize(3, 1000); l != 0 {
		t.Errorf("a jump to 1000 px: level %d, want 0", l)
	}
}

// TestLODDistanceSweep: a camera receding from 3 to 200 units and coming
// back, its distance jittered ±5% every step (a hand-held camera), changes level exactly once
// per boundary each way with hysteresis — and many times without. The
// transitions are logged (the documented visual transitions).
func TestLODDistanceSweep(t *testing.T) {
	run := func(h float32) (int, []string) {
		s := &LODSet{Center: core.Vec3{}, Radius: 1, Thresholds: []float32{256, 128, 64}, Hysteresis: h}
		fov, viewH := float32(1.0), 720
		l, changes := 0, 0
		var log []string
		seed := uint64(1)
		jitter := func() float32 {
			seed = seed*6364136223846793005 + 1442695040888963407
			return float32(seed>>40)/float32(1<<24)*0.1 - 0.05
		}
		step := func(d float32) {
			d *= 1 + jitter()
			n := s.Select(l, core.Mat4Translate(core.V3(0, 0, -d)), core.Vec3{}, fov, viewH)
			if n != l {
				changes++
				log = append(log, fmtTransition(l, n, d, ProjectedSize(1, d, fov, viewH)))
				l = n
			}
		}
		for d := float32(3); d <= 200; d *= 1.005 {
			step(d)
		}
		for d := float32(200); d >= 3; d /= 1.005 {
			step(d)
		}
		return changes, log
	}
	with, log := run(0.15)
	without, _ := run(0)
	for _, l := range log {
		t.Log(l)
	}
	if with != 6 {
		t.Errorf("with hysteresis: %d level changes over the sweep, want 6 (3 boundaries, each way)", with)
	}
	if without <= with {
		t.Errorf("without hysteresis: %d changes, want more than %d (the jitter proves the band)", without, with)
	}
}

func fmtTransition(from, to int, d, px float32) string {
	return fmt.Sprintf("LOD %d → %d at distance %.1f (%.0f px)", from, to, d, px)
}
