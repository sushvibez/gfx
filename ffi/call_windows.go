package ffi

import "syscall"

// Windows: the standard library's SyscallN is already a direct,
// allocation-free native call, and the runtime keeps the block it calls
// through in the thread's own structure, not on the goroutine's stack
// (runtime.syscall_syscalln: "stored in m instead of in the stack because
// the stack can move during fn if it calls back into Go"), so the result
// of a call survives a callback as it is. What Call adds is the escape of
// its pointer arguments (go:uintptrescapes): see the note on pointers in
// call.go.
//
//go:uintptrescapes
func Call(fn, a1, a2, a3, a4, a5, a6 uintptr) uintptr {
	r1, _, _ := syscall.SyscallN(fn, a1, a2, a3, a4, a5, a6)
	return r1
}

// CallStack: the seventh argument onwards; Win64 puts everything after
// the fourth on the stack, which SyscallN does.
//
//go:uintptrescapes
func CallStack(fn, a1, a2, a3, a4, a5, a6 uintptr, stack []uintptr) uintptr {
	args := append([]uintptr{a1, a2, a3, a4, a5, a6}, stack...)
	r1, _, _ := syscall.SyscallN(fn, args...)
	return r1
}
