package app

// pressRunes makes a printable key's release carry the rune its press
// produced. What a key types depends on the modifiers at the moment it is
// read: Shift+1 types '!' on a US layout, but by the time the key comes up
// the platform reports it as '1' (Win32's WM_KEYUP carries the virtual
// key; X11 and the DOM look the key up again with the current Shift
// state). A held-key map keyed by rune would then never see '!' let go.
// Every backend records the rune per physical key code (Win32 virtual
// key, X11 keycode, DOM KeyboardEvent.code) and reports the release with
// it, so KeyEvent's contract holds everywhere: a release carries the same
// Rune as the press it ends.
type pressRunes[K comparable] struct {
	byCode map[K]rune
	// Win32 only: the key of the WM_KEYDOWN whose WM_CHAR comes next.
	pending    K
	hasPending bool
}

// press records that the key with code typed r.
func (p *pressRunes[K]) press(code K, r rune) {
	if p.byCode == nil {
		p.byCode = map[K]rune{}
	}
	p.byCode[code] = r
}

// release returns the rune the key's press typed and forgets it, or
// fallback when no press was recorded (the press went to another window,
// or the key types nothing).
func (p *pressRunes[K]) release(code K, fallback rune) rune {
	if r, ok := p.byCode[code]; ok {
		delete(p.byCode, code)
		return r
	}
	return fallback
}

// keyDown notes a key press whose rune arrives in a separate message
// (Win32 WM_KEYDOWN, then WM_CHAR).
func (p *pressRunes[K]) keyDown(code K) { p.pending, p.hasPending = code, true }

// char attributes a typed rune to the last keyDown, once.
func (p *pressRunes[K]) char(r rune) {
	if p.hasPending {
		p.press(p.pending, r)
		var zero K
		p.pending, p.hasPending = zero, false
	}
}
