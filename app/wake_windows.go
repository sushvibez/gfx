package app

import "sync"

const wmNull = 0x0000

// waker is what Wake needs of a window, apart from the rest of its state,
// which belongs to the event-loop goroutine.
type waker struct {
	mu   sync.Mutex
	hwnd uintptr // 0 once the window is destroyed
	sent bool    // a message is on its way: another would say nothing new
}

// Wake ends the WaitEvent the window's frame loop is in, or the next one
// when it is not in one, so that the loop looks at once at what another
// goroutine left for it. It is the one Window method any goroutine may
// call, at any time: after Destroy, and on a nil Window (a program drawing
// without one), it does nothing.
func (w *Window) Wake() {
	if w == nil || w.waker == nil {
		return
	}
	k := w.waker
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.hwnd != 0 && !k.sent {
		k.sent = postMessageW(k.hwnd, wmNull, 0, 0) != 0
	}
}

// taken notes that the queue has been emptied: a Wake from here on sends
// another message. It goes by that and not by the message arriving, because
// one message taken by other code that looks through the queue would then
// end all wake-ups.
func (k *waker) taken() {
	if k != nil {
		k.mu.Lock()
		k.sent = false
		k.mu.Unlock()
	}
}

// stop makes Wake a no-op, before the handle goes: Windows reuses them.
func (k *waker) stop() {
	if k != nil {
		k.mu.Lock()
		k.hwnd = 0
		k.mu.Unlock()
	}
}
