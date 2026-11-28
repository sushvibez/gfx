package core

import (
	"math"
	"time"
)

// FixedStep turns variable frame times into a whole number of fixed
// simulation ticks, the clock under deterministic gameplay and replay
// (roadmap G-01). A frame loop calls Advance with the real time that
// passed, runs the returned number of ticks of Step each, and renders
// with Alpha, the fraction of a tick already elapsed, to interpolate
// between the last two simulated states.
//
// Time is kept in whole nanoseconds, never accumulated as floats, so the
// same total elapsed time gives the same total tick count however it is
// split into frames, as long as no Advance hits the catch-up cap. A
// spike beyond the cap (a breakpoint, a window drag, a suspended tab)
// runs MaxTicks ticks and drops the rest of the whole ticks; Dropped
// reports how much simulation time was discarded that way.
//
// The zero value is not usable; build one with NewFixedStep. A FixedStep
// belongs to one goroutine, like the rest of a frame loop's state.
type FixedStep struct {
	step     time.Duration
	maxTicks int

	acc     time.Duration // elapsed time not yet consumed by a tick, < step
	ticks   uint64        // ticks returned by Advance since NewFixedStep or Reset
	dropped time.Duration // time discarded by the catch-up cap
	paused  bool
}

// DefaultMaxTicks is the catch-up cap NewFixedStep uses for maxTicks <= 0.
const DefaultMaxTicks = 8

// NewFixedStep returns a clock with ticks of length step that runs at
// most maxTicks ticks per Advance (DefaultMaxTicks when maxTicks <= 0).
// It panics if step is not positive.
func NewFixedStep(step time.Duration, maxTicks int) *FixedStep {
	if step <= 0 {
		panic("core: FixedStep step must be positive")
	}
	if maxTicks <= 0 {
		maxTicks = DefaultMaxTicks
	}
	return &FixedStep{step: step, maxTicks: maxTicks}
}

// NewFixedStepHz returns a clock ticking hz times a simulated second,
// with the step rounded to the nearest nanosecond (60 Hz is
// 16.666667 ms). It panics if hz is not positive.
func NewFixedStepHz(hz int, maxTicks int) *FixedStep {
	if hz <= 0 {
		panic("core: FixedStep rate must be positive")
	}
	return NewFixedStep((time.Second+time.Duration(hz)/2)/time.Duration(hz), maxTicks)
}

// Advance adds elapsed real time and returns how many ticks to simulate
// now, between 0 and MaxTicks. Zero or negative elapsed time and any
// call while paused return 0 and leave the clock as it was.
func (c *FixedStep) Advance(elapsed time.Duration) int {
	if c.paused || elapsed <= 0 {
		return 0
	}
	// Whole steps of elapsed, plus one if its remainder completes the
	// partial tick. Computed without forming acc+elapsed, which can
	// exceed MaxInt64 for large steps and would lose time.
	n := elapsed / c.step
	if r := elapsed % c.step; r >= c.step-c.acc {
		n++
		c.acc = r - (c.step - c.acc)
	} else {
		c.acc += r
	}
	if n > time.Duration(c.maxTicks) {
		// (n-maxTicks)*step <= acc+elapsed-step < MaxInt64: no overflow.
		c.dropped = saturatingAdd(c.dropped, (n-time.Duration(c.maxTicks))*c.step)
		n = time.Duration(c.maxTicks)
	}
	if uint64(n) > math.MaxUint64-c.ticks {
		c.ticks = math.MaxUint64 // saturate the cumulative count
	} else {
		c.ticks += uint64(n)
	}
	return int(n)
}

func saturatingAdd(a, b time.Duration) time.Duration {
	if b > math.MaxInt64-a {
		return math.MaxInt64
	}
	return a + b
}

// Alpha is the fraction of a tick elapsed since the last one, in [0, 1):
// render the previous state blended toward the current one by Alpha.
func (c *FixedStep) Alpha() float64 {
	a := float64(c.acc) / float64(c.step)
	if a >= 1 { // rounding, for steps beyond float64's 53-bit mantissa
		a = math.Nextafter(1, 0)
	}
	return a
}

// Step is the tick length.
func (c *FixedStep) Step() time.Duration { return c.step }

// StepSeconds is the tick length in seconds, the dt a tick simulates.
func (c *FixedStep) StepSeconds() float64 { return c.step.Seconds() }

// MaxTicks is the catch-up cap of one Advance.
func (c *FixedStep) MaxTicks() int { return c.maxTicks }

// Ticks is the number of ticks Advance has returned since the clock was
// made or Reset: the index of the next tick to simulate. It saturates at
// MaxUint64 rather than wrapping.
func (c *FixedStep) Ticks() uint64 { return c.ticks }

// Simulated is the simulation time the returned ticks cover, saturating
// at MaxInt64.
func (c *FixedStep) Simulated() time.Duration {
	if c.ticks > uint64(math.MaxInt64/int64(c.step)) {
		return math.MaxInt64
	}
	return time.Duration(c.ticks) * c.step
}

// Dropped is the elapsed time the catch-up cap discarded, in whole ticks.
func (c *FixedStep) Dropped() time.Duration { return c.dropped }

// Pause stops the clock: Advance returns 0 and accumulates nothing until
// Resume. The partial tick in progress is kept, so Alpha holds still and
// the first frame after Resume continues from it.
func (c *FixedStep) Pause() { c.paused = true }

// Resume restarts a paused clock. The time spent paused is not owed: the
// caller passes only the time since Resume to the next Advance.
func (c *FixedStep) Resume() { c.paused = false }

// Paused reports whether the clock is paused.
func (c *FixedStep) Paused() bool { return c.paused }

// Reset returns the clock to its initial state (no ticks, no partial
// tick, nothing dropped, running), keeping its step and cap.
func (c *FixedStep) Reset() { *c = FixedStep{step: c.step, maxTicks: c.maxTicks} }
