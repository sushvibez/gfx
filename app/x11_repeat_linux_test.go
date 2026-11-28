package app

import (
	"os"
	"testing"
	"unsafe"
)

// keyEv builds an XKeyEvent with the fields repeatPair reads: type (byte
// 0), time (byte 56) and keycode (byte 84).
func keyEv(kind int32, keycode uint32, time uint64) *xEvent {
	var e xEvent
	*(*int32)(unsafe.Pointer(&e.data[0])) = kind
	e.data[7] = time
	*(*uint32)(unsafe.Add(unsafe.Pointer(&e.data[10]), 4)) = keycode
	return &e
}

func TestX11RepeatPair(t *testing.T) {
	cases := []struct {
		name          string
		release, next *xEvent
		want          bool
	}{
		{"synthetic autorepeat", keyEv(xKeyRelease, 10, 500), keyEv(xKeyPress, 10, 500), true},
		{"genuine fast re-press", keyEv(xKeyRelease, 10, 500), keyEv(xKeyPress, 10, 501), false},
		{"another key pressed", keyEv(xKeyRelease, 10, 500), keyEv(xKeyPress, 11, 500), false},
		{"release then release", keyEv(xKeyRelease, 10, 500), keyEv(xKeyRelease, 10, 500), false},
		{"not a release", keyEv(xKeyPress, 10, 500), keyEv(xKeyPress, 10, 500), false},
	}
	for _, c := range cases {
		if got := repeatPair(c.release, c.next); got != c.want {
			t.Errorf("%s: repeatPair = %v, want %v", c.name, got, c.want)
		}
	}
	if e := keyEv(xKeyPress, 42, 7); e.keycode() != 42 || e.keyTime() != 7 || e.kind() != xKeyPress {
		t.Fatalf("field offsets: keycode %d time %d kind %d", e.keycode(), e.keyTime(), e.kind())
	}
}

// On a real server XKB detectable autorepeat is granted, so held keys
// repeat as presses alone and the Release/Press fallback is not needed.
func TestX11DetectableRepeatEnabled(t *testing.T) {
	if os.Getenv("DISPLAY") == "" {
		t.Skip("no X display")
	}
	w, err := NewWindow(Options{Title: "gfx repeat", Width: 64, Height: 64, Hidden: true})
	if err != nil {
		t.Fatalf("NewWindow: %v", err)
	}
	defer w.Destroy()
	if !w.detectableRepeat {
		t.Fatal("XkbSetDetectableAutoRepeat was not granted")
	}
}
