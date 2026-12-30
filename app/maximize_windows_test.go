package app

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// onThread keeps the test on the thread it is on until it ends: a window belongs
// to the thread that made it, and a message sent from another one waits for ever.
func onThread(t *testing.T) {
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
}

// elsewhere runs f on a desktop of its own, where windows can be shown and
// maximised without anyone seeing them. Its thread ends with it.
//
// A thread that has had a window may not change its desktop. Such a one is held
// until a fresh thread is found and then given back: ended, it would take with it
// what the system still keeps on it.
func elsewhere(t *testing.T, f func()) {
	t.Helper()
	user32 := syscall.NewLazyDLL("user32.dll")
	name, _ := syscall.UTF16PtrFromString("gfx-app-test")
	h, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x10000000 /*GENERIC_ALL*/, 0)
	if h == 0 {
		t.Skip("no second desktop: " + err.Error())
	}
	found := make(chan string)
	done := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	why := ""
	for range 20 {
		go func() {
			runtime.LockOSThread()
			if ok, _, err := user32.NewProc("SetThreadDesktop").Call(h); ok == 0 {
				found <- "no second desktop: " + err.Error()
				<-release
				runtime.UnlockOSThread()
				return
			}
			defer close(done) // and never unlocked: the thread stays on that desktop
			found <- ""
			f()
		}()
		if why = <-found; why == "" {
			<-done
			return
		}
	}
	t.Skip(why)
}

// TestMaximizeLeavesTheTaskbar: a window without a frame fills the work area
// of the monitor it is on, comes back to where it was, and goes over the
// taskbar only in full screen. The taskbar is made up: the test's own desktop
// has none.
func TestMaximizeLeavesTheTaskbar(t *testing.T) {
	area, hides := monitorArea, autoHides
	defer func() { monitorArea, autoHides = area, hides }()
	var bar winRect // what a taskbar takes at each edge
	var hiding uint32 = 99
	autoHides = func(edge uint32, _ winRect) bool { return edge == hiding }
	monitorArea = func(h uintptr) (all, work winRect, ok bool) {
		all, _, ok = area(h)
		return all, winRect{all.left + bar.left, all.top + bar.top, all.right - bar.right, all.bottom - bar.bottom}, ok
	}
	elsewhere(t, func() {
		mons, err := Monitors()
		if err != nil {
			t.Error(err)
			return
		}
		w, err := NewWindow(Options{Title: "gfx test", Width: 400, Height: 300, Undecorated: true, Positioned: true, X: mons[0].X + 50, Y: mons[0].Y + 40})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Destroy()
		w.SetMinSize(200, 100)
		is := func(what string, x, y, ww, hh int) {
			t.Helper()
			gx, gy, gw, gh := w.Geometry()
			if gx != x || gy != y || gw != ww || gh != hh {
				t.Errorf("%s: at %d,%d with %dx%d, want %d,%d with %dx%d", what, gx, gy, gw, gh, x, y, ww, hh)
			}
			if cw, ch := w.Size(); cw != ww || ch != hh {
				t.Errorf("%s: the client is %dx%d", what, cw, ch)
			}
		}
		t.Logf("%d monitors", len(mons))
		for _, m := range mons {
			w.SetGeometry(m.X+60, m.Y+70, 500, 320)
			for _, c := range []struct {
				name       string
				bar        winRect
				hiding     uint32
				l, t, r, b int
			}{
				{"bottom", winRect{bottom: 48}, 99, 0, 0, 0, 48},
				{"top", winRect{top: 40}, 99, 0, 40, 0, 0},
				{"left", winRect{left: 62}, 99, 62, 0, 0, 0},
				{"right", winRect{right: 62}, 99, 0, 0, 62, 0},
				{"hiding below", winRect{}, 3, 0, 0, 0, autoHideGap},
				{"hiding at the left", winRect{}, 0, autoHideGap, 0, 0, 0},
				{"none", winRect{}, 99, 0, 0, 0, 0},
			} {
				bar, hiding = c.bar, c.hiding
				max := func(what string) {
					t.Helper()
					is(m.Name+", "+c.name+", "+what, m.X+c.l, m.Y+c.t, m.Width-c.l-c.r, m.Height-c.t-c.b)
				}
				w.ToggleMaximize()
				if !w.Maximized() {
					t.Errorf("%s: not maximised", c.name)
				}
				max("maximised")
				w.SetGeometry(m.X+5, m.Y+5, 300, 300) // it stays while it is maximised
				max("moved")
				w.SetFullscreen(true)
				is(m.Name+", "+c.name+", full screen", m.X, m.Y, m.Width, m.Height)
				w.SetFullscreen(false)
				max("back from full screen")
				w.Minimize()
				showWindow(w.hwnd, 9)
				max("back from the taskbar")
				w.ToggleMaximize()
				is(m.Name+", "+c.name+", restored", m.X+60, m.Y+70, 500, 320)
			}
		}
		// The taskbar moves while the window is maximised.
		m := mons[0]
		w.SetGeometry(m.X+60, m.Y+70, 500, 320)
		bar, hiding = winRect{bottom: 48}, 99
		w.ToggleMaximize()
		bar = winRect{top: 48}
		sendMessageW(w.hwnd, wmSettingChange, spiSetWorkArea, 0)
		is("the taskbar moved", m.X, m.Y+48, m.Width, m.Height-48)
		// Restored by the system's own means, the next toggle maximises.
		showWindow(w.hwnd, 9)
		w.ToggleMaximize()
		is("maximised again", m.X, m.Y+48, m.Width, m.Height-48)
	})
}

// TestTaskbarMinimises: a click in the taskbar minimises a window without a
// frame too, for which it must have the style of a minimise box, and brings it
// back. One that must not be minimised stays.
func TestTaskbarMinimises(t *testing.T) {
	iconic := syscall.NewLazyDLL("user32.dll").NewProc("IsIconic")
	send := syscall.NewLazyDLL("user32.dll").NewProc("SendMessageW")
	elsewhere(t, func() {
		for _, fixed := range []bool{false, true} {
			w, err := NewWindow(Options{Title: "gfx test", Width: 400, Height: 300, Undecorated: true, Unminimizable: fixed})
			if err != nil {
				t.Error(err)
				return
			}
			if err := loadMonitorAPI(); err != nil {
				t.Error(err)
				return
			}
			style := func() bool { return getWindowLongPtrW(w.hwnd, gwlStyle)&wsMinimizeBox != 0 }
			minimised := func() bool { r, _, _ := iconic.Call(w.hwnd); return r != 0 }
			if style() == fixed {
				t.Errorf("unminimizable %v: has a minimise box: %v", fixed, style())
			}
			send.Call(w.hwnd, 0x0112 /*WM_SYSCOMMAND*/, 0xF020 /*SC_MINIMIZE*/, 0)
			if minimised() == fixed {
				t.Errorf("unminimizable %v: minimised: %v", fixed, minimised())
			}
			send.Call(w.hwnd, 0x0112, 0xF120 /*SC_RESTORE*/, 0)
			if minimised() {
				t.Error("it does not come back")
			}
			w.SetFullscreen(true)
			w.SetFullscreen(false)
			if style() == fixed {
				t.Errorf("unminimizable %v: after full screen it has a minimise box: %v", fixed, style())
			}
			w.Destroy()
		}
	})
}
