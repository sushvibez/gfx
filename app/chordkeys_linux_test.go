//go:build linux && !android

package app

import "testing"

func TestX11CtrlRunes(t *testing.T) {
	for keysym, want := range map[uintptr]rune{
		'a': 'a', 'A': 'a', '1': '1', '[': '[', '_': '_', ' ': ' ',
		0xFFE3: 0, // Control itself
		0xE9:   0, // é: Latin-1 stays out of shortcuts
	} {
		if got := ctrlRune(keysym); got != want {
			t.Errorf("keysym %#x: %q, want %q", keysym, got, want)
		}
	}
}
