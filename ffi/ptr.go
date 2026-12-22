//go:build !js

package ffi

import "unsafe"

// Ptr is p as the word a native call takes, and it makes the object p
// points to live on the heap. Use it for every address stored inside a
// block that native code reads (an array a descriptor points to, a
// chained struct): the top-level pointer arguments of Call escape by
// themselves, but the compiler cannot see an address that was turned into
// a uintptr and stored in a field, and would leave its object on the
// stack, which the runtime can move before the native function has read
// it, at any Go function's prologue on the way into the call, and while
// it is being read, when a Go callback runs inside the call (see the note
// in call.go). There is no variant of Ptr that leaves the object where it
// is: a word made from a stack address is not safe to hand to a call.
//
// It costs nothing at run time beyond what the escape costs: an object
// that is already on the heap or in a package variable (a field of a
// long-lived struct, an element of a slice) is passed as it is, and a
// local is allocated. The word Ptr returns holds nothing: once the object
// is on the heap the collector may free it during the call unless the
// caller keeps it alive (runtime.KeepAlive after the call, or a later
// use).
func Ptr(p unsafe.Pointer) uintptr {
	if alwaysFalse {
		escapeSink = p
	}
	return uintptr(p)
}

// The compiler has to assume alwaysFalse may be true, so whatever reaches
// escapeSink escapes. This is how cgo makes the arguments of a C call
// escape (its generated wrappers test _Cgo_always_false).
var (
	alwaysFalse bool
	escapeSink  unsafe.Pointer
)
