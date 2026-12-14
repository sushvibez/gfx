//go:build linux || windows

package main

import (
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app/replay"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/frametrace"
)

// Roadmap G-03: the same replay played in two frame groupings reaches the
// same checkpoint state.
func TestFPSReplayFrameGroupings(t *testing.T) {
	rp, err := replay.Load("replay/plate.json")
	if err != nil {
		t.Fatal(err)
	}
	_, a, err := playReplay(rp, 10, oneTickFrames(rp.TickHz))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(3))
	_, b, err := playReplay(rp, 10, func(int) time.Duration { // 0 to 6 ticks a frame, under the cap
		return time.Duration(rng.Int63n(int64(6 * time.Second / 60)))
	})
	if err != nil {
		t.Fatal(err)
	}
	_, c, err := playReplay(rp, 10, func(int) time.Duration { return time.Second / 144 }) // a 144 Hz display
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 28+1 { // ticks 10 to 280, then the end
		t.Fatalf("%d checkpoints, want 29", len(a))
	}
	if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a, c) {
		for i := range a {
			if a[i] != b[i] || a[i] != c[i] {
				t.Fatalf("checkpoint %d diverged:\n%v\n%v\n%v", i, a[i], b[i], c[i])
			}
		}
	}
	end := a[len(a)-1]
	if end.Tick != 290 || !end.InZone || end.DoorUp < 0.99 {
		t.Fatalf("the plate walk did not open the door: %v", end)
	}
}

func TestFPSReplayWrongFixture(t *testing.T) {
	rp := &replay.Replay{Version: replay.Version, Fixture: "another/level", TickHz: 60, Length: 10}
	if _, _, err := playReplay(rp, 0, oneTickFrames(60)); err == nil || !strings.Contains(err.Error(), "another/level") {
		t.Fatalf("wrong fixture: %v", err)
	}
}

// Roadmap G-04: a fixed run writes a machine-readable trace with one frame
// per tick, its work counted, and each frame's GPU pass times where the
// device has timestamp queries (stated as unsupported where it has none).
// Needs wgpu-native; skips without it.
func TestFPSTraceReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.jsonl")
	if err := traceReplay("replay/plate.json", path, "test", ""); err != nil {
		if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") || strings.Contains(err.Error(), "load") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h, frames, err := frametrace.ReadJSONL(f)
	if err != nil {
		t.Fatal(err)
	}
	if h.Frames != 290 || h.Build != "test" || h.Units != "ns" ||
		(h.GPUTiming != frametrace.GPUTimingUnsupported && h.GPUTiming != frametrace.GPUTimingTimestamps) {
		t.Fatalf("header %+v", h)
	}
	// GPU pass times arrive late and land on the frame they were measured
	// in: with timestamps nearly every frame has the scene's and the
	// HUD's (a frame can lose its times when the GPU falls a ring of
	// frames behind; the run does not wait for it), without them none has.
	timed := 0
	for i, fr := range frames {
		if h.GPUTiming == frametrace.GPUTimingUnsupported {
			if fr.GPUPasses != nil {
				t.Fatalf("frame %d has GPU passes in a trace that says unsupported: %+v", i, fr.GPUPasses)
			}
			continue
		}
		if fr.GPUPasses == nil {
			continue
		}
		timed++
		var main, hud bool
		for _, p := range fr.GPUPasses {
			main = main || p.Name == render.PassMain
			hud = hud || p.Name == passHUD
			if p.Ns < 0 || p.Ns > int64(10*time.Second) {
				t.Fatalf("frame %d: GPU pass %+v", i, p)
			}
		}
		if !main || !hud {
			t.Fatalf("frame %d: GPU passes %+v, want the scene and the HUD", i, fr.GPUPasses)
		}
	}
	if h.GPUTiming == frametrace.GPUTimingTimestamps && timed < len(frames)/2 {
		t.Fatalf("%d of %d frames have GPU pass times", timed, len(frames))
	}
	t.Logf("gpu timing %s: %d of %d frames timed", h.GPUTiming, timed, len(frames))
	// A frame's CPU time may read zero: the recorder's clock is Go's
	// monotonic one, which on Windows steps about every half millisecond,
	// and a frame here takes less. No frame runs backwards, and the run
	// as a whole took time.
	var cpu int64
	for i, fr := range frames {
		if fr.Draws == 0 || fr.Submits != 1 || fr.CPUNs < 0 || len(fr.Phases) != 2 {
			t.Fatalf("frame %d: %+v", i, fr)
		}
		cpu += fr.CPUNs
		// Offscreen: nothing presents, so the cadence is the submit
		// interval and the present interval is null on every frame.
		if fr.PresentIntervalNs != nil || (i == 0) != (fr.SubmitIntervalNs == nil) {
			t.Fatalf("frame %d present interval %v, submit interval %v", i, fr.PresentIntervalNs, fr.SubmitIntervalNs)
		}
	}
	if cpu <= 0 {
		t.Fatalf("%d frames took %d ns of CPU time in all: none was timed", len(frames), cpu)
	}
}
