package app

import (
	"syscall"
	"testing"
)

// Digit and symbol keys with Ctrl or Alt come with their character; what
// Windows itself makes of the key (AltGr text, Alt+number-pad codes, the
// system menu) is left alone.
func TestWin32ChordRunes(t *testing.T) {
	if err := loadWin32(); err != nil {
		t.Skip(err)
	}
	keyState, translate, define := getKeyState, toUnicode, defWindowProcW
	t.Cleanup(func() { getKeyState, toUnicode, defWindowProcW = keyState, translate, define })
	held := map[int32]bool{}
	getKeyState = func(vk int32) int16 {
		if held[vk] {
			return -0x8000
		}
		return 0
	}
	// A US layout, whatever this machine has; and a dead key.
	toUnicode = func(vk, _ uint32, state *byte, buf *uint16, _ int32, flags uint32) int32 {
		if flags != 4 {
			t.Errorf("flags %d would leave a dead key pending", flags)
		}
		shift := getKeyState(0x10) < 0
		pair, ok := map[uint32][2]uint16{0xDB: {'[', '{'}, 0xDC: {'\\', '|'}, 0xDD: {']', '}'},
			0xBF: {'/', '?'}, 0xBD: {'-', '_'}, 0xDE: {'^', '^'}}[vk]
		if !ok {
			return 0
		}
		*buf = pair[0]
		if shift {
			*buf = pair[1]
		}
		if vk == 0xDE {
			return -1
		}
		return 1
	}
	passed := 0
	defWindowProcW = func(uintptr, uintptr, uintptr, uintptr) uintptr { passed++; return 0 }

	const hwnd = 1
	w := &Window{focused: true}
	windows[hwnd] = w
	t.Cleanup(func() { delete(windows, hwnd) })
	send := func(msg, wparam uintptr) { syscall.SyscallN(wndProc(), hwnd, msg, wparam, 0) }

	const shift, ctrl, alt = 0x10, 0x11, 0x12
	for _, c := range []struct {
		vk   uintptr
		mods []int32
		want rune
	}{
		{'1', []int32{alt}, '1'},
		{'1', []int32{alt, shift}, '1'},
		{'1', []int32{ctrl}, '1'},
		{0xBF, []int32{alt}, '/'},
		{0xDB, []int32{ctrl}, '['},
		{0xDC, []int32{ctrl}, '\\'},
		{0xDD, []int32{ctrl}, ']'},
		{0xBF, []int32{ctrl}, '/'},
		{0xBD, []int32{ctrl, shift}, '_'},
		{0xDE, []int32{ctrl}, '^'},
		{'2', []int32{ctrl, alt}, 0},  // AltGr: its character comes in a WM_CHAR
		{0xDB, []int32{ctrl, alt}, 0}, // likewise
		{0x61, []int32{alt}, 0},       // number pad 1: a character code
		{' ', []int32{alt}, 0},        // the system menu
		{0xBF, nil, 0},                // typed: its character comes in a WM_CHAR
	} {
		clear(held)
		for _, m := range c.mods {
			held[m] = true
		}
		down, up := uintptr(wmKeyDown), uintptr(wmKeyUp)
		if held[alt] && !held[ctrl] {
			down, up = wmSysKeyDown, wmSysKeyUp
		}
		send(down, c.vk)
		got := w.KeyEvents()
		if c.want == 0 {
			if len(got) != 0 {
				t.Errorf("key %#x with %v: %+v, want nothing", c.vk, c.mods, got)
			}
			send(up, c.vk)
			w.KeyEvents()
			continue
		}
		if len(got) != 1 || !got[0].Down || got[0].Repeat || got[0].Rune != c.want ||
			got[0].Ctrl != held[ctrl] || got[0].Alt != held[alt] || got[0].Shift != held[shift] {
			t.Errorf("key %#x with %v: %+v, want %q", c.vk, c.mods, got, c.want)
			continue
		}
		send(down, c.vk)
		if got = w.KeyEvents(); len(got) != 1 || !got[0].Repeat {
			t.Errorf("key %#x held: %+v, want a repeat", c.vk, got)
		}
		clear(held) // the modifier goes up first
		send(up, c.vk)
		if got = w.KeyEvents(); len(got) != 1 || got[0].Down || got[0].Rune != c.want {
			t.Errorf("key %#x up: %+v, want the release of %q", c.vk, got, c.want)
		}
	}

	passed = 0
	send(wmSysChar, '1')
	if passed != 0 || len(w.KeyEvents()) != 0 {
		t.Error("Alt+1 went on to the menu bar, which beeps")
	}
	send(wmSysChar, ' ')
	if passed != 1 {
		t.Error("Alt+Space no longer reaches the system")
	}
	send(wmSysKeyDown, 0x73)
	if passed != 2 {
		t.Error("Alt+F4 no longer reaches the system")
	}

	// Alt by itself is KeyMenu, and the system menu does not open; as a part
	// of anything else it is not.
	w.KeyEvents()
	clear(held)
	held[alt] = true
	passed = 0
	tap := func(between func()) int {
		send(wmSysKeyDown, alt)
		between()
		send(wmSysKeyUp, alt)
		n := 0
		for _, k := range w.KeyEvents() {
			if k.Key == KeyMenu {
				n++
			}
		}
		return n
	}
	if n := tap(func() {}); n != 2 || passed != 1 {
		t.Errorf("Alt by itself: %d events of KeyMenu, want its press and release; %d messages went on, want its press", n, passed)
	}
	for what, between := range map[string]func(){
		"Alt+F4":          func() { send(wmSysKeyDown, 0x73); send(wmSysKeyUp, 0x73) },
		"Alt+Space":       func() { send(wmSysKeyDown, ' ') },
		"Alt with a drag": func() { send(wmLButtonDown, 1); send(wmLButtonUp, 0) },
		"Alt+Tab":         func() { send(wmKillFocus, 0) },
	} {
		if n := tap(between); n != 0 {
			t.Errorf("%s is KeyMenu too", what)
		}
	}
	held[ctrl] = true
	send(wmKeyDown, alt)
	send(wmKeyUp, alt)
	if got := w.KeyEvents(); len(got) != 0 {
		t.Errorf("AltGr by itself: %+v", got)
	}
}

// The layout of this machine, through the real ToUnicode: some symbol key
// gives a character, and asking leaves nothing behind.
func TestWin32ChordRuneRealLayout(t *testing.T) {
	if err := loadWin32(); err != nil {
		t.Skip(err)
	}
	n := 0
	for vk := uintptr(0xBA); vk <= 0xC0; vk++ {
		a, b := chordRune(vk, false, true, false), chordRune(vk, false, true, false)
		if a != b {
			t.Errorf("key %#x: %q, then %q", vk, a, b)
		}
		if a != 0 {
			n++
		}
	}
	if n == 0 {
		t.Error("no symbol key gives a character")
	}
}
