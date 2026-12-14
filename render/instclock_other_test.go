//go:build !windows && !js

package render

import "time"

var instClockStart = time.Now()

// instNow is a clock for intervals (the Windows build reads the
// performance counter: instclock_windows_test.go).
func instNow() time.Duration { return time.Since(instClockStart) }
