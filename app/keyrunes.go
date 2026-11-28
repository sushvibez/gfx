package app

import "slices"

// pressRunes makes a printable key's release carry the rune its press
// produced. What a key types depends on the modifiers at the moment it is
// read: Shift+1 types '!' on a US layout, but by the time the key comes up
// the platform reports it as '1' (Win32's WM_KEYUP carries the virtual
// key; X11 and the DOM look the key up again with the current Shift
// state). A held-key map keyed by rune would then never see '!' let go.
// Every backend records the rune per physical key code (Win32 virtual
// key, X11 keycode, DOM KeyboardEvent.code) and reports the release with
// it, so KeyEvent's contract holds everywhere: a release carries the same
// Rune as the press it ends, and a Down of a key already down is marked
// Repeat.
type pressRunes[K comparable] struct {
	byCode map[K]rune
	keys   map[Key]bool // named keys (KeyEnter, KeyLeft, ...) held down
	// Win32 only: the key of the WM_KEYDOWN whose WM_CHAR comes next.
	pending    K
	hasPending bool
}

// press records that the key with code typed r and reports whether the
// key was already down: an auto-repeat. A repeat keeps the rune of the
// first press, which is what the release reports, even when the repeat
// types something else (Shift let go while 1 is held: '!' then '1's).
func (p *pressRunes[K]) press(code K, r rune) (repeat bool) {
	if _, held := p.byCode[code]; held {
		return true
	}
	if p.byCode == nil {
		p.byCode = map[K]rune{}
	}
	p.byCode[code] = r
	return false
}

// release returns the rune the key's press typed and forgets it, or
// fallback when no press was recorded (the press went to another window,
// or the key types nothing).
func (p *pressRunes[K]) release(code K, fallback rune) rune {
	if p.hasPending && p.pending == code {
		// The key came up without typing (a dead key, a key the layout
		// leaves empty): text that arrives later is not its.
		var zero K
		p.pending, p.hasPending = zero, false
	}
	if r, ok := p.byCode[code]; ok {
		delete(p.byCode, code)
		return r
	}
	return fallback
}

// pressKey and releaseKey track the named keys that are down, so cancel
// can release them too.
func (p *pressRunes[K]) pressKey(k Key) {
	if p.keys == nil {
		p.keys = map[Key]bool{}
	}
	p.keys[k] = true
}

func (p *pressRunes[K]) releaseKey(k Key) { delete(p.keys, k) }

// cancel ends every held key on focus loss: it returns one release per
// key still down (named keys first, in Key order, then runes in rune
// order, so the stream is deterministic) and forgets them all. Backends
// append these to the window's key events where the focus loss happens,
// so a consumer that samples only after focus has come back still sees
// each key let go, in order with the events around it, rather than a key
// held forever whose real release went to another window.
func (p *pressRunes[K]) cancel() []KeyEvent {
	var out []KeyEvent
	for k := Key(1); len(p.keys) > 0 && k <= KeyF12; k++ {
		if p.keys[k] {
			out = append(out, KeyEvent{Key: k})
		}
	}
	var runes []rune
	for _, r := range p.byCode {
		runes = append(runes, r)
	}
	slices.Sort(runes)
	runes = slices.Compact(runes)
	for _, r := range runes {
		out = append(out, KeyEvent{Rune: r})
	}
	clear(p.keys)
	p.reset()
	return out
}

// reset forgets every held key: on focus loss, whose releases go to
// another window. A key still held when focus returns then reads as a
// fresh press on its next Down, rather than as a repeat of a press this
// window no longer tracks.
func (p *pressRunes[K]) reset() {
	clear(p.byCode)
	var zero K
	p.pending, p.hasPending = zero, false
}

// keyDown notes a key press whose rune arrives in a separate message
// (Win32 WM_KEYDOWN, then WM_CHAR).
func (p *pressRunes[K]) keyDown(code K) { p.pending, p.hasPending = code, true }

// char attributes a typed rune to the last keyDown, once, and reports
// whether it is an auto-repeat. Text with no keyDown before it (an IME
// commit, a paste) is attributed to no key and is never a repeat.
func (p *pressRunes[K]) char(r rune) (repeat bool) {
	if !p.hasPending {
		return false
	}
	code := p.pending
	var zero K
	p.pending, p.hasPending = zero, false
	return p.press(code, r)
}
