package tray

import (
	"image"
	"image/color"
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

// shellStub stands in for the taskbar and for the menu on the screen.
type shellStub struct {
	mu   sync.Mutex
	gone bool // there is no taskbar
	dpi  int
	has  bool
	last iconData
	info []string
	sets []int // the calls
	pick int   // what the user chooses in the menu
	at   [2]int32
}

func quiet(t *testing.T) *shellStub {
	s := &shellStub{dpi: 96}
	n, m, d := notifyIcon, trackMenu, taskbarDpi
	t.Cleanup(func() { notifyIcon, trackMenu, taskbarDpi = n, m, d })
	taskbarDpi = func() int { s.mu.Lock(); defer s.mu.Unlock(); return s.dpi }
	trackMenu = func(_, _ uintptr, x, y int32) uintptr {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.at = [2]int32{x, y}
		return uintptr(s.pick)
	}
	notifyIcon = func(what uintptr, d *iconData) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.sets = append(s.sets, int(what))
		switch {
		case s.gone, what == nimAdd && s.has, what != nimAdd && !s.has:
			return false
		case what == nimAdd:
			s.has = true
		case what == nimDelete:
			s.has = false
		}
		if d.flags&nifInfo != 0 {
			s.info = append(s.info, syscall.UTF16ToString(d.infoTitle[:])+"|"+syscall.UTF16ToString(d.info[:]))
		} else if d.flags != 0 {
			s.last = *d
		}
		return true
	}
	return s
}

func (s *shellStub) tip() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return syscall.UTF16ToString(s.last.tip[:])
}

func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", what)
		}
	}
}

func got(t *testing.T, c chan string, want string) {
	t.Helper()
	select {
	case s := <-c:
		if s != want {
			t.Fatalf("%q, want %q", s, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%q did not come", want)
	}
}

func TestShellIcon(t *testing.T) {
	s := quiet(t)
	calls := make(chan string, 8)
	run := func(name string) func() { return func() { calls <- name } }
	i, err := New(Options{ID: "org.example.app", Name: "Example", Tip: "one", Icons: pics(16, 32), Open: run("open"),
		Menu: func() []Item {
			return []Item{{Text: "Open", Default: true, Run: run("open")}, {Separator: true}, {Text: "R&D", Checked: true, Run: run("R&D")}}
		}})
	if err != nil {
		t.Fatal(err)
	}
	x := i.sys.(*shellIcon)
	send := func(msg, w, l uintptr) { pPostMessage.Call(x.hwnd, msg, w, l) }
	if !i.HasPlace() || s.tip() != "one" {
		t.Fatalf("%v %q", i.HasPlace(), s.tip())
	}
	send(wmIcon, 0, ninSelect)
	got(t, calls, "open")
	i.SetTip("two")
	soon(t, "the new tip", func() bool { return s.tip() == "two" })

	// The menu, on a display to the left of the first one.
	s.mu.Lock()
	s.pick = 3
	s.mu.Unlock()
	left := int16(-100)
	send(wmIcon, uintptr(uint16(left))|900<<16, wmContextMenu)
	got(t, calls, "R&D")
	if s.at != [2]int32{-100, 900} {
		t.Errorf("the menu is at %v", s.at)
	}

	// Another scale takes another picture.
	before := s.last.icon
	s.mu.Lock()
	s.dpi = 192
	s.mu.Unlock()
	send(wmDisplayChange, 0, 0)
	soon(t, "another picture", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.last.icon != before && s.last.icon != 0 })

	// The Explorer starts again.
	s.mu.Lock()
	s.has = false
	s.mu.Unlock()
	send(x.created, 0, 0)
	soon(t, "the icon", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.has })

	if err := i.Notify(Notice{Title: "Example", Text: "first", Click: run("first")}); err != nil {
		t.Fatal(err)
	}
	if err := i.Notify(Notice{Title: "Example", Click: run("second")}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.info, []string{"Example|first", "Example| "}) {
		t.Errorf("%q", s.info)
	}
	send(wmIcon, 0, ninBalloonClick)
	got(t, calls, "second")

	i.Close()
	i.Close()
	if s.has || i.Notify(Notice{Title: "late"}) == nil {
		t.Error("it is still there")
	}
}

func TestNoTaskbar(t *testing.T) {
	s := quiet(t)
	s.gone = true
	i, err := New(Options{ID: "org.example.app", Name: "Example", Icons: pics(16)})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	if i.HasPlace() || i.Notify(Notice{Title: "x"}) == nil {
		t.Error("there is nothing to show it")
	}
	s.mu.Lock()
	s.gone = false
	s.mu.Unlock()
	pPostMessage.Call(i.sys.(*shellIcon).hwnd, i.sys.(*shellIcon).created, 0, 0)
	soon(t, "the icon", i.HasPlace)
}

// TestSeen puts a real icon and a notice on the screen, for somebody to look
// at: only with GFX_TRAY_SEEN=1.
func TestSeen(t *testing.T) {
	if os.Getenv("GFX_TRAY_SEEN") == "" {
		t.Skip("GFX_TRAY_SEEN=1 shows a real icon")
	}
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for n := range 32 * 32 {
		img.Set(n%32, n/32, color.NRGBA{40, 140, 220, 255})
	}
	end := make(chan bool, 1)
	i, err := New(Options{ID: "org.example.app", Name: "Example", Tip: "Example", Icons: []image.Image{img},
		Menu: func() []Item { return []Item{{Text: "End", Run: func() { end <- true }}} }})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	if err := i.Notify(Notice{Title: "Example", Text: "A notice. \"End\" in the icon's menu ends the test."}); err != nil {
		t.Error(err)
	}
	select {
	case <-end:
	case <-time.After(time.Minute):
	}
}
