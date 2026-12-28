// Package procs tells what the computer's programs use of its memory and
// processors, with the figures of the system's own monitor. All of them are
// read at once; a Meter compares two such readings. Nothing runs in between:
// a program that measures only while somebody looks costs nothing else.
//
// Windows and Linux. Elsewhere All returns ErrNone.
package procs

import (
	"errors"
	"runtime"
	"slices"
	"time"
)

var (
	// ErrNone: this system does not tell a program about others.
	ErrNone = errors.New("procs: not known on this system")
	// ErrGone: the process has ended. Its number may be another's by now.
	ErrGone = errors.New("procs: the process has ended")
)

// Process is a running program at one moment. The system gives the number of
// one that has ended to another, so Pid and Started together say which it is.
type Process struct {
	Pid, Parent int
	Started     time.Time
	Name        string // of its file, "go.exe"; Linux keeps 15 letters
	// Session is the number of its terminal session on Linux, which its
	// children keep when it ends. 0 on Windows.
	Session int
	// CPU is the processor time it has taken, over all its threads. Waited
	// is that of its children that have ended, on Linux only.
	CPU, Waited time.Duration
	// Memory is what it alone holds in RAM: "Memory" in the Windows Task
	// Manager. Committed adds what was moved out to disk, and on Windows what
	// it has reserved and not used yet (there "Commit size", or private bytes).
	Memory, Committed uint64
}

// Is reports whether both are the same process, maybe at different moments.
func (p Process) Is(q Process) bool { return p.Pid == q.Pid && p.Started.Equal(q.Started) }

// Machine is the computer's memory.
type Machine struct {
	Memory, Free uint64
	Processors   int
}

// Reading is all processes at one moment.
type Reading struct {
	At    time.Time
	Took  time.Duration // to read them
	List  []Process     // by Pid
	Since time.Duration // the time that the shares are about; 0: there are none yet

	shares map[int]float64
	kids   map[int][]int // indices in List, by the parent's Pid
}

// Meter reads the processes again and again. The zero value is ready. One
// goroutine at a time may use it.
type Meter struct{ last *Reading }

// Read reads them, with their share of the processors since the last call.
func (m *Meter) Read() (*Reading, error) {
	r, err := read()
	if err != nil {
		return nil, err
	}
	if m.last != nil {
		r.compare(m.last)
	}
	m.last = r
	return r, nil
}

// Forget drops the last reading: the next has no shares.
func (m *Meter) Forget() { m.last = nil }

// Read reads the processes once.
func Read() (*Reading, error) { return read() }

func read() (*Reading, error) {
	at := time.Now()
	list, err := all()
	if err != nil {
		return nil, err
	}
	return newReading(at, list), nil
}

func newReading(at time.Time, list []Process) *Reading {
	slices.SortFunc(list, func(a, b Process) int { return a.Pid - b.Pid })
	r := &Reading{At: at, List: list, kids: map[int][]int{}}
	for i, p := range list {
		r.kids[p.Parent] = append(r.kids[p.Parent], i)
	}
	r.Took = time.Since(at)
	return r
}

func (r *Reading) compare(was *Reading) {
	if r.Since = r.At.Sub(was.At); r.Since <= 0 {
		return
	}
	r.shares = make(map[int]float64, len(r.List))
	for _, p := range r.List {
		spent := time.Duration(0)
		if q, ok := was.Get(p.Pid); ok && q.Is(p) {
			spent = p.CPU - q.CPU
		} else if p.Started.After(was.At.Add(-time.Second)) {
			spent = p.CPU // it is new
		}
		r.shares[p.Pid] = Share(spent, r.Since)
	}
}

// Share is processor time as a part of what all processors have in a span:
// 1 is all of them.
func Share(spent, span time.Duration) float64 {
	if spent <= 0 || span <= 0 {
		return 0
	}
	return min(float64(spent)/float64(span)/float64(runtime.NumCPU()), 1)
}

// Get is the process with a number.
func (r *Reading) Get(pid int) (Process, bool) {
	i, ok := slices.BinarySearchFunc(r.List, pid, func(p Process, pid int) int { return p.Pid - pid })
	if !ok {
		return Process{}, false
	}
	return r.List[i], true
}

// Share is what a process has taken of all processors since the reading
// before: 1 is all of them.
func (r *Reading) Share(pid int) float64 { return r.shares[pid] }

// Children are the processes that one has started and that still run, the
// oldest first. The system keeps a parent's number after its end, so one that
// is older than its parent is somebody else's.
func (r *Reading) Children(p Process) []Process {
	var out []Process
	for _, i := range r.kids[p.Pid] {
		if c := r.List[i]; c.Pid != p.Pid && !c.Started.Before(p.Started) {
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(a, b Process) int { return a.Started.Compare(b.Started) })
	return out
}

// Under is a process with everything that it has started, directly or not:
// itself first, and each before its children. What a program left behind that
// has ended meanwhile can't be found that way.
func (r *Reading) Under(p Process) []Process {
	out, seen := []Process{p}, map[int]bool{p.Pid: true}
	for i := 0; i < len(out); i++ {
		for _, c := range r.Children(out[i]) {
			if !seen[c.Pid] {
				seen[c.Pid] = true
				out = append(out, c)
			}
		}
	}
	return out
}

// Args are the words a process was started with, its own name first. They can
// hold passwords.
func Args(p Process) ([]string, error) { return args(p) }

// End ends a process at once, with no chance to save anything, and returns
// ErrGone when it is not that one any more. What it has started goes on.
func End(p Process) error {
	if p.Pid <= 0 || p.Started.IsZero() {
		return ErrGone
	}
	return end(p)
}

// Computer is this computer's memory and processors.
func Computer() (Machine, error) {
	m, err := machine()
	m.Processors = runtime.NumCPU()
	return m, err
}
