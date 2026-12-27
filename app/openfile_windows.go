package app

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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

// shellExecute is ShellExecuteW, whose result is above 32 on success.
func shellExecute(verb, what string) (uintptr, error) {
	v, err := syscall.UTF16PtrFromString(verb)
	if err != nil {
		return 0, err
	}
	w, err := syscall.UTF16PtrFromString(what)
	if err != nil {
		return 0, err
	}
	r, _, e := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(v)), uintptr(unsafe.Pointer(w)), 0, 0, 1 /*SW_SHOWNORMAL*/)
	return r, e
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
