//go:build linux && !android

package app

import (
	"os"
	"testing"
	"time"
)

// The wait of WaitEvent on a quiet connection (a pipe stands in for it): a
// wake-up ends it, one sent before it is not lost, and none is left over.
func TestWakeEndsTheWait(t *testing.T) {
	conn, other, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	defer other.Close()
	fd := int(conn.Fd())
	wait := func(k *waker, d time.Duration) time.Duration {
		// A signal can end a select early (the runtime sends its threads
		// SIGURG); the frame loop goes round then, and so does this.
		begun := time.Now()
		k.wait(fd, d)
		return time.Since(begun)
	}
	k := newWaker()
	w := &Window{waker: k}
	child := &Window{waker: k}
	for i, target := range []*Window{w, child, w} {
		go func() { time.Sleep(20 * time.Millisecond); target.Wake() }()
		if d := wait(k, 5*time.Second); d > 3*time.Second {
			t.Fatalf("wake %d took %v", i, d)
		}
		time.Sleep(30 * time.Millisecond) // it was a signal: let the wake-up come
		k.wait(fd, time.Millisecond)
	}
	for range 100000 { // more than a pipe holds
		w.Wake()
	}
	if d := wait(k, 5*time.Second); d > time.Second {
		t.Errorf("a wake-up before the wait was lost: it took %v", d)
	}
	quiet := false
	for range 200 { // what is left of the 100,000, and any signal
		if wait(k, 20*time.Millisecond) >= 20*time.Millisecond {
			quiet = true
			break
		}
	}
	if !quiet {
		t.Error("answered wake-ups keep ending the wait")
	}
	if _, err := other.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if d := wait(k, 5*time.Second); d > time.Second {
		t.Errorf("the connection itself no longer ends the wait: %v", d)
	}
	k.stop()
	w.Wake()
	(&Window{}).Wake()
	(*Window)(nil).Wake()
	(*waker)(nil).wait(fd, time.Millisecond)
}
