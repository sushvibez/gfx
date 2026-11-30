//go:build linux || windows || js

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/shell"
)

func main() {
	useGML := flag.Bool("gml", false, "show the GML view (refapp.gml) instead of the Go view")
	shot := flag.String("screenshot", "", "render one frame headlessly (paused, settings open) and write a PNG")
	frames := flag.Int("frames", 0, "exit after N frames (0 = run until closed)")
	flag.Parse()
	if err := run(*useGML, *shot, *frames); err != nil {
		fmt.Fprintln(os.Stderr, "refapp:", err)
		os.Exit(1)
	}
}

func run(useGML bool, shot string, frames int) error {
	ui.SetTheme(ui.DarkTheme()) // the page is dark; controls draw for it
	m := newModel()
	view := goView(m)
	title := "graphics: refapp (Go view)"
	if useGML {
		v, err := gmlView(m)
		if err != nil {
			return err
		}
		view, title = v, "graphics: refapp (GML view)"
	}
	o := shell.Options{Title: title, Width: 640, Height: 480, MaxFrames: frames}
	if shot != "" {
		m.paused.Set(true)
		return shell.ScreenshotUI(o, view, shot)
	}
	// A controller drives it too: the D-pad moves focus (and steps a
	// slider), A confirms, B cancels — Escape, which pauses and resumes.
	var prev app.GamepadState
	return shell.Run(o, shell.Hooks{
		Init: func(*shell.App) (func() ui.Element, error) { return view, nil },
		FrameStart: func(a *shell.App, _ float32, _ []app.MouseEvent, _ []app.KeyEvent) {
			pads := app.Gamepads()
			cur := pads[0]
			a.UI.Gamepad(prev, cur)
			prev = cur
		},
	})
}
