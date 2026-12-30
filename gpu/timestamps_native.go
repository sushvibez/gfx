//go:build !js

package gpu

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

// Timestamp queries on wgpu-native (v29): the standard timestamp-query
// feature, written at the beginning and end of a pass through the pass
// descriptor's timestampWrites. The values a resolve writes are raw ticks;
// wgpuQueueGetTimestampPeriod (wgpu.h, a wgpu-native extension) gives the
// nanoseconds one tick is worth — 1e9/frequency on DX12, the device's
// timestampPeriod on Vulkan.

const (
	featureTimestampQuery = 0x09 // WGPUFeatureName_TimestampQuery
	queryTypeTimestamp    = 0x02 // WGPUQueryType_Timestamp
)

// BufferQueryResolve is the usage of a buffer ResolveQuerySet writes to.
const BufferQueryResolve BufferUsage = 0x200

// querySetDescriptor mirrors WGPUQuerySetDescriptor.
type querySetDescriptor struct {
	nextInChain uintptr
	label       stringView
	typ         uint32
	count       uint32
}

// passTimestampWrites mirrors WGPUPassTimestampWrites.
type passTimestampWrites struct {
	nextInChain uintptr
	querySet    uintptr
	beginning   uint32
	end         uint32
}

// computePassDescriptor mirrors WGPUComputePassDescriptor.
type computePassDescriptor struct {
	nextInChain     uintptr
	label           stringView
	timestampWrites uintptr
}

var (
	_ = [1]struct{}{}[unsafe.Sizeof(querySetDescriptor{})-32]
	_ = [1]struct{}{}[unsafe.Sizeof(passTimestampWrites{})-24]
	_ = [1]struct{}{}[unsafe.Sizeof(computePassDescriptor{})-32]
	_ = [1]struct{}{}[unsafe.Offsetof(renderPassDescriptor{}.timestampWrites)-56]
)

// wgpuQueueGetTimestampPeriod returns a float, which the trampoline does
// not read back, so it stays on purego.RegisterFunc on every platform.
// timestampPeriodOK is false where that binding is refused (or the symbol
// is missing): the device then never asks for the feature.
var (
	wgpuQueueGetTimestampPeriod func(queue uintptr) float32
	timestampPeriodOK           bool
)

func bindTimestamps(lib *ffi.Lib) {
	defer func() {
		if recover() != nil {
			timestampPeriodOK = false
		}
	}()
	lib.Bind(&wgpuQueueGetTimestampPeriod, "wgpuQueueGetTimestampPeriod")
	timestampPeriodOK = true
}

// wantTimestamps reports whether RequestDevice should ask for the
// timestamp-query feature of an adapter that has it.
func (a *Adapter) wantTimestamps() bool {
	return timestampsAllowed() && timestampPeriodOK &&
		wgpuAdapterHasFeature(a.h, featureTimestampQuery)
}

// timestampsAllowed is the switch that forces the feature off:
// GFX_GPU_TIMESTAMPS=off in the environment, or the test hook.
func timestampsAllowed() bool {
	return !timestampsForcedOff.Load() && os.Getenv("GFX_GPU_TIMESTAMPS") != "off"
}

// initTimestamps reads the tick length of a device created with the
// feature. A period that is not a positive number turns the feature's
// use off: the times could not be given units.
func (d *Device) initTimestamps() {
	q := wgpuDeviceGetQueue(d.h)
	p := float64(wgpuQueueGetTimestampPeriod(q))
	wgpuQueueRelease(q)
	if !(p > 0) || p > 1e9 {
		fmt.Fprintf(os.Stderr, "gpu: timestamp period %v is unusable; GPU pass timing is off\n", p)
		return
	}
	d.timestamps, d.tsPeriod = true, p
}

// HasTimestamps reports whether the device can time passes: the adapter
// offers timestamp-query and the device was created with it.
func (d *Device) HasTimestamps() bool { return d.timestamps }

// TimestampPeriod is the nanoseconds one timestamp tick is worth (0
// without the feature). The durations a TimestampRing reports are already
// multiplied by it.
func (d *Device) TimestampPeriod() float64 { return d.tsPeriod }

// TimestampQuantum is the resolution of a reported duration in
// nanoseconds: natively one tick.
func (d *Device) TimestampQuantum() float64 { return d.tsPeriod }

// QuerySet is a set of timestamp queries.
type QuerySet struct {
	h     uintptr
	count int
}

// CreateTimestampQuerySet makes a set of count timestamp queries, or
// returns nil when the device has no timestamps.
func (d *Device) CreateTimestampQuerySet(count int) *QuerySet {
	if !d.timestamps || count <= 0 {
		return nil
	}
	desc := querySetDescriptor{typ: queryTypeTimestamp, count: uint32(count)}
	h := wgpuDeviceCreateQuerySet(d.h, &desc)
	if h == 0 {
		return nil
	}
	return &QuerySet{h: h, count: count}
}

// Count is the number of queries in the set.
func (s *QuerySet) Count() int { return s.count }

func (s *QuerySet) Release() {
	if s.h != 0 {
		wgpuQuerySetRelease(s.h)
		s.h = 0
	}
}

// ResolveQuerySet writes count queries from first into dst at dstOffset
// (a multiple of 256), eight bytes each: a timestamp is a uint64 of ticks.
// dst needs BufferQueryResolve usage.
func (e *CommandEncoder) ResolveQuerySet(s *QuerySet, first, count int, dst *Buffer, dstOffset int) {
	wgpuCommandEncoderResolveQuerySet(e.h, s.h, uint32(first), uint32(count), dst.h, uint64(dstOffset))
}

// CopyBufferToBuffer records a copy of size bytes (a multiple of 4)
// between two buffers.
func (e *CommandEncoder) CopyBufferToBuffer(src *Buffer, srcOffset int, dst *Buffer, dstOffset, size int) {
	wgpuCommandEncoderCopyBufferToBuffer(e.h, src.h, uint64(srcOffset), dst.h, uint64(dstOffset), uint64(size))
}

// stamp is the timestampWrites of the pass about to begin on e: nil
// unless a TimestampRing is timing the encoder's passes. The block is the
// ring's own, read by wgpu during the begin call, so nothing is allocated
// per pass.
func (e *CommandEncoder) stamp() uintptr {
	if e.ts == nil {
		return 0
	}
	r := e.timing()
	if r == nil {
		return 0
	}
	begin, end, ok := r.nextPass()
	if !ok {
		return 0
	}
	r.tw = passTimestampWrites{querySet: r.qs.h, beginning: uint32(begin), end: uint32(end)}
	return ffi.Ptr(unsafe.Pointer(&r.tw))
}

// tsWrites is the backend's per-ring scratch: the block stamp fills.
type tsWrites = passTimestampWrites

// ---- mapping a buffer without waiting ----

// bufferMap is a buffer's asynchronous-map state.
type bufferMap struct {
	id    uintptr       // its key in bufferMaps, 0 until first mapped
	state atomic.Uint32 // a MapState
	size  int
	// cb is the callback-info block of the map being asked for: the
	// buffer's own, so asking allocates nothing and wgpu does not read it
	// from a goroutine's stack (ffi/call.go).
	cb bufferMapCallbackInfo
}

// bufferMaps finds the buffer a map callback is for. A buffer registers
// once, on its first MapReadAsync, and leaves on Release.
var bufferMaps struct {
	sync.Mutex
	next uintptr
	m    map[uintptr]*Buffer
}

// bufferMapCallback receives (status, WGPUStringView message, ud1, ud2).
// The by-value StringView is one pointer argument on Win64 and two
// register arguments on SysV, so userdata1 is the third or the fourth.
var bufferMapCallback = sync.OnceValue(func() uintptr {
	return ffi.Callback(func(status, a, b, c, _ uintptr) uintptr {
		id := c
		if runtime.GOOS == "windows" {
			id = b
		}
		bufferMaps.Lock()
		buf := bufferMaps.m[id]
		bufferMaps.Unlock()
		if buf == nil {
			return 0
		}
		if uint32(status) == 1 { // WGPUMapAsyncStatus_Success
			buf.amap.state.CompareAndSwap(uint32(MapPending), uint32(MapReady))
		} else {
			buf.amap.state.CompareAndSwap(uint32(MapPending), uint32(MapFailed))
		}
		return 0
	})
})

// MapReadAsync asks for the first size bytes of b (a multiple of 4) to be
// mapped for reading and returns at once. MapState says when the map is
// there: natively it arrives during a later Device.Tick, once the GPU has
// finished the work submitted before the call. b needs BufferMapRead
// usage and must not be in a command buffer that is not yet submitted.
func (b *Buffer) MapReadAsync(size int) {
	if b.amap.id == 0 {
		bufferMaps.Lock()
		bufferMaps.next++
		b.amap.id = bufferMaps.next
		if bufferMaps.m == nil {
			bufferMaps.m = map[uintptr]*Buffer{}
		}
		bufferMaps.m[b.amap.id] = b
		bufferMaps.Unlock()
	}
	b.amap.size = size
	b.amap.state.Store(uint32(MapPending))
	b.amap.cb = bufferMapCallbackInfo{mode: callbackModeAllowSpontaneous, callback: bufferMapCallback(), userdata1: b.amap.id}
	issueBufferMapAsync(b.h, mapModeRead, 0, uintptr(size), &b.amap.cb)
}

// MapState is where the map asked for by MapReadAsync stands.
func (b *Buffer) MapState() MapState { return MapState(b.amap.state.Load()) }

// ReadMapped copies the mapped bytes into dst (up to the mapped size) and
// returns how many; 0 unless the state is MapReady.
func (b *Buffer) ReadMapped(dst []byte) int {
	if b.MapState() != MapReady {
		return 0
	}
	n := min(len(dst), b.amap.size)
	ptr := wgpuBufferGetMappedRange(b.h, 0, uintptr(b.amap.size))
	if ptr == nil {
		return 0
	}
	return copy(dst[:n], unsafe.Slice((*byte)(ptr), n))
}

// Unmap gives a mapped buffer back to the GPU (and abandons a map still
// pending).
func (b *Buffer) Unmap() {
	if b.MapState() == MapNone {
		return
	}
	b.amap.state.Store(uint32(MapNone))
	wgpuBufferUnmap(b.h)
}

// forgetMap takes a released buffer out of the callback's table.
func (b *Buffer) forgetMap() {
	if b.amap.id == 0 {
		return
	}
	bufferMaps.Lock()
	delete(bufferMaps.m, b.amap.id)
	bufferMaps.Unlock()
	b.amap.id = 0
}

// yield lets pending work finish: natively it waits for the GPU.
func (d *Device) yield() { wgpuDevicePoll(d.h, 1, nil) }
