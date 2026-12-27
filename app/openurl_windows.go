package app

import "syscall"

var procShellExecuteW = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")

// OpenURL opens url in the system's browser.
func OpenURL(url string) error {
	if r, err := shellExecute("open", url); r <= 32 {
		return err
	}
	return nil
}
