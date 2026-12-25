package app

import (
	"runtime"
	"sync"
	"testing"
	"time"
)

// A wake-up ends the wait it comes in, or the next one; many of them leave
// one message; and a window that is gone takes them quietly.
func TestWakeEndsTheWait(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, err := NewWindow(Options{Title: "gfx test", Width: 200, Height: 100, Hidden: true})
	if err != nil {
		t.Skip("no window here: ", err)
	}
	defer w.Destroy()
	child, err := w.NewChild(Options{Title: "gfx test child", Width: 100, Height: 50, Hidden: true})
	if err != nil {
		t.Fatal(err)
	}
	w.Poll()
	for i, target := range []*Window{w, w, child, child, w} {
		go func() {
			time.Sleep(20 * time.Millisecond)
			target.Wake()
		}()
		begun := time.Now()
		// Windows sends a new window messages of its own: wait past those.
		for !target.waker.isSent() && time.Since(begun) < 5*time.Second {
			w.Poll()
			w.WaitEvent(5 * time.Second)
		}
		if d := time.Since(begun); d > 3*time.Second {
			t.Fatalf("wake %d took %v", i, d)
		}
		w.Poll()
		if target.waker.isSent() {
			t.Fatalf("wake %d: Poll did not take the message", i)
		}
	}

	// Between Poll and WaitEvent: the wake-up is not lost.
	w.Wake()
	begun := time.Now()
	w.WaitEvent(3 * time.Second)
	if d := time.Since(begun); d > time.Second {
		t.Errorf("a wake-up before the wait was lost: it took %v", d)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 5000 { // past the 10,000 messages a queue holds
				w.Wake()
			}
		})
	}
	wg.Wait()
	var msg msgW
	n := 0
	for peekMessageW(&msg, w.hwnd, wmNull, wmNull, pmRemove) != 0 {
		n++
	}
	if n > 1 {
		t.Errorf("%d messages for one wait", n)
	}
	// That message was taken here, as others in the process may: after the
	// next Poll a wake-up sends one again.
	w.Poll()
	w.Wake()
	if peekMessageW(&msg, w.hwnd, wmNull, wmNull, pmRemove) == 0 {
		t.Error("one lost message and no wake-up comes through any more")
	}
	w.Poll()

	w.CloseChild(child)
	child.Wake()
	w.Destroy()
	w.Wake()
	(&Window{}).Wake()
	(*Window)(nil).Wake()
}

func (k *waker) isSent() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sent
}
