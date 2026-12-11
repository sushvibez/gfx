package render

import (
	"syscall"
	"time"
	"unsafe"
)

// The measurements in instmeasure_test.go time parts of a frame that take
// tens of microseconds; time.Now on Windows steps by half a millisecond
// here, so they read the performance counter.

var (
	kernel32Clock    = syscall.NewLazyDLL("kernel32.dll")
	procPerfCounter  = kernel32Clock.NewProc("QueryPerformanceCounter")
	procPerfFreq     = kernel32Clock.NewProc("QueryPerformanceFrequency")
	perfCounterFreq  int64
	perfCounterStart int64
)

// instNow is a clock for intervals: the time since its first call.
func instNow() time.Duration {
	if perfCounterFreq == 0 {
		procPerfFreq.Call(uintptr(unsafe.Pointer(&perfCounterFreq)))
		procPerfCounter.Call(uintptr(unsafe.Pointer(&perfCounterStart)))
	}
	var c int64
	procPerfCounter.Call(uintptr(unsafe.Pointer(&c)))
	c -= perfCounterStart
	return time.Duration(c/perfCounterFreq)*time.Second + time.Duration(c%perfCounterFreq*int64(time.Second)/perfCounterFreq)
}
