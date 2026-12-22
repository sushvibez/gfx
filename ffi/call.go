//go:build !js

package ffi

import (
	"math"
	"unsafe"
)

// Call is the fast path for integer-only native calls: up to six integer or
// pointer arguments (the register-passed set on every 64-bit ABI we target),
// one integer result. It is what generated stubs (ffigen) use. The slow
// path for anything else — floats, by-value structs, more arguments — stays
// purego.RegisterFunc via Bind.
//
// # What a native call may be given
//
// Nothing that native code reads or writes may live on a goroutine's
// stack. The runtime does not move the stack of a goroutine that is inside
// a native call (runtime.copystack throws on a goroutine in a system call,
// and isShrinkStackSafe says no to one), with one exception: a Go callback
// runs on that goroutine, inside the call, after cgocallbackg has taken it
// out of the system-call state, and from then until the callback returns
// the stack moves like any other. It moves when the callback needs more
// than is left (runtime.newstack), and it moves when a garbage collection
// finds less than a quarter of it in use and halves it (runtime.shrinkstack:
// a collection that scans the goroutine while the callback is parked or
// preempted, or one that scanned it earlier, in the call, and left the
// shrink for its next preemption point, which the way into the callback
// can already be). Neither can be prevented from here, so room left on the
// stack before the call is no protection. The native side goes on using
// the addresses it was given, which are now in memory the runtime has
// freed; docs/gpu.md ("Stacks, callbacks and what a call may be given")
// has the evidence and the wgpu entry points this reaches.
//
// So:
//
//   - Call, CallStack and CallF make their pointer arguments escape
//     (go:uintptrescapes, on every platform): an object whose address is
//     converted in the call's argument list is put on the heap by the
//     compiler, and kept alive for the call. A generated stub converts its
//     pointer parameters there, so whatever is passed to a stub escapes.
//   - An address stored inside such an object (the array a descriptor
//     points to, a chained struct) is made with Ptr, which does the same
//     for what the compiler cannot see.
//   - A path that must not allocate keeps its blocks in a long-lived
//     object or borrows them from a Pool: an object already off the stack
//     is passed as it is.
//   - The block Call itself hands to the trampoline, where the result is
//     written, is borrowed from package memory (call_sysv.go). On Windows
//     the runtime keeps its own block in the thread's structure.
//   - Borrowed is the exception, for bulk data the caller owns; its
//     conditions are on it.
//
// What this does not cover: memory the native side keeps after the call
// returns, and addresses nested in a block that were made by a plain
// conversion instead of Ptr (gpu holds its own sources to the rule with a
// test, TestNativePointersGoThroughFFI).
//
// callArgs is the block the trampoline reads; its layout is shared with the
// assembly, so the offsets are asserted below.
type callArgs struct {
	fn    uintptr
	a     [6]uintptr
	r1    uintptr
	r2    uintptr
	stack [maxStack]uintptr // words placed on the stack, in order, for CallStack
	f     [8]uint64         // the eight floating-point argument registers, for CallF
}

// maxStack is how many stack words CallStack passes: enough for one
// by-value struct of the size WebGPU's callback-info blocks are (40
// bytes), after the register arguments.
const maxStack = 8

// A wrong offset is a constant index out of range: it fails to compile.
var (
	_ = [1]struct{}{}[unsafe.Offsetof(callArgs{}.fn)-0]
	_ = [1]struct{}{}[unsafe.Offsetof(callArgs{}.a)-8]
	_ = [1]struct{}{}[unsafe.Offsetof(callArgs{}.r1)-56]
	_ = [1]struct{}{}[unsafe.Offsetof(callArgs{}.r2)-64]
	_ = [1]struct{}{}[unsafe.Offsetof(callArgs{}.stack)-72]
	_ = [1]struct{}{}[unsafe.Offsetof(callArgs{}.f)-136]
	_ = [1]struct{}{}[unsafe.Sizeof(callArgs{})-200]
)

// F32 is a float32 as the register word CallF passes it in: the bits in
// the low half, which is where a single-precision argument sits in XMM0
// on amd64 and S0 on arm64.
func F32(v float32) uint64 { return uint64(math.Float32bits(v)) }

// F64 is a float64 as the register word CallF passes it in.
func F64(v float64) uint64 { return math.Float64bits(v) }
