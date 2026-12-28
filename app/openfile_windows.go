package app

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var procAssocIsDangerous = syscall.NewLazyDLL("shlwapi.dll").NewProc("AssocIsDangerous")

func systemRuns(_, ext string) bool {
	p, err := syscall.UTF16PtrFromString(ext)
	if err != nil {
		return true
	}
	if ext == "" || procAssocIsDangerous.Find() != nil {
		return false
	}
	r, _, _ := procAssocIsDangerous.Call(uintptr(unsafe.Pointer(p)))
	return uint32(r) != 0
}

func openFile(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	const noProgram = 31 // SE_ERR_NOASSOC
	r, err := shellExecute("open", path)
	if r == noProgram {
		r, err = shellExecute("openas", path) // "How do you want to open this file?"
	}
	if r <= 32 {
		return err
	}
	return nil
}

// shellPatience is how long a caller waits for the shell to say how a start
// went. It may load what other programs have added to it, or ask a server or
// a sync client for the file; a window would hang for as long.
const shellPatience = 2 * time.Second

// shellExecute is ShellExecuteW, whose result is above 32 on success, or
// when it is not known in time.
func shellExecute(verb, what string) (uintptr, error) {
	v, err := syscall.UTF16PtrFromString(verb)
	if err != nil {
		return 0, err
	}
	w, err := syscall.UTF16PtrFromString(what)
	if err != nil {
		return 0, err
	}
	return inTime(shellPatience, func() (uintptr, error) {
		defer shellThread()()
		r, _, e := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(w)), 0, 0, 1 /*SW_SHOWNORMAL*/)
		return r, e
	})
}

// inTime is what start gives, or 33, a success, if that takes longer.
func inTime(limit time.Duration, start func() (uintptr, error)) (uintptr, error) {
	type result struct {
		r   uintptr
		err error
	}
	done := make(chan result, 1)
	go func() {
		r, err := start()
		done <- result{r, err}
	}()
	select {
	case x := <-done:
		return x.r, x.err
	case <-time.After(limit):
		return 33, nil
	}
}

func showFile(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if strings.ContainsAny(path, "\"\x00") {
		return fmt.Errorf("app: %q is no file name", path)
	}
	c := exec.Command("explorer.exe")
	// Explorer reads its command line itself: the quotes belong round the path.
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	return startAndForget(c)
}
