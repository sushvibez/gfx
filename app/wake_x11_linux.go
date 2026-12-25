//go:build linux && !android

package app

import (
	"sync"
	"syscall"
	"time"
)

// waker is the pipe Wake writes to and WaitEvent watches beside the X
// connection. Windows on one connection share it, as they share its one
// event wait.
type waker struct {
	mu   sync.Mutex
	r, w int // -1 when there is none
}

func newWaker() *waker {
	var p [2]int
	if err := syscall.Pipe2(p[:], syscall.O_NONBLOCK|syscall.O_CLOEXEC); err != nil {
		return &waker{r: -1, w: -1} // the wait is then bounded by its time alone
	}
	return &waker{r: p[0], w: p[1]}
}

// Wake ends the WaitEvent the window's frame loop is in, or the next one
// when it is not in one, so that the loop looks at once at what another
// goroutine left for it. It is the one Window method any goroutine may
// call, at any time: after Destroy, and on a nil Window (a program drawing
// without one), it does nothing.
func (w *Window) Wake() {
	if w != nil {
		w.waker.wake()
	}
}

func (k *waker) wake() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.w >= 0 {
		// A full pipe refuses the byte, and has wake-ups enough in it.
		_, _ = syscall.Write(k.w, []byte{0})
	}
}

func (k *waker) stop() {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.r >= 0 {
		syscall.Close(k.r)
		syscall.Close(k.w)
	}
	k.r, k.w = -1, -1
}

// wait blocks until fd can be read, a wake-up comes or d has passed.
func (k *waker) wait(fd int, d time.Duration) {
	var set syscall.FdSet
	limit := 64 * len(set.Bits)
	if fd < 0 || fd >= limit {
		time.Sleep(4 * time.Millisecond) // can't select: degrade to a short poll
		return
	}
	watch := func(fd int) { set.Bits[fd/64] |= 1 << (uint(fd) % 64) }
	watch(fd)
	top := fd
	pipe := k != nil && k.r >= 0 && k.r < limit
	if pipe {
		watch(k.r)
		top = max(top, k.r)
	}
	tv := syscall.NsecToTimeval(d.Nanoseconds())
	if n, _ := syscall.Select(top+1, &set, nil, nil, &tv); n > 0 && pipe && set.Bits[k.r/64]&(1<<(uint(k.r)%64)) != 0 {
		var buf [512]byte
		for { // every wake-up so far is answered by the frame that follows
			if n, _ := syscall.Read(k.r, buf[:]); n < len(buf) {
				break
			}
		}
	}
}
