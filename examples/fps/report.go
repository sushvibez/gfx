//go:build linux || windows || js

package main

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"time"

	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/frametrace"
)

// The baseline report (TODO.md "Now", step 1): -replay route.json
// -report out.json renders a replay offscreen at one fixed tick per
// frame, twice in one process, and writes what each pass cost.
//
// The cold pass starts with nothing: it creates the device and the
// renderers, and its first frames build pipelines and upload meshes and
// glyphs. The warm pass walks the route again on the same device and
// renderers with the level rebuilt: pipelines, shaders, the shared unit
// meshes and the glyph atlas are warm; what belongs to the level (its
// tiled box meshes, textures and models, when it has them) uploads again.
//
// Counts (draws, uploads, submits, encoding calls) are exact and the same
// on every run of the same build: countsDigest is their fingerprint, per
// frame. Times are this machine's on this run.

// reportVersion is the report format. 2: GPU pass times (gpuPassesNs,
// gpuFrameNs, gpuPassOrder, gpuFramesTimed, gpuFramesDropped in each pass).
const reportVersion = 2

// phaseUpdate and phaseGPUWait are the report's phases around a rendered
// frame's own (framePhased).
const (
	phaseUpdate  = "update"  // the simulation tick: input, physics, movers
	phaseGPUWait = "gpuWait" // Device.WaitIdle: until the GPU has finished the frame's commands
)

var reportPhases = []string{phaseUpdate, phaseBuild, phaseEncode, phaseHUD, phaseSubmit, phaseGPUWait}

type report struct {
	Version int    `json:"version"`
	Tool    string `json:"tool"`
	Date    string `json:"date"` // wall clock, RFC 3339
	Units   string `json:"units"`

	Machine reportMachine `json:"machine"`
	Run     reportRun     `json:"run"`

	// GPUTiming is "timestamp-query" when each pass's GPU time was
	// measured (gpuPassesNs in each pass of the report), "unsupported"
	// when the device has no timestamp queries or -gpu-time=false: the
	// gpuWait phase is then the nearest measured thing.
	GPUTiming     string `json:"gpuTiming"`
	GPUTimingNote string `json:"gpuTimingNote"`
	// PresentIntervalNs is null: an offscreen run has no swapchain and
	// presents nothing. submitIntervalNs in each pass is its cadence.
	PresentIntervalNs   *reportDist `json:"presentIntervalNs"`
	PresentIntervalNote string      `json:"presentIntervalNote"`
	Determinism         string      `json:"determinism"`

	Cold *reportPass `json:"cold"`
	Warm *reportPass `json:"warm"`
}

type reportMachine struct {
	OS          string `json:"os"`
	OSVersion   string `json:"osVersion"`
	Arch        string `json:"arch"`
	CPU         string `json:"cpu"`
	LogicalCPUs int    `json:"logicalCPUs"`
	GoMaxProcs  int    `json:"gomaxprocs"`
	GoVersion   string `json:"goVersion"`
	GPUAdapter  string `json:"gpuAdapter"`
	// Commit is the VCS revision stamped into the binary (go build does
	// it; go run does not), else the -build flag's value.
	Commit         string `json:"commit"`
	CommitModified bool   `json:"commitModified"` // the tree had uncommitted changes
}

type reportRun struct {
	Replay          string `json:"replay"`
	Fixture         string `json:"fixture"`
	Seed            int64  `json:"seed"`
	TickHz          int    `json:"tickHz"`
	RouteTicks      uint64 `json:"routeTicks"`
	FramesRequested int    `json:"framesRequested"` // -frames; 0: the whole route
	Frames          int    `json:"frames"`          // frames each pass ran
	Timestep        string `json:"timestep"`
	Target          string `json:"target"`
	Font            string `json:"font"`
	Clock           string `json:"clock"` // what timed the frames and phases
	// Assets are the files the level asks for and whether they were
	// there: a missing texture or model falls back to flat colour or
	// nothing, which changes every number below.
	Assets []reportAsset `json:"assets"`
}

type reportAsset struct {
	Path    string `json:"path"`
	Present bool   `json:"present"`
}

// reportDist summarises a per-frame quantity (nearest-rank percentiles).
type reportDist struct {
	N    int   `json:"n"`
	P50  int64 `json:"p50"`
	P95  int64 `json:"p95"`
	P99  int64 `json:"p99"`
	Max  int64 `json:"max"`
	Mean int64 `json:"mean"`
	Sum  int64 `json:"sum"`
}

type reportPass struct {
	Frames int `json:"frames"`
	// SetupNs is what ran before the first frame: the level loaded and
	// built, and in the cold pass the device and both renderers created.
	SetupNs int64 `json:"setupNs"`
	WallNs  int64 `json:"wallNs"` // first frame's start to last frame's end

	// FrameNs is a frame from the start of its tick to the GPU having
	// finished it (every phase, gpuWait included); CPUNs is the same
	// without gpuWait.
	FrameNs reportDist            `json:"frameNs"`
	CPUNs   reportDist            `json:"cpuNs"`
	Phases  map[string]reportDist `json:"phasesNs"`
	// SubmitIntervalNs is the time between consecutive frames' submits.
	SubmitIntervalNs reportDist `json:"submitIntervalNs"`
	// Hitches are the slowest frames by frameNs, worst first.
	Hitches []reportHitch `json:"hitches"`

	// GPUPassesNs is the GPU's own time in each pass, by pass label, over
	// the frames whose times came back (p50 is the median, max the
	// worst); GPUFrameNs is their sum per frame. A pass that did not run
	// in a frame (a shadow map still valid) is not counted for it, so n
	// differs by label. Both are null when gpuTiming is "unsupported".
	// GPUPassOrder is the labels in the order the passes run.
	GPUPassesNs  map[string]reportDist `json:"gpuPassesNs"`
	GPUFrameNs   *reportDist           `json:"gpuFrameNs"`
	GPUPassOrder []string              `json:"gpuPassOrder"`
	// GPUFramesTimed is how many frames have GPU times (the rest never
	// came back: gpuFramesDropped found the timer's ring full).
	GPUFramesTimed   int    `json:"gpuFramesTimed"`
	GPUFramesDropped uint64 `json:"gpuFramesDropped"`

	GC      reportGC      `json:"gc"`
	Draws   reportCount   `json:"draws"`
	Submits uint64        `json:"submits"`
	Calls   reportCalls   `json:"encodingCalls"`
	Uploads reportUploads `json:"uploads"`
	// PipelinesBuilt counts pipelines created while frames were running
	// (each is an event of the frame it happened in).
	PipelinesBuilt int          `json:"pipelinesBuilt"`
	Memory         reportMemory `json:"memory"`

	// CountsDigest fingerprints every frame's draws, submits, and upload
	// calls and bytes (buffers and textures separately), in order: two
	// runs of the same build and route have the same digest.
	CountsDigest string `json:"countsDigest"`
	// EndState is the simulation after the pass's last tick.
	EndState string `json:"endState"`

	counts []frameCounts // per frame, for the determinism test
}

type reportHitch struct {
	Frame      int              `json:"frame"` // index in the pass; the tick it simulated is frame+1
	FrameNs    int64            `json:"frameNs"`
	Phases     map[string]int64 `json:"phasesNs"`
	GCCycles   uint64           `json:"gcCycles"`
	GCPauseNs  int64            `json:"gcPauseNs"`
	Draws      uint64           `json:"draws"`
	UploadB    uint64           `json:"uploadBytes"`
	EventCount int              `json:"eventCount"`
	Events     []string         `json:"events,omitempty"` // the first few
}

type reportGC struct {
	Cycles       uint32 `json:"cycles"`
	PauseTotalNs uint64 `json:"pauseTotalNs"`
	PauseMaxNs   uint64 `json:"pauseMaxNs"`
	// FramesWithGC is how many frames had a collection finish in them.
	FramesWithGC   int    `json:"framesWithGC"`
	AllocBytes     uint64 `json:"allocBytes"`     // allocated during the pass
	Mallocs        uint64 `json:"mallocs"`        // objects allocated during the pass
	HeapAllocBytes uint64 `json:"heapAllocBytes"` // live + not yet swept, at the end
	HeapInuseBytes uint64 `json:"heapInuseBytes"` // in-use heap spans, at the end
	HeapSysBytes   uint64 `json:"heapSysBytes"`   // heap obtained from the OS
	GoSysBytes     uint64 `json:"goSysBytes"`     // everything the Go runtime obtained from the OS
}

type reportCount struct {
	Total    uint64 `json:"total"`
	PerFrame struct {
		Min uint64 `json:"min"`
		P50 uint64 `json:"p50"`
		Max uint64 `json:"max"`
	} `json:"perFrame"`
}

type reportCalls struct {
	BindGroups    int64 `json:"bindGroups"`
	Pipelines     int64 `json:"pipelines"`
	Scissors      int64 `json:"scissors"`
	VertexBuffers int64 `json:"vertexBuffers"`
	Encoders      int64 `json:"encoders"`
	Passes        int64 `json:"passes"`
}

type reportUploads struct {
	BufferCalls  int64 `json:"bufferCalls"`
	BufferBytes  int64 `json:"bufferBytes"`
	TextureCalls int64 `json:"textureCalls"`
	TextureBytes int64 `json:"textureBytes"`
	// FirstFrameBytes is frame 0's share; PerFrameBytes is every frame's.
	FirstFrameBytes int64      `json:"firstFrameBytes"`
	PerFrameBytes   reportDist `json:"perFrameBytes"`
	PerFrameCalls   reportDist `json:"perFrameCalls"`
}

type reportMemory struct {
	// Source says what ResidentBytes is: the OS's figure for the process
	// where it can be read without cgo, else "go-runtime-sys" (the Go
	// runtime's own total, which leaves out the GPU driver and wgpu).
	Source            string `json:"source"`
	ResidentBytes     uint64 `json:"residentBytes"`     // at the end of the pass
	PeakResidentBytes uint64 `json:"peakResidentBytes"` // the process's peak so far; 0 when not reported
}

// frameCounts is the deterministic part of one frame.
type frameCounts struct {
	Draws, Submits               uint64
	BufCalls, BufBytes           int64
	TexCalls, TexBytes           int64
	Binds, Pipes, Encoders, Pass int64
}

type gpuTotals struct {
	bc, bb, tc, tb                 int64
	dr, bi, pi, sc, vb, en, passes int64
}

func readGPUTotals() gpuTotals {
	var t gpuTotals
	t.bc, t.bb, t.tc, t.tb = gpu.UploadStats()
	t.dr, t.bi, t.pi, t.sc, t.vb, t.en, t.passes = gpu.CallStats()
	return t
}

func dist(v []int64) reportDist {
	p := frametrace.Summarize(v)
	d := reportDist{N: p.N, P50: p.P50, P95: p.P95, P99: p.P99, Max: p.Max}
	for _, x := range v {
		d.Sum += x
	}
	if len(v) > 0 {
		d.Mean = d.Sum / int64(len(v))
	}
	return d
}

// reportHitches is how many of the slowest frames a pass lists.
const reportHitches = 8

// runReport is -replay with -report.
func runReport(replayPath, reportPath, build, size string, maxFrames int) error {
	w, h := offW, offH
	if size != "" {
		if n, err := fmt.Sscanf(size, "%dx%d", &w, &h); n != 2 || err != nil || w < 16 || h < 16 || w > 8192 || h > 8192 {
			return fmt.Errorf("-size %q: want WIDTHxHEIGHT, each 16 to 8192", size)
		}
	}
	rep, err := buildReport(replayPath, build, maxFrames, w, h)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(rep, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(reportPath, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("report %s: %s, %d frames a pass, %s\n", reportPath, rep.Run.Fixture, rep.Run.Frames, rep.Machine.GPUAdapter)
	for _, p := range []struct {
		name string
		p    *reportPass
	}{{"cold", rep.Cold}, {"warm", rep.Warm}} {
		worst := p.p.Hitches[0]
		fmt.Printf("  %s: frame p50 %.2f p95 %.2f p99 %.2f max %.2f ms (worst: frame %d); cpu p50 %.2f ms; %d draws, %d uploads of %d B, %d GCs, digest %s\n",
			p.name, ms(p.p.FrameNs.P50), ms(p.p.FrameNs.P95), ms(p.p.FrameNs.P99), ms(p.p.FrameNs.Max), worst.Frame, ms(p.p.CPUNs.P50),
			p.p.Draws.Total, p.p.Uploads.BufferCalls+p.p.Uploads.TextureCalls, p.p.Uploads.BufferBytes+p.p.Uploads.TextureBytes, p.p.GC.Cycles, p.p.CountsDigest)
	}
	return nil
}

// buildReport plays the replay twice, rendered offscreen, and measures
// both passes. It is bounded: each pass runs min(maxFrames, the route's
// ticks) frames (the whole route for maxFrames <= 0), into a target of w
// by h pixels.
func buildReport(replayPath, build string, maxFrames, w, h int) (*report, error) {
	if os.Getenv("GFX_CALLS") != "" {
		return nil, fmt.Errorf("-report reads the gpu call counters that GFX_CALLS resets as it prints: unset GFX_CALLS")
	}
	rp, err := replay.Load(replayPath)
	if err != nil {
		return nil, err
	}
	n := int(rp.Length)
	if maxFrames > 0 && maxFrames < n {
		n = maxFrames
	}
	if n <= 0 {
		return nil, fmt.Errorf("replay %s has no ticks", replayPath)
	}

	t0 := time.Now()
	s, err := newFPSSimFor(rp.Fixture)
	if err != nil {
		return nil, err
	}
	o, err := newOffscreenSized(s, w, h)
	if err != nil {
		return nil, err
	}
	setup := time.Since(t0)
	cold, err := reportPassOver(rp, s, o, n, setup)
	if err != nil {
		return nil, fmt.Errorf("cold pass: %w", err)
	}

	t0 = time.Now()
	if s, err = newFPSSimFor(rp.Fixture); err != nil {
		return nil, err
	}
	o.p = s.p
	setup = time.Since(t0)
	warm, err := reportPassOver(rp, s, o, n, setup)
	if err != nil {
		return nil, fmt.Errorf("warm pass: %w", err)
	}

	font, _ := fontSource()
	rep := &report{
		Version: reportVersion,
		Tool:    "examples/fps -replay -report",
		Date:    time.Now().Format(time.RFC3339),
		Units:   "durations in nanoseconds (names end in Ns), sizes in bytes, counts plain",
		Machine: machineInfo(o.adapter, build),
		Run: reportRun{
			Replay: filepath.ToSlash(replayPath), Fixture: rp.Fixture, Seed: rp.Seed, TickHz: rp.TickHz, RouteTicks: rp.Length,
			FramesRequested: maxFrames, Frames: n,
			Timestep: fmt.Sprintf("fixed: one %d Hz tick per frame, whatever the frame took", rp.TickHz),
			Target:   fmt.Sprintf("offscreen %dx%d RGBA8, no window, no swapchain", w, h),
			Font:     font,
			Clock:    reportClockName,
			Assets:   levelAssets(),
		},
		GPUTiming:           o.gpuTiming(),
		GPUTimingNote:       gpuTimingNote(o),
		PresentIntervalNote: "an offscreen run presents nothing; submitIntervalNs is its frame-to-frame cadence, with no vsync and no compositor",
		Determinism: "per frame: draws, submits, upload calls and bytes are the same on every run of the same build, route and assets " +
			"(countsDigest; cold and warm differ from each other). Times are not.",
		Cold: cold, Warm: warm,
	}
	return rep, nil
}

// reportPassOver runs n frames of the replay on s, drawn through o.
func reportPassOver(rp *replay.Replay, s *fpsSim, o *offscreen, n int, setup time.Duration) (*reportPass, error) {
	rec := frametrace.New(frametrace.Options{Fixture: rp.Fixture, Clock: reportClock(), GPUTiming: o.gpuTiming()})
	dropped0 := o.timer.Stats().DroppedFrames
	o.r3.OnPipeline = func(e render.PipelineEvent) { rec.Event(e.String()) }
	defer func() { o.r3.OnPipeline = nil }()
	dt := float32(core.NewFixedStepHz(rp.TickHz, 0).StepSeconds())
	pl := rp.Player()
	counts := make([]frameCounts, 0, n)

	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	g0 := readGPUTotals()
	start := time.Now()
	for i := 0; i < n; i++ {
		rec.BeginFrame()
		end := rec.Phase(phaseUpdate)
		s.step(pl.Input(s.tick), dt)
		end()
		if err := framePhased(o.device, o.queue, o.r3, o.r2, o.u, s.l, s.pose(), o.view, o.depthView, o.w, o.h, rec.Phase, o.timer, i); err != nil {
			return nil, err
		}
		rec.Submitted()
		end = rec.Phase(phaseGPUWait)
		o.device.WaitIdle()
		end()
		rec.EndFrame()
		// GPU pass times that have come back, for this frame or an earlier
		// one: outside the frame's own time, and no draw, upload or submit.
		if o.timer != nil {
			o.timer.Collect(rec.GPUPass)
		}
		g1 := readGPUTotals()
		fr := rec.Frames()[i]
		counts = append(counts, frameCounts{Draws: fr.Draws, Submits: fr.Submits,
			BufCalls: g1.bc - g0.bc, BufBytes: g1.bb - g0.bb, TexCalls: g1.tc - g0.tc, TexBytes: g1.tb - g0.tb,
			Binds: g1.bi - g0.bi, Pipes: g1.pi - g0.pi, Encoders: g1.en - g0.en, Pass: g1.passes - g0.passes})
		g0 = g1
	}
	wall := time.Since(start)
	runtime.ReadMemStats(&m1)
	o.timer.Flush(gpuFlushTimeout, rec.GPUPass) // the last frames' GPU times

	frames := rec.Frames()
	p := &reportPass{Frames: n, SetupNs: int64(setup), WallNs: int64(wall), Phases: map[string]reportDist{}, counts: counts, EndState: s.checkpoint().String()}
	frameNs, cpuNs := make([]int64, n), make([]int64, n)
	byPhase := map[string][]int64{}
	for i, f := range frames {
		frameNs[i], cpuNs[i] = f.CPUNs, f.CPUNs
		for _, ph := range f.Phases {
			byPhase[ph.Name] = append(byPhase[ph.Name], ph.Ns)
			if ph.Name == phaseGPUWait {
				cpuNs[i] -= ph.Ns
			}
		}
		if f.GCCycles > 0 {
			p.GC.FramesWithGC++
		}
		p.PipelinesBuilt += len(f.Events)
	}
	p.FrameNs, p.CPUNs = dist(frameNs), dist(cpuNs)
	for _, name := range reportPhases {
		p.Phases[name] = dist(byPhase[name])
	}
	p.SubmitIntervalNs = dist(frametrace.SubmitIntervals(frames))
	if o.timer != nil {
		p.GPUPassesNs = map[string]reportDist{}
		p.GPUPassOrder = frametrace.GPUPassLabels(frames)
		for _, label := range p.GPUPassOrder {
			p.GPUPassesNs[label] = dist(frametrace.GPUPassTimes(frames, label))
		}
		total := frametrace.GPUFrameTimes(frames)
		d := dist(total)
		p.GPUFrameNs, p.GPUFramesTimed = &d, len(total)
		p.GPUFramesDropped = o.timer.Stats().DroppedFrames - dropped0
	}

	// The worst hitches: the slowest frames, worst first (ties: earliest).
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return int(frameNs[b] - frameNs[a]) })
	for _, i := range order[:min(n, reportHitches)] {
		f := frames[i]
		h := reportHitch{Frame: i, FrameNs: f.CPUNs, Phases: map[string]int64{}, GCCycles: f.GCCycles, GCPauseNs: f.GCPauseNs,
			Draws: f.Draws, UploadB: f.UploadBytes, EventCount: len(f.Events), Events: f.Events[:min(len(f.Events), 4)]}
		for _, ph := range f.Phases {
			h.Phases[ph.Name] = ph.Ns
		}
		p.Hitches = append(p.Hitches, h)
	}

	// Go's collector over the pass.
	p.GC.Cycles = m1.NumGC - m0.NumGC
	p.GC.PauseTotalNs = m1.PauseTotalNs - m0.PauseTotalNs
	for k := m1.NumGC; k > m0.NumGC && m1.NumGC-k < uint32(len(m1.PauseNs)); k-- { // the runtime keeps the last 256 pauses
		p.GC.PauseMaxNs = max(p.GC.PauseMaxNs, m1.PauseNs[(k+255)%256])
	}
	p.GC.AllocBytes, p.GC.Mallocs = m1.TotalAlloc-m0.TotalAlloc, m1.Mallocs-m0.Mallocs
	p.GC.HeapAllocBytes, p.GC.HeapInuseBytes, p.GC.HeapSysBytes, p.GC.GoSysBytes = m1.HeapAlloc, m1.HeapInuse, m1.HeapSys, m1.Sys

	// The counts, and their fingerprint.
	h := fnv.New64a()
	draws := make([]uint64, n)
	upB, upC := make([]int64, n), make([]int64, n)
	for i, c := range counts {
		fmt.Fprintf(h, "%d %d %d %d %d %d\n", c.Draws, c.Submits, c.BufCalls, c.BufBytes, c.TexCalls, c.TexBytes)
		draws[i] = c.Draws
		upB[i], upC[i] = c.BufBytes+c.TexBytes, c.BufCalls+c.TexCalls
		p.Draws.Total += c.Draws
		p.Submits += c.Submits
		p.Uploads.BufferCalls += c.BufCalls
		p.Uploads.BufferBytes += c.BufBytes
		p.Uploads.TextureCalls += c.TexCalls
		p.Uploads.TextureBytes += c.TexBytes
		p.Calls.BindGroups += c.Binds
		p.Calls.Pipelines += c.Pipes
		p.Calls.Encoders += c.Encoders
		p.Calls.Passes += c.Pass
	}
	p.CountsDigest = fmt.Sprintf("fnv64a:%016x", h.Sum64())
	slices.Sort(draws)
	p.Draws.PerFrame.Min, p.Draws.PerFrame.P50, p.Draws.PerFrame.Max = draws[0], draws[(n-1)/2], draws[n-1]
	p.Uploads.FirstFrameBytes = upB[0]
	p.Uploads.PerFrameBytes, p.Uploads.PerFrameCalls = dist(upB), dist(upC)

	if rss, peak, ok := residentBytes(); ok {
		p.Memory = reportMemory{Source: residentSource, ResidentBytes: rss, PeakResidentBytes: peak}
	} else {
		p.Memory = reportMemory{Source: "go-runtime-sys", ResidentBytes: m1.Sys}
	}
	return p, nil
}

// gpuTimingNote says what the report's GPU times are, or why it has none.
func gpuTimingNote(o *offscreen) string {
	if o.timer == nil {
		why := "this device has no timestamp-query feature"
		if !gpuTime {
			why = "-gpu-time=false"
		} else if o.device.HasTimestamps() {
			why = "the pass timer could not be made"
		}
		return why + ", so there are no per-pass GPU times; " +
			"gpuWait (Device.WaitIdle after the submit) is how long the CPU then waited for the GPU to finish the frame, not the GPU's own time"
	}
	return fmt.Sprintf("gpuPassesNs: each pass's own time on the GPU from its first command to its last (timestamp queries, %.4g ns a tick), "+
		"by pass label; gpuFrameNs is their sum, which leaves out the time between passes and the timestamps' own resolve and copy. "+
		"There is no present in an offscreen run and none in these times. "+
		"gpuWait is still the CPU's wait for the GPU, which includes queueing and the driver.", o.device.TimestampPeriod())
}

// machineInfo names the machine and the build.
func machineInfo(adapter, build string) reportMachine {
	m := reportMachine{
		OS: runtime.GOOS, OSVersion: osVersion(), Arch: runtime.GOARCH, CPU: cpuModel(),
		LogicalCPUs: runtime.NumCPU(), GoMaxProcs: runtime.GOMAXPROCS(0), GoVersion: runtime.Version(),
		GPUAdapter: adapter, Commit: build,
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				m.Commit = s.Value
			case "vcs.modified":
				m.CommitModified = s.Value == "true"
			}
		}
	}
	return m
}

var assetRef = regexp.MustCompile(`(?:texture|source): *"([^"]+)"`)

// levelAssets lists the files the level document names, each once, and
// whether it is there.
func levelAssets() []reportAsset {
	src, dir := levelSource()
	var out []reportAsset
	seen := map[string]bool{}
	for _, m := range assetRef.FindAllStringSubmatch(src, -1) {
		if seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(m[1])))
		out = append(out, reportAsset{Path: m[1], Present: err == nil})
	}
	return out
}
