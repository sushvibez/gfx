//go:build linux || windows || js

package workbench

import (
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"
)

// findFont looks for a font in build/fonts beside the program and in the
// folders above it and the working folder. It tries exact paths only.
func findFont(name string) string {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	for _, d := range dirs {
		for range 6 {
			for _, p := range []string{filepath.Join(d, "build", "fonts", name), filepath.Join(d, "fonts", name)} {
				if _, err := os.Stat(p); err == nil {
					return p
				}
			}
			up := filepath.Dir(d)
			if up == d {
				break
			}
			d = up
		}
	}
	return ""
}

// setFonts registers the interface's other faces. One that is missing
// falls back to the interface font.
func setFonts(r *render.Renderer2D) {
	for family, file := range map[string]string{familySemibold: "Inter-SemiBold.ttf", FamilyCode: "JetBrainsMono-Regular.ttf"} {
		if b, err := app.MapFile(findFont(file)); err == nil {
			r.RegisterFont(family, b)
		}
	}
	if b, err := app.MapFile(findFont("JetBrainsMono-Medium.ttf")); err == nil {
		r.RegisterFontStyled(FamilyCode, render.StyleBold, b)
	}
}

// WindowOptions are the options Run opens the window with. The interface is
// set in Inter and code in JetBrains Mono, from build/fonts or fonts beside
// the program or in a folder above it (scripts/fetch-fonts.sh gets them);
// a face that is missing falls back to the system's.
func (s *Workbench) WindowOptions() uishell.Options {
	w, h := s.opts.Width, s.opts.Height
	if w <= 0 || h <= 0 {
		w, h = 1280, 800
	}
	draws3D := false // the window is drawn in full then, and needs no picture to keep
	for _, t := range s.tools {
		draws3D = draws3D || t.Scene3D
	}
	return uishell.Options{
		OneSample: draws3D, // most of its graphics memory otherwise

		Title: s.windowTitle(), Width: w, Height: h, FontSize: fontPx,
		FontPaths: []string{findFont("Inter-Regular.ttf")}, ClearHex: s.theme.Back,
		Undecorated: true, EventDriven: true, EmbedsWindows: s.opts.EmbedsWindows,
		AcceptFiles: true, // a pane takes them with a ui.DropZone
	}
}

// ReservedKeys are the shortcuts that work whatever pane has the keyboard,
// as they stand with the user's own ("Ctrl+Shift+P"). A pane whose window
// belongs to another program has to catch them there and pass them to Key.
func (s *Workbench) ReservedKeys() []string {
	var out []string
	for _, b := range s.keymap.Reserved() {
		out = append(out, b.Keys)
	}
	return out
}

// Hooks connect the workbench to the runner. Encode3D is set only when a tool
// draws 3D, since it costs the window its partial repaints.
func (s *Workbench) Hooks() uishell.Hooks { return hooks(s, func() *Workbench { return s }) }

// Hooks connect the window to the runner, as Workbench.Hooks does. Whether a
// tool draws 3D is taken from the project that shows now: all are to have the
// same tools.
func (w *Window) Hooks() uishell.Hooks {
	h := hooks(w, w.Current)
	h.Paused = func(*uishell.App) bool { return w.away }
	return h
}

// surface is what a window or a capture drives: a Workbench or a Window.
type surface interface {
	View() ui.Element
	Close() error
	frame(dt float32, mouse []app.MouseEvent, ks []app.KeyEvent)
	encode3D(enc *gpu.CommandEncoder) error
	attach(a *uishell.App)
	detach()
}

func hooks(s surface, shown func() *Workbench) uishell.Hooks {
	h := uishell.Hooks{
		Init: func(a *uishell.App) (func() ui.Element, error) {
			s.attach(a)
			return s.View, nil
		},
		FrameStart: func(a *uishell.App, dt float32, mouse []app.MouseEvent, ks []app.KeyEvent) { s.frame(dt, mouse, ks) },
		DragRegion: func(_ *uishell.App, x, y float32) bool { return shown().dragRegion(x, y) },
		MinSize:    func(*uishell.App) (int, int) { return 480, 320 },
		Close:      func(*uishell.App) { _ = s.Close() },
	}
	for _, t := range shown().tools {
		if t.Scene3D {
			h.Offscreen3D = true
			h.Active = func(*uishell.App) bool { return shown().animating() }
			h.Encode3D = func(_ *uishell.App, enc *gpu.CommandEncoder, _, _ *gpu.TextureView) error { return s.encode3D(enc) }
		}
	}
	return h
}

func (w *Window) encode3D(enc *gpu.CommandEncoder) error { return w.cur.wb.encode3D(enc) }

// attach gives the workbench its renderer and window.
func (s *Workbench) attach(a *uishell.App) {
	setFonts(a.R2)
	s.join(a)
	if a.Win != nil {
		a.Win.OnCloseRequest = s.mayClose
		s.setIcon(a.Win)
	}
}

// setIcon gives the window the logo, for the taskbar and Alt+Tab. A window
// without one still works.
func (s *Workbench) setIcon(w *app.Window) {
	switch {
	case s.opts.Mark != nil:
		var all []image.Image
		for _, px := range []int{16, 20, 24, 32, 40, 48, 64, 128} {
			all = append(all, s.opts.Mark(px))
		}
		_ = w.SetIcon(all...)
	case s.opts.Logo != nil:
		_ = w.SetIcon(s.opts.Logo.Picture(64))
	}
}

const logoSize = 20

// logo is the mark at the left end of the title bar, nil without one. A
// picture is made for the display's scale, so that it is not resized again.
func (s *Workbench) logo() ui.Element {
	switch {
	case s.opts.Mark != nil && s.app != nil && s.app.R2 != nil:
		px := int(math.Round(float64(logoSize * s.app.R2.Scale())))
		if s.mark == nil || s.mark.W != px {
			if s.mark != nil {
				s.mark.Release()
			}
			img := image.NewNRGBA(image.Rect(0, 0, px, px))
			src := s.opts.Mark(px)
			draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
			s.mark = s.app.R2.NewImage(px, px, img.Pix)
		}
		return ui.Img(s.mark, logoSize, logoSize)
	case s.opts.Mark == nil && s.opts.Logo != nil:
		return ui.SVG(s.opts.Logo, logoSize, logoSize)
	}
	return nil
}

// Device is what the window draws on, nil before it is open. Its
// Allocations tell what is kept in graphics memory.
func (s *Workbench) Device() *gpu.Device {
	if s.app == nil {
		return nil
	}
	return s.app.Device
}

func (s *Workbench) detach() { s.app = nil }

func (s *Workbench) encode3D(enc *gpu.CommandEncoder) error {
	for _, id := range s.shownNow() {
		if h := s.panes[id]; h != nil {
			if r, ok := h.pane.(Renderer3D); ok {
				if err := r.Encode3D(enc); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// mayClose answers a request to close the window that did not come from the
// workbench: Alt+F4, the taskbar. Work in a pane is asked about first.
func (s *Workbench) mayClose() bool {
	if s.closing {
		return true
	}
	if keep, _ := s.keepers(""); s.busy("") == "" && len(keep) == 0 {
		return true
	}
	s.quit()
	return false
}

// Run opens the window and returns when it is closed.
func (s *Workbench) Run() error { return uishell.Run(s.WindowOptions(), s.Hooks()) }

// Close closes every pane, and then what OnClose was given.
func (s *Workbench) Close() error {
	s.build++
	s.stopCopying()
	s.dropTips()
	core.SetExternalAnimation(s, false)
	if s.mark != nil {
		s.mark.Release()
		s.mark = nil
	}
	s.gone.stop()
	s.watch.none = true // from here on
	s.unwatch()
	s.drafts.ending = true
	err := s.closePanesOf("")
	s.closeDrafts()
	s.saveTyped()
	list := s.onClose
	s.onClose = nil
	for _, f := range slices.Backward(list) {
		f()
	}
	return err
}
