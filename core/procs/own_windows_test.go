package procs

import (
	"syscall"
	"testing"
	"time"
	"unsafe"
)

type own struct {
	memory, committed uint64
	cpu               time.Duration
}

// systemsOwn asks for one process, with the calls made for that.
func systemsOwn(t *testing.T, pid int) (o own) {
	t.Helper()
	h, err := syscall.OpenProcess(queryLimited|0x0010, false, uint32(pid)) // and PROCESS_VM_READ
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	var created, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	span := func(f syscall.Filetime) time.Duration {
		return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
	}
	o.cpu = span(kernel) + span(user)
	var c struct { // PROCESS_MEMORY_COUNTERS_EX2, since Windows 10 22H2
		size, faults            uint32
		peak, working           uintptr
		quotas                  [4]uintptr
		pagefile, peakPagefile  uintptr
		private, privateWorking uintptr
		sharedCommit            uint64
	}
	c.size = uint32(unsafe.Sizeof(c))
	if ok, _, err := kernel32.NewProc("K32GetProcessMemoryInfo").Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.size)); ok == 0 {
		t.Skip("this Windows does not tell the private working set: ", err)
	}
	o.memory, o.committed = uint64(c.privateWorking), uint64(c.private)
	return o
}
