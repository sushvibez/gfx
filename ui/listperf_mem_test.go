package ui

import "runtime"

// bytesPerRun is the bytes fn allocates per call, averaged over 200.
func bytesPerRun(fn func()) uint64 {
	const n = 200
	var a, b runtime.MemStats
	fn()
	runtime.GC()
	runtime.ReadMemStats(&a)
	for i := 0; i < n; i++ {
		fn()
	}
	runtime.ReadMemStats(&b)
	return (b.TotalAlloc - a.TotalAlloc) / n
}
