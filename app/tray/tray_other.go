//go:build !windows && (!linux || android)

package tray

func newSystem(*Icon, Options) (system, error) { return nil, ErrNone }

// AllowFront does nothing on this system.
func AllowFront(int) {}
