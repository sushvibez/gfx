package shell

import (
	"bytes"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// Stall is a stretch of time in which the frame loop did not come round: the
// window answers nobody meanwhile, and the system may call it hung.
type Stall struct {
	// For is how long the loop has stood still so far, or did when it is Over.
	For time.Duration
	// Over: the loop goes round again. There are no Stacks then.
	Over bool
	// Stacks are those of all goroutines, as a panic prints them: functions,
	// files and lines, and no data. The first is the frame loop's own.
	Stacks []byte
}

const (
	stallAfter  = 3 * time.Second
	stallAgain  = 10 * time.Second // the stacks once more: still the same place?
	stallSure   = 300 * time.Millisecond
	stallStacks = 512 << 10
)

// stallWatch tells of a frame loop that stands still. It is a timer that each
// round sets anew and that rests while the loop waits for events, so an idle
// window costs nothing.
type stallWatch struct {
	tell         func(Stall)
	after, again time.Duration
	sure         time.Duration

	round atomic.Uint64
	timer *time.Timer
	loop  []byte // "goroutine 1 ", the loop's own

	mu    sync.Mutex // guards what follows
	begun time.Time
	on    bool
	told  uint64 // the round that was told of, 0 for none
}

func newStallWatch(tell func(Stall)) *stallWatch {
	if tell == nil || runtime.GOOS == "js" {
		return nil
	}
	w := &stallWatch{tell: tell, after: stallAfter, again: stallAgain, sure: stallSure}
	w.timer = time.AfterFunc(time.Hour, w.look)
	w.timer.Stop()
	return w
}

// begin starts a round. The loop's goroutine calls it.
func (w *stallWatch) begin() { w.turn(true) }

// rest says that the loop waits for events, or has ended.
func (w *stallWatch) rest() { w.turn(false) }

func (w *stallWatch) turn(on bool) {
	if w == nil {
		return
	}
	if w.loop == nil {
		var b [64]byte
		w.loop = append([]byte(nil), firstWords(b[:runtime.Stack(b[:], false)])...)
	}
	now := time.Now()
	w.mu.Lock()
	was := w.round.Load()
	stood := time.Duration(0)
	if w.told == was && was != 0 {
		stood, w.told = now.Sub(w.begun), 0
	}
	w.round.Add(1)
	w.begun, w.on = now, on
	w.mu.Unlock()
	if on {
		w.timer.Reset(w.after)
	} else {
		w.timer.Stop()
	}
	if stood > 0 {
		go w.tell(Stall{For: stood, Over: true})
	}
}

// look runs when a round has taken too long.
func (w *stallWatch) look() {
	n := w.round.Load()
	// A computer that slept, or had no time for this program, goes on now.
	time.Sleep(w.sure)
	if s, ok := w.stands(n, true); ok {
		w.tell(s)
		time.Sleep(w.again - w.after)
		if s, ok := w.stands(n, false); ok {
			w.tell(s)
		}
	}
}

// firstWords is "goroutine 1 " of a stack's first line.
func firstWords(b []byte) []byte {
	if i := bytes.IndexByte(b, '['); i > 0 {
		return b[:i]
	}
	return nil
}

// loopFirst puts the goroutine that begins with loop before the others, which
// a log that is cut short may leave out.
func loopFirst(b, loop []byte) []byte {
	if len(loop) == 0 || bytes.HasPrefix(b, loop) {
		return b
	}
	i := bytes.Index(b, append([]byte("\n\n"), loop...))
	if i < 0 {
		return b
	}
	i += 2
	end := len(b)
	if j := bytes.Index(b[i:], []byte("\n\n")); j >= 0 {
		end = i + j
	}
	out := append(make([]byte, 0, len(b)+2), b[i:end]...)
	out = append(append(out, "\n\n"...), b[:i-2]...)
	return append(out, b[end:]...)
}

// stands takes the stacks if the loop is still in round n.
func (w *stallWatch) stands(n uint64, first bool) (Stall, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.round.Load() != n || !w.on {
		return Stall{}, false
	}
	if first {
		w.told = n
	}
	// The lock is held: the loop can't go on between the look and the stacks.
	b := make([]byte, stallStacks)
	b = b[:runtime.Stack(b, true)]
	return Stall{For: time.Since(w.begun), Stacks: loopFirst(b, w.loop)}, true
}
