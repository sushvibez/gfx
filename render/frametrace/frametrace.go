// Package frametrace records per-frame timing and work for profiling and
// budgets (roadmap G-04): CPU phases, Go garbage collection, draw calls,
// uploaded bytes, submits and the interval between presents (or, for a
// loop with no swapchain, between submissions), written as a
// versioned JSON Lines trace that tools and tests can read back.
//
// A frame loop calls BeginFrame, wraps its phases in Phase (or Begin and
// End), marks Present when it presents (or Submitted when it renders
// offscreen and submits without presenting), and EndFrame:
//
//	rec := frametrace.New(frametrace.Options{Build: "abc123", Profile: "desktop"})
//	for ... {
//		rec.BeginFrame()
//		end := rec.Phase("update"); update(); end()
//		end = rec.Phase("render"); render(); end()
//		rec.Present()
//		rec.EndFrame()
//	}
//	rec.WriteJSONL(f)
//
// Units: every duration is in nanoseconds (fields end in "Ns"), counts are
// plain integers. Data that does not exist is null, never 0: the first
// frame has no present interval, a frame that did not present has none
// (an offscreen loop's frames never do: their cadence is the separate
// submit interval),
// and GPU pass timing is null on every frame when the header says
// "gpuTiming": "unsupported" (the device has no timestamp queries, or
// nothing timed the passes). Zero means measured as zero.
//
// GPU pass times come from timestamp queries (render.PassTimer) and
// arrive some frames after the frame they belong to, so they are added
// to a frame already recorded: GPUPass(frame, label, ns), with the index
// FrameIndex gave when the frame was begun. The header then says
// "gpuTiming": "timestamp-query"; a frame whose times never arrived (the
// run ended first, or the timer's ring was full) keeps null.
package frametrace

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"runtime/metrics"
	"slices"
	"time"

	"github.com/sushvibez/gfx/gpu"
)

// Version is the trace format this package writes.
const Version = 3 // 2: submitIntervalNs; 3: events

// GPUTiming states whether GPU pass timestamps are in the trace:
// unsupported, or measured with timestamp queries.
const (
	GPUTimingUnsupported = "unsupported"
	GPUTimingTimestamps  = "timestamp-query"
)

// Options configures a Recorder. The sources default to the real ones;
// tests replace them.
type Options struct {
	Build   string // build ID, recorded in the header
	Profile string // quality/settings profile name
	Fixture string // what ran (a replay route)
	// GPUTiming is the header's gpuTiming: GPUTimingTimestamps when a
	// pass timer feeds GPUPass, GPUTimingUnsupported (the default) when
	// none does.
	GPUTiming string

	Clock    func() time.Duration // monotonic; default: time since New
	GC       func() GCStats       // default: runtime/metrics
	Counters func() gpu.Counters  // default: gpu.ReadCounters
}

// GCStats is the garbage collector's running totals.
type GCStats struct {
	Cycles uint64        // completed GC cycles
	Pause  time.Duration // total stop-the-world pause
}

// Frame is one frame of the trace.
type Frame struct {
	Index   int     `json:"frame"`
	StartNs int64   `json:"startNs"` // since the recorder started
	CPUNs   int64   `json:"cpuNs"`   // BeginFrame to EndFrame
	Phases  []Phase `json:"phases"`
	// PresentIntervalNs is the time since the previous frame's Present;
	// null for the first presented frame and for a frame that did not
	// present.
	PresentIntervalNs *int64 `json:"presentIntervalNs"`
	// SubmitIntervalNs is the time since the previous frame's Submitted
	// (an offscreen loop's cadence); null like the present interval.
	SubmitIntervalNs *int64 `json:"submitIntervalNs"`
	GCCycles         uint64 `json:"gcCycles"`  // collections that finished during the frame
	GCPauseNs        int64  `json:"gcPauseNs"` // their stop-the-world time
	Draws            uint64 `json:"draws"`
	UploadBytes      uint64 `json:"uploadBytes"`
	Submits          uint64 `json:"submits"`
	// GPUPasses is per-pass GPU time (label and nanoseconds, in the order
	// the passes ran); null while GPU timing is unsupported and for a
	// frame whose times did not arrive.
	GPUPasses []Phase `json:"gpuPasses"`
	// Events are notable things that happened in the frame, in order (a
	// pipeline built on the render path, say); omitted when none.
	Events []string `json:"events,omitempty"`
}

// Phase is a named span of a frame.
type Phase struct {
	Name string `json:"name"`
	Ns   int64  `json:"ns"`
}

// Header is the trace's first line.
type Header struct {
	Version   int    `json:"version"`
	Build     string `json:"build"`
	Profile   string `json:"profile"`
	Fixture   string `json:"fixture"`
	Units     string `json:"units"`     // "ns"
	GPUTiming string `json:"gpuTiming"` // "unsupported" or "timestamp-query" (see the package doc)
	Frames    int    `json:"frames"`
}

// Recorder collects frames.
type Recorder struct {
	o      Options
	frames []Frame

	cur        *Frame
	open       map[string]time.Duration
	presented  bool
	lastPres   time.Duration
	hasPres    bool
	submitted  bool
	lastSub    time.Duration
	hasSub     bool
	frameStart time.Duration
	gc0        GCStats
	cnt0       gpu.Counters
}

// New returns a recorder.
func New(o Options) *Recorder {
	if o.Clock == nil {
		t0 := time.Now()
		o.Clock = func() time.Duration { return time.Since(t0) }
	}
	if o.GC == nil {
		o.GC = readGC
	}
	if o.Counters == nil {
		o.Counters = gpu.ReadCounters
	}
	if o.GPUTiming == "" {
		o.GPUTiming = GPUTimingUnsupported
	}
	return &Recorder{o: o, open: map[string]time.Duration{}}
}

// BeginFrame starts a frame (ending one still open).
func (r *Recorder) BeginFrame() {
	if r.cur != nil {
		r.EndFrame()
	}
	now := r.o.Clock()
	r.frames = append(r.frames, Frame{Index: len(r.frames), StartNs: int64(now)})
	r.cur = &r.frames[len(r.frames)-1]
	r.frameStart = now
	r.presented, r.submitted = false, false
	r.gc0 = r.o.GC()
	r.cnt0 = r.o.Counters()
	clear(r.open)
}

// Begin opens a named phase; End closes it. A phase begun twice before
// its End restarts; one never ended is dropped at EndFrame.
func (r *Recorder) Begin(name string) {
	if r.cur != nil {
		r.open[name] = r.o.Clock()
	}
}

// End closes a named phase and records its duration.
func (r *Recorder) End(name string) {
	if r.cur == nil {
		return
	}
	t0, ok := r.open[name]
	if !ok {
		return
	}
	delete(r.open, name)
	r.cur.Phases = append(r.cur.Phases, Phase{Name: name, Ns: int64(r.o.Clock() - t0)})
}

// Phase opens a named phase and returns the func that closes it.
func (r *Recorder) Phase(name string) func() {
	r.Begin(name)
	return func() { r.End(name) }
}

// Present marks the frame's present.
func (r *Recorder) Present() {
	if r.cur == nil || r.presented {
		return
	}
	now := r.o.Clock()
	if r.hasPres {
		iv := int64(now - r.lastPres)
		r.cur.PresentIntervalNs = &iv
	}
	r.lastPres, r.hasPres, r.presented = now, true, true
}

// Event records a notable thing in the current frame.
func (r *Recorder) Event(what string) {
	if r.cur != nil {
		r.cur.Events = append(r.cur.Events, what)
	}
}

// Submitted marks that the frame's work was submitted without a present
// (offscreen rendering): it records the submit interval and leaves the
// present interval null.
func (r *Recorder) Submitted() {
	if r.cur == nil || r.submitted {
		return
	}
	now := r.o.Clock()
	if r.hasSub {
		iv := int64(now - r.lastSub)
		r.cur.SubmitIntervalNs = &iv
	}
	r.lastSub, r.hasSub, r.submitted = now, true, true
}

// EndFrame closes the frame.
func (r *Recorder) EndFrame() {
	if r.cur == nil {
		return
	}
	f := r.cur
	f.CPUNs = int64(r.o.Clock() - r.frameStart)
	gc := r.o.GC()
	f.GCCycles = gc.Cycles - r.gc0.Cycles
	f.GCPauseNs = int64(gc.Pause - r.gc0.Pause)
	c := r.o.Counters()
	f.Draws, f.UploadBytes, f.Submits = c.Draws-r.cnt0.Draws, c.UploadBytes-r.cnt0.UploadBytes, c.Submits-r.cnt0.Submits
	if f.Phases == nil {
		f.Phases = []Phase{}
	}
	r.cur = nil
}

// FrameIndex is the index of the frame being recorded (the next one's
// outside BeginFrame and EndFrame): what GPUPass is to be called with
// when that frame's GPU times arrive.
func (r *Recorder) FrameIndex() int {
	if r.cur != nil {
		return r.cur.Index
	}
	return len(r.frames)
}

// GPUPass adds a pass's GPU time to the frame with that index, which
// may have ended many frames ago (the times arrive late). A frame not
// recorded is ignored. It is the func a render.PassTimer's Collect takes.
func (r *Recorder) GPUPass(frame int, label string, ns int64) {
	if frame < 0 || frame >= len(r.frames) {
		return
	}
	f := &r.frames[frame]
	f.GPUPasses = append(f.GPUPasses, Phase{Name: label, Ns: ns})
}

// Frames returns the recorded frames.
func (r *Recorder) Frames() []Frame { return r.frames }

// Header is the header the trace is written with.
func (r *Recorder) Header() Header {
	return Header{Version: Version, Build: r.o.Build, Profile: r.o.Profile, Fixture: r.o.Fixture,
		Units: "ns", GPUTiming: r.o.GPUTiming, Frames: len(r.frames)}
}

// WriteJSONL writes the header line, then one line per frame.
func (r *Recorder) WriteJSONL(w io.Writer) error {
	if r.cur != nil {
		r.EndFrame()
	}
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw)
	if err := enc.Encode(r.Header()); err != nil {
		return err
	}
	for i := range r.frames {
		if err := enc.Encode(&r.frames[i]); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// ReadJSONL reads a trace written by WriteJSONL.
func ReadJSONL(rd io.Reader) (Header, []Frame, error) {
	dec := json.NewDecoder(rd)
	dec.DisallowUnknownFields()
	var h Header
	if err := dec.Decode(&h); err != nil {
		return h, nil, fmt.Errorf("frametrace: header: %w", err)
	}
	if h.Version != Version {
		return h, nil, fmt.Errorf("frametrace: version %d, this build reads %d", h.Version, Version)
	}
	var frames []Frame
	for dec.More() {
		var f Frame
		if err := dec.Decode(&f); err != nil {
			return h, nil, fmt.Errorf("frametrace: frame %d: %w", len(frames), err)
		}
		frames = append(frames, f)
	}
	// Only the end of the input may follow the frames: dec.More stops at a
	// stray top-level ']' or '}' as well as at EOF.
	if tok, err := dec.Token(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("unexpected %v", tok)
		}
		return h, nil, fmt.Errorf("frametrace: after frame %d: %w", len(frames), err)
	}
	if len(frames) != h.Frames {
		return h, nil, fmt.Errorf("frametrace: header says %d frames, read %d", h.Frames, len(frames))
	}
	return h, frames, nil
}

// Percentiles are a distribution's summary, nearest-rank.
type Percentiles struct {
	N             int
	P50, P95, P99 int64
	Max           int64
}

// Summarize is the nearest-rank percentiles of the values; zero N when
// there are none.
func Summarize(values []int64) Percentiles {
	if len(values) == 0 {
		return Percentiles{}
	}
	v := slices.Clone(values)
	slices.Sort(v)
	rank := func(p float64) int64 {
		i := int(p*float64(len(v))+0.999999) - 1 // ceil(p*n) - 1
		return v[max(0, min(i, len(v)-1))]
	}
	return Percentiles{N: len(v), P50: rank(0.50), P95: rank(0.95), P99: rank(0.99), Max: v[len(v)-1]}
}

// GPUPassLabels is every GPU pass label in the frames, in the order
// first seen.
func GPUPassLabels(frames []Frame) []string {
	var out []string
	for _, f := range frames {
		for _, p := range f.GPUPasses {
			if !slices.Contains(out, p.Name) {
				out = append(out, p.Name)
			}
		}
	}
	return out
}

// GPUPassTimes is one label's GPU time in every frame that has it; a
// frame where the label ran more than once counts their sum.
func GPUPassTimes(frames []Frame, label string) []int64 {
	var out []int64
	for _, f := range frames {
		var ns int64
		found := false
		for _, p := range f.GPUPasses {
			if p.Name == label {
				ns += p.Ns
				found = true
			}
		}
		if found {
			out = append(out, ns)
		}
	}
	return out
}

// GPUFrameTimes is the sum of every pass's GPU time in each frame that
// has GPU times.
func GPUFrameTimes(frames []Frame) []int64 {
	var out []int64
	for _, f := range frames {
		if f.GPUPasses == nil {
			continue
		}
		var ns int64
		for _, p := range f.GPUPasses {
			ns += p.Ns
		}
		out = append(out, ns)
	}
	return out
}

// SubmitIntervals is every recorded submit interval (see PresentIntervals).
func SubmitIntervals(frames []Frame) []int64 {
	var out []int64
	for _, f := range frames {
		if f.SubmitIntervalNs != nil {
			out = append(out, *f.SubmitIntervalNs)
		}
	}
	return out
}

// PresentIntervals is every recorded present interval, skipping the
// frames that have none.
func PresentIntervals(frames []Frame) []int64 {
	var out []int64
	for _, f := range frames {
		if f.PresentIntervalNs != nil {
			out = append(out, *f.PresentIntervalNs)
		}
	}
	return out
}

var gcSamples = []metrics.Sample{{Name: "/gc/cycles/total:gc-cycles"}, {Name: "/sched/pauses/total/gc:seconds"}}

func readGC() GCStats {
	metrics.Read(gcSamples)
	var s GCStats
	if v := gcSamples[0].Value; v.Kind() == metrics.KindUint64 {
		s.Cycles = v.Uint64()
	}
	if v := gcSamples[1].Value; v.Kind() == metrics.KindFloat64Histogram {
		h := v.Float64Histogram()
		var total float64
		for i, c := range h.Counts {
			// The bucket's lower bound: a conservative total.
			lo := h.Buckets[i]
			if lo < 0 || lo != lo || lo > 1e9 {
				continue
			}
			total += lo * float64(c)
		}
		s.Pause = time.Duration(total * float64(time.Second))
	}
	return s
}
