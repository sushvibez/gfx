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
	// (Adapted three times. As written this part took one half second and
	// held it to "late <= blocks the device overran + 2" and to TestStats's
	// conditions. On the hosted Windows runner that failed twice on main:
	// run 51269214186, where the machine was so slow that the device took
	// 59 blocks of about 94, and run 51320144448, 31 late with 27 overrun.
	// What holds up the mixer's own thread between blocks is in no write
	// of the device, which is what round 2 of #334 found and gave
	// TestStats a control device for; the bound without one does not
	// hold on that machine. So this part is judged as TestStats and
	// TestStatsSlowDevice are: a control device runs beside it, the half
	// second is held to TestStats's whole judgement (statsRun.faults,
	// which allows the control's overruns too), and one that fails is
	// taken again, statsTries at most.)
	var s Stats
	var short, owed int
	for try := 1; ; try++ {
		stop := startControl()
		s, short, owed = reviewRun(slowDevice, 0)
		r := statsRun{Stats: s, overran: owed, control: stop()}
		t.Logf("a device that sleeps long: %d late, %d short writes, %d blocks overrun, the control device %d, worst write %v", s.Late, short, owed, r.control, s.WorstWrite)
		faults := r.faults()
		if len(faults) == 0 {
			break
		}
		if try == statsTries {
			t.Errorf("a device that sleeps long fails TestStats's judgement in %d half seconds; in the last, %v: %v", statsTries, r, faults)
			break
		}
	}

	s, short, owed = reviewRun(nil, 20*time.Millisecond)
	t.Logf("a mixer that stalls: %d late, %d short writes, %d blocks overrun, worst write %v, worst mix %v", s.Late, short, owed, s.WorstWrite, s.WorstMix)
	if s.WorstMix < 15*time.Millisecond || s.Late <= 2 {
		t.Skipf("the mixer was not held up as meant (stats %+v)", s)
	}
	if s.Late <= owed+2 && owed == 0 {
		t.Errorf("a mixer that stalls: %d late and the device overran nothing, yet within the bound", s.Late)
	}

	// (Adapted in the fix round of #339. As written this part took one
	// half second and allowed the blocks the device itself overran and two
	// more. On a busy machine it failed twice in four runs of the tests of
	// every package, four packages at a time (18 late with 8 overrun, 25
	// with 19): what holds up the mixer's own thread between blocks is in
	// no write of the device, which is what round 2 of #334 found and gave
	// TestStats a control device for. So it is judged as TestStats is: a
	// control device runs beside it (startControl), its overruns are allowed
	// too, and a half second that fails is taken again, statsTries at most,
	// only when the machine itself ran late in it. On a machine that ran on
	// time nothing is overrun, and the bound is the two it was, in the
	// first half second.)
	for try := 1; ; try++ {
		stop := startControl()
		s, short, owed = reviewRun(nil, 0)
		control := stop()
		t.Logf("neither: %d late, %d short writes, %d blocks overrun, the control device %d, worst write %v", s.Late, short, owed, control, s.WorstWrite)
		if s.Late <= owed+control+2 {
			break
		}
		if owed+control == 0 || try == statsTries {
			t.Errorf("neither: %d late, and the device overran %d blocks, the control device %d (half second %d of at most %d)", s.Late, owed, control, try, statsTries)
			break
		}
	}
}

// Round 2 (the fix round, 61fda90): what TestStats's new judgement does
// with mixers the round-1 test did not make.

// reviewRunHeld is reviewRun with the mixer held up n times for stall,
// every period, and the control device beside it that TestStats runs.
func reviewRunHeld(stall, period time.Duration, n int) statsRun {
	be := &probeBackend{backend: newNullBackend()}
	d := newDevice(be)
	stop := startControl()
	d.run()
	go func() {
		time.Sleep(30 * time.Millisecond)
		for i := 0; i < n; i++ {
			d.startMu.Lock()
			time.Sleep(stall)
			d.startMu.Unlock()
			time.Sleep(period - stall)
		}
	}()
	time.Sleep(500 * time.Millisecond)
	r := statsRun{Stats: d.Stats()}
	r.control = stop()
	d.Close()
	r.overran = int(be.overran.Load())
	return r
}

// A mixer held up for less than the ring's length, more often (7 ms,
// eleven times in the half second: under the bound on its longest block
// and on its mean), is caught by the late count on a machine that ran on
// time. Passes today.
func TestReviewCI334R2ShortStallsOftenAreCaught(t *testing.T) {
	for try := 1; try <= 3; try++ {
		r := reviewRunHeld(7*time.Millisecond, 40*time.Millisecond, 11)
		if r.overran+r.control > 0 {
			t.Logf("half second %d: this machine ran late (%v): not judged", try, r)
			continue
		}
		if r.Late <= 2 {
			t.Skipf("the mixer was not held up as meant: %v", r)
		}
		t.Logf("%v", r)
		if len(r.faults()) == 0 {
			t.Errorf("TestStats's judgement passes a mixer held up for 7 ms eleven times: %v", r)
		}
		return
	}
	t.Skip("this machine did not run on time in three half seconds: nothing to judge")
}

// Finding (minor). TestStats passes when one half second in three is
// clean, whatever was wrong with the other two. A mixer held up for 20 ms
// four times in each of the first two half seconds and not in the third
// passes, on a machine that overran nothing in any of them: the two
// faulty half seconds were the mixer's and nothing else's by the test's
// own measurements, and they are logged and forgotten. The loop below was
// a copy of TestStats's, with the fault put into the first two tries.
// Failed at 82ad7e9.
//
// (Adapted after round 2, when TestStats's loop became judgeStats and
// stops at a fault with nothing overrun: the copy of the loop is replaced
// by a call of judgeStats itself, so this tests the loop TestStats uses.
// It is the mixer's fault that must stand: the test is judged when the
// first half second, which has the fault, overran nothing, and skipped
// when the machine was late in it. The assertion is the reviewer's.)
func TestReviewCI334R2ThreeTriesForgiveAFaultFinding(t *testing.T) {
	const stall = 20 * time.Millisecond
	held := []time.Duration{stall, stall, 0}
	mixers := 0 // half seconds at fault with nothing overrun by the machine
	_, faults := judgeStats(t, func(try int) statsRun {
		r := runStats(nil, held[try-1])
		if len(r.faults()) > 0 && r.overran+r.control == 0 {
			mixers++
		}
		return r
	})
	if mixers < 1 {
		t.Skipf("this machine ran late in the half seconds that were to show the mixer's fault (none clean of it): nothing to judge")
	}
	if len(faults) == 0 {
		t.Errorf("TestStats's three tries pass a mixer that was late in two half seconds of three, in both of which the device and the control device overran nothing")
	}
}

// What a narrower rule would cost: take a half second again only when the
// machine was late in it (the device or the control device overran
// something), and let a fault in a half second where nothing overran
// stand. Here a healthy mixer is run for six half seconds; the rule costs
// something only if one of them is at fault with nothing overrun. On the
// reviewer's laptop none was, idle or with 16, 32 and 64 busy threads on
// 16 cores (72 faulty half seconds of a healthy mixer, every one with
// blocks overrun). Passes today; a failure here is evidence against the
// narrower rule on that machine, not against the mixer.
func TestReviewCI334R2AFaultWithNothingOverrunIsNotTheMachine(t *testing.T) {
	for i := 1; i <= 6; i++ {
		r := runStats(nil, 0)
		f := r.faults()
		if len(f) > 0 && r.overran+r.control == 0 {
			t.Errorf("half second %d: a healthy mixer at fault with nothing overrun: %v: %v", i, r, f)
		}
	}
}
