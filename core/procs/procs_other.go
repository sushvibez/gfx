//go:build !windows && !linux

package procs

func all() ([]Process, error)        { return nil, ErrNone }
func args(Process) ([]string, error) { return nil, ErrNone }
func end(Process) error              { return ErrNone }
func machine() (Machine, error)      { return Machine{}, ErrNone }
