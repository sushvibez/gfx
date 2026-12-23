package audio

import (
	"testing"
	"time"
)

// realWinmm opens the real waveOut device (not openBackend's choice, which
// is WASAPI wherever that opens), or skips on a machine that has none.
// These tests write silence only.
func realWinmm(t *testing.T) *winmmBackend {
	t.Helper()
	b, err := openWinmm()
	if err != nil {
		t.Skipf("no waveOut device: %v", err)
	}
	return b
}

// A device closed with chunks still queued, which is how the mixer always
// leaves it, gives its buffers back before the headers are unprepared:
// every call of the shutdown succeeds.
func TestWinmmShutdownWithQueuedBuffers(t *testing.T) {
	b := realWinmm(t)
	silence := make([]int16, blockFrames*2)
	for range 2 { // both buffers queued, neither played out
		if err := b.write(silence); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if err := b.shutdown(); err != nil {
		t.Fatalf("shutdown with buffers queued: %v", err)
	}
	if err := b.write(silence); err == nil {
		t.Error("write succeeded on a device that was shut down")
	}
}

// Open then close at once, and again: nothing lingers that stops the next
// open.
func TestWinmmOpenCloseCycles(t *testing.T) {
	silence := make([]int16, blockFrames*2)
	for i := range 3 {
		b := realWinmm(t)
		for range i { // 0, 1 and 2 chunks queued at shutdown
			if err := b.write(silence); err != nil {
				t.Fatalf("cycle %d: write: %v", i, err)
			}
		}
		if err := b.shutdown(); err != nil {
			t.Fatalf("cycle %d: shutdown: %v", i, err)
		}
	}
}

// The whole path: a Device over the real backend plays a voice and closes
// while it sounds.
func TestWinmmDeviceCloseDuringPlayback(t *testing.T) {
	d := newDevice(realWinmm(t))
	d.run()
	snd := &Sound{dev: d, samples: make([]float32, SampleRate*2)} // a second of silence
	snd.Loop()
	started := func() bool { return d.Stats().Chunks > 0 }
	for deadline := time.Now().Add(5 * time.Second); !started(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the mixer never wrote a chunk to the device")
		}
	}
	d.Close()
	unreleasedMu.Lock()
	n := len(unreleased)
	unreleasedMu.Unlock()
	if n != 0 {
		t.Errorf("%d backends failed to shut down", n)
	}
}

// The device must come back from a stall. With two chunks queued it did
// not: after one late refill waveOut settled into taking two chunks every
// 60 ms and stayed there, playing 43 ms of sound in every 60 (a steady
// sound became a helicopter). A write paces itself on the device, so the
// chunks written in a time measure it.
func TestWinmmRecoversFromAStall(t *testing.T) {
	// Long by the rule (six seconds of playing to the real device), and for
	// a second reason while board issue #338 is open: it fails when other
	// packages are tested beside it, which is how the regression bucket
	// runs (go test ./... tests packages in parallel).
	long(t)
	b := realWinmm(t)
	defer b.close()
	silence := make([]int16, blockFrames*2)
	play := func(d time.Duration) int {
		n := 0
		for start := time.Now(); time.Since(start) < d; n++ {
			if err := b.write(silence); err != nil {
				t.Fatal(err)
			}
		}
		return n
	}
	play(time.Second)
	for i := 0; i < 3; i++ { // a game's start-up: the mixer held up, repeatedly
		time.Sleep(150 * time.Millisecond)
		play(200 * time.Millisecond)
	}
	const secs = 4
	n := play(secs * time.Second)
	if want := secs * SampleRate / blockFrames; n < want*97/100 {
		t.Fatalf("after a stall the device took %d blocks in %d s, want about %d: it is starved", n, secs, want)
	}
}
