//go:build js

package gpu

import "syscall/js"

// Timestamp queries in the browser: the timestamp-query feature of
// WebGPU. A resolve writes nanoseconds, so the period is 1; a browser may
// quantise the values to 100 microseconds unless the page is cross-origin
// isolated (TimestampQuantum). A map is a promise: MapReadAsync leaves two callbacks on it
// that only set the buffer's state, and MapState reads that — nothing
// awaits, so it is safe from frame code and from js.FuncOf callbacks
// alike (the promise settles once the Go code has yielded to the event
// loop, which a frame loop does between frames).

const featureTimestampQuery = "timestamp-query"

// BufferQueryResolve is the usage of a buffer ResolveQuerySet writes to.
const BufferQueryResolve BufferUsage = 0x200

// wantTimestamps reports whether RequestDevice should ask for the
// timestamp-query feature of an adapter that has it.
func (a *Adapter) wantTimestamps() bool {
	if timestampsForcedOff.Load() {
		return false
	}
	f := a.v.Get("features")
	return f.Truthy() && f.Call("has", featureTimestampQuery).Bool()
}

// HasTimestamps reports whether the device can time passes: the adapter
// offers timestamp-query and the device was created with it.
func (d *Device) HasTimestamps() bool { return d.timestamps }

// TimestampPeriod is the nanoseconds one timestamp tick is worth: 1 in a
// browser (0 without the feature).
func (d *Device) TimestampPeriod() float64 {
	if !d.timestamps {
		return 0
	}
	return 1
}

// TimestampQuantum is the coarsest resolution a reported duration may
// have, in nanoseconds: 100 microseconds, or 1 ns for a cross-origin
// isolated page, which is what WebGPU lets a browser round to (0 without
// the feature). A browser may return finer values than it must: headless
// Chrome 2026-12 on this project's test machine did not round at all.
func (d *Device) TimestampQuantum() float64 {
	if !d.timestamps {
		return 0
	}
	if js.Global().Get("crossOriginIsolated").Truthy() {
		return 1
	}
	return 100_000
}

// QuerySet is a set of timestamp queries.
type QuerySet struct {
	v     js.Value
	count int
}

// CreateTimestampQuerySet makes a set of count timestamp queries, or
// returns nil when the device has no timestamps.
func (d *Device) CreateTimestampQuerySet(count int) *QuerySet {
	if !d.timestamps || count <= 0 {
		return nil
	}
	v := d.v.Call("createQuerySet", map[string]any{"type": "timestamp", "count": count})
	return &QuerySet{v: v, count: count}
}

// Count is the number of queries in the set.
func (s *QuerySet) Count() int { return s.count }

func (s *QuerySet) Release() {
	if s.v.Truthy() {
		s.v.Call("destroy")
		s.v = js.Value{}
	}
}

// ResolveQuerySet writes count queries from first into dst at dstOffset
// (a multiple of 256), eight bytes each: a timestamp is a uint64 of
// nanoseconds. dst needs BufferQueryResolve usage.
func (e *CommandEncoder) ResolveQuerySet(s *QuerySet, first, count int, dst *Buffer, dstOffset int) {
	e.v.Call("resolveQuerySet", s.v, first, count, dst.v, dstOffset)
}

// CopyBufferToBuffer records a copy of size bytes (a multiple of 4)
// between two buffers.
func (e *CommandEncoder) CopyBufferToBuffer(src *Buffer, srcOffset int, dst *Buffer, dstOffset, size int) {
	e.v.Call("copyBufferToBuffer", src.v, srcOffset, dst.v, dstOffset, size)
}

// stamp adds timestampWrites to the descriptor of the pass about to begin
// on e when a TimestampRing is timing the encoder's passes.
func (e *CommandEncoder) stamp(desc map[string]any) map[string]any {
	r := e.timing()
	if r == nil {
		return desc
	}
	begin, end, ok := r.nextPass()
	if !ok {
		return desc
	}
	desc["timestampWrites"] = map[string]any{
		"querySet":                  r.qs.v,
		"beginningOfPassWriteIndex": begin,
		"endOfPassWriteIndex":       end,
	}
	return desc
}

// tsWrites is the backend's per-ring scratch: none in the browser.
type tsWrites = struct{}

// ---- mapping a buffer without waiting ----

// bufferMap is a buffer's asynchronous-map state. The two callbacks are
// made on the first map and released with the buffer, once no promise can
// still call them. Promises settle in the order they were made, so skip
// (the maps abandoned while pending) tells a late settlement of an
// abandoned map from the current one's.
type bufferMap struct {
	state    MapState
	size     int
	ok, fail js.Func
	made     bool
	pending  int  // promises not yet settled
	skip     int  // of those, abandoned ones still ahead of the current map
	dead     bool // the buffer is released: free the callbacks when pending is 0
}

func (m *bufferMap) settle(to MapState) {
	m.pending--
	switch {
	case m.skip > 0:
		m.skip--
	case m.state == MapPending:
		m.state = to
	}
	if m.dead && m.pending == 0 {
		m.ok.Release()
		m.fail.Release()
	}
}

// MapReadAsync asks for the first size bytes of b (a multiple of 4) to be
// mapped for reading and returns at once. MapState says when the map is
// there: the promise settles when the Go code next yields to the event
// loop after the GPU has finished the work submitted before the call. b
// needs BufferMapRead usage and must not be in a command buffer that is
// not yet submitted.
func (b *Buffer) MapReadAsync(size int) {
	m := &b.amap
	if !m.made {
		m.made = true
		m.ok = js.FuncOf(func(js.Value, []js.Value) any { m.settle(MapReady); return nil })
		m.fail = js.FuncOf(func(js.Value, []js.Value) any { m.settle(MapFailed); return nil })
	}
	m.size = size
	m.state = MapPending
	m.pending++
	b.v.Call("mapAsync", mapModeReadJS, 0, size).Call("then", m.ok, m.fail)
}

// MapState is where the map asked for by MapReadAsync stands.
func (b *Buffer) MapState() MapState { return b.amap.state }

// ReadMapped copies the mapped bytes into dst (up to the mapped size) and
// returns how many; 0 unless the state is MapReady.
func (b *Buffer) ReadMapped(dst []byte) int {
	if b.amap.state != MapReady {
		return 0
	}
	n := min(len(dst), b.amap.size)
	if uint8Array.IsUndefined() {
		uint8Array = js.Global().Get("Uint8Array")
	}
	mapped := uint8Array.New(b.v.Call("getMappedRange", 0, b.amap.size))
	return js.CopyBytesToGo(dst[:n], mapped)
}

// Unmap gives a mapped buffer back to the GPU (and abandons a map still
// pending).
func (b *Buffer) Unmap() {
	m := &b.amap
	if m.state == MapNone {
		return
	}
	if m.state == MapPending {
		m.skip++ // its settlement is still to come, and is not the next map's
	}
	m.state = MapNone
	b.v.Call("unmap")
}

// forgetMap lets go of a released buffer's map callbacks: now, or when
// the last promise that can call them has settled.
func (b *Buffer) forgetMap() {
	m := &b.amap
	if !m.made || m.dead {
		return
	}
	m.state = MapNone
	m.dead = true
	if m.pending == 0 {
		m.ok.Release()
		m.fail.Release()
	}
}

// yield lets pending work finish: in the browser that is the event loop's
// business, reached by the caller's sleep.
func (d *Device) yield() {}
