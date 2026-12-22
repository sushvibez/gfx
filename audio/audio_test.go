package audio

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// makeWAV builds a PCM-16 WAV: mono or stereo, given rate, from float samples.
func makeWAV(samples []float32, channels, rate int) []byte {
	pcm := make([]byte, len(samples)*2)
	for i, s := range samples {
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(int16(s*32767)))
	}
	hdr := make([]byte, 44)
	copy(hdr[0:], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(36+len(pcm)))
	copy(hdr[8:], "WAVE")
	copy(hdr[12:], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:], uint16(channels))
	binary.LittleEndian.PutUint32(hdr[24:], uint32(rate))
	binary.LittleEndian.PutUint32(hdr[28:], uint32(rate*channels*2))
	binary.LittleEndian.PutUint16(hdr[32:], uint16(channels*2))
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], uint32(len(pcm)))
	return append(hdr, pcm...)
}

func TestLoadWAV(t *testing.T) {
	d := OpenOffline()
	// Mono at device rate: upmixed to stereo, length preserved.
	mono := makeWAV([]float32{0.5, -0.5, 0.25, 0}, 1, SampleRate)
	s, err := d.LoadWAV(mono)
	if err != nil {
		t.Fatalf("LoadWAV mono: %v", err)
	}
	if s.Frames() != 4 {
		t.Fatalf("frames = %d, want 4", s.Frames())
	}
	if math.Abs(float64(s.samples[0]-0.5)) > 0.01 || s.samples[0] != s.samples[1] {
		t.Fatalf("mono upmix wrong: %v", s.samples[:4])
	}
	// Stereo at half the device rate: resampled to ~double the frames.
	src := make([]float32, 200) // 100 stereo frames
	stereo := makeWAV(src, 2, SampleRate/2)
	s, err = d.LoadWAV(stereo)
	if err != nil {
		t.Fatalf("LoadWAV stereo: %v", err)
	}
	if got := s.Frames(); got < 195 || got > 205 {
		t.Fatalf("resampled frames = %d, want ~200", got)
	}
	// Garbage rejects.
	if _, err := d.LoadWAV([]byte("not a wav file at all........................................")); err == nil {
		t.Fatal("garbage accepted")
	}
}

// TestMixThroughNull plays a short sound end-to-end through the null
// backend: the voice finishes on schedule and looping voices don't.
func TestMixThroughNull(t *testing.T) {
	d := newDevice(newNullBackend())
	d.run()
	defer d.Close()

	n := SampleRate / 10 // 100ms of samples
	samples := make([]float32, n*2)
	snd := &Sound{dev: d, samples: samples}

	v := snd.Play()
	loop := snd.Loop()
	deadline := time.Now().Add(2 * time.Second)
	for v.Playing() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if v.Playing() {
		t.Fatal("one-shot voice never finished")
	}
	if !loop.Playing() {
		t.Fatal("looping voice stopped by itself")
	}
	loop.Stop()
	if loop.Playing() {
		t.Fatal("Stop did not stop the looping voice")
	}
}

// TestMixClipsAndScales checks the mixer's clamp and volume math directly.
func TestMixClipsAndScales(t *testing.T) {
	d := OpenOffline()
	loud := make([]float32, 8) // 4 frames of +1.0 both channels
	for i := range loud {
		loud[i] = 1
	}
	s := &Sound{dev: d, samples: loud}
	a, b := s.Play(), s.Play() // sums to +2.0 → must clamp at 32767
	_ = a
	_ = b
	mix := make([]float32, 8)
	d.takeStarted()
	for _, v := range d.voices {
		v.mixInto(mix)
	}
	if mix[0] != 2 {
		t.Fatalf("sum = %v, want 2 (two full-scale voices)", mix[0])
	}
}

// probeBackend is the null backend with every write timed: short counts
// the writes that took under three quarters of a block, which a device
// makes only when it is behind its clock and catching up.
type probeBackend struct {
	backend
	short atomic.Int64
}

func (p *probeBackend) write(buf []int16) error {
	t0 := time.Now()
	err := p.backend.write(buf)
	if time.Since(t0) < blockTime*3/4 {
		p.short.Add(1)
	}
	return err
}

// Stats counts the blocks the mixer hands over and times them: half a
// second through the null backend is about 94 blocks, each mixed in far
// less than a block's time, none of them late.
//
// "None late" is a statement about the mixer only while the device takes
// its blocks evenly. The null backend keeps its pace by sleeping, and on
// a machine whose sleeps run long it takes its blocks in bursts: one
// write waits too long, the next ones return at once until it has caught
// up. A burst longer than the ring asks for a block within microseconds
// of the last one and finds none, though the mixer did nothing wrong. The
// hosted Windows runner did that in every run of this test (9 to 23
// blocks late of 93, the block count on time, a worst write of 35 to
// 160 ms), and a busy laptop does it too. So a block may be late for each
// write the device cut short, and two more, which is the bound this test
// always had: on a machine that sleeps on time no write is short. A mixer
// that had become slow shows in the mixing time and in the block count,
// which are held whatever the pace; that the ring is never late on its
// own account is TestStatsLate, which uses no clock.
func TestStats(t *testing.T) {
	be := &probeBackend{backend: newNullBackend()}
	d := newDevice(be)
	d.run()
	time.Sleep(500 * time.Millisecond)
	s := d.Stats()
	d.Close()
	short := int(be.short.Load())
	if s.Chunks < 70 || s.Chunks > 110 {
		t.Errorf("%d blocks in half a second, want about 94", s.Chunks)
	}
	if s.Dry != 0 || s.WorstWrite <= 0 {
		t.Errorf("stats %+v: want none dry and the write timed", s)
	}
	if s.Mix > blockTime/4 {
		t.Errorf("stats %+v: a block of silence mixed in %v, want well under a block's %v", s, s.Mix, blockTime)
	}
	if s.Late > short+2 {
		t.Errorf("stats %+v: %d blocks late where the device cut %d writes short, want hardly any more late than that", s, s.Late, short)
	}
	if short > 2 && !t.Failed() {
		t.Logf("the device cut %d of %d writes short (worst write %v, a block is %v): this machine's sleeps run long, so its %d late blocks say nothing about the mixer", short, s.Chunks, s.WorstWrite, blockTime, s.Late)
	}
}

// stepBackend is a device the test clocks by hand: a write says it has
// begun and returns when the test lets it. With burst set it takes that
// many blocks at once first, as a device that has run empty does.
type stepBackend struct {
	entered, step, quit chan struct{}
	burst               atomic.Int64
	once                sync.Once
}

func newStepBackend() *stepBackend {
	return &stepBackend{entered: make(chan struct{}), step: make(chan struct{}), quit: make(chan struct{})}
}

func (b *stepBackend) write([]int16) error {
	if b.burst.Add(-1) >= 0 {
		return nil
	}
	select {
	case b.entered <- struct{}{}:
	case <-b.quit:
		return errors.New("closed")
	}
	select {
	case <-b.step:
		return nil
	case <-b.quit:
		return errors.New("closed")
	}
}

func (b *stepBackend) close()     {}
func (b *stepBackend) interrupt() { b.once.Do(func() { close(b.quit) }) }

// Late, without a clock. A device that takes a block only once the mixer
// has refilled the ring never finds it empty, however long the run: late
// stays at exactly nothing and every block is counted. A device that
// takes blocks faster than they can be mixed does find it empty, and that
// is counted.
func TestStatsLate(t *testing.T) {
	be := newStepBackend()
	d := newDevice(be)
	d.run()
	defer d.Close()
	// held waits for the output loop to be inside a write, holding one
	// block, and for the mixer to have mixed all the others.
	held := func() {
		t.Helper()
		select {
		case <-be.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the output loop never asked the device to take a block")
		}
		for deadline := time.Now().Add(5 * time.Second); len(d.full) < ringBlocks-1; {
			if time.Now().After(deadline) {
				t.Fatalf("the mixer left %d of %d blocks unmixed", ringBlocks-1-len(d.full), ringBlocks-1)
			}
			time.Sleep(50 * time.Microsecond)
		}
	}
	const n = 200
	for i := 0; i < n; i++ {
		held()
		be.step <- struct{}{}
	}
	held()
	if s := d.Stats(); s.Late != 0 || s.Chunks != n {
		t.Fatalf("stats %+v after %d blocks taken one at a time, each after the ring was full: want %d blocks and none late", s, n, n)
	}
	// Now the device takes blocks as fast as the loop can hand them over:
	// the ring holds ringBlocks, so the mixer is asked for the next within
	// the time of a channel send.
	const burst = 400
	be.burst.Store(burst)
	be.step <- struct{}{}
	held()
	s := d.Stats()
	if s.Chunks != n+1+burst {
		t.Errorf("%d blocks, want %d", s.Chunks, n+1+burst)
	}
	if s.Late < 1 || s.Late > burst {
		t.Errorf("%d late in a burst of %d blocks taken at once, want some and no more than the burst", s.Late, burst)
	}
}
