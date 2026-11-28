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
