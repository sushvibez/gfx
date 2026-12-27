//go:build linux && !android

package app

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// systemRuns: a file with the permission to run that is a program or names
// its interpreter. The permission alone says little, since some mounts give it
// to every file.
func systemRuns(path, _ string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0o111 == 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return true
	}
	defer f.Close()
	var b [4]byte
	n, _ := f.Read(b[:])
	head := string(b[:n])
	return strings.HasPrefix(head, "#!") || head == "\x7fELF"
}

func openFile(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	return startAndForget(exec.Command("xdg-open", path))
}

func showFile(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// The file managers' common interface selects the file; without one that
	// has it, the folder opens. dbus-send splits its arrays at commas.
	at := strings.ReplaceAll((&url.URL{Scheme: "file", Path: path}).String(), ",", "%2C")
	c := exec.Command("dbus-send", "--session", "--print-reply", "--reply-timeout=2000", "--dest=org.freedesktop.FileManager1",
		"--type=method_call", "/org/freedesktop/FileManager1", "org.freedesktop.FileManager1.ShowItems", "array:string:"+at, "string:")
	if err := c.Start(); err != nil {
		return startAndForget(exec.Command("xdg-open", filepath.Dir(path)))
	}
	go func() {
		if c.Wait() != nil {
			_ = startAndForget(exec.Command("xdg-open", filepath.Dir(path)))
		}
	}()
	return nil
}
