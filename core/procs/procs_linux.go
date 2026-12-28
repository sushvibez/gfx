package procs

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// tick is what /proc counts processor time and starts in: USER_HZ is 100 on
// every architecture that Go runs on.
const tick = 10 * time.Millisecond

const (
	pidfdOpen = 434 // the same number everywhere
	pidfdSend = 424
)

// bootTime is when the system was started.
var bootTime = sync.OnceValues(func() (time.Time, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, err
	}
	_, rest, _ := strings.Cut(string(b), "\nbtime ")
	line, _, _ := strings.Cut(rest, "\n")
	sec, err := strconv.ParseInt(line, 10, 64)
	return time.Unix(sec, 0), err
})

func all() ([]Process, error) {
	d, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	names, err := d.Readdirnames(-1)
	d.Close()
	if err != nil {
		return nil, err
	}
	var out []Process
	for _, n := range names {
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		if p, err := one(pid); err == nil { // else it has just ended
			out = append(out, p)
		}
	}
	return out, nil
}

// one reads a process. One that has ended and that nobody has waited for is
// gone too.
func one(pid int) (Process, error) {
	boot, err := bootTime()
	if err != nil {
		return Process{}, err
	}
	dir := "/proc/" + strconv.Itoa(pid)
	b, err := os.ReadFile(dir + "/stat")
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			err = ErrGone
		}
		return Process{}, err
	}
	p, state, ok := parseStat(b, boot)
	if !ok || state == 'Z' || state == 'X' {
		return Process{}, ErrGone
	}
	p.Pid = pid
	if b, err = os.ReadFile(dir + "/status"); err == nil {
		p.Memory = field(b, "RssAnon:")
		p.Committed = p.Memory + field(b, "VmSwap:")
	}
	return p, nil
}

// parseStat reads /proc/N/stat. The name is in brackets and can hold
// anything; the fields after it count from the last bracket.
func parseStat(b []byte, boot time.Time) (p Process, state byte, ok bool) {
	i, j := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if i < 0 || j < i {
		return p, 0, false
	}
	f := strings.Fields(string(b[j+1:]))
	if len(f) < 20 {
		return p, 0, false
	}
	num := func(k int) int64 { n, _ := strconv.ParseInt(f[k], 10, 64); return n } // field k+3 of the manual
	p.Name = string(b[i+1 : j])
	p.Parent, p.Session = int(num(1)), int(num(3))
	p.CPU = time.Duration(num(11)+num(12)) * tick
	p.Waited = time.Duration(num(13)+num(14)) * tick
	p.Started = boot.Add(time.Duration(num(19)) * tick)
	return p, f[0][0], true
}

// field is a line of /proc/N/status or /proc/meminfo, in kB there.
func field(b []byte, name string) uint64 {
	i := bytes.Index(b, []byte("\n"+name))
	if i < 0 {
		if !bytes.HasPrefix(b, []byte(name)) {
			return 0
		}
		i = -1
	}
	line, _, _ := bytes.Cut(b[i+1+len(name):], []byte("\n"))
	f := bytes.Fields(line)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseUint(string(f[0]), 10, 64)
	return n << 10
}

func args(p Process) ([]string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(p.Pid) + "/cmdline")
	if err != nil {
		return nil, err
	}
	if q, err := one(p.Pid); err != nil || !q.Is(p) {
		return nil, ErrGone
	}
	if len(b) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00"), nil
}

// end holds on to the process before it looks which one it is, so that its
// number can't become another's in between.
func end(p Process) error {
	fd, _, e := syscall.Syscall(pidfdOpen, uintptr(p.Pid), 0, 0)
	held := e == 0
	if held {
		defer syscall.Close(int(fd))
	} else if e == syscall.ESRCH {
		return ErrGone
	} else if e != syscall.ENOSYS { // Linux before 5.3
		return e
	}
	q, err := one(p.Pid)
	if err != nil {
		return err
	}
	if !q.Is(p) {
		return ErrGone
	}
	if held {
		if _, _, e = syscall.Syscall6(pidfdSend, fd, uintptr(syscall.SIGKILL), 0, 0, 0, 0); e != 0 {
			err = e
		}
	} else {
		err = syscall.Kill(p.Pid, syscall.SIGKILL)
	}
	if errors.Is(err, syscall.ESRCH) {
		return ErrGone
	}
	return err
}

func machine() (Machine, error) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return Machine{}, err
	}
	return Machine{Memory: field(b, "MemTotal:"), Free: field(b, "MemAvailable:")}, nil
}
