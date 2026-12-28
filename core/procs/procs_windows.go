package procs

import (
	"errors"
	"fmt"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	ntdll    = syscall.NewLazyDLL("ntdll.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	querySystem   = ntdll.NewProc("NtQuerySystemInformation")
	queryProcess  = ntdll.NewProc("NtQueryInformationProcess")
	memoryStatus  = kernel32.NewProc("GlobalMemoryStatusEx")
	commandToArgv = shell32.NewProc("CommandLineToArgvW")
)

const (
	processInformation     = 5          // SystemProcessInformation
	commandLineInformation = 60         // ProcessCommandLineInformation
	lengthMismatch         = 0xC0000004 // STATUS_INFO_LENGTH_MISMATCH

	queryLimited = 0x1000 // PROCESS_QUERY_LIMITED_INFORMATION
	terminate    = 0x0001

	errInvalidParameter = syscall.Errno(87)
)

type unicodeString struct {
	length, most uint16 // in bytes
	text         *uint16
}

// systemProcess is SYSTEM_PROCESS_INFORMATION, as far as it is read here. The
// private working set is there since Windows 7.
type systemProcess struct {
	next, threads          uint32
	privateWorking         int64
	hardFaults, mostThread uint32
	cycles                 uint64
	created, user, kernel  int64 // in 100 ns; created since 1601
	name                   unicodeString
	priority               int32
	pid, parent            uintptr
	handles, session       uint32
	key                    uintptr
	peakVirtual, virtual   uintptr
	faults                 uint32
	peakWorking, working   uintptr
	quotas                 [4]uintptr
	pagefile, peakPagefile uintptr
	private                uintptr
}

// all asks once for everything: no process has to be opened, and those of
// other users are there too.
func all() ([]Process, error) {
	size := uint32(512 << 10)
	for range 8 {
		buf := make([]uint64, size/8)
		var need uint32
		status, _, _ := querySystem.Call(processInformation, uintptr(unsafe.Pointer(&buf[0])), uintptr(size), uintptr(unsafe.Pointer(&need)))
		if status == lengthMismatch {
			size = (max(need, size) + 128<<10) &^ 7 // more may start meanwhile
			continue
		}
		if status != 0 {
			return nil, fmt.Errorf("procs: the processes can't be read: %#x", status)
		}
		return parse(buf), nil
	}
	return nil, errors.New("procs: the processes can't be read: there are ever more")
}

func parse(buf []uint64) []Process {
	var out []Process
	for at := unsafe.Pointer(&buf[0]); ; {
		x := (*systemProcess)(at)
		if x.pid != 0 { // the idle process
			ft := syscall.Filetime{LowDateTime: uint32(x.created), HighDateTime: uint32(x.created >> 32)}
			p := Process{Pid: int(x.pid), Parent: int(x.parent), Started: time.Unix(0, ft.Nanoseconds()),
				CPU: time.Duration(x.user+x.kernel) * 100, Memory: uint64(x.privateWorking), Committed: uint64(x.private)}
			if n := x.name.length / 2; n > 0 && x.name.text != nil {
				p.Name = string(utf16.Decode(unsafe.Slice(x.name.text, n)))
			}
			out = append(out, p)
		}
		if x.next == 0 {
			return out
		}
		at = unsafe.Add(at, x.next)
	}
}

// open opens a process if it is still the one that was meant.
func open(p Process, access uint32) (syscall.Handle, error) {
	h, err := syscall.OpenProcess(access|queryLimited, false, uint32(p.Pid))
	if err != nil {
		if errors.Is(err, errInvalidParameter) {
			return 0, ErrGone
		}
		return 0, err
	}
	var created, exited, kernel, user syscall.Filetime
	if err = syscall.GetProcessTimes(h, &created, &exited, &kernel, &user); err == nil && !time.Unix(0, created.Nanoseconds()).Equal(p.Started) {
		err = ErrGone
	}
	if err != nil {
		syscall.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

func end(p Process) error {
	h, err := open(p, terminate|syscall.SYNCHRONIZE)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	if err := syscall.TerminateProcess(h, 1); err != nil {
		if s, _ := syscall.WaitForSingleObject(h, 0); s == syscall.WAIT_OBJECT_0 {
			return ErrGone // it has ended by itself
		}
		return err
	}
	return nil
}

func args(p Process) ([]string, error) {
	h, err := open(p, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint64, 512)
	for range 3 {
		var need uint32
		status, _, _ := queryProcess.Call(uintptr(h), commandLineInformation, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&need)))
		if status == lengthMismatch && int(need) > len(buf)*8 {
			buf = make([]uint64, need/8+1)
			continue
		}
		if status != 0 {
			return nil, fmt.Errorf("procs: the command of process %d can't be read: %#x", p.Pid, status)
		}
		s := (*unicodeString)(unsafe.Pointer(&buf[0]))
		if s.length == 0 || s.text == nil {
			return nil, nil
		}
		line := append(utf16.Encode(utf16.Decode(unsafe.Slice(s.text, s.length/2))), 0)
		return split(line)
	}
	return nil, fmt.Errorf("procs: the command of process %d can't be read", p.Pid)
}

// split is how Windows itself takes a command line apart.
func split(line []uint16) ([]string, error) {
	var n int32
	list, _, err := commandToArgv.Call(uintptr(unsafe.Pointer(&line[0])), uintptr(unsafe.Pointer(&n)))
	if list == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(list))
	var out []string
	for _, w := range unsafe.Slice(*(***uint16)(unsafe.Pointer(&list)), n) {
		k := 0
		for *(*uint16)(unsafe.Add(unsafe.Pointer(w), 2*k)) != 0 {
			k++
		}
		out = append(out, string(utf16.Decode(unsafe.Slice(w, k))))
	}
	return out, nil
}

func machine() (Machine, error) {
	var s struct {
		length, load                                                    uint32
		total, free, totalPage, freePage, totalVirtual, freeVirtual, ex uint64
	}
	s.length = uint32(unsafe.Sizeof(s))
	if ok, _, err := memoryStatus.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return Machine{}, err
	}
	return Machine{Memory: s.total, Free: s.free}, nil
}
