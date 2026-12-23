package audio

// Reviewer's tests for board ticket #334 (round 1): what TestStats can
// still tell about the mixer now that a late block is excused by each
// write the device cut short.

import (
	"sync/atomic"
	"testing"
	"time"
)

// reviewBackend is the null backend with each write timed two ways: short
// as TestStats's probeBackend counts it (a write under three quarters of a
// block), and owed, the whole blocks by which the device itself fell
// behind its clock: a write that took a block and a half or more owes the
// blocks it overran, rounded up. pad makes the device take longer over a
// write, as a machine whose sleeps run long does.
type reviewBackend struct {
	backend
	n           int
	pad         func(n int) time.Duration
	short, owed atomic.Int64
}

func (p *reviewBackend) write(buf []int16) error {
	t0 := time.Now()
	p.n++
	if p.pad != nil {
		if d := p.pad(p.n); d > 0 {
			time.Sleep(d)
		}
	}
	err := p.backend.write(buf)
	took := time.Since(t0)
	if took < blockTime*3/4 {
		p.short.Add(1)
	}
	if over := took - blockTime; over >= blockTime/2 {
		p.owed.Add(int64((over + blockTime - 1) / blockTime))
	}
	return err
}

// reviewRun is TestStats's half second. With stall, the mixer is held up
// four times for that long: the test takes the lock the mixer takes at
// the start of every block (takeStarted), which is what a game thread
// that started sounds slowly would do to it.
func reviewRun(pad func(int) time.Duration, stall time.Duration) (s Stats, short, owed int) {
	be := &reviewBackend{backend: newNullBackend(), pad: pad}
	d := newDevice(be)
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
	s = d.Stats()
	d.Close()
	return s, int(be.short.Load()), int(be.owed.Load())
}

// reviewStatsVerdict was TestStats's conditions at 21d7481, word for word
// (with "s.Late > short+2" as the last): true when TestStats would pass.
//
// Adapted in the fix round of #334, the only change to this file (the
// reviewer's original is build/review-CI334-r1-orig/audio_review_ci334_test.go.txt):
// it is now TestStats's judgement after the fix (statsRun.faults in
// audio_test.go), given the blocks this file's own backend counted overrun
// and no control device, which is the judgement at its strictest. With
// the old conditions the Finding test below asserted a defect that is
// gone; with these it asserts that the defect stays gone.
func reviewStatsVerdict(s Stats, owed int) bool {
	return len(statsRun{Stats: s, overran: owed}.faults()) == 0
}

// Finding (major). A mixer that stops for 20 ms four times in the half
// second (four gaps anyone would hear, each nearly four blocks long)
// passes TestStats. Its late blocks are excused by the device's short
// writes, and those short writes are the mixer's own doing: a device that
// waited for a block is behind its clock, so the null backend takes the
// next ones without sleeping. Before aef0764 the bound was two late
// blocks, and this mixer failed it.
func TestReviewCI334StatsPassesAStalledMixerFinding(t *testing.T) {
	const stall = 20 * time.Millisecond
	s, short, owed := reviewRun(nil, stall)
	if s.WorstMix < stall*3/4 || s.Late <= 2 {
		t.Skipf("the mixer was not held up as meant (stats %+v): nothing to judge", s)
	}
	if owed > 0 {
		t.Skipf("this machine's own sleeps ran long in this run (the device owes %d blocks): nothing to judge", owed)
	}
	t.Logf("stats %+v; the device cut %d writes short, and overran none", s, short)
	if reviewStatsVerdict(s, owed) {
		t.Errorf("TestStats's conditions pass a mixer that stalled for %v four times: %d blocks late, the worst block mixed in %v, and no write of the device longer than %v",
			stall, s.Late, s.WorstMix, s.WorstWrite)
	}
}

// What tells the two causes apart is which side took too long. A device
// that fell behind by itself has a long write behind it (the hosted
// runner's worst write was 35 to 160 ms); a device that waited for the
// mixer has none. So "late <= blocks the device overran + 2" excuses the
// runner and not the mixer. Passes today: it is the alternative, measured.
func TestReviewCI334LateJudgedByLongWrites(t *testing.T) {
	// The runner's case: every twentieth write takes 25 ms longer.
	slowDevice := func(n int) time.Duration {
		if n%20 == 0 {
			return 25 * time.Millisecond
		}
		return 0
	}
	s, short, owed := reviewRun(slowDevice, 0)
	t.Logf("a device that sleeps long: %d late, %d short writes, %d blocks overrun, worst write %v", s.Late, short, owed, s.WorstWrite)
	if s.Late > owed+2 {
		t.Errorf("a device that sleeps long: %d late, and it overran %d blocks: the bound would fail a healthy mixer", s.Late, owed)
	}
	if !reviewStatsVerdict(s, owed) {
		t.Errorf("a device that sleeps long fails TestStats's conditions: stats %+v, %d short", s, short)
	}

	s, short, owed = reviewRun(nil, 20*time.Millisecond)
	t.Logf("a mixer that stalls: %d late, %d short writes, %d blocks overrun, worst write %v, worst mix %v", s.Late, short, owed, s.WorstWrite, s.WorstMix)
	if s.WorstMix < 15*time.Millisecond || s.Late <= 2 {
		t.Skipf("the mixer was not held up as meant (stats %+v)", s)
	}
	if s.Late <= owed+2 && owed == 0 {
		t.Errorf("a mixer that stalls: %d late and the device overran nothing, yet within the bound", s.Late)
	}

	s, short, owed = reviewRun(nil, 0)
	t.Logf("neither: %d late, %d short writes, %d blocks overrun, worst write %v", s.Late, short, owed, s.WorstWrite)
	if s.Late > owed+2 {
		t.Errorf("neither: %d late, and the device overran %d blocks", s.Late, owed)
	}
}
