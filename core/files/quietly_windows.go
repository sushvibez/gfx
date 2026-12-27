package files

import "syscall"

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	getCurrentThread  = kernel32.NewProc("GetCurrentThread")
	setThreadPriority = kernel32.NewProc("SetThreadPriority")
)

func quieten() {
	const lowest = -2
	level := lowest
	thread, _, _ := getCurrentThread.Call()
	_, _, _ = setThreadPriority.Call(thread, uintptr(level))
}
