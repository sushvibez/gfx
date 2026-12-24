//go:build linux || windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/frametrace"
)

// The baseline report (TODO.md "Now", step 1) is deterministic in what it
// counts: the same bounded replay reported twice gives the same draws,
// submits and uploads (calls and bytes) on every frame, cold against cold
// and warm against warm, and the same simulation at the end. Only counts
// are compared, never times, so load on the machine cannot fail it. Needs
// wgpu-native; skips without it.
func TestFPSReportDeterministic(t *testing.T) {
	long(t)
	const frames = 320 // the corridor, the door and the first steps into the yard
	var reps [2]*report
	for i := range reps {
		rep, err := buildReport("replay/bench.json", "test", frames, offW, offH)
		if err != nil {
			if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") || strings.Contains(err.Error(), "load") {
				t.Skip(err)
			}
			t.Fatal(err)
		}
		reps[i] = rep
	}
	a, b := reps[0], reps[1]
	for _, p := range []struct {
		name string
		a, b *reportPass
	}{{"cold", a.Cold, b.Cold}, {"warm", a.Warm, b.Warm}} {
		if p.a.Frames != frames || len(p.a.counts) != frames || len(p.b.counts) != frames {
			t.Fatalf("%s: %d frames (%d and %d counted), want %d", p.name, p.a.Frames, len(p.a.counts), len(p.b.counts), frames)
		}
		for i := range p.a.counts {
			if p.a.counts[i] != p.b.counts[i] {
				t.Fatalf("%s frame %d: the two runs counted differently:\n%+v\n%+v", p.name, i, p.a.counts[i], p.b.counts[i])
			}
			if c := p.a.counts[i]; c.Draws == 0 || c.Submits != 1 || c.BufCalls == 0 {
				t.Fatalf("%s frame %d drew or uploaded nothing: %+v", p.name, i, c)
			}
		}
		if p.a.CountsDigest != p.b.CountsDigest || p.a.Draws.Total != p.b.Draws.Total || p.a.Uploads != uploadsCounts(p.a.Uploads, p.b.Uploads) {
			t.Errorf("%s: totals or digest differ: %s %d %+v, %s %d %+v", p.name,
				p.a.CountsDigest, p.a.Draws.Total, p.a.Uploads, p.b.CountsDigest, p.b.Draws.Total, p.b.Uploads)
		}
		if len(p.a.Hitches) != reportHitches || !slices.IsSortedFunc(p.a.Hitches, func(x, y reportHitch) int { return int(y.FrameNs - x.FrameNs) }) {
			t.Errorf("%s: %d hitches, or not worst first: %+v", p.name, len(p.a.Hitches), p.a.Hitches)
		}
		if p.a.FrameNs.N != frames || p.a.FrameNs.Max != p.a.Hitches[0].FrameNs || p.a.FrameNs.P50 > p.a.FrameNs.P95 || p.a.FrameNs.P95 > p.a.FrameNs.P99 || p.a.FrameNs.P99 > p.a.FrameNs.Max {
			t.Errorf("%s: frame times %+v, worst hitch %+v", p.name, p.a.FrameNs, p.a.Hitches[0])
		}
		for _, name := range reportPhases {
			if p.a.Phases[name].N != frames {
				t.Errorf("%s: phase %q timed on %d frames of %d", p.name, name, p.a.Phases[name].N, frames)
			}
		}
		if p.a.Memory.ResidentBytes == 0 || p.a.Memory.Source == "" || p.a.GC.GoSysBytes == 0 {
			t.Errorf("%s: memory %+v, gc %+v", p.name, p.a.Memory, p.a.GC)
		}
	}
	// The same route from the same start: both passes of both runs end in
	// the same simulation state, past the door.
	if end := a.Cold.EndState; end != a.Warm.EndState || end != b.Cold.EndState || end != b.Warm.EndState || !strings.Contains(end, "door 1.000") {
		t.Errorf("end states differ or the door is not open:\n%s\n%s\n%s\n%s", a.Cold.EndState, a.Warm.EndState, b.Cold.EndState, b.Warm.EndState)
	}
	// What is not measured says so rather than reading zero.
	if a.PresentIntervalNs != nil || a.Machine.GPUAdapter == "" || a.Machine.GoVersion == "" {
		t.Errorf("present interval %v, machine %+v", a.PresentIntervalNs, a.Machine)
	}
	// GPU pass times: there for every frame and every pass where the
	// device has timestamp queries, null where it has none.
	for _, p := range []struct {
		name string
		p    *reportPass
	}{{"cold", a.Cold}, {"warm", a.Warm}, {"cold again", b.Cold}, {"warm again", b.Warm}} {
		checkReportGPU(t, p.name, a.GPUTiming, p.p, frames)
	}
}

// checkReportGPU holds a pass's GPU times to what the report says of
// them.
func checkReportGPU(t *testing.T, name, timing string, p *reportPass, frames int) {
	t.Helper()
	switch timing {
	case frametrace.GPUTimingUnsupported:
		if p.GPUPassesNs != nil || p.GPUFrameNs != nil || p.GPUPassOrder != nil || p.GPUFramesTimed != 0 {
			t.Errorf("%s: GPU times in a report that says it has none: %+v", name, p.GPUPassesNs)
		}
	case frametrace.GPUTimingTimestamps:
		// The report waits for the GPU after every frame, so no frame's
		// times are lost; the sun's shadow pass runs only when its map
		// would change, the scene and the HUD every frame.
		if p.GPUFramesTimed != frames || p.GPUFramesDropped != 0 || p.GPUFrameNs == nil || p.GPUFrameNs.N != frames {
			t.Fatalf("%s: %d of %d frames have GPU times (%d dropped): %+v", name, p.GPUFramesTimed, frames, p.GPUFramesDropped, p.GPUFrameNs)
		}
		for _, label := range []string{render.PassMain, passHUD} {
			d, ok := p.GPUPassesNs[label]
			if !ok || d.N != frames || d.P50 <= 0 || d.P50 > d.P95 || d.P95 > d.Max {
				t.Errorf("%s: GPU pass %q: %+v", name, label, d)
			}
		}
		if d := p.GPUPassesNs[render.PassShadowSun]; d.N == 0 || d.N > frames || d.P50 <= 0 {
			t.Errorf("%s: GPU pass %q: %+v", name, render.PassShadowSun, d)
		}
		if len(p.GPUPassOrder) != len(p.GPUPassesNs) || !slices.Contains(p.GPUPassOrder, render.PassMain) {
			t.Errorf("%s: pass order %v for %d passes", name, p.GPUPassOrder, len(p.GPUPassesNs))
		}
		// The GPU's time in the passes fits in the time the frames took.
		if p.GPUFrameNs.Sum <= 0 || p.GPUFrameNs.Sum >= p.WallNs || p.GPUFrameNs.Max >= p.WallNs {
			t.Errorf("%s: GPU time %d ns in all (worst frame %d) against a wall time of %d ns", name, p.GPUFrameNs.Sum, p.GPUFrameNs.Max, p.WallNs)
		}
		t.Logf("%s: gpu frame p50 %.3f p95 %.3f max %.3f ms; main p50 %.3f, hud p50 %.3f, %s p50 %.3f ms on %d frames", name,
			ms(p.GPUFrameNs.P50), ms(p.GPUFrameNs.P95), ms(p.GPUFrameNs.Max), ms(p.GPUPassesNs[render.PassMain].P50),
			ms(p.GPUPassesNs[passHUD].P50), render.PassShadowSun, ms(p.GPUPassesNs[render.PassShadowSun].P50), p.GPUPassesNs[render.PassShadowSun].N)
	default:
		t.Errorf("%s: gpu timing %q", name, timing)
	}
}

// With GPU pass timing off — by the flag, or on a device made without
// timestamp queries — the report says "unsupported", has no GPU times,
// and counts exactly what the timed report counts: the timing adds no
// draw, upload, submit, encoder or pass.
func TestFPSReportGPUTimingOff(t *testing.T) {
	long(t)
	const frames = 40
	run := func() *report {
		rep, err := buildReport("replay/bench.json", "test", frames, offW, offH)
		if err != nil {
			if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") || strings.Contains(err.Error(), "load") {
				t.Skip(err)
			}
			t.Fatal(err)
		}
		return rep
	}
	on := run()
	gpuTime = false
	flagOff := run()
	gpuTime = true
	gpu.SetTimestampsEnabled(false)
	featureOff := run()
	gpu.SetTimestampsEnabled(true)
	for _, c := range []struct {
		name string
		rep  *report
	}{{"-gpu-time=false", flagOff}, {"no timestamp-query feature", featureOff}} {
		if c.rep.GPUTiming != frametrace.GPUTimingUnsupported || !strings.Contains(c.rep.GPUTimingNote, "no per-pass GPU times") {
			t.Errorf("%s: gpu timing %q, note %q", c.name, c.rep.GPUTiming, c.rep.GPUTimingNote)
		}
		for _, p := range []struct {
			name      string
			off, with *reportPass
		}{{"cold", c.rep.Cold, on.Cold}, {"warm", c.rep.Warm, on.Warm}} {
			checkReportGPU(t, c.name+" "+p.name, c.rep.GPUTiming, p.off, frames)
			if !slices.Equal(p.off.counts, p.with.counts) || p.off.CountsDigest != p.with.CountsDigest || p.off.Calls != p.with.Calls {
				t.Errorf("%s %s: counts differ from the timed run's: digest %s calls %+v, timed %s %+v",
					c.name, p.name, p.off.CountsDigest, p.off.Calls, p.with.CountsDigest, p.with.Calls)
			}
		}
	}
	b, err := json.Marshal(flagOff)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"gpuPassesNs":null`) || !strings.Contains(string(b), `"gpuFrameNs":null`) {
		t.Error("GPU times that were not measured are not written as null")
	}
}

// uploadsCounts is a with its timing-free fields taken from b: equal to a
// exactly when the two passes uploaded the same.
func uploadsCounts(a, b reportUploads) reportUploads {
	a.BufferCalls, a.BufferBytes, a.TextureCalls, a.TextureBytes = b.BufferCalls, b.BufferBytes, b.TextureCalls, b.TextureBytes
	a.FirstFrameBytes, a.PerFrameBytes, a.PerFrameCalls = b.FirstFrameBytes, b.PerFrameBytes, b.PerFrameCalls
	return a
}

// -report writes JSON that reads back, bounded by -frames, and refuses a
// bad -size.
func TestFPSReportFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := runReport("replay/bench.json", path, "test", "640x360", 12); err != nil {
		if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") || strings.Contains(err.Error(), "load") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rep report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Version != reportVersion || rep.Run.Frames != 12 || rep.Run.FramesRequested != 12 || rep.Run.RouteTicks != 760 ||
		rep.Cold == nil || rep.Warm == nil || rep.Cold.Frames != 12 || rep.Warm.Submits != 12 || !strings.Contains(rep.Run.Target, "640x360") {
		t.Fatalf("report: %s", b)
	}
	if !strings.Contains(string(b), `"presentIntervalNs": null`) {
		t.Error("the present interval is not written as null")
	}
	if err := runReport("replay/bench.json", path, "test", "big", 12); err == nil {
		t.Error("-size big was accepted")
	}
}
