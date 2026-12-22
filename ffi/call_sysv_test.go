//go:build (linux || android || darwin || freebsd) && (amd64 || arm64)

package ffi

import (
	"runtime"
	"testing"
	"unsafe"
)

// A pointer argument does not make its object escape: a block built on
// the caller's stack is passed from the stack, so a call that takes a
// descriptor allocates nothing. This is what the frame guards in
// render/allocs_test.go rest on; with go:uintptrescapes on Call every
// such call allocated its descriptor (a warm 3D frame allocated 4 times
// on Linux and never on Windows, a frame through Post 18 times against 2).
func TestCallPointerArgDoesNotAllocate(t *testing.T) {
	lib := openLibc(t)
	strlen, _ := lib.Sym("strlen")
	var got uintptr
	allocs := testing.AllocsPerRun(100, func() {
		s := [8]byte{'h', 'e', 'l', 'l', 'o'}
		got = Call(strlen, uintptr(unsafe.Pointer(&s)), 0, 0, 0, 0, 0)
		runtime.KeepAlive(&s)
	})
	if got != 5 {
		t.Fatalf("strlen = %d, want 5", got)
	}
	if allocs != 0 {
		t.Errorf("a call with a pointer to a stack object: %.0f allocs, want 0", allocs)
	}
}
