package gpu

import (
	"encoding/binary"
	"sync/atomic"
	"time"
)

// GPU pass timing. A pass descriptor can ask the GPU to write a timestamp
// when the pass begins and another when it ends (WebGPU's timestamp-query
// feature, requested by RequestDevice wherever the adapter has it and
// never required: Device.HasTimestamps says whether it is there). The
// timestamps live in a QuerySet on the GPU; a frame resolves them into a
// buffer, copies that into a mappable buffer, and maps it without
// waiting. The result arrives some frames later. TimestampRing does all
// of it with a small ring of mappable buffers, so a frame never waits for
// the GPU and never allocates:
//
//	ring := dev.NewTimestampRing(0, 0) // nil without the feature
//	...
//	enc := dev.CreateCommandEncoder()
//	ring.Begin(enc, frame)            // passes begun on enc are timed
//	enc.PassLabel("shadow")           // under the label current at their begin
//	...passes...
//	ring.End(enc)                     // resolve and copy, after the last pass
//	queue.Submit(enc.Finish())
//	ring.Poll(func(frame uint64, label string, ns int64) { ... })
//
// Every method is a no-op on a nil ring, and PassLabel on an encoder no
// ring is timing, so code that labels its passes costs a nil check when
// timing is off or the feature is missing.
//
// Units: the durations are nanoseconds. Natively the GPU counts ticks and
// wgpu-native's wgpuQueueGetTimestampPeriod gives a tick's length
// (Device.TimestampPeriod); in a browser the values are nanoseconds
// already, and may be quantised to 100 microseconds unless the page is
// cross-origin isolated (Device.TimestampQuantum). A duration is the GPU's own time
// between a pass's first and last command — not the CPU's encoding, not
// the present.
//
// What the machinery adds to a timed frame: one resolve and one buffer
// copy in the frame's encoder, one map request and one non-blocking
// device poll. It makes no draw, no upload and no submit of its own, so
// Counters are the same with it on or off.

// MapState is where an asynchronous buffer map stands (Buffer.MapReadAsync).
type MapState uint32

const (
	MapNone    MapState = iota // not mapped, none asked for
	MapPending                 // asked for, not there yet
	MapReady                   // mapped: ReadMapped, then Unmap
	MapFailed                  // the map was refused or the buffer went away: Unmap
)

// timestampsForcedOff makes RequestDevice leave the feature out, for
// tests of the path without it (see timestampsAllowed).
var timestampsForcedOff atomic.Bool

// SetTimestampsEnabled turns the request for the timestamp-query feature
// on or off for devices created afterwards (on is the default; the
// GFX_GPU_TIMESTAMPS=off environment setting does the same from outside).
// It is the switch for measuring the feature's cost and for testing code
// on a device without it.
func SetTimestampsEnabled(on bool) { timestampsForcedOff.Store(!on) }

// Defaults of NewTimestampRing.
const (
	DefaultTimedPasses = 64 // passes timed in one frame
	DefaultRingFrames  = 8  // frames whose results may be in flight
)

// tsSlot is one frame's results on their way back.
type tsSlot struct {
	buf    *Buffer // MapRead|CopyDst, 16 bytes a pass
	state  uint8
	frame  uint64
	n      int      // passes
	labels []string // their labels, len n
}

const (
	slotFree      uint8 = iota
	slotRecorded        // resolve and copy are in an encoder not yet submitted
	slotSubmitted       // submitted: the map can be asked for
	slotMapping         // map asked for
)

// TimestampRing times the passes of one frame at a time and hands the
// results back a few frames later. It belongs to the goroutine that
// renders.
type TimestampRing struct {
	dev       *Device
	qs        *QuerySet
	resolve   *Buffer // QueryResolve|CopySrc
	slots     []tsSlot
	maxPasses int

	// The frame being recorded. The ring does not hold its encoder (that
	// would move every timed frame's encoder to the heap): the encoder
	// holds the ring and the generation it was attached at, and gen moves
	// on when the frame ends, which detaches it.
	active bool
	gen    uint32
	cur    int // its slot, -1 outside Begin/End
	frame  uint64
	n      int
	label  string
	labels []string // per pass, cap maxPasses

	tw      tsWrites // the backend's timestampWrites block (native)
	scratch []byte

	dropped  uint64 // frames not timed: every slot was in flight
	overflow uint64 // passes not timed: more than maxPasses in a frame
	failed   uint64 // frames whose map failed or whose encoder was dropped
}

// NewTimestampRing makes a ring that times up to passes passes a frame
// with up to frames frames in flight (0: the defaults; a frame's buffer
// is made when the lag first needs it). It returns nil
// when the device has no timestamps, and every method of a nil ring is a
// no-op.
func (d *Device) NewTimestampRing(passes, frames int) *TimestampRing {
	if !d.HasTimestamps() {
		return nil
	}
	if passes <= 0 {
		passes = DefaultTimedPasses
	}
	if frames <= 0 {
		frames = DefaultRingFrames
	}
	qs := d.CreateTimestampQuerySet(2 * passes)
	if qs == nil {
		return nil
	}
	r := &TimestampRing{
		dev: d, qs: qs, maxPasses: passes, cur: -1,
		resolve: d.CreateBuffer(BufferQueryResolve|BufferCopySrc, 16*passes),
		slots:   make([]tsSlot, frames),
		labels:  make([]string, 0, passes),
		scratch: make([]byte, 16*passes),
	}
	// A slot's buffer and label list are made the first time the slot is
	// used (Begin), so a ring sized for a GPU far behind costs only what
	// the lag there really is.
	return r
}

// Release frees the query set and the buffers. Results still in flight
// are lost.
func (r *TimestampRing) Release() {
	if r == nil || r.qs == nil {
		return
	}
	r.abandon()
	for i := range r.slots {
		s := &r.slots[i]
		if s.buf != nil {
			if s.state == slotMapping {
				s.buf.Unmap()
			}
			s.buf.Release()
			s.buf = nil
		}
		s.state = slotFree
	}
	r.resolve.Release()
	r.qs.Release()
	r.resolve, r.qs = nil, nil
}

// Begin starts timing the passes begun on enc, for the frame numbered
// frame (the number comes back with the results). When every slot of the
// ring is still in flight the frame is not timed (Dropped counts it).
func (r *TimestampRing) Begin(enc *CommandEncoder, frame uint64) {
	if r == nil || r.qs == nil {
		return
	}
	r.abandon() // a frame never ended: forget it
	// The first free slot that has its buffer, else the first never used.
	for i := range r.slots {
		if s := &r.slots[i]; s.state == slotFree && (s.buf != nil || r.cur < 0) {
			r.cur = i
			if s.buf != nil {
				break
			}
		}
	}
	if r.cur < 0 {
		r.dropped++
		return
	}
	if s := &r.slots[r.cur]; s.buf == nil {
		s.buf = r.dev.CreateBuffer(BufferMapRead|BufferCopyDst, 16*r.maxPasses)
		s.labels = make([]string, 0, r.maxPasses)
	}
	r.active, r.frame, r.n, r.label = true, frame, 0, ""
	r.labels = r.labels[:0]
	enc.ts, enc.tsGen = r, r.gen
}

// timing returns the ring timing e's passes, or nil.
func (e *CommandEncoder) timing() *TimestampRing {
	if r := e.ts; r != nil && r.active && r.gen == e.tsGen {
		return r
	}
	return nil
}

// Timing reports whether a frame is being timed (between a Begin that
// found a slot and its End).
func (r *TimestampRing) Timing() bool { return r != nil && r.active }

// PassLabel names the passes begun on e from here on, for the
// TimestampRing timing them; without one it does nothing. Passes with the
// same label are separate results: add them up for a group.
func (e *CommandEncoder) PassLabel(label string) {
	if e.ts != nil {
		if r := e.timing(); r != nil {
			r.label = label
		}
	}
}

// nextPass hands the pass about to begin its two query indices.
func (r *TimestampRing) nextPass() (begin, end int, ok bool) {
	if r.n >= r.maxPasses {
		r.overflow++
		return 0, 0, false
	}
	i := r.n
	r.n++
	r.labels = append(r.labels, r.label)
	return 2 * i, 2*i + 1, true
}

// End stops timing enc's passes and records the resolve of this frame's
// timestamps and their copy into the ring. Call it after the frame's last
// pass has ended and before enc.Finish.
func (r *TimestampRing) End(enc *CommandEncoder) {
	if r == nil || enc.timing() != r {
		return
	}
	enc.ts = nil
	s := &r.slots[r.cur]
	r.abandon()
	if r.n == 0 {
		return
	}
	enc.ResolveQuerySet(r.qs, 0, 2*r.n, r.resolve, 0)
	enc.CopyBufferToBuffer(r.resolve, 0, s.buf, 0, 16*r.n)
	s.state, s.frame, s.n = slotRecorded, r.frame, r.n
	s.labels = append(s.labels[:0], r.labels...)
	enc.tsSlot = s
}

// submitted is called by Queue.Submit for the command buffer holding the
// slot's copy; dropped says the buffer was not submitted after all.
func (s *tsSlot) submitted(dropped bool) {
	if s.state != slotRecorded {
		return
	}
	if dropped {
		s.state = slotFree
		return
	}
	s.state = slotSubmitted
}

// Poll delivers the results that have arrived, oldest frame first, one
// call of fn per timed pass in the order the passes began: the frame's
// number, the pass's label and its GPU time in nanoseconds. A pass whose
// timestamps are unusable (never written, or the end before the
// beginning) is left out. Poll never waits: it asks for the maps of
// frames submitted since the last call and collects those the GPU has
// finished. It returns the number of frames delivered.
func (r *TimestampRing) Poll(fn func(frame uint64, label string, ns int64)) int {
	if r == nil || r.qs == nil {
		return 0
	}
	mapping := false
	for i := range r.slots {
		s := &r.slots[i]
		if s.state == slotSubmitted {
			s.buf.MapReadAsync(16 * s.n)
			s.state = slotMapping
		}
		mapping = mapping || s.state == slotMapping
	}
	if !mapping {
		return 0
	}
	r.dev.Tick() // natively, map callbacks fire here
	delivered := 0
	for {
		// The oldest frame in flight; nothing newer goes out before it.
		var s *tsSlot
		for i := range r.slots {
			c := &r.slots[i]
			if c.state == slotMapping && (s == nil || c.frame < s.frame) {
				s = c
			}
		}
		if s == nil {
			return delivered
		}
		switch s.buf.MapState() {
		case MapPending:
			return delivered
		case MapReady:
			data := r.scratch[:16*s.n]
			got := s.buf.ReadMapped(data)
			s.buf.Unmap()
			if got == len(data) {
				period := r.dev.TimestampPeriod()
				for p := 0; p < s.n; p++ {
					t0 := binary.LittleEndian.Uint64(data[16*p:])
					t1 := binary.LittleEndian.Uint64(data[16*p+8:])
					if t0 == 0 && t1 == 0 || t1 < t0 {
						continue
					}
					if fn != nil {
						fn(s.frame, s.labels[p], int64(float64(t1-t0)*period+0.5))
					}
				}
				delivered++
			} else {
				r.failed++
			}
		default:
			s.buf.Unmap()
			r.failed++
		}
		s.state = slotFree
	}
}

// InFlight is the number of frames recorded whose results have not been
// delivered.
func (r *TimestampRing) InFlight() int {
	if r == nil {
		return 0
	}
	n := 0
	for i := range r.slots {
		if r.slots[i].state != slotFree {
			n++
		}
	}
	return n
}

// Drain waits, up to timeout, for the results in flight and delivers them
// like Poll; it reports whether nothing is left. It is for the end of a
// run and for tests: it blocks. In a browser it must not run inside a
// js.FuncOf callback, where the maps cannot settle.
func (r *TimestampRing) Drain(timeout time.Duration, fn func(frame uint64, label string, ns int64)) bool {
	if r == nil {
		return true
	}
	deadline := time.Now().Add(timeout)
	for {
		r.Poll(fn)
		waiting := false
		for i := range r.slots {
			// A frame recorded and never submitted will not arrive.
			waiting = waiting || r.slots[i].state == slotMapping || r.slots[i].state == slotSubmitted
		}
		if !waiting {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		r.dev.yield()
		time.Sleep(time.Millisecond)
	}
}

// TimestampStats counts what a ring could not time.
type TimestampStats struct {
	DroppedFrames  uint64 // frames not timed: the ring was full of frames in flight
	OverflowPasses uint64 // passes beyond the ring's per-frame capacity
	FailedFrames   uint64 // frames whose results could not be read
}

// Stats returns the ring's running totals.
func (r *TimestampRing) Stats() TimestampStats {
	if r == nil {
		return TimestampStats{}
	}
	return TimestampStats{DroppedFrames: r.dropped, OverflowPasses: r.overflow, FailedFrames: r.failed}
}

// abandon forgets the frame being recorded: its encoder was finished
// before End.
func (r *TimestampRing) abandon() {
	r.active, r.cur = false, -1
	r.gen++
}
