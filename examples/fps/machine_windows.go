package main

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

// reportClockName names reportClock.
const reportClockName = "QueryPerformanceCounter (Go's own monotonic clock on Windows steps about every half millisecond, more than most phases take; the GC pause figures are the runtime's and keep that step)"

var (
	procQPC  = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
	procQPF  = syscall.NewLazyDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")
	qpcStart = time.Now()
)

// reportClock is a monotonic clock fine enough to time a phase: the
// performance counter, or Go's clock when that cannot be read.
func reportClock() func() time.Duration {
	var freq, t0 int64
	procQPF.Call(uintptr(unsafe.Pointer(&freq)))
	procQPC.Call(uintptr(unsafe.Pointer(&t0)))
	if freq <= 0 || t0 == 0 {
		return func() time.Duration { return time.Since(qpcStart) }
	}
	return func() time.Duration {
		var t int64
		procQPC.Call(uintptr(unsafe.Pointer(&t)))
		d := t - t0
		return time.Duration(d/freq)*time.Second + time.Duration(d%freq)*time.Second/time.Duration(freq)
	}
}

// regString reads a string value under HKEY_LOCAL_MACHINE; "" when it is
// not there.
func regString(key, name string) string {
	b, typ := regValue(key, name)
	if typ != syscall.REG_SZ || len(b) < 2 {
		return ""
	}
	u := unsafe.Slice((*uint16)(unsafe.Pointer(&b[0])), len(b)/2)
	return syscall.UTF16ToString(u)
}

func regDWord(key, name string) (uint32, bool) {
	b, typ := regValue(key, name)
	if typ != syscall.REG_DWORD || len(b) < 4 {
		return 0, false
	}
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, true
}

func regValue(key, name string) ([]byte, uint32) {
	k, err := syscall.UTF16PtrFromString(key)
	if err != nil {
		return nil, 0
	}
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, 0
	}
	var h syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, k, 0, syscall.KEY_READ, &h) != nil {
		return nil, 0
	}
	defer syscall.RegCloseKey(h)
	buf := make([]byte, 1024)
	size, typ := uint32(len(buf)), uint32(0)
	if syscall.RegQueryValueEx(h, n, nil, &typ, &buf[0], &size) != nil || int(size) > len(buf) {
		return nil, 0
	}
	return buf[:size], typ
}

// cpuModel is the processor's name as the firmware reports it.
func cpuModel() string {
	return regString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, "ProcessorNameString")
}

// osVersion is the Windows build. (The registry's ProductName still says
// "Windows 10" on Windows 11, so the build number is what identifies it:
// 22000 and later are Windows 11.)
func osVersion() string {
	const cv = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	v := "Windows build " + regString(cv, "CurrentBuild")
	if ubr, ok := regDWord(cv, "UBR"); ok {
		v += fmt.Sprintf(".%d", ubr)
	}
	if d := regString(cv, "DisplayVersion"); d != "" {
		v += " (" + d + ")"
	}
	if e := regString(cv, "EditionID"); e != "" {
		v += " " + e
	}
	return v
}

// residentSource names what residentBytes reads.
const residentSource = "windows working set (GetProcessMemoryInfo): the process's resident pages, the GPU driver's and wgpu's in-process memory included; not VRAM"

var procGetProcessMemoryInfo = syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

// processMemoryCounters mirrors PROCESS_MEMORY_COUNTERS.
type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

// residentBytes is the process's working set and its peak.
func residentBytes() (rss, peak uint64, ok bool) {
	if procGetProcessMemoryInfo.Find() != nil {
		return 0, 0, false
	}
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, 0, false
	}
	var c processMemoryCounters
	c.cb = uint32(unsafe.Sizeof(c))
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.cb)); r == 0 {
		return 0, 0, false
	}
	return uint64(c.workingSetSize), uint64(c.peakWorkingSetSize), true
}
