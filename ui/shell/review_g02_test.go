//go:build linux || windows || js

package shell

import (
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestReviewG02ShellRepeatPreservesTextAndHeldRune(t *testing.T) {
	in := NewInput()
	in.DrainEvents([]app.KeyEvent{{Down: true, Rune: '!', Shift: true}}, nil)
	if !in.Rune('!') {
		t.Fatal("original rune is not held")
	}
	repeat := app.KeyEvent{Down: true, Rune: '1', Repeat: true}
	in.DrainEvents([]app.KeyEvent{repeat}, nil)
	if events := in.Events(); len(events) != 1 || events[0] != repeat {
		t.Fatalf("repeat was not preserved in raw events: %+v", events)
	}
	if !in.Rune('!') || in.Rune('1') {
		t.Fatalf("repeat changed held runes: original=%v repeat=%v", in.Rune('!'), in.Rune('1'))
	}
	in.DrainEvents([]app.KeyEvent{{Rune: '!'}}, nil)
	if in.Rune('!') || in.Rune('1') {
		t.Fatal("a rune is still held after release")
	}
}
