//go:build !js

package gpu

import (
	"fmt"
	"runtime"
	"unsafe"
)

// Compute pipelines and buffer readback — the gpu surface phase 2's ECS
// columns and particle systems run on.

type programmableStageDescriptor struct {
	nextInChain   uintptr
	module        uintptr
	entryPoint    stringView
	constantCount uintptr
	constants     uintptr
}

type computePipelineDescriptor struct {
	nextInChain uintptr
	label       stringView
	layout      uintptr
	compute     programmableStageDescriptor
}

// ComputePipeline is a compiled compute shader entry point.
type ComputePipeline struct{ h uintptr }

func (p *ComputePipeline) Release() { wgpuComputePipelineRelease(p.h) }

// BindGroupLayout returns the pipeline's auto-derived layout for a group.
func (p *ComputePipeline) BindGroupLayout(index int) *BindGroupLayout {
	return &BindGroupLayout{wgpuComputePipelineGetBindGroupLayout(p.h, uint32(index))}
}

// CreateComputePipeline compiles a compute pipeline from a WGSL module's
// entry point, with an auto-derived layout.
func (d *Device) CreateComputePipeline(m *ShaderModule, entry string) (*ComputePipeline, error) {
	e := []byte(entry)
	desc := computePipelineDescriptor{
		compute: programmableStageDescriptor{
			module:     m.h,
			entryPoint: strView(e),
		},
	}
	h := wgpuDeviceCreateComputePipeline(d.h, &desc)
	runtime.KeepAlive(e)
	if h == 0 {
		return nil, fmt.Errorf("gpu: compute pipeline creation failed")
	}
	return &ComputePipeline{h}, nil
}

// ComputePass records compute work. Like a RenderPass it is a wrapper the
// encoder carries: valid until its End, and the next BeginComputePass on
// the same encoder hands the same one back.
type ComputePass struct{ h uintptr }

// BeginComputePass starts recording compute commands. It allocates
// nothing: an encoder has one pass open at a time.
func (e *CommandEncoder) BeginComputePass() *ComputePass {
	if tw := e.stamp(); tw != 0 {
		e.cp.h = beginTimedComputePass(e.h, tw)
	} else {
		e.cp.h = wgpuCommandEncoderBeginComputePass(e.h, nil)
	}
	return &e.cp
}

// beginTimedComputePass begins a compute pass that writes timestamps. Its
// descriptor is borrowed, not a local (see passBlocks), and given back on
// every way out.
func beginTimedComputePass(encoder, timestampWrites uintptr) uintptr {
	pb, slot := passBlockPool.Get()
	defer passBlockPool.Put(slot)
	pb.compute = computePassDescriptor{timestampWrites: timestampWrites}
	return wgpuCommandEncoderBeginComputePass(encoder, unsafe.Pointer(&pb.compute))
}

func (c *ComputePass) SetPipeline(p *ComputePipeline) { wgpuComputePassEncoderSetPipeline(c.h, p.h) }

func (c *ComputePass) SetBindGroup(index int, g *BindGroup) {
	wgpuComputePassEncoderSetBindGroup(c.h, uint32(index), g.h, 0, nil)
}

// Dispatch launches x*y*z workgroups.
func (c *ComputePass) Dispatch(x, y, z int) {
	wgpuComputePassEncoderDispatch(c.h, uint32(x), uint32(y), uint32(z))
}

// End closes and releases the pass encoder.
func (c *ComputePass) End() {
	wgpuComputePassEncoderEnd(c.h)
	wgpuComputePassEncoderRelease(c.h)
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

	enc := d.CreateCommandEncoder()
	wgpuCommandEncoderCopyBufferToBuffer(enc.h, b.h, 0, staging.h, 0, uint64(n))
	q.Submit(enc.Finish())

	mapResult.Lock()
	defer mapResult.Unlock()
	mapResult.fired = false
	issueBufferMapAsync(staging.h, mapModeRead, 0, uintptr(n),
		&bufferMapCallbackInfo{mode: callbackModeAllowSpontaneous, callback: mapCallback()})
	wgpuDevicePoll(d.h, 1, nil)
	if !mapResult.fired || mapResult.status != 1 {
		return nil, fmt.Errorf("gpu: buffer map failed (fired=%v status=%d)", mapResult.fired, mapResult.status)
	}
	ptr := wgpuBufferGetMappedRange(staging.h, 0, uintptr(n))
	if ptr == nil {
		return nil, fmt.Errorf("gpu: GetMappedRange returned nil")
	}
	out := make([]byte, size)
	copy(out, unsafe.Slice((*byte)(ptr), size))
	wgpuBufferUnmap(staging.h)
	return out, nil
}
