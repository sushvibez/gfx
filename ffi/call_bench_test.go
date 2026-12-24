//go:build !js

package ffi

import (
	"runtime"
	"testing"
)

// labsAddr is libc's labs: about as small as a native function gets, so
// the benchmark below times the crossing and not the callee.
func labsAddr(b testing.TB) uintptr {
	b.Helper()
	lib := openLibc(b)
	if runtime.GOOS == "windows" {
		var err error
		if lib, err = Open("msvcrt.dll"); err != nil {
			b.Skip(err)
		}
	}
	addr, err := lib.Sym("labs")
	if err != nil {
		b.Skip(err)
	}
	return addr
}

// BenchmarkCallCost is what one native call through Call costs, on every
// platform (BenchmarkCall in call_test.go compares it with purego's two
// other ways and is not built on Windows). Every GPU call pays this.
// Parallel is the same from GOMAXPROCS goroutines at once, which is where
// anything shared between calls would show.
func BenchmarkCallCost(b *testing.B) {
	labs := labsAddr(b)
	b.Run("Serial", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			Call(labs, ^uintptr(6), 0, 0, 0, 0, 0)
		}
	})
	b.Run("Parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				Call(labs, ^uintptr(6), 0, 0, 0, 0, 0)
			}
		})
	})
}
