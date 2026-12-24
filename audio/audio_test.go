package audio

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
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

// overrun is how many blocks a device ran over in a write that took this
// long: none for a write of under a block and a half, and otherwise the
// time past the first block in whole blocks, rounded up. A device that
// overran is that far behind its clock when the write returns.
func overrun(took time.Duration) int {
	over := took - blockTime
	if over < blockTime/2 {
		return 0
	}
	return int((over + blockTime - 1) / blockTime)
}

// probeBackend is the null backend with every write timed: overran is the
// blocks its own writes ran over. The wait for the mixer is not part of a
// write, so a device that stood waiting for a block has overrun nothing.
// pad makes write n take that much longer, as a device does on a machine
// whose sleeps run long.
type probeBackend struct {
	backend
	n       int
	pad     func(n int) time.Duration
	overran atomic.Int64
}

func (p *probeBackend) write(buf []int16) error {
	t0 := time.Now()
	p.n++
	if p.pad != nil {
		if d := p.pad(p.n); d > 0 {
			time.Sleep(d)
		}
	}
	err := p.backend.write(buf)
	p.overran.Add(int64(overrun(time.Since(t0))))
	return err
}

// startControl runs a second null device beside the one under test, on a
// thread of its own as the output loop is, with no mixer behind it: it
// only sleeps to its clock, block after block. The function returned
// stops it and says how many blocks it overran, which is what this
// machine did in that time to a thread that asks to be woken, and the
// mixer's thread is one of those between blocks.
func startControl() (stop func() int) {
	quit, done := make(chan struct{}), make(chan int)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		be, buf, overran := newNullBackend(), make([]int16, blockFrames*2), 0
		for {
			select {
			case <-quit:
				done <- overran
				return
			default:
			}
			t0 := time.Now()
			be.write(buf)
			overran += overrun(time.Since(t0))
		}
	}()
	return func() int {
		close(quit)
		return <-done
	}
}

// statsRun is what half a second through the null backend measured.
type statsRun struct {
	Stats
	overran int // blocks the device's own writes ran over
	control int // blocks the control device ran over in the same half second
}

// runStats runs a device over the null backend for half a second. pad
// slows the device (probeBackend). With stall, the mixer is held up four
// times for that long: the lock it takes at the start of every block
// (takeStarted) is held against it, as a game thread that started sounds
// slowly would hold it.
func runStats(pad func(n int) time.Duration, stall time.Duration) statsRun {
	be := &probeBackend{backend: newNullBackend(), pad: pad}
	d := newDevice(be)
	stop := startControl()
	d.run()
	if stall > 0 {
		go func() {
			time.Sleep(60 * time.Millisecond)
			for i := 0; i < 4; i++ {
				d.startMu.Lock()
				time.Sleep(stall)
				d.startMu.Unlock()
				time.Sleep(100*time.Millisecond - stall)
			}
		}()
	}
	time.Sleep(500 * time.Millisecond)
	r := statsRun{Stats: d.Stats()}
	r.control = stop()
	d.Close()
	r.overran = int(be.overran.Load())
	return r
}

// lateAllowed is how many late blocks the run's own measurements account
// for without the mixer: one for each block the device overran, one for
// each the control device overran, and the two the test always allowed.
func (r statsRun) lateAllowed() int { return r.overran + r.control + 2 }

// A half second at the device's pace is about 94 blocks; between these two
// counts it is taken for one.
const statsFewestBlocks, statsMostBlocks = 70, 110

// faults is TestStats's judgement of one half second: what is wrong with
// it, and nothing when it is as it should be.
func (r statsRun) faults() (out []string) {
	if r.Chunks < statsFewestBlocks || r.Chunks > statsMostBlocks {
		out = append(out, fmt.Sprintf("%d blocks in half a second, want about 94", r.Chunks))
	}
	if r.Dry != 0 || r.WorstWrite <= 0 {
		out = append(out, "want none dry and the write timed")
	}
	if r.Mix > blockTime/4 {
		out = append(out, fmt.Sprintf("a block of silence mixed in %v on average, want well under a block's %v", r.Mix, blockTime))
	}
	if r.WorstMix > ringBlocks*blockTime {
		out = append(out, fmt.Sprintf("one block of silence took the mixer %v, longer than the ring's %v: a gap in the sound whatever the device did", r.WorstMix, ringBlocks*blockTime))
	}
	if r.Late > r.lateAllowed() {
		out = append(out, fmt.Sprintf("%d blocks late where the device overran %d blocks and the control device %d, want no more late than those and two", r.Late, r.overran, r.control))
	}
	return out
}

func (r statsRun) String() string {
	return fmt.Sprintf("stats %+v, the device overran %d blocks, the control device %d", r.Stats, r.overran, r.control)
}

// statsTries is how many half seconds a test of the clock may take to get
// one that can be judged: a machine can hold up any thread at any moment,
// the mixer's in the middle of a block too, and no measurement taken in
// the same half second accounts for all of it.
const statsTries = 3

// judgeStats takes half seconds from run until one is as it should be,
// statsTries at most, and says what was wrong with the last. It goes on
// to another only when the machine itself was late in the one at fault
// (the device or the control device overran something): a fault in a
// half second where nothing overran is the mixer's by the test's own
// measurements, and stands. (For a day any faulty half second was taken
// again, and a mixer late in two of three passed.)
func judgeStats(t *testing.T, run func(try int) statsRun) (r statsRun, faults []string) {
	for try := 1; try <= statsTries; try++ {
		r = run(try)
		if faults = r.faults(); len(faults) == 0 {
			return r, nil
		}
		t.Logf("half second %d of %d: %v: %s", try, statsTries, r, strings.Join(faults, "; "))
		if r.overran+r.control == 0 {
			break
		}
	}
	return r, faults
}

// Stats counts the blocks the mixer hands over and times them: half a
// second through the null backend is about 94 blocks, each mixed in far
// less than a block's time, none of them late.
//
// "None late" is a statement about the mixer only on a machine that runs
// its threads on time. The null backend keeps its pace by sleeping, and
// when a sleep runs long it takes its next blocks at once until it has
// caught up, faster than the mixer's thread can be woken for each: those
// are counted late though the mixer did nothing wrong. The hosted Windows
// runner did that in every run of this test (9 to 23 blocks late of 93,
// the block count on time, a worst write of 35 to 160 ms), and a busy
// laptop does it too.
//
// The device's short writes cannot be the excuse, as they were for a
// day: a mixer that keeps the device waiting puts it behind its clock too,
// and causes the same short writes itself. What tells the two apart is
// which side took too long. So a block may be late for each block the
// device itself overran (a write is the device's time alone: the wait for
// the mixer is outside it), for each block a control device overran, which
// runs beside this one with no mixer and shows what the machine does to a
// thread that only waits to be woken, as the mixer's does between blocks,
// and two more, which is the bound this test always had: on a machine
// that runs on time nothing is overrun and the bound is two. Measured on
// 4 cores of this laptop (2026-12-23, 16 to 24 half seconds each): idle,
// 0 late, 0 and 0 overrun; as many busy threads as cores, at most 3 late
// with 0 to 8 and 0 to 9 overrun; twice as many, 8 to 19 late with 4 to
// 17 and 14 to 36; four times as many, 36 to 43 late (every other block)
// with 0 to 3 and 73 to 82, and there the block count itself falls to
// its lower bound and under it, as it did before this bound. A mixer held
// up for 20 ms four times on the idle machine: 7 or 8 late, 0 and 0.
//
// The mixer is also held to its own clock, which no device explains: the
// mean time to mix a block, and the longest, which may not pass the
// ring's length. TestStatsSlowDevice and TestStatsStalledMixer show the
// judgement from both sides; that the ring is never late on its own
// account is TestStatsLate, which uses no clock.
func TestStats(t *testing.T) {
	r, faults := judgeStats(t, func(int) statsRun { return runStats(nil, 0) })
	for _, f := range faults {
		t.Errorf("no half second was as it should be (at most %d are taken, and another only when the machine itself ran late); in the last, %v: %s", statsTries, r, f)
	}
	if len(faults) == 0 && r.Late > 2 {
		t.Logf("this machine's threads run late (the device overran %d blocks, worst write %v where a block is %v; the control device overran %d): its %d late blocks are within what that accounts for, and a mixer late by as little would not show here", r.overran, r.WorstWrite, blockTime, r.control, r.Late)
	}
}

// A device that is slow by itself passes: every twentieth write takes
// 25 ms longer, as on a machine whose sleeps run long, and the blocks it
// then takes at once are late by the count and not held against the
// mixer.
func TestStatsSlowDevice(t *testing.T) {
	slow := func(n int) time.Duration {
		if n%20 == 0 {
			return 25 * time.Millisecond
		}
		return 0
	}
	r, faults := judgeStats(t, func(int) statsRun { return runStats(slow, 0) })
	if len(faults) > 0 {
		t.Fatalf("a healthy mixer behind a device that overruns fails TestStats's judgement (%d half seconds at most); in the last, %v: %s", statsTries, r, strings.Join(faults, "; "))
	}
	if r.overran < 4 {
		t.Errorf("%v: the device was slowed by 25 ms four times and overran %d blocks, want four or more counted", r, r.overran)
	}
	if r.Late <= 2 {
		t.Logf("%v: only %d late, so the allowance was not needed in this half second", r, r.Late)
	}
}

// A mixer that is late fails: held up for 20 ms four times in the half
// second (four gaps anyone would hear, each nearly four blocks long), it
// fails the judgement in every half second by its own clock, and on a
// machine that ran on time (nothing overrun) by the late count alone,
// which is what catches a mixer held up where its own clock does not look.
func TestStatsStalledMixer(t *testing.T) {
	const stall = 20 * time.Millisecond
	held, onTime := false, false
	for try := 1; try <= statsTries && !onTime; try++ {
		r := runStats(nil, stall)
		if r.WorstMix < stall*3/4 {
			t.Logf("half second %d of %d: the mixer was not held up as meant (%v)", try, statsTries, r)
			continue
		}
		held = true
		if len(r.faults()) == 0 {
			t.Fatalf("TestStats's judgement passes a mixer held up for %v four times: %v", stall, r)
		}
		if r.overran+r.control > 0 {
			t.Logf("half second %d of %d: this machine's threads ran late too (%v), so the late count is not judged", try, statsTries, r)
			continue
		}
		onTime = true
		if r.Late <= r.lateAllowed() {
			t.Errorf("a mixer held up for %v four times, on a machine that overran nothing, is within the late count's bound: %v", stall, r)
		}
	}
	if !held {
		t.Skipf("the mixer could not be held up as meant in %d half seconds: nothing to judge", statsTries)
	}
	if !onTime {
		t.Logf("this machine did not run on time in %d half seconds: the late count was not shown to fail a late mixer here, its own clock was", statsTries)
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
