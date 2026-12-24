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
// stack. The runtime moves a goroutine's stack and does not tell native
// code, nor does it correct an address that has been turned into a
// uintptr: such a word still names the place the stack used to be, which
// the runtime has freed. A stack moves in the prologue of a Go function,
// when the function needs more than is left (runtime.newstack to
// copystack) and when a preemption is taken there with a shrink pending
// (a garbage collection that found less than a quarter of the stack in
// use: runtime.shrinkstack); and a collection that finds the goroutine
// parked, as one waiting inside a callback is, shrinks its stack there
// and then (runtime.scanstack). It does not move while the goroutine is in
// the native code itself (copystack throws on a goroutine in a system
// call, and isShrinkStackSafe says no to one). So a word made from a
// stack address goes stale in two places:
//
//   - before the native function runs: between the conversion and the
//     native code lie Call's own prologue (Call is an ordinary function;
//     the directive below forbids inlining it) and, on the platforms with
//     a trampoline, borrowBlock's. No callback is needed for this;
//   - inside the call, when the native side runs a Go callback: the
//     callback is ordinary Go code on the calling goroutine
//     (cgocallbackg has taken it out of the system-call state), every
//     function it enters has a prologue, and a shrink a collection left
//     pending during the call can be taken at the very first of them.
//
// Neither can be prevented from here, so room left on the stack before
// the call is no protection. docs/gpu.md ("Stacks, callbacks and what a
// call may be given") has the evidence and the wgpu entry points that
// call back.
//
// So no address of a stack object ever becomes a word:
//
//   - Call, CallStack and CallF make the pointers among their six word
//     arguments escape (go:uintptrescapes, on every platform): an object
//     whose address is converted in the call's argument list is put on
//     the heap by the compiler, and kept alive for the call. A generated
//     stub converts its pointer parameters there, so whatever is passed
//     to a stub escapes. The directive does not reach the elements of
//     CallStack's stack and CallF's floats: an address put in one of
//     those slices needs Ptr and a KeepAlive like any other nested one.
//   - An address stored inside a block (the array a descriptor points
//     to, a chained struct) is made with Ptr, which does the same for
//     what the compiler cannot see.
//   - A path that must not allocate keeps its blocks in a long-lived
//     object or borrows them from a Pool: an object already off the stack
//     is passed as it is.
//   - The block Call itself hands to the trampoline, where the result is
//     written, is borrowed from package memory (call_sysv.go). On Windows
//     the runtime keeps its own block in the thread's structure.
//
// There is no exception for memory the native function is known to be
// done with early (an upload's bytes, say): the word can be stale before
// the function has started.
//
// What this does not cover: memory the native side keeps after the call
// returns, and addresses that were made by a plain conversion outside a
// call's argument list instead of Ptr (gpu holds its own sources to the
// rule with a test, TestNativePointersGoThroughFFI).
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
