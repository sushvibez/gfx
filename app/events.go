package app

// clipboardFallback is the in-process copy of the clipboard text. Every
// backend has OS clipboard integration (Win32, X11 selections, Android's
// ClipboardManager, the browser's clipboard API); SetClipboardText also
// stores the text here and ClipboardText returns it when the OS clipboard
// cannot be read, so copy and paste within the program keep working. On
// the web it is also where the paste event and the asynchronous readText
// leave the system's text (web_js.go).
var clipboardFallback string

// MouseKind classifies a mouse event.
type MouseKind int

const (
	MouseDown MouseKind = iota
	MouseUp
	MouseMove
	MouseScroll
	// MouseCancel ends a held button without releasing it: the window lost
	// focus while the button was down, and the real release went to
	// another window. Treat it as the end of a press that is not a click,
	// not a drop and not a release gesture (Button says which).
	MouseCancel
)

// MouseEvent is a pointer event in window pixel coordinates. For
// MouseScroll, ScrollY/ScrollX are in pixels with the DOM convention:
// positive ScrollY scrolls the content down (wheel pulled toward you),
// positive ScrollX scrolls it right (tilt wheel / horizontal gesture).
type MouseEvent struct {
	Kind    MouseKind
	X, Y    float32
	Button  int // 1 = primary
	ScrollY float32
	ScrollX float32
	Shift   bool // shift held at event time (constrained drawing/selection)
	Ctrl    bool // control held at event time (snapping)

	// Relative motion (MouseMove while the pointer is captured — see
	// Window.SetPointerCapture). Zero when uncaptured.
	DX, DY float32
}

// TouchPhase classifies one touch point's lifecycle event.
type TouchPhase int

const (
	TouchBegin TouchPhase = iota
	TouchMove
	TouchEnd
	TouchCancel
)

// TouchEvent is one finger's update in window logical pixels. ID is stable
// for the finger's lifetime (Begin through End/Cancel) and may be reused
// afterwards. Platforms that synthesize mouse events from the primary touch
// (Android, browsers, Windows) keep doing so — plain UIs work untouched;
// consume this stream for multi-touch gestures (see Gestures).
type TouchEvent struct {
	ID    int
	Phase TouchPhase
	X, Y  float32
}

// Cursor names a mouse-pointer shape. Backends map these to the OS cursor.
// ResizeEdge names a window border for BeginResize (values follow EWMH
// _NET_WM_MOVERESIZE directions).
type ResizeEdge int

const (
	EdgeTopLeft     ResizeEdge = 0
	EdgeTop         ResizeEdge = 1
	EdgeTopRight    ResizeEdge = 2
	EdgeRight       ResizeEdge = 3
	EdgeBottomRight ResizeEdge = 4
	EdgeBottom      ResizeEdge = 5
	EdgeBottomLeft  ResizeEdge = 6
	EdgeLeft        ResizeEdge = 7
)

type Cursor int

const (
	CursorDefault Cursor = iota // arrow
	CursorPointer               // hand (clickable)
	CursorText                  // I-beam (editable text)
	CursorEW                    // left-right arrows (a value dragged sideways)
	CursorNS                    // up-down arrows (a window's top / bottom edge)
	CursorNWSE                  // diagonal: a window's top-left / bottom-right corner
	CursorNESW                  // diagonal: a window's top-right / bottom-left corner
)

// Key identifies a non-printable key. Printable input arrives as
// KeyEvent.Rune instead.
type Key int

const (
	KeyNone Key = iota
	KeyBackspace
	KeyDelete
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyHome
	KeyEnd
	KeyEnter
	KeyTab
	KeyEscape
	KeyPageUp
	KeyPageDown
	KeyInsert
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	// KeyMenu is Alt pressed and let go with nothing in between: a press and
	// a release, when it comes up. Windows and Linux only.
	KeyMenu
)

// altTap finds KeyMenu: whether Alt went down by itself, and nothing else
// has happened since.
type altTap bool

// up ends it with Alt's release.
func (t *altTap) up(keys []KeyEvent) []KeyEvent {
	if *t {
		*t = false
		keys = append(keys, KeyEvent{Down: true, Key: KeyMenu}, KeyEvent{Key: KeyMenu})
	}
	return keys
}

// KeyEvent is a keyboard event: Rune holds the printable character if any,
// Key the editing/navigation key if any, plus the Shift/Ctrl/Alt modifier
// state at the time of the event. IME text (CJK composition results) also
// arrives as Rune events, one per rune.
//
// A printable key's release carries the same Rune as its press, whatever
// the modifiers are when it comes up: Shift+1 pressed as '!' is released
// as '!', even after Shift is let go (each backend remembers the rune per
// physical key). A release whose press went to another window carries the
// key's unshifted rune where the platform can tell, or none.
//
// With Ctrl or Alt held, Rune names the key for a shortcut and is not text:
// a letter in lower case, a digit, or the symbol the layout types with it
// (Ctrl+[, Ctrl+Shift+- as '_'). Both held is how Windows reports AltGr,
// whose Rune is text.
//
// Repeat marks an auto-repeat Down of a printable key that is already
// down. It types text like any Down (and may type a different rune than
// the first press, when a modifier changed in between), but it starts no
// new press: held-key state (shell.Input, app/action) ignores it.
//
// Losing focus ends every key the window saw go down and not up: the
// backend appends a release for each (Down false, its Key or press Rune)
// at that point of the stream, since the real releases go to another
// window. A consumer that drains events only after focus has come back
// still sees the keys let go. Win32 and the browser end mouse buttons held
// at a focus loss the same way, with a MouseCancel each (not a MouseUp,
// which would click what is under the pointer). X11 delivers a button's
// release to the window that saw its press (the implicit grab). A key still held when focus returns reads
// as a fresh press (not Repeat) on its next Down. On X11 a
// held key's repeats are Downs alone, never a release and a new press.
type KeyEvent struct {
	Down   bool
	Rune   rune
	Key    Key
	Shift  bool
	Ctrl   bool
	Alt    bool
	Repeat bool
}

// wheelNotchPx is how far one wheel notch scrolls. Measured from Qt rather
// than assumed: a QtTest case sending one notch (an angle delta of 120) to
// a ListView and a Flickable moves each of them 72 pixels, and notches add
// up linearly (three notches, 216). Qt scales the angle delta by 0.6.
const wheelNotchPx = 72

// WheelNotchPx is wheelNotchPx for code outside the package that
// synthesises wheel events (a pinch, in the shell).
const WheelNotchPx = wheelNotchPx
