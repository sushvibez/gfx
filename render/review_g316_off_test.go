//go:build !js

package render

// Review of G3-16, round 1: the pictures of scenes that use every material
// pipeline variant, with no probe ever set. This file is the same in the
// branch and in the tree the branch was cut from (7132989, which is the
// branch without db71b13), so the hashes it prints can be compared: "with
// no probes set the picture is what it was, to the byte".

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// rvG316Scene queues the draws of the review's scene: a floor, an opaque
// part-metal cube, a blended one, a masked one, a double-sided one,
// instanced cubes, and the skinned bar opaque and faded.
type rvG316Scene struct {
	mats  []*Material
	model *Model
}

func newRvG316Scene(t *testing.T, r *Renderer3D) *rvG316Scene {
	t.Helper()
	s := &rvG316Scene{mats: []*Material{
		{Color: RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1}, Roughness: 0.9},
		{Color: RGBA{R: 0.8, G: 0.3, B: 0.2, A: 1}, Roughness: 0.4, Metallic: 0.7},
		{Color: RGBA{R: 0.2, G: 0.4, B: 0.8, A: 1}, Roughness: 0.5, Alpha: 0.5},
		{Color: RGBA{R: 0.3, G: 0.7, B: 0.3, A: 0.9}, Roughness: 0.8, AlphaCutoff: 0.5},
		{Color: RGBA{R: 0.7, G: 0.7, B: 0.2, A: 1}, Roughness: 0.7, DoubleSided: true},
		{Color: RGBA{R: 0.5, G: 0.5, B: 0.9, A: 1}, Roughness: 0.6},
	}}
	m, err := r.BuildModel(skinnedBarDoc())
	if err != nil {
		t.Fatal(err)
	}
	bend(m, 0.3)
	s.model = m
	t.Cleanup(func() {
		for _, m := range s.mats {
			m.Release()
		}
		s.model.Release()
	})
	r.SetPointLights([]PointLight{
		{Pos: core.V3(0, 2, 1), Color: RGBA{R: 1, G: 0.8, B: 0.6, A: 1}, Energy: 2, Range: 6},
		{Pos: core.V3(-2, 1, -1), Color: RGBA{R: 0.3, G: 0.8, B: 1, A: 1}, Energy: 1.5, Range: 5},
	})
	r.SetSpotLights([]SpotLight{{Pos: core.V3(2, 3, 2), Dir: core.V3(-0.5, -1, -0.5), Color: RGBA{R: 1, G: 1, B: 0.9, A: 1}, Energy: 3, Range: 9, Shadow: true}})
	return s
}

func (s *rvG316Scene) draws(r *Renderer3D) {
	cube := r.CubeMesh()
	r.DrawMaterial(cube, core.Mat4Translate(core.V3(0, -0.5, 0)).Mul(core.Mat4Scale(core.V3(12, 1, 12))), s.mats[0])
	r.DrawMaterial(cube, core.Mat4Translate(core.V3(-1.6, 0.5, 0.4)), s.mats[1])
	r.DrawMaterial(cube, core.Mat4Translate(core.V3(1.7, 0.5, 0.8)), s.mats[2])
	r.DrawMaterial(cube, core.Mat4Translate(core.V3(-0.2, 0.4, 1.6)).Mul(core.Mat4Scale(core.V3(0.8, 0.8, 0.8))), s.mats[3])
	r.DrawMaterial(cube, core.Mat4Translate(core.V3(0.9, 0.3, 1.9)).Mul(core.Mat4RotateY(0.5)).Mul(core.Mat4Scale(core.V3(0.6, 0.6, 0.6))), s.mats[4])
	var inst [4]core.Mat4
	for i := range inst {
		inst[i] = core.Mat4Translate(core.V3(-2.4+float32(i)*0.7, 0.25, -1.2)).Mul(core.Mat4Scale(core.V3(0.5, 0.5, 0.5)))
	}
	r.DrawInstanced(cube, inst[:], s.mats[5])
	s.model.Draw(r, core.Mat4Translate(core.V3(0.3, 0, -0.3)))
	s.model.DrawFaded(r, core.Mat4Translate(core.V3(-0.7, 0, 0.6)), 0.6)
}

// Where each kind of draw shows, for the tests that ask whether a pixel
// of it changed.
var rvG316Places = []struct {
	name string
	at   core.Vec3
}{
	{"the floor", core.V3(2.6, 0, 2.2)},
	{"the opaque cube's top", core.V3(-1.6, 1, 0.4)},
	{"the blended cube's top", core.V3(1.7, 1, 0.8)},
	{"the masked cube's top", core.V3(-0.2, 0.8, 1.6)},
	{"the double-sided cube's top", core.V3(0.9, 0.6, 1.9)},
	{"an instanced cube's top", core.V3(-1.7, 0.5, -1.2)},
}

func rvG316Settings(hdr bool) FrameSettings {
	fs := DefaultFrameSettings()
	if hdr {
		fs.Tonemap = TonemapHDR
	}
	fs.SkyLight, fs.SkyAmbient = RGBA{R: 0.2, G: 0.25, B: 0.3, A: 1}, 0.5
	return fs
}

var rvG316Eye, rvG316At = core.V3(0.5, 3.2, 5.5), core.V3(0, 0.6, 0)

// rvG316Pictures draws the scene three ways and returns each picture's
// bytes: in HDR with motion vectors (the matVelBit variants), in HDR
// without, and in LDR. hook, if set, is called on each renderer before its
// first frame and again before the frame that is read ("first", "read").
func rvG316Pictures(t *testing.T, hook func(way, when string, r *Renderer3D)) (map[string][]byte, map[string]core.Mat4) {
	t.Helper()
	defer swapGPUSkinning(true)()
	out, vps := map[string][]byte{}, map[string]core.Mat4{}
	call := func(way, when string, r *Renderer3D) {
		if hook != nil {
			hook(way, when, r)
		}
	}
	for _, way := range []string{"hdr-vel", "hdr"} {
		g := newVelRig(t)
		g.r.SetFrameSettings(rvG316Settings(true))
		s := newRvG316Scene(t, g.r)
		call(way, "first", g.r)
		g.frame(rvG316Eye, rvG316At, way == "hdr", s.draws)
		call(way, "read", g.r)
		g.frame(rvG316Eye, rvG316At, way == "hdr", s.draws)
		pix, err := g.dev.ReadTexture(g.q, g.color, velW, velH)
		if err != nil {
			t.Fatal(err)
		}
		out[way], vps[way] = append([]byte(nil), pix...), g.vp
	}
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	r.ModelMaterials = true
	r.SetFrameSettings(rvG316Settings(false))
	r.SetShadowArea(core.V3(0, 0, 0), 12)
	target, view, dview, release := drawTargets(dev, velW, velH)
	defer release()
	s := newRvG316Scene(t, r)
	vp := core.Mat4Perspective(0.9, float32(velW)/velH, 0.1, 100).Mul(core.Mat4LookAt(rvG316Eye, rvG316At, core.V3(0, 1, 0)))
	for _, when := range []string{"first", "read"} {
		call("ldr", when, r)
		r.Begin(vp, core.V3(-0.3, -1, -0.4), rvG316Eye)
		s.draws(r)
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
	}
	pix, err := dev.ReadTexture(q, target, velW, velH)
	if err != nil {
		t.Fatal(err)
	}
	out["ldr"], vps["ldr"] = append([]byte(nil), pix...), vp
	return out, vps
}

func rvG316Hashes(pics map[string][]byte) string {
	var names []string
	for n := range pics {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		h := sha256.Sum256(pics[n])
		b.WriteString(n + " " + hex.EncodeToString(h[:]) + "\n")
	}
	return b.String()
}

// TestReviewG316OffPictures prints the hashes of the three pictures with
// no probes ever set. RV_G316_HASHES_OUT writes them to a file;
// RV_G316_HASHES_WANT names a file (written by the same test in the tree
// without the ticket) they must equal.
func TestReviewG316OffPictures(t *testing.T) {
	long(t) // three renderers, every material variant compiled
	gpuErrs := gpu.ErrorCount()
	pics, _ := rvG316Pictures(t, nil)
	if n := gpu.ErrorCount() - gpuErrs; n != 0 {
		t.Errorf("%d GPU errors while drawing", n)
	}
	got := rvG316Hashes(pics)
	t.Logf("pictures with no probes set:\n%s", got)
	for n, p := range pics {
		lit := 0
		for _, b := range p {
			if b != 0 {
				lit++
			}
		}
		if lit < len(p)/8 {
			t.Errorf("%s: the picture is nearly empty (%d of %d bytes are not zero)", n, lit, len(p))
		}
	}
	if p := os.Getenv("RV_G316_HASHES_OUT"); p != "" {
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if p := os.Getenv("RV_G316_HASHES_WANT"); p != "" {
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != got {
			t.Errorf("the pictures are not the ones of the tree without the ticket:\n%swant:\n%s", got, want)
		}
	}
}
