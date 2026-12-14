package frametrace

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/gpu"
)

// sim is a fake clock, GC and GPU counter source.
type sim struct {
	now time.Duration
	gc  GCStats
	cnt gpu.Counters
}

func (s *sim) rec() *Recorder {
	return New(Options{Build: "test", Profile: "desktop", Fixture: "unit",
		Clock: func() time.Duration { return s.now }, GC: func() GCStats { return s.gc }, Counters: func() gpu.Counters { return s.cnt }})
}

func TestSimulatedFramesUnitsAndMissingData(t *testing.T) {
	s := &sim{}
	r := s.rec()
	ms := time.Millisecond

	// Frame 0: update 2 ms, render 5 ms, presents (no interval yet), 3
	// draws, 1 KiB uploaded, one submit.
	s.now = 10 * ms
	r.BeginFrame()
	end := r.Phase("update")
	s.now += 2 * ms
	end()
	r.Begin("render")
	s.now += 5 * ms
	s.cnt.Draws += 3
	s.cnt.UploadBytes += 1024
	s.cnt.Submits++
	r.End("render")
	r.Present()
	s.now += 1 * ms
	r.EndFrame()

	// Frame 1: a GC cycle with a 300 µs pause; presents 16.7 ms after
	// frame 0's present.
	s.now = 10*ms + 7*ms + 16700*time.Microsecond
	r.BeginFrame()
	s.gc.Cycles++
	s.gc.Pause += 300 * time.Microsecond
	r.Present()
	r.Present() // a second Present in a frame is ignored
	r.EndFrame()

	// Frame 2: no present, an unclosed phase, an End without a Begin.
	r.BeginFrame()
	r.Begin("leak")
	r.End("never-begun")
	s.now += 4 * ms
	r.EndFrame()

	f := r.Frames()
	if len(f) != 3 {
		t.Fatalf("%d frames", len(f))
	}
	if f[0].StartNs != int64(10*ms) || f[0].CPUNs != int64(8*ms) {
		t.Fatalf("frame 0 start %d cpu %d, want ns", f[0].StartNs, f[0].CPUNs)
	}
	if len(f[0].Phases) != 2 || f[0].Phases[0] != (Phase{"update", int64(2 * ms)}) || f[0].Phases[1] != (Phase{"render", int64(5 * ms)}) {
		t.Fatalf("frame 0 phases %+v", f[0].Phases)
	}
	if f[0].PresentIntervalNs != nil {
		t.Fatal("the first present has an interval")
	}
	if f[0].Draws != 3 || f[0].UploadBytes != 1024 || f[0].Submits != 1 || f[0].GCCycles != 0 {
		t.Fatalf("frame 0 counters %+v", f[0])
	}
	if f[1].PresentIntervalNs == nil || *f[1].PresentIntervalNs != int64(16700*time.Microsecond) {
		t.Fatalf("frame 1 present interval %v", f[1].PresentIntervalNs)
	}
	if f[1].GCCycles != 1 || f[1].GCPauseNs != int64(300*time.Microsecond) || f[1].Draws != 0 {
		t.Fatalf("frame 1 %+v", f[1])
	}
	if f[2].PresentIntervalNs != nil || len(f[2].Phases) != 0 || f[2].Phases == nil {
		t.Fatalf("frame 2 %+v (no present, no closed phases, an empty list)", f[2])
	}

	// The written trace says what is missing rather than writing zeros.
	var b bytes.Buffer
	if err := r.WriteJSONL(&b); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("%d lines", len(lines))
	}
	for _, want := range []string{`"units":"ns"`, `"gpuTiming":"unsupported"`, `"frames":3`, `"build":"test"`} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("header %s lacks %s", lines[0], want)
		}
	}
	if !strings.Contains(lines[1], `"presentIntervalNs":null`) || !strings.Contains(lines[1], `"gpuPasses":null`) {
		t.Errorf("frame 0 line: %s", lines[1])
	}
	if !strings.Contains(lines[2], `"presentIntervalNs":16700000`) {
		t.Errorf("frame 1 line: %s", lines[2])
	}
	h, back, err := ReadJSONL(bytes.NewReader(b.Bytes()))
	if err != nil || h.Frames != 3 || len(back) != 3 || *back[1].PresentIntervalNs != 16700000 || back[0].PresentIntervalNs != nil {
		t.Fatalf("read back: %v %+v", err, back)
	}
	if _, _, err := ReadJSONL(strings.NewReader(strings.Replace(b.String(), `"version":3`, `"version":4`, 1))); err == nil {
		t.Fatal("a future version was read")
	}
	if _, _, err := ReadJSONL(strings.NewReader(strings.Replace(b.String(), `"frames":3`, `"frames":4`, 1))); err == nil {
		t.Fatal("a truncated trace was read")
	}
}

func TestSummarize(t *testing.T) {
	var v []int64
	for i := 1; i <= 100; i++ {
		v = append(v, int64(i))
	}
	p := Summarize(v)
	if p.N != 100 || p.P50 != 50 || p.P95 != 95 || p.P99 != 99 || p.Max != 100 {
		t.Fatalf("%+v", p)
	}
	if p := Summarize([]int64{7}); p.P50 != 7 || p.P99 != 7 {
		t.Fatalf("one value: %+v", p)
	}
	if p := Summarize(nil); p.N != 0 {
		t.Fatalf("none: %+v", p)
	}
	iv := int64(5)
	if got := PresentIntervals([]Frame{{}, {PresentIntervalNs: &iv}, {}}); len(got) != 1 || got[0] != 5 {
		t.Fatalf("PresentIntervals %v", got)
	}
}

// The real GC source moves when the runtime collects.
func TestRealGCSource(t *testing.T) {
	a := readGC()
	runtime.GC()
	b := readGC()
	if b.Cycles <= a.Cycles || b.Pause < a.Pause {
		t.Fatalf("GC stats did not advance: %+v → %+v", a, b)
	}
}

// An offscreen loop marks Submitted: the submit interval is recorded, the
// present interval stays null, and the two are independent (review G-04 r1).
func TestSubmittedIsNotAPresent(t *testing.T) {
	now := time.Duration(0)
	r := New(Options{Clock: func() time.Duration { return now }})
	for i := 0; i < 3; i++ {
		r.BeginFrame()
		now += 5 * time.Millisecond
		r.Submitted()
		r.Submitted() // once per frame
		r.EndFrame()
	}
	fs := r.Frames()
	for i, f := range fs {
		if f.PresentIntervalNs != nil {
			t.Errorf("frame %d has a present interval", i)
		}
	}
	if fs[0].SubmitIntervalNs != nil || fs[1].SubmitIntervalNs == nil || *fs[1].SubmitIntervalNs != int64(5*time.Millisecond) {
		t.Errorf("submit intervals %v %v", fs[0].SubmitIntervalNs, fs[1].SubmitIntervalNs)
	}
	if got := SubmitIntervals(fs); len(got) != 2 || len(PresentIntervals(fs)) != 0 {
		t.Errorf("SubmitIntervals %v, PresentIntervals %v", got, PresentIntervals(fs))
	}
}

// Events land in their frame, in order, and round-trip; a frame without
// any omits the field (G3-06: pipeline creations in a replay's trace).
func TestFrameEvents(t *testing.T) {
	now := time.Duration(0)
	r := New(Options{Clock: func() time.Duration { return now }})
	r.BeginFrame()
	r.EndFrame()
	r.BeginFrame()
	r.Event("pipeline created on the render path: material opaque culled skinned")
	r.Event("second")
	r.EndFrame()
	var b bytes.Buffer
	if err := r.WriteJSONL(&b); err != nil {
		t.Fatal(err)
	}
	if strings.Count(b.String(), `"events"`) != 1 {
		t.Errorf("events written for a frame without any:\n%s", b.String())
	}
	_, fs, err := ReadJSONL(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(fs[0].Events) != 0 || len(fs[1].Events) != 2 || fs[1].Events[1] != "second" {
		t.Errorf("events %v %v", fs[0].Events, fs[1].Events)
	}
}

// GPU pass times arrive late and are added to the frame they belong to;
// a frame none arrived for keeps null, and the header says how they were
// measured.
func TestGPUPassesArriveLate(t *testing.T) {
	s := &sim{}
	r := New(Options{GPUTiming: GPUTimingTimestamps,
		Clock: func() time.Duration { return s.now }, GC: func() GCStats { return s.gc }, Counters: func() gpu.Counters { return s.cnt }})
	var index []int
	for i := 0; i < 3; i++ {
		r.BeginFrame()
		index = append(index, r.FrameIndex())
		r.EndFrame()
		if i == 1 { // frame 0's times, a frame late
			r.GPUPass(index[0], "shadow", 1500)
			r.GPUPass(index[0], "main", 4000)
		}
	}
	if r.FrameIndex() != 3 || index[0] != 0 || index[2] != 2 {
		t.Fatalf("frame indices %v, next %d", index, r.FrameIndex())
	}
	r.GPUPass(2, "main", 5000)
	r.GPUPass(2, "main", 250) // the label twice in a frame: summed by GPUPassTimes
	r.GPUPass(7, "main", 1)   // no such frame: ignored
	r.GPUPass(-1, "main", 1)
	f := r.Frames()
	if len(f[0].GPUPasses) != 2 || f[0].GPUPasses[1] != (Phase{"main", 4000}) || f[1].GPUPasses != nil || len(f[2].GPUPasses) != 2 {
		t.Fatalf("gpu passes %+v / %+v / %+v", f[0].GPUPasses, f[1].GPUPasses, f[2].GPUPasses)
	}
	if l := GPUPassLabels(f); len(l) != 2 || l[0] != "shadow" || l[1] != "main" {
		t.Errorf("labels %v", l)
	}
	if m := GPUPassTimes(f, "main"); len(m) != 2 || m[0] != 4000 || m[1] != 5250 {
		t.Errorf("main times %v", m)
	}
	if sh := GPUPassTimes(f, "shadow"); len(sh) != 1 || sh[0] != 1500 {
		t.Errorf("shadow times %v", sh)
	}
	if tot := GPUFrameTimes(f); len(tot) != 2 || tot[0] != 5500 || tot[1] != 5250 {
		t.Errorf("frame totals %v", tot)
	}
	var b bytes.Buffer
	if err := r.WriteJSONL(&b); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if !strings.Contains(lines[0], `"gpuTiming":"timestamp-query"`) ||
		!strings.Contains(lines[1], `"gpuPasses":[{"name":"shadow","ns":1500},{"name":"main","ns":4000}]`) ||
		!strings.Contains(lines[2], `"gpuPasses":null`) {
		t.Errorf("trace:\n%s", b.String())
	}
	h, back, err := ReadJSONL(bytes.NewReader(b.Bytes()))
	if err != nil || h.GPUTiming != GPUTimingTimestamps || len(back[0].GPUPasses) != 2 || back[1].GPUPasses != nil {
		t.Fatalf("read back: %v %+v", err, h)
	}
}
