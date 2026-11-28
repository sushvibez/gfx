package app

import "testing"

// Win32 on a US layout: Shift+1 is WM_KEYDOWN(VK '1'), WM_CHAR('!'),
// WM_KEYUP(VK '1'). The release must report '!', not '1'.
func TestPressRunesWin32ShiftedDigit(t *testing.T) {
	var p pressRunes[uintptr]
	p.keyDown('1')
	p.char('!')
	if r := p.release('1', '1'); r != '!' {
		t.Fatalf("release = %q, want '!'", r)
	}
	// Recorded once: a second release (or one whose press went to another
	// window) falls back.
	if r := p.release('1', '1'); r != '1' {
		t.Fatalf("unrecorded release = %q, want the fallback '1'", r)
	}
	// A WM_CHAR with no WM_KEYDOWN before it (pasted, IME) claims nothing.
	p.char('x')
	if r := p.release('X', 0); r != 0 {
		t.Fatalf("stray WM_CHAR was attributed: %q", r)
	}
}

// Auto-repeat re-records the same rune; interleaved keys keep their own.
func TestPressRunesInterleaved(t *testing.T) {
	var p pressRunes[uint32]
	p.press(10, 'a')
	p.press(11, '!')
	p.press(10, 'a') // repeat
	if r := p.release(11, '1'); r != '!' {
		t.Fatalf("key 11 = %q", r)
	}
	if r := p.release(10, 'A'); r != 'a' {
		t.Fatalf("key 10 = %q", r)
	}
}

// Shift+1 held, Shift let go, the key repeats as '1': the repeats are
// flagged, the press keeps '!', and the release reports '!'.
func TestPressRunesRepeatKeepsFirstRune(t *testing.T) {
	var p pressRunes[uintptr]
	p.keyDown('1')
	if p.char('!') {
		t.Fatal("first press flagged as a repeat")
	}
	for i := 0; i < 3; i++ {
		p.keyDown('1')
		if !p.char('1') {
			t.Fatalf("repeat %d not flagged", i)
		}
	}
	if r := p.release('1', '1'); r != '!' {
		t.Fatalf("release = %q, want '!'", r)
	}
	p.keyDown('1')
	if p.char('1') {
		t.Fatal("a new press after the release flagged as a repeat")
	}
}

// W pressed here, focus lost, W released in another window, focus back,
// W pressed again: the second press is a fresh press, not a repeat, and
// a key still held through the focus change reads the same way.
func TestPressRunesFocusLossForgetsHeldKeys(t *testing.T) {
	var p pressRunes[uintptr]
	p.keyDown('W')
	if p.char('w') {
		t.Fatal("first press flagged as a repeat")
	}
	p.keyDown('Q') // a keyDown whose WM_CHAR never comes before focus is lost
	p.reset()      // WM_KILLFOCUS; W's WM_KEYUP goes elsewhere
	p.char('x')    // stray text after focus loss claims nothing
	if r := p.release('Q', 0); r != 0 {
		t.Fatalf("pending keyDown survived reset: %q", r)
	}
	p.keyDown('W')
	if p.char('w') {
		t.Fatal("press after refocus flagged as a repeat of a press the window no longer tracks")
	}
	if r := p.release('W', 0); r != 'w' {
		t.Fatalf("release = %q", r)
	}
}

// Focus loss ends every held key in the event stream: named keys in Key
// order, then press runes in rune order, each once, and forgets them.
func TestPressRunesCancelReleasesHeldKeys(t *testing.T) {
	var p pressRunes[uint32]
	p.pressKey(KeyLeft)
	p.pressKey(KeyEnter)
	p.pressKey(KeyTab)
	p.releaseKey(KeyTab)
	p.press(10, 'w')
	p.press(11, '!')
	p.press(12, 'w') // two physical keys typing the same rune: one release
	got := p.cancel()
	want := []KeyEvent{{Key: KeyLeft}, {Key: KeyEnter}, {Rune: '!'}, {Rune: 'w'}}
	if KeyLeft > KeyEnter {
		want[0], want[1] = want[1], want[0]
	}
	if len(got) != len(want) {
		t.Fatalf("cancel = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("cancel = %+v, want %+v", got, want)
		}
	}
	if again := p.cancel(); len(again) != 0 {
		t.Fatalf("second cancel = %+v, want nothing", again)
	}
	if p.press(10, 'w') {
		t.Fatal("press after cancel flagged as a repeat")
	}
}

func TestHeldButtonsCancel(t *testing.T) {
	var h heldButtons
	h.note(MouseEvent{Kind: MouseDown, Button: 1})
	h.note(MouseEvent{Kind: MouseDown, Button: 3})
	h.note(MouseEvent{Kind: MouseDown, Button: 2})
	h.note(MouseEvent{Kind: MouseUp, Button: 2})
	h.note(MouseEvent{Kind: MouseDown, Button: 9}) // out of range: ignored
	got := h.cancel()
	if len(got) != 2 || got[0] != (MouseEvent{Kind: MouseCancel, Button: 1}) || got[1] != (MouseEvent{Kind: MouseCancel, Button: 3}) {
		t.Fatalf("cancel = %+v", got)
	}
	if again := h.cancel(); len(again) != 0 {
		t.Fatalf("second cancel = %+v", again)
	}
}
