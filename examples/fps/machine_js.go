package main

import "time"

// The browser exposes none of these to wasm; the report (which the web
// build has no use for) falls back to the Go runtime's own figures.

func cpuModel() string  { return "" }
func osVersion() string { return "" }

const residentSource = ""

func residentBytes() (rss, peak uint64, ok bool) { return 0, 0, false }

// reportClockName names reportClock.
const reportClockName = "the Go monotonic clock (the browser's, coarsened)"

// reportClock is the clock the report times frames with.
func reportClock() func() time.Duration {
	t0 := time.Now()
	return func() time.Duration { return time.Since(t0) }
}
