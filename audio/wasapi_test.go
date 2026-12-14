package audio

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeWASAPI is a shared-mode render client that plays a period each time
// it is waited on (as Windows signals the event), or fails on request.
type fakeWASAPI struct {
	mu       sync.Mutex
	frames   uint32
	queued   uint32
	played   []int16 // what reached the "speakers", in order
	got      []int16 // what was filled, in order
	started  bool
	stalled  bool        // wait plays nothing: a device that stopped taking audio
	lostOnce bool        // the next fill finds the endpoint gone
	changed  atomic.Bool // Windows made another device the default
	closed   bool
	waits    atomic.Int32
}

func newFakeWASAPI() *fakeWASAPI { return &fakeWASAPI{frames: 960} }

func (f *fakeWASAPI) bufferFrames() uint32 { return f.frames }

func (f *fakeWASAPI) padding() (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queued, nil
}

func (f *fakeWASAPI) fill(frames []int16) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lostOnce {
		f.lostOnce = false
		return errDeviceLost
	}
	n := uint32(len(frames) / 2)
	if f.queued+n > f.frames {
		panic("fill past the buffer")
	}
	f.queued += n
	f.got = append(f.got, frames...)
	return nil
}

func (f *fakeWASAPI) start() error {
	f.mu.Lock()
	f.started = true
	f.mu.Unlock()
	return nil
}

// wait plays one 10 ms period.
func (f *fakeWASAPI) wait(uint32) {
	f.waits.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stalled || !f.started {
		f.mu.Unlock()
		time.Sleep(time.Millisecond)
		f.mu.Lock()
		return
	}
	f.drainLocked(480)
}

func (f *fakeWASAPI) drainLocked(n uint32) {
	n = min(n, f.queued)
	f.queued -= n
}

func (f *fakeWASAPI) defaultChanged() bool { return f.changed.Load() }

func (f *fakeWASAPI) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

func block(v int16) []int16 {
	b := make([]int16, blockFrames*2)
	for i := range b {
		b[i] = v
	}
	return b
}

// Blocks fill the buffer in order, playback starts once it is half full,
// and a write waits for room rather than overfilling.
func TestWASAPIFillsAndStarts(t *testing.T) {
	f := newFakeWASAPI()
	b := newWASAPI(f, func() (wasapiDevice, error) { return nil, errors.New("no") })
	if err := b.write(block(1)); err != nil {
		t.Fatal(err)
	}
	if f.started {
		t.Fatal("started with a quarter of the buffer queued")
	}
	if err := b.write(block(2)); err != nil {
		t.Fatal(err)
	}
	if !f.started {
		t.Fatal("not started with half the buffer queued")
	}
	for i := int16(3); i <= 12; i++ {
		if err := b.write(block(i)); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.got) != 12*blockFrames*2 || f.got[0] != 1 || f.got[len(f.got)-1] != 12 {
		t.Fatalf("filled %d samples (%d … %d), want twelve blocks in order", len(f.got), f.got[0], f.got[len(f.got)-1])
	}
	if f.waits.Load() == 0 {
		t.Error("twelve blocks into a 960-frame buffer never waited for room")
	}
	if b.dry() != 0 {
		t.Errorf("%d gaps with the buffer kept full", b.dry())
	}
	if got := b.latency(); got != 20*time.Millisecond {
		t.Errorf("latency %v, want the 20 ms buffer", got)
	}
}

// A write that finds the buffer played out counts a gap.
func TestWASAPICountsGaps(t *testing.T) {
	f := newFakeWASAPI()
	b := newWASAPI(f, nil)
	for i := 0; i < 4; i++ {
		b.write(block(1))
	}
	f.mu.Lock()
	f.drainLocked(f.queued) // the writer was late: everything played
	f.mu.Unlock()
	b.write(block(1))
	if b.dry() != 1 {
		t.Fatalf("%d gaps, want 1", b.dry())
	}
}

// A device that stops taking audio does not hold a closing writer.
func TestWASAPIInterrupt(t *testing.T) {
	f := newFakeWASAPI()
	f.stalled = true
	b := newWASAPI(f, nil)
	done := make(chan error, 1)
	go func() {
		for {
			if err := b.write(block(1)); err != nil {
				done <- err
				return
			}
		}
	}()
	for f.waits.Load() < 3 {
		time.Sleep(time.Millisecond)
	}
	b.interrupt()
	select {
	case err := <-done:
		if err != errInterrupted {
			t.Fatalf("write returned %v, want errInterrupted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("write kept waiting on a stalled device after interrupt")
	}
}

// When the endpoint goes away the backend opens the default again and
// plays the block on it, in full.
func TestWASAPIReopensALostEndpoint(t *testing.T) {
	first, second := newFakeWASAPI(), newFakeWASAPI()
	opens := 0
	b := newWASAPI(first, func() (wasapiDevice, error) { opens++; return second, nil })
	b.write(block(1))
	b.write(block(2))
	first.lostOnce = true
	if err := b.write(block(3)); err != nil {
		t.Fatal(err)
	}
	if opens != 1 || !first.closed {
		t.Fatalf("opens %d, old endpoint closed %v: want one reopen and the old one released", opens, first.closed)
	}
	if len(second.got) != blockFrames*2 || second.got[0] != 3 {
		t.Fatalf("the new endpoint got %d samples, want the lost block in full", len(second.got))
	}
}

// With no endpoint at all, the backend keeps real time and tries again.
func TestWASAPIWithoutEndpoint(t *testing.T) {
	defer func(d time.Duration) { wasapiReopenEvery = d }(wasapiReopenEvery)
	wasapiReopenEvery = 30 * time.Millisecond
	f := newFakeWASAPI()
	var avail atomic.Bool
	later := newFakeWASAPI()
	b := newWASAPI(f, func() (wasapiDevice, error) {
		if avail.Load() {
			return later, nil
		}
		return nil, errors.New("no endpoint")
	})
	f.lostOnce = true
	start := time.Now()
	for i := 0; i < 10; i++ {
		if err := b.write(block(int16(i))); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(start); took < 8*blockTime {
		t.Errorf("ten blocks without an endpoint took %v: not paced in real time", took)
	}
	avail.Store(true)
	time.Sleep(40 * time.Millisecond)
	b.write(block(42))
	if len(later.got) == 0 || later.got[len(later.got)-1] != 42 {
		t.Fatal("the endpoint that came back was not used")
	}
}

// The whole Device over WASAPI: the output loop runs on the device
// thread, and Close releases the endpoint and ends the thread.
func TestWASAPIDevice(t *testing.T) {
	f := newFakeWASAPI()
	b := newWASAPI(f, nil)
	go b.serve()
	d := newDevice(b)
	d.run()
	snd := &Sound{dev: d, samples: make([]float32, SampleRate)}
	snd.Loop()
	for deadline := time.Now().Add(2 * time.Second); d.Stats().Chunks < 10; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no blocks reached the device")
		}
	}
	if s := d.Stats(); s.Latency <= 20*time.Millisecond || s.Latency > 40*time.Millisecond {
		t.Errorf("latency %v, want the 20 ms buffer and the ring (about 36 ms)", s.Latency)
	}
	d.Close()
	select {
	case <-b.exited:
	default:
		t.Error("the device thread is still running after Close")
	}
	if !f.closed {
		t.Error("the endpoint was not released")
	}
}

// When Windows makes another device the default, the next block plays on
// it.
func TestWASAPIFollowsTheDefault(t *testing.T) {
	old, next := newFakeWASAPI(), newFakeWASAPI()
	b := newWASAPI(old, func() (wasapiDevice, error) { return next, nil })
	b.write(block(1))
	old.changed.Store(true)
	b.write(block(2))
	if !old.closed || len(next.got) != blockFrames*2 || next.got[0] != 2 {
		t.Fatalf("old released %v, new got %d samples: want the block on the new default", old.closed, len(next.got))
	}
}

// A backend closed before the Device ran its output loop still releases
// the endpoint.
func TestWASAPICloseUnused(t *testing.T) {
	f := newFakeWASAPI()
	b := newWASAPI(f, nil)
	go b.serve()
	b.close()
	if !f.closed {
		t.Fatal("endpoint not released")
	}
}
