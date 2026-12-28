//go:build linux || windows

package shell

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/ui"
)

// TestStalledWindow is the frame loop of a hidden window, which is idle for
// longer than a hang takes to be told of, and then hangs. Run by hand
// (GFX_WINDOW_TESTS=1), as TestDynamicResolutionWindow is.
func TestStalledWindow(t *testing.T) {
	if os.Getenv("GFX_WINDOW_TESTS") == "" {
		t.Skip("set GFX_WINDOW_TESTS=1 to open a window")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	needGPU(t)
	const idle = stallAfter + 1500*time.Millisecond
	var begun time.Time
	done, hung, drawn := errors.New("done"), false, 0
	told := make(chan Stall, 10)
	err := Run(Options{Title: "stall", Width: 320, Height: 200, Hidden: true, EventDriven: true, Stalled: func(s Stall) { told <- s }}, Hooks{
		Init: func(*App) (func() ui.Element, error) { return func() ui.Element { return ui.Div() }, nil },
		FrameStart: func(*App, float32, []app.MouseEvent, []app.KeyEvent) {
			if begun.IsZero() {
				begun = time.Now()
			}
			if !hung && time.Since(begun) > idle {
				if len(told) != 0 {
					t.Error("an idle window is said to hang")
				}
				hung = true
				theCulprit(stallAfter + 800*time.Millisecond)
			}
		},
		Active: func(*App) bool { return hung },
		Encode3D: func(*App, *gpu.CommandEncoder, *gpu.TextureView, *gpu.TextureView) error {
			drawn++
			if hung {
				return done
			}
			return nil
		},
	})
	if !errors.Is(err, done) {
		t.Fatal(err)
	}
	if drawn > 20 {
		t.Errorf("the window was not idle: %d frames", drawn)
	}
	s := next(t, told)
	if first, _, _ := bytes.Cut(s.Stacks, []byte("\n\n")); s.Over || !bytes.Contains(first, []byte("theCulprit")) {
		t.Errorf("told of %v, over %v:\n%s", s.For, s.Over, first)
	}
	if s := next(t, told); !s.Over || s.For < stallAfter {
		t.Errorf("the end: %v, over %v", s.For, s.Over)
	}
}
