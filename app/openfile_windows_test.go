package app

import (
	"errors"
	"testing"
	"time"
)

// A shell that takes its time does not hold the window up.
func TestShellInTime(t *testing.T) {
	no := errors.New("no")
	if r, err := inTime(time.Minute, func() (uintptr, error) { return 5, no }); r != 5 || err != no {
		t.Errorf("%d, %v", r, err)
	}
	end := make(chan struct{})
	defer close(end)
	if r, err := inTime(20*time.Millisecond, func() (uintptr, error) { <-end; return 5, no }); r != 33 || err != nil {
		t.Errorf("in time: %d, %v", r, err)
	}
}
