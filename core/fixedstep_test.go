package core

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

const ms = time.Millisecond

func TestFixedStepTable(t *testing.T) {
	type adv struct {
		elapsed time.Duration
		ticks   int
		alpha   float64
	}
	cases := []struct {
		name    string
		max     int
		pause   int // pause before this Advance index (-1 none)
		resume  int // resume before this Advance index (-1 none)
		steps   []adv
		dropped time.Duration
	}{
		{"zero time", 4, -1, -1, []adv{{0, 0, 0}, {0, 0, 0}}, 0},
		{"negative time", 4, -1, -1, []adv{{-5 * ms, 0, 0}, {5 * ms, 0, 0.5}}, 0},
		{"exact ticks", 4, -1, -1, []adv{{10 * ms, 1, 0}, {20 * ms, 2, 0}}, 0},
		{"partial accumulates", 4, -1, -1, []adv{{4 * ms, 0, 0.4}, {4 * ms, 0, 0.8}, {4 * ms, 1, 0.2}}, 0},
		{"spike capped", 4, -1, -1, []adv{{3 * ms, 0, 0.3}, {1005 * ms, 4, 0.8}}, 96 * 10 * ms},
		{"cap exactly", 4, -1, -1, []adv{{40 * ms, 4, 0}}, 0},
		{"one over cap", 4, -1, -1, []adv{{50 * ms, 4, 0}}, 10 * ms},
		{"overflow saturates", 4, -1, -1, []adv{{5 * ms, 0, 0.5}, {math.MaxInt64, 4, -1}, {5 * ms, -1, -1}}, -1},
		{"pause holds alpha", 4, 1, 3, []adv{{15 * ms, 1, 0.5}, {100 * ms, 0, 0.5}, {7 * ms, 0, 0.5}, {5 * ms, 1, 0}}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := NewFixedStep(10*ms, c.max)
			total := 0
			for i, s := range c.steps {
				if i == c.pause {
					f.Pause()
				}
				if i == c.resume {
					f.Resume()
				}
				n := f.Advance(s.elapsed)
				total += n
				if s.ticks >= 0 && n != s.ticks {
					t.Fatalf("advance %d (%v): %d ticks, want %d", i, s.elapsed, n, s.ticks)
				}
				if n < 0 || n > c.max {
					t.Fatalf("advance %d: %d ticks outside [0, %d]", i, n, c.max)
				}
				a := f.Alpha()
				if a < 0 || a >= 1 {
					t.Fatalf("advance %d: alpha %v outside [0,1)", i, a)
				}
				if s.alpha >= 0 && math.Abs(a-s.alpha) > 1e-9 {
					t.Fatalf("advance %d: alpha %v, want %v", i, a, s.alpha)
				}
			}
			if uint64(total) != f.Ticks() {
				t.Errorf("Ticks() = %d, sum of advances %d", f.Ticks(), total)
			}
			if c.dropped >= 0 && f.Dropped() != c.dropped {
				t.Errorf("Dropped() = %v, want %v", f.Dropped(), c.dropped)
			}
		})
	}
}

func TestFixedStepOverflowKeepsWorking(t *testing.T) {
	f := NewFixedStep(10*ms, 4)
	for i := 0; i < 3; i++ {
		if n := f.Advance(math.MaxInt64); n != 4 {
			t.Fatalf("saturated advance %d: %d ticks, want 4", i, n)
		}
	}
	if f.Dropped() != math.MaxInt64 {
		t.Errorf("Dropped() = %v, want saturated", f.Dropped())
	}
	if a := f.Alpha(); a < 0 || a >= 1 {
		t.Fatalf("alpha %v after saturation", a)
	}
	f.Reset()
	if f.Ticks() != 0 || f.Dropped() != 0 || f.Alpha() != 0 || f.Paused() {
		t.Fatalf("Reset left state: ticks %d dropped %v alpha %v paused %v", f.Ticks(), f.Dropped(), f.Alpha(), f.Paused())
	}
	if n := f.Advance(25 * ms); n != 2 {
		t.Fatalf("after Reset: %d ticks, want 2", n)
	}
}

// Equal total time within the cap gives equal tick counts under any
// frame grouping: the clock counts in whole nanoseconds, so no rounding
// error builds up from many small frames.
func TestFixedStepGroupingInvariant(t *testing.T) {
	f60 := NewFixedStepHz(60, 0)
	if f60.Step() != 16666667 {
		t.Fatalf("60 Hz step = %v", f60.Step())
	}
	rng := rand.New(rand.NewSource(1))
	for trial := 0; trial < 50; trial++ {
		total := time.Duration(rng.Int63n(int64(2 * time.Second)))
		// Split total into random frames, none long enough to hit the cap.
		maxFrame := f60.Step() * time.Duration(f60.MaxTicks())
		var frames []time.Duration
		for left := total; left > 0; {
			d := time.Duration(rng.Int63n(int64(maxFrame))) + 1
			if d > left {
				d = left
			}
			frames = append(frames, d)
			left -= d
		}
		a, b := NewFixedStepHz(60, 0), NewFixedStepHz(60, 0)
		for _, d := range frames {
			a.Advance(d)
		}
		// b sees the same time in frames of 1 ns to 200 µs.
		for left := total; left > 0; {
			d := time.Duration(rng.Int63n(int64(200*time.Microsecond))) + 1
			if d > left {
				d = left
			}
			b.Advance(d)
			left -= d
		}
		want := uint64(total / a.Step())
		if a.Ticks() != want || b.Ticks() != want {
			t.Fatalf("trial %d: total %v gives %d and %d ticks, want %d", trial, total, a.Ticks(), b.Ticks(), want)
		}
		if a.Alpha() != b.Alpha() {
			t.Fatalf("trial %d: alpha %v vs %v", trial, a.Alpha(), b.Alpha())
		}
		if a.Dropped() != 0 || b.Dropped() != 0 {
			t.Fatalf("trial %d: dropped %v / %v within the cap", trial, a.Dropped(), b.Dropped())
		}
		if a.Simulated() != time.Duration(want)*a.Step() {
			t.Fatalf("trial %d: Simulated %v", trial, a.Simulated())
		}
	}
}

func TestFixedStepRejectsBadConfig(t *testing.T) {
	for _, fn := range []func(){
		func() { NewFixedStep(0, 1) },
		func() { NewFixedStep(-ms, 1) },
		func() { NewFixedStepHz(0, 1) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("expected a panic")
				}
			}()
			fn()
		}()
	}
	if f := NewFixedStep(ms, -3); f.MaxTicks() != DefaultMaxTicks {
		t.Errorf("MaxTicks = %d, want default", f.MaxTicks())
	}
}

func BenchmarkFixedStepAdvance(b *testing.B) {
	f := NewFixedStepHz(120, 0)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		f.Advance(16 * ms)
	}
}
