//go:build !js

package gpu

import (
	"testing"
	"time"
)

// timestampDevice makes a device of its own for a test.
func timestampDevice(t *testing.T) (*Device, *Queue) {
	t.Helper()
	if err := Load(libPath(t)); err != nil {
		t.Fatalf("Load: %v", err)
	}
	inst, err := NewInstance()
	if err != nil {
		t.Fatalf("NewInstance: %v", err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatalf("RequestAdapter: %v", err)
	}
	dev, err := adapter.RequestDevice()
	if err != nil {
		t.Fatalf("RequestDevice: %v", err)
	}
	t.Logf("adapter %s: timestamps %v, period %v ns", adapter.Name(), dev.HasTimestamps(), dev.TimestampPeriod())
	q := dev.Queue()
	t.Cleanup(func() { q.Release(); dev.Release(); adapter.Release(); inst.Release() })
	return dev, q
}

// A heavy pass reports more GPU time than a trivial one, every time is
// in range, and the results come back in frame order without the frame
// waiting for them.
func TestTimestampPasses(t *testing.T) {
	dev, q := timestampDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the adapter has no timestamp-query feature")
	}
	if p := dev.TimestampPeriod(); p <= 0 {
		t.Fatalf("timestamp period %v", p)
	}
	ring := dev.NewTimestampRing(0, 0)
	if ring == nil {
		t.Fatal("no ring on a device with timestamps")
	}
	defer ring.Release()
	before := ReadCounters()
	const n = 12
	r := timestampFrames(t, dev, q, ring, n)
	checkTimedFrames(t, r, n)
	// The machinery submits nothing and uploads nothing of its own.
	c := ReadCounters()
	if d, s, u := c.Draws-before.Draws, c.Submits-before.Submits, c.UploadBytes-before.UploadBytes; d != 2*n || s != n || u != 0 {
		t.Errorf("counters moved by %d draws, %d submits, %d upload bytes; want %d, %d, 0", d, s, u, 2*n, n)
	}
	if st := ring.Stats(); st != (TimestampStats{}) {
		t.Errorf("stats %+v, want none dropped", st)
	}
}

// A ring smaller than the GPU's lag drops frames rather than wait, and a
// frame with more passes than the ring holds times the first of them.
func TestTimestampRingLimits(t *testing.T) {
	dev, q := timestampDevice(t)
	if !dev.HasTimestamps() {
		t.Skip("the adapter has no timestamp-query feature")
	}
	ring := dev.NewTimestampRing(2, 1)
	defer ring.Release()
	view := func() (*Texture, *TextureView) {
		tex := dev.CreateRenderTexture(8, 8, FormatRGBA8Unorm)
		return tex, tex.CreateView()
	}
	tex, v := view()
	defer tex.Release()
	defer v.Release()
	frame := func(f uint64) {
		enc := dev.CreateCommandEncoder()
		ring.Begin(enc, f)
		for i := 0; i < 3; i++ {
			enc.BeginRenderPass(v, Color{}).End()
		}
		ring.End(enc)
		q.Submit(enc.Finish())
	}
	frame(1)
	frame(2) // the one slot is in flight: not timed
	var frames []uint64
	passes := 0
	if !ring.Drain(10*time.Second, func(f uint64, label string, ns int64) {
		frames = append(frames, f)
		passes++
		if label != "" || ns < 0 {
			t.Errorf("pass %q took %d ns", label, ns)
		}
	}) {
		t.Fatal("drain timed out")
	}
	if passes != 2 || frames[0] != 1 || frames[1] != 1 {
		t.Errorf("delivered %v, want two passes of frame 1", frames)
	}
	if st := ring.Stats(); st.DroppedFrames != 1 || st.OverflowPasses != 1 || st.FailedFrames != 0 {
		t.Errorf("stats %+v, want 1 dropped frame and 1 overflow pass", st)
	}
	// An encoder finished without End is forgotten, and a frame recorded
	// but never submitted does not hold the drain up.
	enc := dev.CreateCommandEncoder()
	ring.Begin(enc, 3)
	enc.BeginRenderPass(v, Color{}).End()
	q.Submit(enc.Finish())
	if ring.Timing() {
		t.Error("still timing after the encoder was finished")
	}
	frame(4)
	if !ring.Drain(10*time.Second, func(f uint64, _ string, _ int64) {
		if f != 4 {
			t.Errorf("frame %d delivered, want only 4", f)
		}
	}) {
		t.Fatal("drain timed out")
	}
}

// Without the feature everything is a no-op: no ring, labels and the
// ring's methods do nothing, passes render as before.
func TestTimestampsOff(t *testing.T) {
	SetTimestampsEnabled(false)
	defer SetTimestampsEnabled(true)
	dev, q := timestampDevice(t)
	if dev.HasTimestamps() || dev.TimestampPeriod() != 0 {
		t.Fatalf("timestamps %v, period %v on a device made with them off", dev.HasTimestamps(), dev.TimestampPeriod())
	}
	if qs := dev.CreateTimestampQuerySet(8); qs != nil {
		t.Error("a query set without the feature")
	}
	ring := dev.NewTimestampRing(0, 0)
	if ring != nil {
		t.Fatal("a ring without the feature")
	}
	before := ErrorCount()
	r := timestampFrames(t, dev, q, ring, 3)
	if len(r.frames) != 0 || r.polled != 0 || ring.Timing() || ring.InFlight() != 0 || ring.Stats() != (TimestampStats{}) {
		t.Errorf("results without the feature: %+v", r)
	}
	ring.Release()
	if n := ErrorCount() - before; n != 0 {
		t.Errorf("%d device errors", n)
	}
}

// The environment switch does what the test switch does.
func TestTimestampsEnvOff(t *testing.T) {
	t.Setenv("GFX_GPU_TIMESTAMPS", "off")
	dev, _ := timestampDevice(t)
	if dev.HasTimestamps() {
		t.Error("timestamps with GFX_GPU_TIMESTAMPS=off")
	}
}
