//go:build !js

package render

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/gpu"
)

// clipFrame draws 50 rounded clips with a quad under each; shift moves
// every clip by that many pixels, n > 50 adds more.
func clipFrame(r *Renderer2D, w, h, n int, shift float32) {
	r.Begin(w, h)
	for i := 0; i < n; i++ {
		x, y := float32(i%10)*32+shift, float32(i/10)*40
		r.PushClipRound(x+2, y+2, 28, 36, 8)
		r.FillRect(x, y, 32, 40, RGBA{R: float32(i%5) / 4, G: 0.6, B: 1 - float32(i%7)/6, A: 1})
		r.PopClip()
	}
}

// A frame that clips as the last one did writes no clip uniforms, and
// draws what it drew when every slot was written every frame.
func TestClipPoolWrites(t *testing.T) {
	dev, q := headlessDevice(t)
	const W, H = 320, 240
	target := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	// The frames of a run: still, still, every clip moved, more clips,
	// fewer again (slots change the shape they hold).
	steps := []struct {
		n     int
		shift float32
	}{{50, 0}, {50, 0}, {50, 3}, {60, 3}, {50, 0}, {50, 0}}
	run := func(every bool) (pics [][]byte, writes []int64, allocs float64) {
		clipWriteEvery = every
		defer func() { clipWriteEvery = false }()
		r, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Release()
		flush := func() {
			enc := dev.CreateCommandEncoder()
			pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
			if err := r.Flush(pass); err != nil {
				t.Fatal(err)
			}
			pass.End()
			q.Submit(enc.Finish())
		}
		for _, s := range steps {
			clipFrame(r, W, H, s.n, s.shift)
			gpu.ResetUploadStats()
			flush()
			bc, _, _, _ := gpu.UploadStats()
			writes = append(writes, bc)
			pix, err := dev.ReadTexture(q, target, W, H)
			if err != nil {
				t.Fatal(err)
			}
			pics = append(pics, pix)
		}
		allocs = testing.AllocsPerRun(20, func() {
			clipFrame(r, W, H, 50, 0)
			flush()
		})
		return
	}
	wantPix, before, beforeAllocs := run(true)
	gotPix, after, afterAllocs := run(false)
	t.Logf("50 rounded clips, buffer writes a frame (still, still, moved, 60 clips, 50, still): written every frame %v, written when changed %v", before, after)
	t.Logf("allocs a still frame: %.0f and %.0f", beforeAllocs, afterAllocs)
	for i := range wantPix {
		if !bytes.Equal(wantPix[i], gotPix[i]) {
			t.Errorf("frame %d: another picture when the clip slots are written only when changed", i)
		}
	}
	if bytes.Equal(gotPix[1], gotPix[2]) {
		t.Error("moving the clips changed nothing: the frame tests no clip")
	}
	if d := before[1] - after[1]; d != 51 {
		t.Errorf("a still frame saved %d buffer writes, want 51 (50 clips and the identity)", d)
	}
	if after[2] != before[2]-1 { // the identity slot is as it was
		t.Errorf("a frame whose clips all moved made %d buffer writes, want %d", after[2], before[2]-1)
	}
}

func BenchmarkClipFrame(b *testing.B) {
	for _, every := range []bool{true, false} {
		name := "changed"
		if every {
			name = "every"
		}
		b.Run(name, func(b *testing.B) {
			clipWriteEvery = every
			defer func() { clipWriteEvery = false }()
			dev, q := headlessDevice(b)
			const W, H = 320, 240
			target := dev.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
			defer target.Release()
			view := target.CreateView()
			defer view.Release()
			r, err := New2D(dev, q, gpu.FormatRGBA8Unorm)
			if err != nil {
				b.Fatal(err)
			}
			defer r.Release()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				clipFrame(r, W, H, 50, 0)
				enc := dev.CreateCommandEncoder()
				pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
				if err := r.Flush(pass); err != nil {
					b.Fatal(err)
				}
				pass.End()
				q.Submit(enc.Finish())
			}
		})
	}
}
