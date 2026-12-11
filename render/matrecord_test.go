//go:build !js

package render

import (
	"bytes"
	"io"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// One Material drawn twice in a frame, its colour changed between the two
// draws (as a model's shared material is, Model.mappedMaterial): each draw
// keeps the colour it was queued with. The material table is keyed by what
// a material resolves to, not by its pointer.
func TestMaterialChangedBetweenDraws(t *testing.T) {
	matLibPath = wgpuLib(t)
	device, queue := matDevice()
	if device == nil {
		t.Skip("no headless device")
	}
	const W, H = 128, 128
	target, view, dview, release := drawTargets(device, W, H)
	defer release()
	r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New3D: %v", err)
	}
	defer r.Release()
	m := &Material{Unlit: true}
	defer m.Release()
	cam := core.V3(0, 0, 6)
	vp := core.Mat4Perspective(math.Pi/3, 1, 0.1, 100).Mul(core.Mat4LookAt(cam, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	colours := []RGBA{{R: 1, A: 1}, {G: 1, A: 1}, {B: 1, A: 1}, {R: 1, A: 1}}
	for frame := 0; frame < 2; frame++ {
		r.Begin(vp, core.V3(-0.3, -1, -0.4), cam)
		for i, c := range colours {
			m.Color = c
			r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(float32(i)*1.5-2.25, 0, 0)), m)
		}
		// Red, green, blue, and red again: the last is not the record the
		// material holds (blue's), so it takes a fourth.
		if len(r.mmats) != 4 || len(r.minst) != 4 {
			t.Fatalf("frame %d: %d material records for %d draws, want 4 and 4", frame, len(r.mmats), len(r.minst))
		}
		enc := device.CreateCommandEncoder()
		if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatalf("Render: %v", err)
		}
		queue.Submit(enc.Finish())
		pix, err := device.ReadTexture(queue, target, W, H)
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		for i, c := range colours {
			x, y := pixelOf(vp, core.V3(float32(i)*1.5-2.25, 0, 0), W, H)
			o := (y*W + x) * 4
			got := [3]bool{pix[o] > 200, pix[o+1] > 200, pix[o+2] > 200}
			want := [3]bool{c.R > 0, c.G > 0, c.B > 0}
			if got != want {
				t.Errorf("frame %d, cube %d: pixel %v, want the colour %+v it was queued with", frame, i, pix[o:o+3], c)
			}
		}
	}
}

// A material drawn by many draws unchanged takes one record, and the
// default material (a nil one) is one material.
func TestMaterialTableShared(t *testing.T) {
	r := &Renderer3D{pickTag: -1, matStamp: matStamps.Add(1)} // as after a Begin
	a, b := &Material{Roughness: 0.4}, &Material{Roughness: 0.4}
	for i := 0; i < 10; i++ {
		r.drawInstanced(&Mesh{}, []core.Mat4{core.Mat4Identity()}, a, nil, nil)
		r.drawInstanced(&Mesh{}, []core.Mat4{core.Mat4Identity(), core.Mat4Identity()}, b, nil, nil)
		r.drawInstanced(&Mesh{}, []core.Mat4{core.Mat4Identity()}, nil, nil, nil)
	}
	if len(r.mmats) != 3 || len(r.minst) != 40 {
		t.Fatalf("%d material records and %d instances, want 3 and 40", len(r.mmats), len(r.minst))
	}
	for i, it := range r.mitems {
		for k := 0; k < it.count; k++ {
			if got := r.minst[it.base+k].mat; got != uint32(i%3) {
				t.Fatalf("item %d instance %d: material %d, want %d", i, k, got, i%3)
			}
		}
	}
	// A skinned draw's palette base is the word itself, whatever its size.
	pal := &skinPalette{base: 1<<24 + 1} // not a float32
	r.skinFailed = true                  // no device: the pipelines are not built, the record is still written
	r.drawInstanced(&Mesh{}, []core.Mat4{core.Mat4Identity()}, a, nil, pal)
	if got := r.minst[len(r.minst)-1].palette; got != 1<<24+1 {
		t.Errorf("palette base %d, want %d", got, 1<<24+1)
	}
}

// A model matrix that is not affine is drawn as its affine part, and said
// so once.
func TestNonAffineModel(t *testing.T) {
	var buf bytes.Buffer
	defer func(w io.Writer) { nonAffineOut, nonAffineOnce = w, sync.Once{} }(nonAffineOut)
	nonAffineOut, nonAffineOnce = &buf, sync.Once{}
	r := &Renderer3D{pickTag: -1}
	proj := core.Mat4Perspective(1, 1, 0.1, 10)
	affine := core.Mat4Translate(core.V3(1, 2, 3)).Mul(core.Mat4RotateY(0.5))
	r.DrawMaterial(&Mesh{}, affine, nil)
	if buf.Len() != 0 {
		t.Fatalf("an affine matrix was reported: %s", buf.String())
	}
	r.DrawMaterial(&Mesh{}, proj, nil)
	r.DrawInstanced(&Mesh{}, []core.Mat4{affine, proj}, nil)
	if n := strings.Count(buf.String(), "not affine"); n != 1 {
		t.Errorf("%d reports for two non-affine draws, want one: %q", n, buf.String())
	}
	want := proj
	want[3], want[7], want[11], want[15] = 0, 0, 0, 1
	if got := r.minst[1].model(); got != want {
		t.Errorf("the record holds %v, want the matrix's three rows %v", got, want)
	}
	if r.mitems[1].model != want {
		t.Errorf("the item's matrix (the depth passes' cull) is %v, want %v", r.mitems[1].model, want)
	}
	if r.minst[0].model() != affine || r.minst[2].model() != affine || r.minst[3].model() != want {
		t.Error("the other records are not their matrices")
	}
}
