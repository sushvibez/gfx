package core

import (
	"math"
	"strconv"
	"testing"
	"time"
)

func TestReviewG01GroupingAcrossDurationOverflow(t *testing.T) {
	const step = time.Duration(1 << 62)
	a := NewFixedStep(step, 2)
	b := NewFixedStep(step, 2)

	// Both schedules supply 3*step-2 nanoseconds. Each elapsed value fits
	// in time.Duration and neither schedule needs to drop any ticks.
	for _, elapsed := range []time.Duration{step - 1, math.MaxInt64} {
		a.Advance(elapsed)
	}
	for _, elapsed := range []time.Duration{step, step, step - 2} {
		b.Advance(elapsed)
	}
	if a.Ticks() != 2 || b.Ticks() != 2 || a.Dropped() != 0 || b.Dropped() != 0 {
		t.Fatalf("grouped: %d ticks and %v dropped; split: %d ticks and %v dropped; want 2 ticks and 0 dropped for both",
			a.Ticks(), a.Dropped(), b.Ticks(), b.Dropped())
	}
	if a.Alpha() != b.Alpha() {
		t.Fatalf("equal elapsed time produced alpha %g and %g", a.Alpha(), b.Alpha())
	}
}

func TestReviewG01AlphaImmediatelyBeforeLargeTick(t *testing.T) {
	const step = time.Duration(1 << 60)
	f := NewFixedStep(step, 1)
	if got := f.Advance(step - 1); got != 0 {
		t.Fatalf("before the tick boundary: got %d ticks, want 0", got)
	}
	if a := f.Alpha(); !(a > 0 && a < 1) {
		t.Errorf("alpha one nanosecond before tick boundary = %g, want strictly between 0 and 1", a)
	}
	if got := f.Advance(time.Nanosecond); got != 1 || f.Alpha() != 0 {
		t.Errorf("at the tick boundary: got %d ticks and alpha %g, want 1 and 0", got, f.Alpha())
	}
}

func TestReviewG01SimulatedTimeStaysSaturated(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("test uses a 64-bit catch-up cap to reach the counter boundary in three calls")
	}
	f := NewFixedStep(time.Nanosecond, math.MaxInt)
	for i := 0; i < 3; i++ {
		f.Advance(math.MaxInt64)
		if got := f.Simulated(); got != math.MaxInt64 {
			t.Fatalf("advance %d: simulated time = %v, want the saturated maximum", i+1, got)
		}
	}
}

func TestReviewG01AdvanceDoesNotAllocate(t *testing.T) {
	f := NewFixedStep(10*time.Millisecond, 2)
	if got := testing.AllocsPerRun(100, func() {
		f.Advance(3 * time.Millisecond)
		f.Advance(100 * time.Millisecond)
	}); got != 0 {
		t.Errorf("partial tick and capped advance allocate %g times, want zero", got)
	}
}

func TestReviewG01CappedOverflowPreservesRemainder(t *testing.T) {
	const step = time.Duration(1 << 62)
	f := NewFixedStep(step, 1)
	if got := f.Advance(step - 1); got != 0 {
		t.Fatalf("initial partial tick: got %d ticks, want 0", got)
	}
	if got := f.Advance(math.MaxInt64); got != 1 || f.Dropped() != step {
		t.Fatalf("capped advance: got %d ticks and %v dropped, want 1 tick and %v dropped", got, f.Dropped(), step)
	}
	// The remainder is step-2. A float alpha cannot distinguish it from
	// step-1 at this magnitude, so probe the exact next tick boundary.
	if got := f.Advance(time.Nanosecond); got != 0 {
		t.Fatalf("first nanosecond after spike: got %d ticks, want 0", got)
	}
	if got := f.Advance(time.Nanosecond); got != 1 || f.Alpha() != 0 || f.Dropped() != step {
		t.Fatalf("boundary: got %d ticks, alpha %g, dropped %v; want 1, 0, %v",
			got, f.Alpha(), f.Dropped(), step)
	}
}
