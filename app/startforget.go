//go:build windows || (linux && !android)

package app

import "os/exec"

// startAndForget starts a program and collects it when it ends.
func startAndForget(c *exec.Cmd) error {
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}
