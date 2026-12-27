// Package tray is a program's icon in the system tray, with a menu, and the
// system's notifications. It needs no window and loads no graphics library,
// so a small program that stays in the background can have one.
//
// On Windows both go through the shell's notification icon; Windows 10 and 11
// show its notices as they show any other. On Linux they go over D-Bus:
// org.freedesktop.Notifications, and StatusNotifierItem for the icon, for
// which not every desktop has a place (HasPlace).
package tray

import (
	"errors"
	"image"
	"strings"
	"sync"
)

// ErrNone is what New returns where there is neither a tray nor notices.
var ErrNone = errors.New("tray: this system has no place for an icon")

// Options describes an icon.
type Options struct {
	// ID names the program to the desktop: letters, digits, "-" and ".".
	ID string
	// Name is the program's name for people.
	Name string
	// Icons is the picture in several sizes, 16 to 64 pixels wide; the
	// nearest one is taken.
	Icons []image.Image
	// Tip is what the pointer over the icon shows. See Icon.SetTip.
	Tip string
	// Open is a click on the icon.
	Open func()
	// Menu makes the menu, each time that it opens. It must return at once.
	Menu func() []Item
}

// Item is an entry of the menu.
type Item struct {
	Text string
	// Separator is a line; nothing else of the item counts then.
	Separator bool
	Disabled  bool
	Checked   bool
	// Default is what a click on the icon does as well: shown bold.
	Default bool
	Run     func()
}

// Notice is a notification.
type Notice struct {
	Title, Text string
	// Click is a click on it. On Windows only the last notice hears one,
	// and only while it is on the screen.
	Click func()
	// Silent leaves the system's sound out.
	Silent bool
}

// Icon is the icon. Its methods may be called from any goroutine. What the
// options and notices are given to call runs on a goroutine of the icon's
// own, one at a time; Menu may run beside it.
type Icon struct {
	mu     sync.Mutex
	o      Options
	sys    system
	closed bool
	calls  chan func()
	done   chan struct{}
}

// system is a platform's part.
type system interface {
	place() bool
	refresh(Options)
	notify(Notice) error
	// menuChanged: the menu will differ from the one that was given.
	menuChanged()
	close()
}

// New puts the icon into the tray. Where a desktop has no place for icons
// there may still be notices: see HasPlace.
func New(o Options) (*Icon, error) {
	if len(o.Icons) == 0 {
		return nil, errors.New("tray: no picture for the icon")
	}
	i := &Icon{o: o, calls: make(chan func(), 64), done: make(chan struct{})}
	sys, err := newSystem(i, o)
	if err != nil {
		return nil, err
	}
	i.sys = sys
	go func() {
		for {
			select {
			case f := <-i.calls:
				f()
			case <-i.done:
				return
			}
		}
	}()
	return i, nil
}

// HasPlace reports whether the icon can be seen. That may change: a desktop's
// panel can come and go.
func (i *Icon) HasPlace() bool { return i.sys.place() }

// SetTip changes the text that the pointer over the icon shows.
func (i *Icon) SetTip(text string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.o.Tip == text {
		return
	}
	i.o.Tip = text
	i.sys.refresh(i.o)
}

// SetIcons changes the picture.
func (i *Icon) SetIcons(sizes []image.Image) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || len(sizes) == 0 {
		return
	}
	i.o.Icons = sizes
	i.sys.refresh(i.o)
}

// MenuChanged says that Options.Menu has other items now. Some desktops of
// Linux ask for the menu only then.
func (i *Icon) MenuChanged() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.closed {
		i.sys.menuChanged()
	}
}

// Notify shows a notice. Whether the user sees it is for the system to say:
// it may be set to keep quiet.
func (i *Icon) Notify(n Notice) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return errors.New("tray: the icon is closed")
	}
	return i.sys.notify(n)
}

// Close takes the icon and its notices away.
func (i *Icon) Close() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return
	}
	i.closed = true
	i.sys.close()
	close(i.done)
}

// call runs f on the icon's goroutine.
func (i *Icon) call(f func()) {
	if f == nil {
		return
	}
	select {
	case i.calls <- f:
	case <-i.done:
	default: // it does not get on with what there is already
	}
}

func (i *Icon) items() []Item {
	if i.o.Menu == nil {
		return nil
	}
	return i.o.Menu()
}

// nearest is the smallest picture that is at least px wide, else the
// largest.
func nearest(sizes []image.Image, px int) image.Image {
	best := sizes[0]
	for _, x := range sizes[1:] {
		have, n := best.Bounds().Dx(), x.Bounds().Dx()
		if have < px && n > have || n >= px && n < have {
			best = x
		}
	}
	return best
}

// short cuts a text to a number of UTF-16 units, as Windows counts.
func short(s string, most int) string {
	n := 0
	for at, r := range s {
		w := 1
		if r > 0xffff {
			w = 2
		}
		if n+w > most || n+w == most && len(s) > at+len(string(r)) {
			return strings.TrimRight(s[:at], " ") + "…"
		}
		n += w
	}
	return s
}
