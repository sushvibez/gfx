//go:build !js

package render

import (
	"bytes"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
)

// TestRepack: letters and icons that were first drawn while much graphics
// memory was in use hold the blocks that the peak took. Repack frees them, and
// the next picture is the same.
func TestRepack(t *testing.T) {
	device, queue := headlessDevice(t)
	const w, h = 400, 300
	target := device.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	font, err := r.NewFont(goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer font.Release()
	icon, err := ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><path d="M4 10A6 6 0 1 0 6 5.500L4 7.500" fill="none" stroke="#fff" stroke-width="2"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	white := RGBA{R: 1, G: 1, B: 1, A: 1}
	picture := func() []byte {
		t.Helper()
		r.Begin(w, h)
		r.PushClipRound(5, 5, w-10, h-10, 9)
		r.FillRect(0, 0, w, h, RGBA{R: 0.2, G: 0.3, B: 0.4, A: 1})
		for i, msdf := range []bool{false, true} {
			r.SetMSDFText(msdf)
			for k := range 5 {
				r.DrawText(font.AtSize(float64(12+3*k)), 20, float32(20+22*k+120*i), "Letters of many sizes", white)
			}
		}
		r.SetMSDFText(false)
		r.FillPath(disc(330, 60, 30, false), white)
		r.DrawSVG(icon, 300, 120, 2, white)
		r.PopClip()
		enc := device.CreateCommandEncoder()
		pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
		if err := r.Flush(pass); err != nil {
			t.Fatal(err)
		}
		pass.End()
		queue.Submit(enc.Finish())
		pix, err := device.ReadTexture(queue, target, w, h)
		if err != nil {
			t.Fatal(err)
		}
		return pix
	}
	held := func() (n int64) {
		for _, b := range gpu.DriverBlocks() {
			n += b >> 20
		}
		return n
	}

	device.WaitIdle()
	before := held()
	var large []*gpu.Buffer
	for range 14 {
		large = append(large, device.CreateBuffer(gpu.BufferVertex|gpu.BufferCopyDst, 32<<20))
	}
	was := picture()
	image := r.NewImage(1, 1, []byte{1, 2, 3, 4}) // one of the caller's
	peak := held()
	for _, b := range large {
		b.Release()
	}
	queue.Flush()
	device.WaitIdle()
	stays := held()
	r.Repack(image.Release, func() { image = r.NewImage(1, 1, []byte{1, 2, 3, 4}) })
	defer func() { image.Release() }()
	after := held()
	t.Logf("the driver holds %d MB, %d at the peak, %d after it, %d repacked", before, peak, stays, after)
	if before > 0 && after > before+130 { // it keeps one block of each kind
		t.Errorf("the driver still holds %d MB, %d before the peak", after, before)
	}
	if !bytes.Equal(was, picture()) {
		t.Error("the picture is another one after it")
	}
	r.Repack(nil, nil) // and again, with nothing to gain
	if !bytes.Equal(was, picture()) {
		t.Error("the picture is another one after the second time")
	}
}
