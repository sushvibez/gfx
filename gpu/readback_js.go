//go:build js

package gpu

import (
	"fmt"
	"strings"
	"syscall/js"
)

// GPU readback in the browser. WebGPU maps buffers asynchronously
// (GPUBuffer.mapAsync returns a promise), so these block the calling
// goroutine on that promise with awaitPromise. That is safe from main and
// from frame code under app.Window.EachFrame, which run on ordinary
// goroutines; it deadlocks if called from inside a js.FuncOf callback,
// because the promise can only settle once the callback has returned to
// the JS event loop.

const mapModeReadJS = 0x1 // GPUMapMode.READ

// readStaging maps a MAP_READ staging buffer and copies size bytes out.
func readStaging(staging *Buffer, size int) ([]byte, error) {
	if _, err := awaitPromise(staging.v.Call("mapAsync", mapModeReadJS, 0, size)); err != nil {
		return nil, fmt.Errorf("gpu: buffer map failed: %w", err)
	}
	if uint8Array.IsUndefined() {
		uint8Array = js.Global().Get("Uint8Array")
	}
	mapped := uint8Array.New(staging.v.Call("getMappedRange", 0, size))
	out := make([]byte, size)
	js.CopyBytesToGo(out, mapped)
	staging.v.Call("unmap")
	return out, nil
}

// ReadTexture copies a width×height region of t back to the CPU as tightly
// packed rows, blocking until the GPU is done — for screenshots, goldens
// and tests, not per-frame use. t needs copy-source usage (render textures
// have it, and on the web so does the canvas texture).
func (d *Device) ReadTexture(q *Queue, t *Texture, width, height int) ([]byte, error) {
	const rowAlign = 256 // WebGPU requires 256-byte-aligned rows for copies
	bpt := max(1, t.bpt)
	row := width * bpt
	paddedRow := (row + rowAlign - 1) / rowAlign * rowAlign
	size := paddedRow * height

	staging := d.CreateBuffer(BufferMapRead|BufferCopyDst, size)
	defer staging.Release()

	enc := d.v.Call("createCommandEncoder")
	enc.Call("copyTextureToBuffer",
		map[string]any{"texture": t.v},
		map[string]any{"buffer": staging.v, "bytesPerRow": paddedRow, "rowsPerImage": height},
		[]any{width, height, 1})
	q.v.Call("submit", []any{enc.Call("finish")})

	padded, err := readStaging(staging, size)
	if err != nil {
		return nil, err
	}
	out := make([]byte, row*height)
	for y := range height {
		copy(out[y*row:(y+1)*row], padded[y*paddedRow:y*paddedRow+row])
	}
	return out, nil
}

// ReadBuffer copies size bytes of b back to the CPU, blocking until the
// GPU is done — for tests and tools, not per-frame use. b needs
// BufferCopySrc usage. WebGPU copies and maps whole 4-byte words, so the
// copy is rounded up (within b) and the result trimmed to size.
func (d *Device) ReadBuffer(q *Queue, b *Buffer, size int) ([]byte, error) {
	if size <= 0 || size > b.Size() {
		return nil, fmt.Errorf("gpu: ReadBuffer size %d outside buffer of %d bytes", size, b.Size())
	}
	n := readSize(size, b.Size())
	staging := d.CreateBuffer(BufferMapRead|BufferCopyDst, n)
	defer staging.Release()
	enc := d.v.Call("createCommandEncoder")
	enc.Call("copyBufferToBuffer", b.v, 0, staging.v, 0, n)
	q.v.Call("submit", []any{enc.Call("finish")})
	out, err := readStaging(staging, n)
	if err != nil {
		return nil, err
	}
	return out[:size], nil
}

// Frame capture: globalThis.gfx.captureFrame() returns a promise of the
// next frame a Surface presents, as {width, height, data} with data an
// RGBA Uint8ClampedArray (ready for new ImageData). The copy is taken in
// Surface.Present, after the frame's commands and before the browser
// composites the canvas, so it is exactly what the program drew. It lets
// tests and tools check a live web build's pixels: page screenshots cannot
// always see a WebGPU canvas (headless Chrome shows it blank).
//
// A request waits for the next frame that acquires a texture; a program
// that only redraws on input captures on its next redraw.

type captureRequest struct{ resolve, reject js.Value }

var (
	captureQueue     []captureRequest
	captureInstalled bool
)

// installCapture defines globalThis.gfx.captureFrame once.
func installCapture() {
	if captureInstalled {
		return
	}
	captureInstalled = true
	g := js.Global()
	ns := g.Get("gfx")
	if ns.IsUndefined() || ns.IsNull() {
		ns = g.Get("Object").New()
		g.Set("gfx", ns)
	}
	promise := g.Get("Promise")
	ns.Set("captureFrame", js.FuncOf(func(js.Value, []js.Value) any {
		var exec js.Func
		exec = js.FuncOf(func(_ js.Value, args []js.Value) any {
			captureQueue = append(captureQueue, captureRequest{resolve: args[0], reject: args[1]})
			exec.Release()
			return nil
		})
		return promise.New(exec)
	}))
}

// captureFrame answers pending captureFrame requests from this frame's
// surface texture. Called from Surface.Present on the frame goroutine.
func (s *Surface) captureFrame() {
	reqs := captureQueue
	captureQueue = nil
	w, h := s.canvas.Get("width").Int(), s.canvas.Get("height").Int()
	px, err := s.dev.ReadTexture(&Queue{s.dev.v.Get("queue")}, s.cur, w, h)
	if err == nil && strings.HasPrefix(string(s.format), "bgra") {
		for i := 0; i+3 < len(px); i += 4 {
			px[i], px[i+2] = px[i+2], px[i]
		}
	}
	for _, r := range reqs {
		if err != nil {
			r.reject.Invoke(js.Global().Get("Error").New(err.Error()))
			continue
		}
		u8 := newUint8Array(len(px)) // the page keeps it: not the scratch
		js.CopyBytesToJS(u8, px)
		data := js.Global().Get("Uint8ClampedArray").New(u8.Get("buffer"))
		r.resolve.Invoke(map[string]any{"width": w, "height": h, "data": data})
	}
}
