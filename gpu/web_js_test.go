//go:build js

package gpu

import (
	"bytes"
	"fmt"
	"syscall/js"
	"testing"
	"time"
)

// Tests of the browser backend. They need a browser with WebGPU, so they
// run through scripts/web-test.sh (headless Chrome), not `go test`:
//
//	scripts/web-test.sh ./gpu -test.run TestWeb -test.v
//
// Under Node (go_js_wasm_exec) there is no navigator.gpu and they skip.

var (
	webDev      *Device
	webQueue    *Queue
	webDevErr   error
	webUncaught []string // messages of uncapturederror events
	webLost     string   // the device-lost message, once lost
)

// webDevice returns the one device the tests share, or skips.
func webDevice(t *testing.T) (*Device, *Queue) {
	t.Helper()
	if webDev == nil && webDevErr == nil {
		webDevErr = func() error {
			inst, err := NewInstance()
			if err != nil {
				return err
			}
			adapter, err := inst.RequestAdapter(nil)
			if err != nil {
				return err
			}
			d, err := adapter.RequestDevice()
			if err != nil {
				return err
			}
			d.v.Call("addEventListener", "uncapturederror", js.FuncOf(func(_ js.Value, args []js.Value) any {
				webUncaught = append(webUncaught, args[0].Get("error").Get("message").String())
				return nil
			}))
			d.v.Get("lost").Call("then", js.FuncOf(func(_ js.Value, args []js.Value) any {
				webLost = args[0].Get("reason").String() + ": " + args[0].Get("message").String()
				return nil
			}))
			webDev, webQueue = d, d.Queue()
			return nil
		}()
	}
	if webDevErr != nil {
		t.Skip(webDevErr)
	}
	return webDev, webQueue
}

// webErrors opens validation, out-of-memory and internal error scopes and
// returns the function that closes them and reports what they caught,
// along with any uncaptured error and a lost device.
func webErrors(t *testing.T, d *Device) func() []string {
	t.Helper()
	filters := []string{"validation", "out-of-memory", "internal"}
	for _, f := range filters {
		d.v.Call("pushErrorScope", f)
	}
	before := len(webUncaught)
	return func() []string {
		var errs []string
		for i := len(filters) - 1; i >= 0; i-- {
			e, err := awaitPromise(d.v.Call("popErrorScope"))
			if err != nil {
				errs = append(errs, "popErrorScope: "+err.Error())
			} else if e.Truthy() {
				errs = append(errs, filters[i]+": "+e.Get("message").String())
			}
		}
		for _, m := range webUncaught[before:] {
			errs = append(errs, "uncaptured: "+m)
		}
		if webLost != "" {
			errs = append(errs, "device lost: "+webLost)
		}
		return errs
	}
}

// webNoErrors is webErrors for a test that expects none.
func webNoErrors(t *testing.T, d *Device) func() {
	t.Helper()
	done := webErrors(t, d)
	return func() {
		t.Helper()
		for _, e := range done() {
			t.Error(e)
		}
	}
}

func webIdle(t *testing.T, q *Queue) {
	t.Helper()
	if _, err := awaitPromise(q.v.Call("onSubmittedWorkDone")); err != nil {
		t.Fatal(err)
	}
}

// webReadTexels reads a w×h×depth block of one mip level back, tightly
// packed, starting at (x, y, z) where z is the array layer or the slice.
func webReadTexels(t *testing.T, d *Device, q *Queue, tex *Texture, mip, x, y, z, w, h, depth int) []byte {
	t.Helper()
	bpt := max(1, tex.bpt)
	row := w * bpt
	padded := (row + 255) / 256 * 256
	size := padded * h * depth
	staging := d.CreateBuffer(BufferMapRead|BufferCopyDst, size)
	defer staging.Release()
	enc := d.v.Call("createCommandEncoder")
	enc.Call("copyTextureToBuffer",
		map[string]any{"texture": tex.v, "mipLevel": mip, "origin": []any{x, y, z}},
		map[string]any{"buffer": staging.v, "bytesPerRow": padded, "rowsPerImage": h},
		[]any{w, h, depth})
	q.v.Call("submit", []any{enc.Call("finish")})
	raw, err := readStaging(staging, size)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 0, row*h*depth)
	for i := range h * depth {
		out = append(out, raw[i*padded:i*padded+row]...)
	}
	return out
}

// pattern is n bytes that differ by position and by seed.
func pattern(n, seed int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/251 + seed*31 + 3)
	}
	return b
}

func webSame(t *testing.T, what string, got, want []byte) {
	t.Helper()
	if !bytes.Equal(got, want) {
		at := 0
		for at < len(got) && at < len(want) && got[at] == want[at] {
			at++
		}
		t.Errorf("%s: read back %d bytes, want %d; first difference at byte %d", what, len(got), len(want), at)
	}
}

// Buffer writes arrive whole and where they were aimed: at an offset, back
// to back (each must be copied when it is made, not when the queue is
// flushed), and after the size of the write goes up and down again.
func TestWebWriteBuffer(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const size = 4096
	a := d.CreateBuffer(BufferCopySrc|BufferCopyDst, size)
	b := d.CreateBuffer(BufferCopySrc|BufferCopyDst, size)
	defer a.Release()
	defer b.Release()

	wantA, wantB := pattern(size, 1), pattern(size, 2)
	q.WriteBuffer(a, 0, wantA)
	q.WriteBuffer(b, 0, wantB)
	// Small writes at offsets, alternating between the two buffers.
	for i := range 16 {
		off, n := 64+i*200, 4+i*8
		pa, pb := pattern(n, 10+i), pattern(n, 50+i)
		q.WriteBuffer(a, off, pa)
		q.WriteBuffer(b, off+8, pb)
		copy(wantA[off:], pa)
		copy(wantB[off+8:], pb)
	}
	// A large write to another buffer in between, then small ones again.
	big := d.CreateBuffer(BufferCopySrc|BufferCopyDst, 3<<20)
	defer big.Release()
	wantBig := pattern(3<<20, 7)
	q.WriteBuffer(big, 0, wantBig)
	tail := pattern(12, 99)
	q.WriteBuffer(a, size-12, tail)
	copy(wantA[size-12:], tail)
	q.WriteBuffer(big, 1<<20, tail)
	copy(wantBig[1<<20:], tail)

	for _, c := range []struct {
		name string
		buf  *Buffer
		want []byte
	}{{"a", a, wantA}, {"b", b, wantB}, {"big", big, wantBig}} {
		got, err := d.ReadBuffer(q, c.buf, len(c.want))
		if err != nil {
			t.Fatal(err)
		}
		webSame(t, "buffer "+c.name, got, c.want)
	}
}

// Whole textures and bands of rows, in formats of one, four and eight
// bytes a texel.
func TestWebWriteTextureRows(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const w, h = 70, 40
	for _, f := range []TextureFormat{FormatR8Unorm, FormatRGBA8Unorm, FormatRGBA16Float} {
		bpt := BytesPerTexel(f)
		finite := func(b []byte) []byte {
			if f == FormatRGBA16Float {
				for i := 1; i < len(b); i += 2 {
					b[i] &= 0x3f // no infinities or NaNs, which a copy may rewrite
				}
			}
			return b
		}
		want := finite(pattern(w*h*bpt, 1))
		tex := d.CreateTexture2D(w, h, f, TextureCopySrc|TextureCopyDst|TextureBinding)
		q.WriteTexture(tex, w, h, want)
		for i, band := range [][2]int{{0, 1}, {7, 5}, {33, 7}} {
			y, rows := band[0], band[1]
			p := finite(pattern(w*rows*bpt, 20+i))
			q.WriteTextureRows(tex, w, y, rows, p)
			copy(want[y*w*bpt:], p)
		}
		got, err := d.ReadTexture(q, tex, w, h)
		tex.Release()
		if err != nil {
			t.Fatal(err)
		}
		webSame(t, FormatName(f), got, want)
	}
}

func TestWebWriteTextureMip(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const size = 64
	mips := MipLevels(size, size)
	tex := d.CreateTexture2DMips(size, size, FormatRGBA8Unorm, TextureCopySrc|TextureCopyDst|TextureBinding, mips)
	defer tex.Release()
	var want [][]byte
	for m := range mips {
		s := max(size>>m, 1)
		want = append(want, pattern(s*s*4, m))
		q.WriteTextureMip(tex, m, s, s, want[m])
	}
	for m := range mips {
		s := max(size>>m, 1)
		webSame(t, fmt.Sprintf("mip %d", m), webReadTexels(t, d, q, tex, m, 0, 0, 0, s, s, 1), want[m])
	}
}

func TestWebWriteTextureRegion(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const w, h, layers = 48, 32, 3
	tex := d.CreateTexture2DArray(w, h, layers, FormatRGBA8Unorm, TextureCopySrc|TextureCopyDst|TextureBinding)
	defer tex.Release()
	var want [][]byte
	for l := range layers {
		want = append(want, pattern(w*h*4, l))
		q.WriteTextureLayer(tex, l, w, h, want[l])
	}
	// Blocks inside layers 0 and 2; layer 1 stays as written.
	for i, r := range [][5]int{{0, 4, 6, 8, 5}, {2, 0, 0, 48, 1}, {2, 40, 20, 8, 12}} {
		l, x, y, rw, rh := r[0], r[1], r[2], r[3], r[4]
		p := pattern(rw*rh*4, 40+i)
		q.WriteTextureRegion(tex, l, x, y, rw, rh, p)
		for row := range rh {
			copy(want[l][((y+row)*w+x)*4:], p[row*rw*4:(row+1)*rw*4])
		}
	}
	for l := range layers {
		webSame(t, fmt.Sprintf("layer %d", l), webReadTexels(t, d, q, tex, 0, 0, 0, l, w, h, 1), want[l])
	}
}

func TestWebWriteTexture3D(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const w, h, depth = 20, 12, 6
	for _, f := range []TextureFormat{FormatR8Unorm, FormatRGBA8Unorm} {
		want := pattern(w*h*depth*BytesPerTexel(f), 5)
		tex := d.CreateTexture3D(w, h, depth, f, TextureCopySrc|TextureCopyDst|TextureBinding)
		q.WriteTexture3D(tex, w, h, depth, want)
		got := webReadTexels(t, d, q, tex, 0, 0, 0, 0, w, h, depth)
		tex.Release()
		webSame(t, "3d "+FormatName(f), got, want)
	}
}

// A one-off upload far above what the scratch array keeps is followed by
// small writes that still arrive intact.
func TestWebWriteLargeThenSmall(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const side = 2048 // 16 MiB of RGBA8
	tex := d.CreateTexture2D(side, side, FormatRGBA8Unorm, TextureCopySrc|TextureCopyDst|TextureBinding)
	defer tex.Release()
	want := pattern(side*side*4, 3)
	q.WriteTexture(tex, side, side, want)
	small := d.CreateBuffer(BufferCopySrc|BufferCopyDst, 256)
	defer small.Release()
	wantSmall := pattern(256, 8)
	q.WriteBuffer(small, 0, wantSmall)
	got, err := d.ReadTexture(q, tex, side, side)
	if err != nil {
		t.Fatal(err)
	}
	webSame(t, "16 MiB texture", got, want)
	gotSmall, err := d.ReadBuffer(q, small, 256)
	if err != nil {
		t.Fatal(err)
	}
	webSame(t, "small buffer after it", gotSmall, wantSmall)
}

// webClearCopy records a pass that clears src to c and a copy of src into
// dst, and returns the encoder with both recorded and nothing submitted.
func webClearCopy(d *Device, src, dst *Texture, view *TextureView, w, h int, c Color) *CommandEncoder {
	enc := d.CreateCommandEncoder()
	enc.BeginRenderPass(view, c).End()
	enc.v.Call("copyTextureToTexture",
		map[string]any{"texture": src.v}, map[string]any{"texture": dst.v}, []any{w, h, 1})
	return enc
}

func webWantColor(t *testing.T, what string, d *Device, q *Queue, tex *Texture, w, h int, rgba [4]byte) {
	t.Helper()
	got, err := d.ReadTexture(q, tex, w, h)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(got); i += 4 {
		if [4]byte(got[i:i+4]) != rgba {
			t.Errorf("%s: texel %d is %v, want %v", what, i/4, got[i:i+4], rgba)
			return
		}
	}
}

// A texture released right after the frame that drew into it was
// submitted, and one released while that frame is still being recorded
// (which the native backend allows: the command buffer holds it), both
// give the frame its picture and no validation error.
func TestWebTextureReleaseAroundSubmit(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	const w, h = 64, 64
	usage := TextureCopySrc | TextureCopyDst | TextureBinding

	// Released after Submit.
	src := d.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	dst := d.CreateTexture2D(w, h, FormatRGBA8Unorm, usage)
	view := src.CreateView()
	enc := webClearCopy(d, src, dst, view, w, h, Color{R: 1, A: 1})
	q.Submit(enc.Finish())
	view.Release()
	src.Release()
	webWantColor(t, "released after submit", d, q, dst, w, h, [4]byte{255, 0, 0, 255})
	dst.Release()

	// Released between recording and Submit.
	src = d.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	dst = d.CreateTexture2D(w, h, FormatRGBA8Unorm, usage)
	view = src.CreateView()
	enc = webClearCopy(d, src, dst, view, w, h, Color{G: 1, A: 1})
	view.Release()
	src.Release()
	q.Submit(enc.Finish())
	webWantColor(t, "released before submit", d, q, dst, w, h, [4]byte{0, 255, 0, 255})
	dst.Release()

	// Two encoders open, the texture used by the one submitted last.
	src = d.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	dst = d.CreateTexture2D(w, h, FormatRGBA8Unorm, usage)
	other := d.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	otherView := other.CreateView()
	view = src.CreateView()
	enc = webClearCopy(d, src, dst, view, w, h, Color{B: 1, A: 1})
	first := d.CreateCommandEncoder()
	first.BeginRenderPass(otherView, Color{}).End()
	src.Release()
	q.Submit(first.Finish())
	q.Submit(enc.Finish())
	webWantColor(t, "released with two encoders open", d, q, dst, w, h, [4]byte{0, 0, 255, 255})
	dst.Release()
	other.Release()
}

// Release destroys at once when no encoder is open, waits for the Submit
// that closes the last one otherwise, and gives up on (rather than holds
// for ever) what waits behind an encoder that is never submitted.
func TestWebReleaseBookkeeping(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	if openEncoders != 0 || len(doomed) != 0 {
		t.Fatalf("at the start: %d encoders open, %d textures waiting", openEncoders, len(doomed))
	}
	tex := func() *Texture { return d.CreateRenderTexture(8, 8, FormatRGBA8Unorm) }
	a := tex()
	a.Release()
	a.Release() // a second Release is harmless
	if len(doomed) != 0 {
		t.Errorf("released with no encoder open: %d waiting, want 0", len(doomed))
	}

	enc := d.CreateCommandEncoder()
	b := tex()
	enc.BeginRenderPass(b.CreateView(), Color{}).End()
	b.Release()
	if len(doomed) != 1 {
		t.Errorf("released with an encoder open: %d waiting, want 1", len(doomed))
	}
	q.Submit(enc.Finish())
	if len(doomed) != 0 || openEncoders != 0 {
		t.Errorf("after the submit: %d waiting, %d encoders open, want 0 and 0", len(doomed), openEncoders)
	}

	// An encoder that is never submitted.
	d.CreateCommandEncoder()
	c := tex()
	c.Release()
	for range doomedMaxAge - 1 {
		enc := d.CreateCommandEncoder()
		q.Submit(enc.Finish())
	}
	if len(doomed) != 1 {
		t.Errorf("before the age bound: %d waiting, want 1", len(doomed))
	}
	enc = d.CreateCommandEncoder()
	q.Submit(enc.Finish())
	if len(doomed) != 0 {
		t.Errorf("past the age bound: %d waiting, want 0", len(doomed))
	}
	openEncoders = 0 // forget the abandoned encoder for the tests that follow
}

// What the browser does when a texture is destroyed between recording and
// submit: the submit is a validation error. This is why Texture.Release
// waits for open encoders.
func TestWebDestroyBeforeSubmitIsAnError(t *testing.T) {
	d, q := webDevice(t)
	done := webErrors(t, d)
	const w, h = 16, 16
	src := d.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	dst := d.CreateTexture2D(w, h, FormatRGBA8Unorm, TextureCopySrc|TextureCopyDst)
	enc := webClearCopy(d, src, dst, src.CreateView(), w, h, Color{R: 1, A: 1})
	src.v.Call("destroy")
	q.Submit(enc.Finish())
	webIdle(t, q)
	errs := done()
	if len(errs) == 0 {
		t.Error("no error from submitting a command buffer that uses a destroyed texture")
	}
	for _, e := range errs {
		t.Log(e)
	}
	webUncaught = nil
	dst.Release()
}

// The canvas's current texture is the browser's: releasing the wrapper
// must leave it usable for the rest of the frame.
func TestWebCanvasTextureNotDestroyed(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("no document")
	}
	canvas := doc.Call("createElement", "canvas")
	inst, _ := NewInstance()
	s, err := inst.CreateSurfaceCanvas(canvas)
	if err != nil {
		t.Skip(err)
	}
	const w, h = 32, 32
	s.Configure(d, w, h, FormatRGBA8Unorm)
	tex, _ := s.CurrentTexture()
	view := tex.CreateView()
	tex.Release()
	enc := d.CreateCommandEncoder()
	enc.BeginRenderPass(view, Color{R: 1, G: 1, A: 1}).End()
	q.Submit(enc.Finish())
	again, _ := s.CurrentTexture() // the same texture until the frame ends
	webWantColor(t, "canvas", d, q, again, w, h, [4]byte{255, 255, 0, 255})
	s.Present()
	s.Release()
}

// Many large render targets made, drawn into and released in a row, as a
// window being resized does: with Release destroying them the device
// never holds more than a few.
func TestWebTextureChurn(t *testing.T) {
	d, q := webDevice(t)
	done := webErrors(t, d)
	const side, rounds, perRound = 2048, 24, 16 // 16 targets of 32 MiB a round, 12 GiB in all
	start := time.Now()
	var worst time.Duration
	failedAt := -1
	for r := range rounds {
		roundStart := time.Now()
		// One "frame": fifteen HDR targets and a depth buffer, all drawn.
		var texs []*Texture
		enc := d.CreateCommandEncoder()
		for range perRound - 1 {
			tex := d.CreateRenderTexture(side, side, FormatRGBA16Float)
			texs = append(texs, tex)
			enc.BeginRenderPass(tex.CreateView(), Color{R: 0.5, A: 1}).End()
		}
		depth := d.CreateDepthTexture(side, side)
		texs = append(texs, depth)
		q.Submit(enc.Finish())
		for _, tex := range texs {
			tex.Release()
		}
		webIdle(t, q) // also lets the browser's event loop (and its GC) run
		worst = max(worst, time.Since(roundStart))
		if webLost != "" || len(webUncaught) > 0 {
			failedAt = r
			break
		}
	}
	errs := done()
	t.Logf("%d rounds of %d × %d² targets in %v (slowest round %v); device counts %d bytes live",
		rounds, perRound, side, time.Since(start).Round(time.Millisecond), worst.Round(time.Millisecond), d.AllocatedBytes())
	if failedAt >= 0 {
		t.Errorf("stopped in round %d", failedAt)
	}
	for _, e := range errs {
		t.Error(e)
	}
}

// TestWebWritePerf times the upload paths. It asserts nothing: the numbers
// are for comparing two builds (run with -test.v).
func TestWebWritePerf(t *testing.T) {
	d, q := webDevice(t)
	defer webNoErrors(t, d)()
	heap := func() float64 {
		m := js.Global().Get("performance").Get("memory")
		if !m.Truthy() {
			return 0
		}
		return m.Get("usedJSHeapSize").Float()
	}

	buf := d.CreateBuffer(BufferCopyDst|BufferUniform, 1<<20)
	defer buf.Release()
	for _, c := range []struct{ size, count int }{{64, 50000}, {256, 50000}, {4096, 20000}, {65536, 2000}} {
		data := pattern(c.size, 1)
		best := time.Duration(1 << 62)
		for range 3 {
			h0 := heap()
			start := time.Now()
			for i := range c.count {
				q.WriteBuffer(buf, (i%64)*256, data)
			}
			call := time.Since(start)
			h1 := heap()
			webIdle(t, q)
			total := time.Since(start)
			if call < best {
				best = call
				t.Logf("WriteBuffer %6d B × %5d: %8.1f ms in the calls (%6.0f ns each, %7.0f writes/ms), %8.1f ms until the GPU is done, JS heap %+.1f MiB",
					c.size, c.count, ms(call), float64(call.Nanoseconds())/float64(c.count), float64(c.count)/ms(call), ms(total), (h1-h0)/(1<<20))
			}
		}
	}

	// A glyph-atlas band: 1024 × 16 RGBA8, as the 2D renderer uploads.
	atlas := d.CreateTexture2D(1024, 1024, FormatRGBA8Unorm, TextureCopyDst|TextureBinding)
	defer atlas.Release()
	band := pattern(1024*16*4, 2)
	const bands = 5000
	start := time.Now()
	for i := range bands {
		q.WriteTextureRows(atlas, 1024, (i%63)*16, 16, band)
	}
	call := time.Since(start)
	webIdle(t, q)
	t.Logf("WriteTextureRows 64 KiB × %d: %.1f ms in the calls (%.0f ns each), %.1f ms until the GPU is done",
		bands, ms(call), float64(call.Nanoseconds())/bands, ms(time.Since(start)))

	// Small blocks, as an atlas taking one glyph at a time: before and
	// after a large upload, so that whatever array the backend keeps is
	// small the first time and at its largest the second.
	glyph := pattern(16*16*4, 5)
	const glyphs = 20000
	for _, when := range []string{"before", "after"} {
		start = time.Now()
		for i := range glyphs {
			q.WriteTextureRegion(atlas, 0, (i%60)*16, (i/60%60)*16, 16, 16, glyph)
		}
		call = time.Since(start)
		webIdle(t, q)
		t.Logf("WriteTextureRegion 1 KiB × %d, %s an 8 MiB upload: %.1f ms in the calls (%.0f ns each), %.1f ms until the GPU is done",
			glyphs, when, ms(call), float64(call.Nanoseconds())/glyphs, ms(time.Since(start)))
		large := d.CreateBuffer(BufferCopyDst, 8<<20)
		q.WriteBuffer(large, 0, make([]byte, 8<<20))
		large.Release()
	}

	const side = 2048 // 16 MiB
	tex := d.CreateTexture2D(side, side, FormatRGBA8Unorm, TextureCopyDst|TextureBinding)
	defer tex.Release()
	pixels := pattern(side*side*4, 3)
	const uploads = 20
	var calls, totals time.Duration
	bestCall := time.Duration(1 << 62)
	h0 := heap()
	for range uploads {
		start := time.Now()
		q.WriteTexture(tex, side, side, pixels)
		c := time.Since(start)
		webIdle(t, q)
		calls += c
		totals += time.Since(start)
		bestCall = min(bestCall, c)
	}
	t.Logf("WriteTexture 16 MiB × %d: %.2f ms a call (best %.2f), %.2f ms each until the GPU is done, JS heap %+.1f MiB",
		uploads, ms(calls)/uploads, ms(bestCall), ms(totals)/uploads, (heap()-h0)/(1<<20))
}

func ms(d time.Duration) float64 { return float64(d.Nanoseconds()) / 1e6 }
