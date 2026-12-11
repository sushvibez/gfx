package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// procField is the value of the first "name: value" line of a /proc file.
func procField(path, name string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.TrimSpace(k) == name {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// cpuModel is the processor's name from /proc/cpuinfo.
func cpuModel() string { return procField("/proc/cpuinfo", "model name") }

// osVersion is the distribution's name and the kernel's release.
func osVersion() string {
	var name string
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				name = strings.Trim(v, `"`)
			}
		}
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		name = strings.TrimSpace(name + " kernel " + strings.TrimSpace(string(b)))
	}
	return name
}

// residentSource names what residentBytes reads.
const residentSource = "linux VmRSS and VmHWM (/proc/self/status): the process's resident pages, the GPU driver's and wgpu's in-process memory included; not VRAM"

// residentBytes is the process's resident set and its high-water mark.
func residentBytes() (rss, peak uint64, ok bool) {
	kb := func(name string) uint64 {
		f := strings.Fields(procField("/proc/self/status", name)) // "123456 kB"
		if len(f) == 0 {
			return 0
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		return n * 1024
	}
	rss, peak = kb("VmRSS"), kb("VmHWM")
	return rss, peak, rss > 0
}

// reportClockName names reportClock.
const reportClockName = "the Go monotonic clock (clock_gettime, nanoseconds)"

// reportClock is the clock the report times frames with.
func reportClock() func() time.Duration {
	t0 := time.Now()
	return func() time.Duration { return time.Since(t0) }
}
