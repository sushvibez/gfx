package app

import (
	"syscall"
	"testing"
)

func TestReviewG02Win32FocusBlipReleasesShortcutRunes(t *testing.T) {
	savedKeyState := getKeyState
	t.Cleanup(func() { getKeyState = savedKeyState })
	getKeyState = func(vk int32) int16 {
		if vk == 0x11 { // VK_CONTROL
			return -0x8000
		}
		return 0
	}

	const hwnd = 1
	w := &Window{focused: true}
	windows[hwnd] = w
	t.Cleanup(func() { delete(windows, hwnd) })
	send := func(msg, vk uintptr) { syscall.SyscallN(wndProc(), hwnd, msg, vk, 0) }

	for _, shortcut := range []struct {
		vk   uintptr
		rune rune
	}{{'C', 'c'}, {'1', '1'}} {
		send(wmKeyDown, shortcut.vk)
		got := w.KeyEvents()
		if len(got) != 1 || !got[0].Down || !got[0].Ctrl || got[0].Rune != shortcut.rune {
			t.Fatalf("Ctrl+%c down events = %+v", shortcut.vk, got)
		}

		// The real key-up goes to the other window. The next poll can
		// observe focus restored without ever sampling focused=false.
		send(wmKillFocus, 0)
		send(wmSetFocus, 0)
		got = w.KeyEvents()
		if !w.Focused() || len(got) != 1 || got[0].Down || got[0].Repeat || got[0].Rune != shortcut.rune {
			t.Errorf("Ctrl+%c after refocus: focused=%v, events=%+v, want one release of %q", shortcut.vk, w.Focused(), got, shortcut.rune)
		}
	}
}

func TestReviewG02Win32FocusBlipReleasesMouseButton(t *testing.T) {
	const hwnd = 1
	w := &Window{focused: true}
	windows[hwnd] = w
	t.Cleanup(func() { delete(windows, hwnd) })
	send := func(msg uintptr) { syscall.SyscallN(wndProc(), hwnd, msg, 0, 0) }
	send(wmLButtonDown)
	got := w.MouseEvents()
	if len(got) != 1 || got[0].Kind != MouseDown || got[0].Button != 1 {
		t.Fatalf("primary down events = %+v", got)
	}

	// Focus returns before the next poll, and the real mouse-up is
	// delivered elsewhere.
	send(wmKillFocus)
	send(wmSetFocus)
	got = w.MouseEvents()
	// Round 6 reply: the end of a held button at focus loss is a
	// MouseCancel, not a MouseUp, so it cannot click what is under the
	// pointer (TestReviewG02WebBlurDoesNotClickControl).
	if !w.Focused() || len(got) != 1 || got[0].Kind != MouseCancel || got[0].Button != 1 {
		t.Errorf("after refocus: focused=%v, events=%+v, want the primary button cancelled", w.Focused(), got)
	}
}
