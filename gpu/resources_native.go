//go:build !js

package gpu

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

// Buffers, vertex input, blending, offscreen textures and CPU readback —
// the gpu surface area phase 1's 2D renderer and headless screenshots need.

// ---- raw struct mirrors (verified against webgpu.h v0.19) ----

type bufferDescriptor struct {
	nextInChain      uintptr
	label            stringView
	usage            uint64
	size             uint64
	mappedAtCreation uint32
	_                uint32
}

type extent3D struct {
	width              uint32
	height             uint32
	depthOrArrayLayers uint32
}

type textureDescriptor struct {
	nextInChain     uintptr
	label           stringView
	usage           uint64
	dimension       uint32
	size            extent3D
	format          uint32
	mipLevelCount   uint32
	sampleCount     uint32
	viewFormatCount uintptr
	viewFormats     uintptr
}

type origin3D struct {
	x, y, z uint32
}

// imageCopyTexture mirrors WGPUTexelCopyTextureInfo (no nextInChain in 29.x).
type imageCopyTexture struct {
	texture  uintptr
	mipLevel uint32
	origin   origin3D
	aspect   uint32
	_        uint32
}

// textureDataLayout mirrors WGPUTexelCopyBufferLayout (no nextInChain).
type textureDataLayout struct {
	offset       uint64
	bytesPerRow  uint32
	rowsPerImage uint32
}

// imageCopyBuffer mirrors WGPUTexelCopyBufferInfo (no nextInChain).
type imageCopyBuffer struct {
	layout textureDataLayout
	buffer uintptr
}

// bufferMapCallbackInfo mirrors WGPUBufferMapCallbackInfo (40 bytes).
type bufferMapCallbackInfo struct {
	nextInChain uintptr
	mode        uint32
	_           uint32
	callback    uintptr
	userdata1   uintptr
	userdata2   uintptr
}

type vertexAttribute struct {
	nextInChain    uintptr // added in 29.x
	format         uint32
	_              uint32
	offset         uint64
	shaderLocation uint32
	_              uint32
}

type vertexBufferLayout struct {
	nextInChain    uintptr // added in 29.x; stepMode now precedes arrayStride
	stepMode       uint32
	_              uint32
	arrayStride    uint64
	attributeCount uintptr
	attributes     uintptr
}

type blendComponent struct {
	operation uint32
	srcFactor uint32
	dstFactor uint32
}

type blendState struct {
	color blendComponent
	alpha blendComponent
}

// ---- public API ----

// BufferUsage is a WGPUBufferUsage flag set (uint64 in 29.x).
type BufferUsage uint64

const (
	BufferMapRead BufferUsage = 0x01
	BufferCopySrc BufferUsage = 0x04
	BufferCopyDst BufferUsage = 0x08
	BufferIndex   BufferUsage = 0x10
	BufferVertex  BufferUsage = 0x20
	BufferUniform BufferUsage = 0x40
	BufferStorage BufferUsage = 0x80
)

// VertexFormat names a vertex attribute layout (29.x enum values).
type VertexFormat uint32

const (
	// Unorm8x4 is four bytes read as a vec4f in 0…1: a vertex colour.
	VertexUnorm8x4 VertexFormat = 0x09
	// Uint16x4 is the skinning joint-index format (four bone indices per
	// vertex, read as vec4<u32> in WGSL).
	VertexUint16x4  VertexFormat = 0x0F
	VertexFloat32x2 VertexFormat = 0x1D
	VertexFloat32x3 VertexFormat = 0x1E
	VertexFloat32x4 VertexFormat = 0x1F
)

// FormatRGBA8Unorm is the offscreen/readback-friendly texture format.
const FormatRGBA8Unorm TextureFormat = 0x16

// FormatBGRA8Unorm is the format most native surfaces prefer; a readback
// of it is blue-first (see ReadTexture callers that write PNGs).
const FormatBGRA8Unorm TextureFormat = 0x1B

// FormatR8Unorm is one byte a texel: coverage masks, and nothing else
// so far. A glyph sheet holds an alpha channel and three bytes of white
// that every shader throws away.
const FormatR8Unorm TextureFormat = 0x01

// FormatRGBA16Float is a half-float colour target: an HDR accumulation
// buffer (additive point clouds, bloom) that a later pass tone-maps.
const FormatRGBA16Float TextureFormat = 0x28 // WGPUTextureFormat_RGBA16Float

const (
	dimension2D       = 0x2
	mapModeRead       = 0x1
	aspectAll         = 0x1
	blendOpAdd        = 0x1
	blendFactorOne    = 0x2
	blendSrcAlpha     = 0x5
	blendOneMinusSrcA = 0x6
	usageCopySrc      = 0x1

	// Dual-source blend factors (29.x), for subpixel/LCD text: the fragment's
	// second output (src1) is a per-channel coverage mask.
	blendSrc1              = 0x0E
	blendOneMinusSrc1      = 0x0F
	blendSrc1Alpha         = 0x10
	blendOneMinusSrc1Alpha = 0x11
)

// BlendFactor is a WGPUBlendFactor: what a colour-target blend multiplies
// the source or destination by.
type BlendFactor uint32

const (
	BlendZero             BlendFactor = 0x1
	BlendOne              BlendFactor = 0x2
	BlendSrc              BlendFactor = 0x3
	BlendOneMinusSrc      BlendFactor = 0x4
	BlendSrcAlpha         BlendFactor = 0x5
	BlendOneMinusSrcAlpha BlendFactor = 0x6
	BlendDst              BlendFactor = 0x7
	BlendOneMinusDst      BlendFactor = 0x8
	BlendDstAlpha         BlendFactor = 0x9
	BlendOneMinusDstAlpha BlendFactor = 0xA
)

// BlendOp is a WGPUBlendOperation: how the two weighted terms combine.
type BlendOp uint32

const (
	BlendAdd         BlendOp = 0x1
	BlendSubtract    BlendOp = 0x2
	BlendRevSubtract BlendOp = 0x3
	BlendMin         BlendOp = 0x4
	BlendMax         BlendOp = 0x5
)

// BlendComponent is one channel group's blend equation.
type BlendComponent struct {
	Op       BlendOp
	Src, Dst BlendFactor
}

// BlendDesc is a colour target's full blend state. Pass it on a pipeline
// to get an equation other than the standard alpha blend — the separable
// blend modes (multiply, screen, darken, lighten) are exactly this.
type BlendDesc struct {
	Color, Alpha BlendComponent
}

// Buffer is GPU-resident memory.
type Buffer struct {
	h    uintptr
	size int
	sim  bool      // counted against GFX_SIM_VRAM_MB
	acct *memEntry // counted in its device's AllocatedBytes
	amap bufferMap // MapReadAsync's state (timestamps_native.go)
}

func (b *Buffer) Release() {
	b.forgetMap()
	b.acct.release()
	b.acct = nil
	if b.sim {
		simUsed.Add(-int64(b.size))
		b.sim = false
	}
	wgpuBufferRelease(b.h)
}

// Size returns the buffer's capacity in bytes.
func (b *Buffer) Size() int { return b.size }

// CreateBuffer allocates a GPU buffer.
func (d *Device) CreateBuffer(usage BufferUsage, size int) *Buffer {
	if limit := d.limits.MaxBufferSize; limit > 0 && int64(size) > limit {
		// Say so here, once, with the call site — that is the whole
		// difference between a five-minute fix and an afternoon.
		buf := make([]byte, 4096)
		n := runtime.Stack(buf, false)
		fmt.Fprintf(os.Stderr,
			"gpu: buffer of %d bytes (%.0f MB) exceeds the device's %d MB maximum; "+
				"this will be an invalid buffer and the next draw that binds it will abort\n%s\n",
			size, float64(size)/(1<<20), limit>>20, buf[:n])
	}
	desc := bufferDescriptor{usage: uint64(usage), size: uint64(size)}
	if simVRAM > 0 && usage&BufferMapRead == 0 { // a readback's staging is not the scene's
		return d.simBuffer(desc, size)
	}
	return &Buffer{h: wgpuDeviceCreateBuffer(d.h, &desc), size: size, acct: d.mem.buffer(size)}
}

// WriteBuffer schedules a copy of data into b at offset. The bytes are
// handed to wgpu where they are, and like everything a native call reads
// they may not be on a goroutine's stack (ffi/call.go), so the compiler
// puts them on the heap: a caller that builds a small block in a local
// (`var u [64]byte`) pays an allocation on every write. A caller on a
// per-frame path writes such a block with WriteBlock instead, as render's
// do, or keeps it in a long-lived object.
func (q *Queue) WriteBuffer(b *Buffer, offset int, data []byte) {
	countUpload(len(data))
	if len(data) == 0 {
		return
	}
	noteBufferUpload(len(data))
	defer uploadTimer(false)()
	// wgpu-native serves writes up to ~1 MB from its staging belt (≈0.4 ms
	// per MB measured); anything larger gets a dedicated host-visible
	// allocation per call and costs 25–200 ms. Split big writes so a 20 MB
	// skinned-mesh upload stays on the fast path.
	for off := 0; off < len(data); off += writeChunk {
		end := min(off+writeChunk, len(data))
		var t0 time.Time
		if traceUploads {
			t0 = time.Now()
		}
		wgpuQueueWriteBuffer(q.h, b.h, uint64(offset+off), unsafe.Pointer(&data[off]), uintptr(end-off))
		q.noteStaging(end - off)
		if traceUploads {
			if d := time.Since(t0); d > 2*time.Millisecond {
				fmt.Fprintf(os.Stderr, "gpu: slow WriteBuffer buf=%x size=%d KB off=%d took %v\n", b.h, (end-off)/1024, offset+off, d)
			}
		}
	}
	runtime.KeepAlive(data)
}

// WriteBlock is WriteBuffer for a small block its caller builds on the
// spot: a uniform struct, a few parameters in a local array. data is
// copied into a block of gpu's own before wgpu is given it, so data does
// not escape: the caller's local stays a local, and writing it every
// frame allocates nothing. A block larger than WriteBlockMax is copied to
// the heap instead; use WriteBuffer for those, from memory that is
// already there.
func (q *Queue) WriteBlock(b *Buffer, offset int, data []byte) {
	if len(data) > WriteBlockMax {
		q.WriteBuffer(b, offset, append([]byte(nil), data...))
		return
	}
	blk, slot := writeBlocks.Get()
	defer writeBlocks.Put(slot)
	q.WriteBuffer(b, offset, blk[:copy(blk[:], data)])
}

// WriteBlockMax is the largest block WriteBlock passes on without
// allocating.
const WriteBlockMax = 1024

var writeBlocks ffi.Pool[[WriteBlockMax]byte]

// writeChunk is the largest single staging write we issue (buffer or
// texture band).
const writeChunk = 1 << 20

// stagingFlush is how much staging data may accumulate between submits
// before the queue flushes itself with an empty command buffer, which lets
// wgpu recycle its staging chunks instead of growing the belt.
const stagingFlush = 16 << 20

// stagingMost is how much staging data may be alive at once: past 64 MB the
// library takes a second block of memory for it, 128 MB, and keeps that. The
// block has gaps and other things in it, too, so with 48 MB it sometimes did.
const stagingMost = 32 << 20

// noteStaging accounts a staging write, flushes the queue when the pending
// volume is large (load-time texture bursts), and waits for the GPU when it has
// not copied what the bound allows. Who may not wait asks Room first.
func (q *Queue) noteStaging(n int) {
	if q.pending == nil || q.pending.Add(int64(n)) < stagingFlush {
		return
	}
	q.Flush()
	had := q.sent.bytes.Load()
	if had > stagingMost-stagingFlush && wgpuDevicePoll(q.dev, 1, nil) != 0 {
		q.sent.bytes.Add(-had)
	}
}

// Room is how many bytes can be written now without a wait for the GPU: what is
// staged lives until the GPU has copied it, and there is a bound for that. It
// does not wait itself. 0 means: in a later frame.
//
// What is copied shows by the queue being empty. A GPU that is never done with
// all frames would leave no room for good, so after a second without any there
// is some again, and that write may wait.
func (q *Queue) Room() int {
	if q.pending == nil {
		return stagingMost
	}
	if had := q.sent.bytes.Load(); had > 0 && wgpuDevicePoll(q.dev, 0, nil) != 0 {
		// The queue is empty, but the memory is not always free yet: that it
		// is after a poll that waits, for which nothing is left to wait for.
		wgpuDevicePoll(q.dev, 1, nil)
		q.sent.bytes.Add(-had)
	}
	room := max(0, stagingMost-q.sent.bytes.Load()-q.pending.Load())
	if room > 0 {
		q.sent.full.Store(0)
		return int(room)
	}
	now := time.Now().UnixNano()
	if q.sent.full.CompareAndSwap(0, now) || now-q.sent.full.Load() < int64(time.Second) {
		return 0
	}
	q.sent.full.Store(0)
	return stagingFlush
}

// sentStaging is what has been submitted.
type sentStaging struct {
	bytes atomic.Int64 // that perhaps are not copied yet
	full  atomic.Int64 // since when there is no room, 0 while there is
}

// noteSubmitted counts what is staged as on its way.
func (q *Queue) noteSubmitted() {
	if q.pending != nil {
		q.sent.bytes.Add(q.pending.Swap(0))
	}
}

// Flush submits an empty command buffer so pending writes are handed to the
// GPU now. Submit does that for the pending-staging count too.
func (q *Queue) Flush() {
	q.noteSubmitted()
	wgpuQueueSubmit(q.h, 0, nil)
}

// traceUploads (GFX_UPLOAD_TRACE=1) logs individual slow buffer writes.
var traceUploads = os.Getenv("GFX_UPLOAD_TRACE") != ""

// SetVertexBuffer binds b to a vertex buffer slot for subsequent draws.
func (r *RenderPass) SetVertexBuffer(slot int, b *Buffer) {
	callVBuf.Add(1)
	wgpuRenderPassEncoderSetVertexBuffer(r.h, uint32(slot), b.h, 0, uint64(b.size))
}

// SetScissor restricts subsequent draws to a pixel rectangle, which must
// lie within the render target.
func (r *RenderPass) SetScissor(x, y, w, h int) {
	callScissor.Add(1)
	wgpuRenderPassEncoderSetScissorRect(r.h, uint32(x), uint32(y), uint32(w), uint32(h))
}

// SetViewport maps clip space onto a pixel rectangle of the render
// target, so one pass can draw several views into one image — the split
// screen. Pair it with SetScissor: the viewport transforms, and only the
// scissor actually clips.
func (r *RenderPass) SetViewport(x, y, w, h float32) {
	setViewport(r.h, x, y, w, h, 0, 1)
}

// CreateRenderTexture allocates a 2D texture usable as a render target and
// as a readback source (headless rendering, DESIGN.md §8.1).
func (d *Device) CreateRenderTexture(width, height int, format TextureFormat) *Texture {
	desc := textureDescriptor{
		usage:         usageRenderAttachment | usageCopySrc,
		dimension:     dimension2D,
		size:          extent3D{uint32(width), uint32(height), 1},
		format:        uint32(format),
		mipLevelCount: 1,
		sampleCount:   1,
	}
	return d.newTexture(&desc, format)
}

// CreateMSAATexture allocates a multisampled color target for anti-aliased
// rendering; resolve it into a 1-sample texture in the render pass. It is a
// transient attachment (not readable/copyable).
func (d *Device) CreateMSAATexture(width, height int, format TextureFormat, samples int) *Texture {
	return d.multisampled(width, height, format, samples, usageRenderAttachment)
}

// CreateMSAADepthTexture allocates a multisampled Depth32Float attachment
// for BeginRenderPassTargets. With PassDepth.Store a shader can read it after
// the pass, as a texture_depth_multisampled_2d.
func (d *Device) CreateMSAADepthTexture(width, height, samples int) *Texture {
	return d.multisampled(width, height, FormatDepth32Float, samples, usageRenderAttachment|uint64(TextureBinding))
}

func (d *Device) multisampled(width, height int, format TextureFormat, samples int, usage uint64) *Texture {
	if samples < 1 {
		samples = 1
	}
	desc := textureDescriptor{
		usage:         usage,
		dimension:     dimension2D,
		size:          extent3D{uint32(width), uint32(height), 1},
		format:        uint32(format),
		mipLevelCount: 1,
		sampleCount:   uint32(samples),
	}
	return d.newTexture(&desc, format)
}

// mapCallback delivers wgpuBufferMapAsync's status; requests are serialized
// by mapResult's lock.
var mapResult struct {
	sync.Mutex
	status uint32
	fired  bool
}

// mapCallback receives (status, WGPUStringView message, ud1, ud2); the
// StringView is two scalar args. Map success status is 1 in the 29.x ABI.
var mapCallback = sync.OnceValue(func() uintptr {
	return ffi.Callback(func(status, _, _, _, _ uintptr) uintptr {
		mapResult.status = uint32(status)
		mapResult.fired = true
		return 0
	})
})

// ReadTexture copies a rendered texture back to the CPU and returns tightly
// packed rows of its own texels: width*height*BytesPerTexel bytes (4 for
// RGBA8/BGRA8, 1 for R8, 8 half floats for RGBA16Float). It blocks until the GPU is done —
// a tool for tests, screenshots and goldens, not for per-frame use.
func (d *Device) ReadTexture(q *Queue, t *Texture, width, height int) ([]byte, error) {
	return d.readTextureAt(q, t, 0, 0, width, height)
}

// readTextureAt is ReadTexture for one mip level and one array layer (or
// depth slice); width and height are that level's.
func (d *Device) readTextureAt(q *Queue, t *Texture, mip, layer, width, height int) ([]byte, error) {
	const rowAlign = 256 // WebGPU requires 256-byte-aligned rows for copies
	bpt := max(1, t.bpt)
	row := width * bpt
	paddedRow := (row + rowAlign - 1) / rowAlign * rowAlign
	size := paddedRow * height

	staging := d.CreateBuffer(BufferMapRead|BufferCopyDst, size)
	defer staging.Release()

	enc := d.CreateCommandEncoder()
	src := imageCopyTexture{texture: t.h, mipLevel: uint32(mip), aspect: aspectAll, origin: origin3D{0, 0, uint32(layer)}}
	dst := imageCopyBuffer{
		layout: textureDataLayout{bytesPerRow: uint32(paddedRow), rowsPerImage: uint32(height)},
		buffer: staging.h,
	}
	ext := extent3D{uint32(width), uint32(height), 1}
	wgpuCommandEncoderCopyTextureToBuffer(enc.h, &src, &dst, &ext)
	q.Submit(enc.Finish())

	mapResult.Lock()
	defer mapResult.Unlock()
	mapResult.fired = false
	issueBufferMapAsync(staging.h, mapModeRead, 0, uintptr(size),
		&bufferMapCallbackInfo{mode: callbackModeAllowSpontaneous, callback: mapCallback()})
	wgpuDevicePoll(d.h, 1, nil)                    // wait=true: blocks until queue is empty
	if !mapResult.fired || mapResult.status != 1 { // 1 = MapAsyncStatus_Success
		return nil, fmt.Errorf("gpu: buffer map failed (fired=%v status=%d)", mapResult.fired, mapResult.status)
	}
	ptr := wgpuBufferGetMappedRange(staging.h, 0, uintptr(size))
	if ptr == nil {
		return nil, fmt.Errorf("gpu: GetMappedRange returned nil")
	}
	mapped := unsafe.Slice((*byte)(ptr), size)
	out := make([]byte, row*height)
	for y := range height {
		copy(out[y*row:(y+1)*row], mapped[y*paddedRow:y*paddedRow+row])
	}
	wgpuBufferUnmap(staging.h)
	return out, nil
}

// Tick lets the device process completed work without blocking: it retires
// finished submissions and recycles their staging memory (the buffers
// WriteBuffer allocates per call). Call once per frame in loops that upload
// a lot; without it wgpu can only reclaim staging inside Submit, and a frame
// with dozens of large WriteBuffers keeps allocating fresh host-visible
// memory.
func (d *Device) Tick() { wgpuDevicePoll(d.h, 0, nil) }

// WaitIdle blocks until every submitted command buffer has finished.
func (d *Device) WaitIdle() { wgpuDevicePoll(d.h, 1, nil) }
