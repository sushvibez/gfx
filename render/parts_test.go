//go:build !js

package render

import (
	"bytes"
	"math"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// TestUploadInParts: a mesh uploaded a few bytes at a time is the mesh.
func TestUploadInParts(t *testing.T) {
	matLibPath = wgpuLib(t)
	device, queue := matDevice()
	if device == nil {
		t.Skip("no headless device")
	}
	r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	var verts []Vertex3D
	var idx []uint32
	const n = 24
	for i := range n {
		for j := range n {
			a, b := 2*math.Pi*float64(i)/(n-1), math.Pi*float64(j)/(n-1)
			p := core.V3(float32(math.Cos(a)*math.Sin(b)), float32(math.Sin(a)*math.Sin(b)), float32(math.Cos(b)))
			verts = append(verts, Vertex3D{Pos: p, Normal: p})
			if k := uint32(i*n + j); i < n-1 && j < n-1 {
				idx = append(idx, k, k+1, k+n, k+1, k+n+1, k+n)
			}
		}
	}
	d := PrepareMesh(verts, idx)
	shot := func(m *Mesh) []byte {
		const w = 96
		eye := core.V3(0, -4, 1)
		r.Begin(core.Mat4Perspective(1, 1, 0.1, 50).Mul(core.Mat4LookAt(eye, core.Vec3{}, core.V3(0, 0, 1))), core.V3(-0.3, 1, -0.4), eye)
		r.Draw(m, core.Mat4Identity(), RGBA{1, 0.8, 0.3, 1})
		target := device.CreateRenderTexture(w, w, gpu.FormatRGBA8Unorm)
		view, depth := target.CreateView(), device.CreateDepthTexture(w, w)
		dv := depth.CreateView()
		defer func() { dv.Release(); depth.Release(); view.Release(); target.Release() }()
		enc := device.CreateCommandEncoder()
		if err := r.Render(enc, view, dv, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		queue.Submit(enc.Finish())
		pix, err := device.ReadTexture(queue, target, w, w)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	whole := r.Upload(d)
	defer whole.Release()
	u := r.UploadInParts(d)
	defer u.Release()
	sum, steps := 0, 0
	for u.Mesh() == nil {
		k := u.Step(1021)
		if k <= 0 || k > 1021 {
			t.Fatalf("a portion of %d bytes", k)
		}
		sum, steps = sum+k, steps+1
	}
	if sum != d.Bytes() || steps < sum/1021 || u.Step(1000) != 0 {
		t.Errorf("%d bytes in %d portions, the mesh has %d", sum, steps, d.Bytes())
	}
	a, b := shot(whole), shot(u.Mesh())
	if !bytes.Equal(a, b) {
		t.Error("it looks different")
	}
	if bytes.Equal(a, make([]byte, len(a))) || a[(48*96+48)*4] < 40 {
		t.Error("nothing shows")
	}
	if r.UploadInParts(nil) != nil || (*MeshUpload)(nil).Mesh() != nil {
		t.Error("nothing gives something")
	}
	(*MeshUpload)(nil).Release()
	if room := r.UploadRoom(); room <= 0 {
		t.Errorf("room for %d bytes with nothing under way", room)
	}
}

// TestStrokeJoins: a curve needs no joins at its many points and has no gaps
// without them; a corner is round.
func TestStrokeJoins(t *testing.T) {
	const w, h = 64, 64
	white := RGBA{R: 1, G: 1, B: 1, A: 1}
	var count int
	draw := func(p *Path, width float32) func(x, y int) int {
		pix := drawClipped(t, w, h, func(r *Renderer2D) {
			before := len(r.verts)
			r.StrokePathAA(p, width, white)
			count = (len(r.verts) - before) / floatsPerVertex
		})
		return func(x, y int) int { return int(pix[(y*w+x)*4]) }
	}
	for _, back := range []bool{false, true} {
		at := draw(disc(32, 32, 20, back), 6)
		if count > 48*18+2*12*9 {
			t.Errorf("a circle of 48 points takes %d vertices", count)
		}
		for i := range 720 {
			a := 2 * math.Pi * float64(i) / 720
			if v := at(int(32+20*math.Cos(a)), int(32+20*math.Sin(a))); v < 250 {
				t.Fatalf("a gap at %d degrees: %d", i/2, v)
			}
		}
	}
	p := NewPath()
	p.MoveTo(10, 50)
	p.LineTo(32, 14)
	p.LineTo(54, 50)
	at := draw(p, 8)
	if count < 3*12*9 {
		t.Errorf("a corner and two ends take %d vertices", count)
	}
	if at(32, 14) < 250 || at(32, 11) < 250 || at(32, 5) > 5 {
		t.Errorf("the corner: %d %d %d", at(32, 14), at(32, 11), at(32, 5))
	}
}
