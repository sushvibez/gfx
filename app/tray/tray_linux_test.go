package tray

import (
	"os"
	"testing"
	"time"
)

// TestSeen puts a real icon and a notice on the desktop, for somebody to
// look at: only with GFX_TRAY_SEEN=1.
func TestSeen(t *testing.T) {
	if os.Getenv("GFX_TRAY_SEEN") == "" {
		t.Skip("GFX_TRAY_SEEN=1 shows a real icon")
	}
	end := make(chan bool, 1)
	i, err := New(Options{ID: "org.example.app", Name: "Example", Tip: "Example", Icons: pics(16, 32),
		Menu: func() []Item { return []Item{{Text: "End", Run: func() { end <- true }}} }})
	if err != nil {
		t.Fatal(err)
	}
	defer i.Close()
	t.Log("a place for the icon: ", i.HasPlace())
	if err := i.Notify(Notice{Title: "Example", Text: "A notice"}); err != nil {
		t.Error(err)
	}
	select {
	case <-end:
	case <-time.After(time.Minute):
	}
}
