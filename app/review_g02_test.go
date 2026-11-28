package app

import "testing"

func TestReviewG02RepeatAfterModifierChangeKeepsReleaseIdentity(t *testing.T) {
	var pressed pressRunes[uint32]
	const code = 10
	pressed.press(code, '!')
	// The numeric key stays down when Shift is released, so its next
	// repeat may be translated as '1' by the window backend.
	pressed.press(code, '1')
	if got := pressed.release(code, '1'); got != '!' {
		t.Fatalf("release after a modifier-changing repeat = %q, want original press rune '!'", got)
	}
}

func TestReviewG02UntranslatedWinKeyReleaseClearsPendingRune(t *testing.T) {
	var pressed pressRunes[uintptr]
	const deadKey = 0xDE
	pressed.keyDown(deadKey)
	if got := pressed.release(deadKey, 0); got != 0 {
		t.Fatalf("key released without a character: got %q, want none", got)
	}
	// A later text message without a matching keydown must not be
	// attributed to the physical key that already came up.
	pressed.char('é')
	if got := pressed.release(deadKey, 0); got != 0 {
		t.Fatalf("unmatched text registered against a released key: got %q, want none", got)
	}
}

func TestReviewG02FocusResetClearsEveryPhysicalKey(t *testing.T) {
	var pressed pressRunes[uint32]
	pressed.press(10, '!')
	pressed.press(11, 'w')
	pressed.keyDown(12)

	// The releases of all three physical codes can go to another window.
	pressed.reset()
	if got := pressed.release(10, '1'); got != '1' {
		t.Errorf("post-reset unmatched release = %q, want the fallback '1'", got)
	}
	if pressed.press(11, 'W') {
		t.Error("fresh press of a second code was marked as repeat after reset")
	}
	if got := pressed.release(11, 'w'); got != 'W' {
		t.Errorf("fresh press did not establish its own release identity: %q", got)
	}
	pressed.char('q')
	if got := pressed.release(12, 0); got != 0 {
		t.Errorf("unmatched character claimed a code from before focus loss: %q", got)
	}
}
