//go:build !android

package app

import (
	"slices"
	"testing"
)

func TestReviewG02X11FocusBlipOrdersKeyReleases(t *testing.T) {
	savedLookup := xLookupString
	t.Cleanup(func() { xLookupString = savedLookup })
	xLookupString = func(ev *xEvent, buf *byte, _ int32, keysym *uintptr, _ uintptr) int32 {
		if ev.keycode() == 36 {
			*keysym = 0xff0d // XK_Return
			return 0
		}
		*keysym, *buf = 'w', 'w'
		return 1
	}

	w := Window{focused: true, detectableRepeat: true}
	w.apply(keyEv(xKeyPress, 25, 1))
	w.apply(keyEv(xKeyPress, 36, 2))
	w.KeyEvents()

	w.apply(keyEv(xFocusOut, 0, 3))
	w.apply(keyEv(xFocusIn, 0, 4))
	w.apply(keyEv(xKeyPress, 25, 5))
	want := []KeyEvent{{Key: KeyEnter}, {Rune: 'w'}, {Down: true, Rune: 'w'}}
	if got := w.KeyEvents(); !w.Focused() || !slices.Equal(got, want) {
		t.Fatalf("focused=%v, events=%+v, want focused=true and events=%+v", w.Focused(), got, want)
	}
}
