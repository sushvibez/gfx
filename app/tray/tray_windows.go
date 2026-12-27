package tray

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pNotifyIcon        = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandle   = kernel32.NewProc("GetModuleHandleW")
	pRegisterClassEx   = user32.NewProc("RegisterClassExW")
	pCreateWindowEx    = user32.NewProc("CreateWindowExW")
	pDestroyWindow     = user32.NewProc("DestroyWindow")
	pDefWindowProc     = user32.NewProc("DefWindowProcW")
	pGetMessage        = user32.NewProc("GetMessageW")
	pDispatchMessage   = user32.NewProc("DispatchMessageW")
	pPostMessage       = user32.NewProc("PostMessageW")
	pPostQuitMessage   = user32.NewProc("PostQuitMessage")
	pRegisterMessage   = user32.NewProc("RegisterWindowMessageW")
	pCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	pAppendMenu        = user32.NewProc("AppendMenuW")
	pSetMenuDefault    = user32.NewProc("SetMenuDefaultItem")
	pTrackPopupMenu    = user32.NewProc("TrackPopupMenuEx")
	pDestroyMenu       = user32.NewProc("DestroyMenu")
	pSetForeground     = user32.NewProc("SetForegroundWindow")
	pAllowForeground   = user32.NewProc("AllowSetForegroundWindow")
	pCreateIconFromRes = user32.NewProc("CreateIconFromResourceEx")
	pDestroyIcon       = user32.NewProc("DestroyIcon")
	pFindWindow        = user32.NewProc("FindWindowW")
	pGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	pSetThreadDpi      = user32.NewProc("SetThreadDpiAwarenessContext")
)

const (
	wmNull          = 0x0000
	wmDestroy       = 0x0002
	wmSettingChange = 0x001A
	wmDisplayChange = 0x007E
	wmContextMenu   = 0x007B
	wmDpiChanged    = 0x02E0
	wmIcon          = 0x8000 + 1 // from the shell
	wmDo            = 0x8000 + 2 // there is work in shellIcon.work
	ninSelect       = 0x0400
	ninKeySelect    = 0x0401
	ninBalloonHide  = 0x0403
	ninBalloonOver  = 0x0404
	ninBalloonClick = 0x0405

	nimAdd, nimModify, nimDelete, nimSetVersion = 0, 1, 2, 4

	nifMessage, nifIcon, nifTip, nifInfo, nifShowTip = 0x01, 0x02, 0x04, 0x10, 0x80

	niifUser, niifNoSound, niifLargeIcon = 0x04, 0x10, 0x20
)

// iconData mirrors NOTIFYICONDATAW.
type iconData struct {
	size        uint32
	hwnd        uintptr
	id          uint32
	flags       uint32
	message     uint32
	icon        uintptr
	tip         [128]uint16
	state, mask uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        syscall.GUID
	balloon     uintptr
}

// What is seen on the screen goes through these two, so that a test shows
// nothing.
var (
	notifyIcon = func(what uintptr, d *iconData) bool {
		r, _, _ := pNotifyIcon.Call(what, uintptr(unsafe.Pointer(d)))
		return r != 0
	}
	trackMenu = func(menu, hwnd uintptr, x, y int32) uintptr {
		// Without this the menu stays open when the user clicks elsewhere.
		pSetForeground.Call(hwnd)
		const returnCmd, noNotify, rightButton = 0x0100, 0x0080, 0x0002
		id, _, _ := pTrackPopupMenu.Call(menu, returnCmd|noNotify|rightButton, uintptr(x), uintptr(y), hwnd, 0)
		pPostMessage.Call(hwnd, wmNull, 0, 0)
		return id
	}
)

// AllowFront lets another process bring its window to the front, which only
// the program may that the user works with: after a click on the icon that is
// this one.
func AllowFront(pid int) { pAllowForeground.Call(uintptr(pid)) }

// shellIcon is the icon. It has a hidden window with a thread of its own.
type shellIcon struct {
	i       *Icon
	hwnd    uintptr
	created uintptr // the message that says that there is a new taskbar

	mu   sync.Mutex
	work []func()

	// The thread's.
	o     Options
	icons map[int]uintptr // by size
	on    bool            // the shell has it
	click func()          // of the last notice
	open  bool            // the menu is

	seen sync.Mutex
	has  bool
}

var (
	classOnce sync.Once
	classErr  error
	className = syscall.StringToUTF16Ptr("gfx-tray")
	byWindow  sync.Map // of *shellIcon
	making    sync.Mutex
	made      *shellIcon // the one whose window is being created
)

func registerClass() error {
	classOnce.Do(func() {
		type classEx struct {
			size, style                        uint32
			proc                               uintptr
			clsExtra, wndExtra                 int32
			instance, icon, cursor, background uintptr
			menu, name                         *uint16
			iconSm                             uintptr
		}
		module, _, _ := pGetModuleHandle.Call(0)
		c := classEx{proc: syscall.NewCallback(windowProc), instance: module, name: className}
		c.size = uint32(unsafe.Sizeof(c))
		if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&c))); r == 0 {
			classErr = fmt.Errorf("tray: RegisterClassEx: %w", err)
		}
	})
	return classErr
}

func windowProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	s := made
	if x, ok := byWindow.Load(hwnd); ok {
		s = x.(*shellIcon)
	}
	if s != nil && s.take(msg, wparam, lparam) {
		return 0
	}
	r, _, _ := pDefWindowProc.Call(hwnd, msg, wparam, lparam)
	return r
}

func newSystem(i *Icon, o Options) (system, error) {
	s := &shellIcon{i: i, o: o, icons: map[int]uintptr{}}
	ready := make(chan error)
	go s.run(ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return s, nil
}

func (s *shellIcon) run(ready chan error) {
	runtime.LockOSThread() // and never unlocked: the thread goes with the icon
	if pSetThreadDpi.Find() == nil {
		pSetThreadDpi.Call(^uintptr(3)) // per monitor, version 2: sharp menus
	}
	if err := registerClass(); err != nil {
		ready <- err
		return
	}
	s.created, _, _ = pRegisterMessage.Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("TaskbarCreated"))))
	// An ordinary window that is never shown: one for messages only does not
	// hear of a new taskbar.
	making.Lock()
	made = s
	module, _, _ := pGetModuleHandle.Call(0)
	hwnd, _, err := pCreateWindowEx.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0, 0, module, 0)
	made = nil
	if hwnd != 0 {
		s.hwnd = hwnd
		byWindow.Store(hwnd, s)
	}
	making.Unlock()
	if hwnd == 0 {
		ready <- fmt.Errorf("tray: CreateWindowEx: %w", err)
		return
	}
	s.add()
	ready <- nil
	var msg struct {
		hwnd           uintptr
		message        uint32
		wparam, lparam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
	}
	byWindow.Delete(hwnd)
	for _, h := range s.icons {
		pDestroyIcon.Call(h)
	}
}

// do runs f on the icon's thread, soon.
func (s *shellIcon) do(f func()) {
	s.mu.Lock()
	s.work = append(s.work, f)
	s.mu.Unlock()
	pPostMessage.Call(s.hwnd, wmDo, 0, 0)
}

// take acts on a message of the window and reports whether it was its own.
func (s *shellIcon) take(msg, wparam, lparam uintptr) bool {
	switch msg {
	case wmDo:
		s.mu.Lock()
		list := s.work
		s.work = nil
		s.mu.Unlock()
		for _, f := range list {
			f()
		}
	case wmIcon:
		switch lparam & 0xffff {
		case ninSelect, ninKeySelect:
			s.i.call(s.o.Open)
		case wmContextMenu:
			s.menu(int32(int16(wparam)), int32(int16(wparam>>16)))
		case ninBalloonClick:
			f := s.click
			s.click = nil
			s.i.call(f)
		}
	case wmSettingChange, wmDisplayChange, wmDpiChanged:
		s.change() // another scale wants another size
		return false
	case wmDestroy:
		pPostQuitMessage.Call(0)
	case s.created:
		// The Explorer has started again and knows of no icon.
		if s.created != 0 {
			s.on = false
			s.add()
		}
	default:
		return false
	}
	return true
}

func (s *shellIcon) data() *iconData {
	d := &iconData{hwnd: s.hwnd, id: 1}
	d.size = uint32(unsafe.Sizeof(*d))
	return d
}

func (s *shellIcon) dress(d *iconData) {
	d.flags |= nifMessage | nifTip | nifShowTip
	d.message = wmIcon
	put(d.tip[:], s.o.Tip)
	if d.icon = s.icon(16); d.icon != 0 {
		d.flags |= nifIcon
	}
}

func (s *shellIcon) add() {
	d := s.data()
	s.dress(d)
	// The Explorer may be too busy to answer, or not be there yet. It then
	// tells of its taskbar, and this is called again.
	s.on = notifyIcon(nimAdd, d) || notifyIcon(nimModify, d)
	if s.on {
		d.version = 4
		notifyIcon(nimSetVersion, d)
	}
	s.seen.Lock()
	s.has = s.on
	s.seen.Unlock()
}

func (s *shellIcon) change() {
	if !s.on {
		s.add()
		return
	}
	d := s.data()
	s.dress(d)
	notifyIcon(nimModify, d)
}

// icon is the picture at a size that is given for a display of 96 dpi.
func (s *shellIcon) icon(size int) uintptr {
	px := size * taskbarDpi() / 96
	if h := s.icons[px]; h != 0 {
		return h
	}
	h, err := makeIcon(nearest(s.o.Icons, px), px)
	if err != nil {
		return 0
	}
	s.icons[px] = h
	return h
}

// taskbarDpi is the scale of the display with the taskbar.
var taskbarDpi = func() int {
	if pGetDpiForWindow.Find() != nil {
		return 96
	}
	bar, _, _ := pFindWindow.Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("Shell_TrayWnd"))), 0)
	if bar == 0 {
		return 96
	}
	dpi, _, _ := pGetDpiForWindow.Call(bar)
	return max(int(dpi), 96)
}

// makeIcon makes a system icon of a picture; the system scales it to px.
func makeIcon(img image.Image, px int) (uintptr, error) {
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return 0, err
	}
	const version = 0x00030000
	h, _, err := pCreateIconFromRes.Call(uintptr(unsafe.Pointer(&b.Bytes()[0])), uintptr(b.Len()), 1, version, uintptr(px), uintptr(px), 0)
	if h == 0 {
		return 0, fmt.Errorf("tray: CreateIconFromResourceEx: %w", err)
	}
	return h, nil
}

// put writes a text into a field, cut if it is too long.
func put(to []uint16, s string) {
	s = short(strings.ReplaceAll(s, "\x00", ""), len(to)-1)
	copy(to, syscall.StringToUTF16(s))
}

func (s *shellIcon) menu(x, y int32) {
	items := s.i.items()
	if len(items) == 0 || s.open {
		return
	}
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)
	for n, it := range items {
		const greyed, checked, line = 0x1, 0x8, 0x800
		flags := uintptr(0)
		if it.Separator {
			pAppendMenu.Call(menu, line, 0, 0)
			continue
		}
		if it.Disabled {
			flags |= greyed
		}
		if it.Checked {
			flags |= checked
		}
		// A single & would underline the letter after it.
		text, err := syscall.UTF16PtrFromString(strings.ReplaceAll(short(strings.ReplaceAll(it.Text, "\x00", ""), 100), "&", "&&"))
		if err != nil {
			continue
		}
		pAppendMenu.Call(menu, flags, uintptr(n+1), uintptr(unsafe.Pointer(text)))
	}
	if n := slices.IndexFunc(items, func(i Item) bool { return i.Default }); n >= 0 {
		pSetMenuDefault.Call(menu, uintptr(n+1), 0)
	}
	s.open = true // the thread goes on taking messages meanwhile
	id := int(trackMenu(menu, s.hwnd, x, y))
	s.open = false
	if id > 0 && id <= len(items) {
		s.i.call(items[id-1].Run)
	}
}

func (s *shellIcon) place() bool {
	s.seen.Lock()
	defer s.seen.Unlock()
	return s.has
}

func (s *shellIcon) refresh(o Options) {
	s.do(func() {
		if !slices.Equal(o.Icons, s.o.Icons) {
			old := s.icons
			s.icons = map[int]uintptr{}
			defer func() {
				for _, h := range old {
					pDestroyIcon.Call(h)
				}
			}()
		}
		s.o = o
		s.change()
	})
}

func (s *shellIcon) menuChanged() {}

func (s *shellIcon) notify(n Notice) error {
	answer := make(chan error, 1)
	s.do(func() {
		if !s.on {
			s.add()
		}
		d := s.data()
		d.flags = nifInfo
		text := n.Text
		if text == "" { // a notice without one is taken for the end of the last
			text = " "
		}
		put(d.info[:], text)
		put(d.infoTitle[:], n.Title)
		d.infoFlags = niifUser | niifLargeIcon
		if d.balloon = s.icon(32); d.balloon == 0 {
			d.infoFlags = 0
		}
		if n.Silent {
			d.infoFlags |= niifNoSound
		}
		s.click = n.Click
		if !notifyIcon(nimModify, d) {
			answer <- errors.New("tray: the shell has not taken the notice")
			return
		}
		answer <- nil
	})
	return <-answer
}

func (s *shellIcon) close() {
	done := make(chan struct{})
	s.do(func() {
		notifyIcon(nimDelete, s.data())
		pDestroyWindow.Call(s.hwnd)
		close(done)
	})
	<-done
}
