//go:build linux || windows

package workbench

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/navcube"
)

// cubePane has a renderer of its own, as a tab with a 3D view does.
type cubePane struct{ cube *navcube.Cube }

func (cubePane) ID() string                  { return "cube" }
func (cubePane) Title() string               { return "" }
func (p cubePane) View() ui.Element          { return p.cube.Viewport(120, nil) }
func (cubePane) SetFocused(bool)             {}
func (cubePane) HandleKey(app.KeyEvent) bool { return false }
func (p cubePane) Close() error              { p.cube.Release(); return nil }

// A closed window leaves nothing on the GPU: one object that is forgotten
// keeps the device, and all its memory.
func TestCloseReleasesTheGPU(t *testing.T) {
	made := false
	w := New(Options{ConfigDir: t.TempDir(), Project: t.TempDir(), Theme: "dark", Sync: true,
		Tools: []Tool{FilesTool(), {ID: "cube", Title: "Cube", Slot: dock.Main, Open: true, New: func(ctx Context) (Pane, error) {
			c, err := navcube.New(ctx.App.Device, ctx.App.Queue, ctx.App.Format, ctx.App.R2, navcube.Options{Axes: true})
			made = err == nil
			return cubePane{c}, err
		}}}})
	r, err := NewCaptureRenderer()
	if err != nil {
		w.Close()
		t.Skip("no GPU to draw with: ", err)
	}
	c, err := r.Capture(w, 900, 600, 1.25)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if !made {
		t.Fatal("the cube was not made")
	}
	held := "not asked"
	r.free[0] = func() { held = r.inst.Held(); r.inst.Release() }
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	r.Release()
	if held != "" {
		t.Error("still held: ", held)
	}
}
