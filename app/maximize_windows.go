package app

import (
	"syscall"
	"unsafe"
)

// Maximising a window without a system frame. For one with a frame the system
// takes the monitor's work area; for one without it takes the whole monitor,
// over the taskbar, as if for a full screen. So the place is given here, each
// time the system is about to set it.

var (
	procMonitorFromWindow = syscall.NewLazyDLL("user32.dll").NewProc("MonitorFromWindow")
	procMonitorFromRect   = syscall.NewLazyDLL("user32.dll").NewProc("MonitorFromRect")
	procSHAppBarMessage   = syscall.NewLazyDLL("shell32.dll").NewProc("SHAppBarMessage")
)

const (
	wmWindowPosChanging = 0x0046
	wmSettingChange     = 0x001A
	wmDisplayChange     = 0x007E
	spiSetWorkArea      = 0x002F
	wsCaption           = 0x00C00000
	wsMinimize          = 0x20000000
	monitorNearest      = 2
	// autoHideGap is left free at the edge of a taskbar that hides itself:
	// covered to the last pixel, the edge would not bring it up.
	autoHideGap = 2
)

// monitorArea is a monitor's rectangle and its work area. A test puts another
// one here.
var monitorArea = func(hmon uintptr) (all, work winRect, ok bool) {
	if hmon == 0 || loadMonitorAPI() != nil {
		return
	}
	var mi monitorInfoExW
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if getMonitorInfoW(hmon, &mi) == 0 {
		return
	}
	return mi.rcMonitor, mi.rcWork, true
}

// autoHides reports whether a taskbar that hides itself is at an edge of a
// monitor: 0 left, 1 top, 2 right, 3 bottom.
var autoHides = func(edge uint32, monitor winRect) bool {
	if procSHAppBarMessage.Find() != nil {
		return false
	}
	const getAutoHideBarEx = 11
	d := struct {
		size     uint32
		hwnd     uintptr
		callback uint32
		edge     uint32
		rc       winRect
		lparam   uintptr
	}{edge: edge, rc: monitor}
	d.size = uint32(unsafe.Sizeof(d))
	r, _, _ := procSHAppBarMessage.Call(getAutoHideBarEx, uintptr(unsafe.Pointer(&d)))
	return r != 0
}

// maximizedArea is where a maximised window without a frame goes.
func maximizedArea(hmon uintptr) (area, monitor winRect, ok bool) {
	all, area, ok := monitorArea(hmon)
	if !ok {
		return
	}
	// A taskbar that hides itself takes nothing from the work area.
	if area.left == all.left && autoHides(0, all) {
		area.left += autoHideGap
	}
	if area.top == all.top && autoHides(1, all) {
		area.top += autoHideGap
	}
	if area.right == all.right && autoHides(2, all) {
		area.right -= autoHideGap
	}
	if area.bottom == all.bottom && autoHides(3, all) {
		area.bottom -= autoHideGap
	}
	return area, all, true
}

// frameless reports a window without a system frame that isn't in full screen.
func (w *Window) frameless() bool {
	return !w.fullscreen && loadMonitorAPI() == nil && getWindowLongPtrW(w.hwnd, gwlStyle)&wsCaption != wsCaption
}

// windowPos is WINDOWPOS.
type windowPos struct {
	hwnd, after  uintptr
	x, y, cx, cy int32
	flags        uint32
}

// keepMaximized puts a maximised window where it belongs, whoever is about to
// place it: the system on maximising or when the monitors change, the user
// who sends it to another monitor by the keyboard.
func (w *Window) keepMaximized(lparam uintptr) {
	const noSize, noMove = 0x0001, 0x0002
	if lparam == 0 || isZoomed(w.hwnd) == 0 || !w.frameless() || getWindowLongPtrW(w.hwnd, gwlStyle)&wsMinimize != 0 {
		return
	}
	// The message's pointer, read through its address (memory of the system
	// for the call, not Go's).
	p := *(**windowPos)(unsafe.Pointer(&lparam))
	if p.flags&(noSize|noMove) == noSize|noMove {
		return
	}
	var hmon uintptr
	if p.flags&(noSize|noMove) == 0 {
		r := winRect{p.x, p.y, p.x + p.cx, p.y + p.cy}
		hmon, _, _ = procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorNearest)
	} else {
		hmon, _, _ = procMonitorFromWindow.Call(w.hwnd, monitorNearest)
	}
	if a, _, ok := maximizedArea(hmon); ok {
		p.x, p.y, p.cx, p.cy = a.left, a.top, a.right-a.left, a.bottom-a.top
		p.flags &^= noSize | noMove
	}
}

// refitMaximized places a maximised window again: the taskbar has moved, or
// begun or ceased to hide, or the monitors have changed.
func (w *Window) refitMaximized() {
	if isZoomed(w.hwnd) == 0 || !w.frameless() {
		return
	}
	hmon, _, _ := procMonitorFromWindow.Call(w.hwnd, monitorNearest)
	if a, _, ok := maximizedArea(hmon); ok {
		setWindowPos(w.hwnd, 0, a.left, a.top, a.right-a.left, a.bottom-a.top, swpNoZOrder|swpNoActivate|swpNoOwnerZOrder)
	}
}
