//go:build !js

package gpu

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

// asyncMaps holds each in-flight async map's status (0 = not yet), keyed
// by the id carried in the callback's first userdata. The callback receives
// (status, WGPUStringView message, ud1, ud2): the by-value StringView is
// one pointer argument on Win64 and two register arguments on SysV, so
// userdata1 is the third argument on Windows and the fourth elsewhere.
var (
	asyncMaps  sync.Map // uintptr -> *atomic.Uint32
	asyncNext  atomic.Uintptr
	asyncMapCB = sync.OnceValue(func() uintptr {
		return ffi.Callback(func(status, _, a, b, _ uintptr) uintptr {
			ud1 := b
			if runtime.GOOS == "windows" {
				ud1 = a
			}
			if v, ok := asyncMaps.Load(ud1); ok {
				v.(*atomic.Uint32).Store(uint32(status) | 0x100) // 0x100: fired
			}
			return 0
		})
	})
)

// ReadTextureAsync copies a width×height region of t to a staging buffer
// and asks for it to be mapped, without waiting. Poll the result.
func (d *Device) ReadTextureAsync(q *Queue, t *Texture, width, height int) *Readback {
	const rowAlign = 256
	bpt := max(1, t.bpt)
	r := &Readback{d: d, row: width * bpt, height: height}
	r.padded = (r.row + rowAlign - 1) / rowAlign * rowAlign
	size := r.padded * height
	r.staging = d.CreateBuffer(BufferMapRead|BufferCopyDst, size)

	enc := d.CreateCommandEncoder()
	src := imageCopyTexture{texture: t.h, aspect: aspectAll}
	dst := imageCopyBuffer{
		layout: textureDataLayout{bytesPerRow: uint32(r.padded), rowsPerImage: uint32(height)},
		buffer: r.staging.h,
	}
	ext := extent3D{uint32(width), uint32(height), 1}
	wgpuCommandEncoderCopyTextureToBuffer(enc.h, &src, &dst, &ext)
	q.Submit(enc.Finish())

	r.id = asyncNext.Add(1)
	asyncMaps.Store(r.id, new(atomic.Uint32))
	issueBufferMapAsync(r.staging.h, mapModeRead, 0, uintptr(size),
		&bufferMapCallbackInfo{mode: callbackModeAllowSpontaneous, callback: asyncMapCB(), userdata1: r.id})
	return r
}

// Poll lets the device retire finished work without blocking and returns
// the packed pixels once the copy has landed (ready), or an error if the
// map failed. After ready or an error, further calls return the same.
func (r *Readback) Poll() (data []byte, ready bool, err error) {
	if r.done {
		return r.data, r.err == nil, r.err
	}
	wgpuDevicePoll(r.d.h, 0, nil)
	v, ok := asyncMaps.Load(r.id)
	if !ok {
		return nil, false, fmt.Errorf("gpu: readback released")
	}
	st := v.(*atomic.Uint32).Load()
	if st&0x100 == 0 {
		return nil, false, nil
	}
	r.done = true
	r.forget()
	if st&0xff != 1 { // 1 = MapAsyncStatus_Success
		r.err = fmt.Errorf("gpu: async buffer map failed (status %d)", st&0xff)
		return nil, false, r.err
	}
	ptr := wgpuBufferGetMappedRange(r.staging.h, 0, uintptr(r.padded*r.height))
	if ptr == nil {
		r.err = fmt.Errorf("gpu: GetMappedRange returned nil")
		return nil, false, r.err
	}
	mapped := unsafe.Slice((*byte)(ptr), r.padded*r.height)
	r.data = make([]byte, r.row*r.height)
	for y := range r.height {
		copy(r.data[y*r.row:(y+1)*r.row], mapped[y*r.padded:y*r.padded+r.row])
	}
	wgpuBufferUnmap(r.staging.h)
	return r.data, true, nil
}

func (r *Readback) forget() {
	if r.id != 0 {
		asyncMaps.Delete(r.id)
	}
}
