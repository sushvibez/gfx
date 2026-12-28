package shell

import (
	"bytes"
	"testing"
	"time"
)

func quickWatch() (*stallWatch, chan Stall) {
	c := make(chan Stall, 10)
	w := newStallWatch(func(s Stall) { c <- s })
	w.after, w.again, w.sure = 60*time.Millisecond, 160*time.Millisecond, 20*time.Millisecond
	return w, c
}

func next(t *testing.T, c chan Stall) Stall {
	t.Helper()
	select {
	case s := <-c:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was told")
		return Stall{}
	}
}

//go:noinline
func theCulprit(d time.Duration) { time.Sleep(d) }

func TestStall(t *testing.T) {
	w, c := quickWatch()
	w.begin()
	theCulprit(400 * time.Millisecond)
	w.begin()
	defer w.rest()
	for i := range 2 {
		s := next(t, c)
		first, _, _ := bytes.Cut(s.Stacks, []byte("\n\n"))
		if s.Over || s.For < 60*time.Millisecond || !bytes.Contains(first, []byte("theCulprit")) {
			t.Fatalf("%d: %v over %v, first stack:\n%s", i, s.For, s.Over, first)
		}
	}
	if s := next(t, c); !s.Over || s.For < 400*time.Millisecond || s.Stacks != nil {
		t.Fatalf("the end: %v over %v", s.For, s.Over)
	}
}

// A loop that rests, and one that goes round, are left alone.
func TestNoStall(t *testing.T) {
	w, c := quickWatch()
	w.begin()
	w.rest()
	time.Sleep(200 * time.Millisecond)
	for range 20 {
		w.begin()
		time.Sleep(10 * time.Millisecond)
	}
	w.rest()
	time.Sleep(150 * time.Millisecond)
	select {
	case s := <-c:
		t.Fatalf("told of %v, over %v:\n%s", s.For, s.Over, s.Stacks)
	default:
	}
	var none *stallWatch // nobody wants to know
	none.begin()
	none.rest()
}

func TestLoopFirst(t *testing.T) {
	const a, b, c = "goroutine 7 [running]:\na()", "goroutine 1 [sleep]:\nb()", "goroutine 12 [select]:\nc()"
	loop := firstWords([]byte("goroutine 1 [running]:\n"))
	for in, want := range map[string]string{
		a + "\n\n" + b + "\n\n" + c: b + "\n\n" + a + "\n\n" + c,
		a + "\n\n" + c + "\n\n" + b: b + "\n\n" + a + "\n\n" + c,
		b + "\n\n" + c:              b + "\n\n" + c,
		a + "\n\n" + c:              a + "\n\n" + c,
	} {
		if got := string(loopFirst([]byte(in), loop)); got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	}
}
