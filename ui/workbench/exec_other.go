//go:build !windows

package workbench

import "os/exec"

func hideWindow(*exec.Cmd) {}
