//go:build !js

package ffi

import "unsafe"

// Ptr is p as the word a native call takes, and it makes the object p
// points to live on the heap. Use it for every address stored inside a
// block that native code reads (an array a descriptor points to, a
// chained struct): the top-level pointer arguments of Call escape by
// themselves, but the compiler cannot see an address that was turned into
// a uintptr and stored in a field, and would leave its object on the
// stack, where a Go callback that runs inside the call can move it (see
// the note in call.go).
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

// Borrowed is p as the word a native call takes, WITHOUT making its object
// escape: the object stays where the caller has it, and that may be the
// caller's stack. It is the exception to the rule in call.go, for a bulk
// payload the caller owns (the bytes of a buffer or texture upload), where
// making it escape would allocate on every call of every caller. It is
// sound only when the native function has finished with the memory before
// any Go callback can run inside the call, which has to be established
// from the callee's source and written down where Borrowed is used; a
// package's uses of it should be few enough to list (gpu's are held to a
// list by its TestNativePointersGoThroughFFI).
func Borrowed(p unsafe.Pointer) uintptr { return uintptr(p) }
