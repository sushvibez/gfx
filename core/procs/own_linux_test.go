package procs

import (
	"fmt"
	"os"
	"testing"
	"time"
)

type own struct {
	memory, committed uint64
	cpu               time.Duration
}

// systemsOwn asks for one process, with the calls made for that: the map of
// its memory, and the scheduler's own count of nanoseconds, a thread each.
func systemsOwn(t *testing.T, pid int) (o own) {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
	if err != nil {
		t.Skip("this Linux does not add up a program's memory: ", err)
	}
	o.memory = field(b, "Anonymous:")
	o.committed = o.memory + field(b, "Swap:")
	threads, err := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range threads {
		var ns int64
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/task/%s/schedstat", pid, x.Name()))
		if err != nil {
			t.Skip("this Linux does not count the processor time in detail: ", err)
		}
		fmt.Sscan(string(b), &ns)
		o.cpu += time.Duration(ns)
	}
	return o
}
