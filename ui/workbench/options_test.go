//go:build linux || windows

package workbench

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"

	"github.com/sushvibez/gfx/ui/dock"
)

// The zero Options work: a window with nothing in it.
func TestNoTools(t *testing.T) {
	s := New(Options{Sync: true})
	defer s.Close()
	s.w, s.h = 800, 600
	w := &window{t: t, s: s, u: ui.New(nil, nil, s.View)}
	s.app = &uishell.App{UI: w.u}
	w.frame()
	s.Problems().Set("x", []Problem{{Severity: Error, Text: "bad"}}) // no window for it: no line that leads there
	w.frame()
	w.press("Search commands")
	if s.palette == nil {
		t.Error("the way to start does not work")
	}
	if got := s.windowTitle(); got != "" {
		t.Errorf("title %q with no name", got)
	}
	if s.runner != "" || s.RunCommand("nothing") {
		t.Error("something to run came from nowhere")
	}
}

func TestOptions(t *testing.T) {
	logo, err := render.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20"><circle cx="10" cy="10" r="8" fill="#f00"/></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	attention, ran := false, 0
	o := Options{Name: "Notes", Logo: logo, Width: 900, Height: 700, Project: t.TempDir(), Sync: true,
		Tools: []Tool{FilesTool(), {ID: "chat", Title: "Chat", Slot: dock.Right, Notice: "Nobody is here.",
			Badge: func(*Workbench) (Severity, bool) { return Info, attention }}},
		Commands: []Command{{ID: "greet", Title: "Say hello", Runner: true, Run: func() { ran++ }}, {ID: "other", Title: "Other", Runner: true, Run: func() {}}},
		Welcome:  []string{"greet", "missing"},
		FileIcon: func(name string) string { return map[string]string{"song.mid": "play"}[name] },
	}
	s := New(o)
	defer s.Close()
	s.w, s.h = 1200, 700
	w := &window{t: t, s: s, u: ui.New(nil, nil, s.View)}
	s.app = &uishell.App{UI: w.u}
	w.frame()
	if got := s.windowTitle(); !strings.HasSuffix(got, " - Notes") {
		t.Errorf("title %q", got)
	}
	if got := s.WindowOptions(); got.Width != 900 || got.Height != 700 {
		t.Errorf("window %dx%d", got.Width, got.Height)
	}
	if s.runner != "greet" {
		t.Errorf("the title bar runs %q, want the first Runner", s.runner)
	}
	w.press("Say hello") // the welcome line, or the title bar's button
	if ran != 1 {
		t.Errorf("ran %d times", ran)
	}
	if _, on := s.badge("chat"); on {
		t.Error("a dot with nothing to see")
	}
	attention = true
	if c, on := s.badge("chat"); !on || c != s.colors.Blue {
		t.Errorf("dot %v, %v", c, on)
	}
	f := &files{ListPane: NewListPane(Context{ID: FilesID, Shell: s}, 24)}
	for n, want := range map[*fileNode]string{{name: "song.mid"}: "play", {name: "a.go"}: "code", {name: "song.mid", dir: true}: "files", {name: "x"}: "file"} {
		if got := f.icon(n); got != want {
			t.Errorf("%+v: icon %q, want %q", *n, got, want)
		}
	}
}

func TestClashingToolsPanic(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("two tools with one key were taken")
		}
	}()
	a, b := FilesTool(), ProjectsTool()
	a.Keys, b.Keys = "Alt+1", "Alt+1"
	New(Options{Tools: []Tool{a, b}})
}

// A request to close the window from outside it (Alt+F4) asks what the
// window's own button asks.
func TestCloseRequestAsks(t *testing.T) {
	w := open(t, Options{})
	made := addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas"})
	w.s.Open(canvasID)
	w.frame()
	if !w.s.mayClose() || w.s.dialog != nil {
		t.Fatal("nothing is busy: the window just closes")
	}
	made[canvasID].busy = "An export is running."
	if w.s.mayClose() || w.s.dialog == nil {
		t.Fatal("closed over running work")
	}
	w.frame()
	w.key(0, app.KeyEscape, "")
	if w.s.mayClose() {
		t.Fatal("a No is not kept: the next request closes")
	}
	w.key(0, app.KeyEnter, "")
	if !w.s.mayClose() {
		t.Fatal("Quit was answered and the window stays")
	}
}

// The window's own loop, in a window that is never shown: work posted from
// another goroutine ends the idle wait, and a request to close is refused
// while a pane is busy. By hand, like the shell's own (GFX_WINDOW_TESTS=1).
func TestLiveWindow(t *testing.T) {
	if os.Getenv("GFX_WINDOW_TESTS") == "" {
		t.Skip("set GFX_WINDOW_TESTS=1 to make a window")
	}
	runtime.LockOSThread() // a window belongs to its thread
	defer runtime.UnlockOSThread()
	s := New(withTools(Options{Project: t.TempDir()}))
	made := addDemo(t, s, Tool{ID: canvasID, Title: "Canvas"})
	s.Open(canvasID)
	o := s.WindowOptions()
	o.Hidden = true
	var worst time.Duration
	refused, asked := false, false
	go func() {
		time.Sleep(3 * time.Second) // the first frames are over: idle
		for range 20 {
			time.Sleep(60 * time.Millisecond)
			sent, done := time.Now(), make(chan bool)
			s.Post(func() { d := time.Since(sent); worst = max(worst, d); close(done) })
			<-done
		}
		s.Post(func() {
			made[canvasID].busy = "An export is running."
			refused = !s.app.Win.OnCloseRequest()
			asked = s.dialog != nil
			s.acceptDialog() // Quit
		})
	}()
	if err := uishell.Run(o, s.Hooks()); err != nil {
		t.Skip("no window here: ", err)
	}
	t.Logf("posted work ran after %v at most", worst)
	if worst > 100*time.Millisecond {
		t.Errorf("posted work waited %v", worst)
	}
	if !refused || !asked {
		t.Errorf("refused %v, asked %v", refused, asked)
	}
	s.Post(func() {}) // the window is gone: nothing happens
}
