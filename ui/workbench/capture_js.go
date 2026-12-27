package workbench

import (
	"errors"
	"image"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// Capture draws without a window. The web has no such thing: NewCapture
// fails there, and gfx.captureFrame() takes the picture of a running page.
type Capture struct{ W, H int }

var errNoCapture = errors.New("workbench: drawing without a window is for the desktop; on the web use gfx.captureFrame()")

// CaptureRenderer and ShareCaptures are there for programs that build for
// the web too.
type CaptureRenderer struct{}

func NewCaptureRenderer() (*CaptureRenderer, error) { return nil, errNoCapture }
func (*CaptureRenderer) Release()                   {}
func (*CaptureRenderer) Capture(*Workbench, int, int, float32) (*Capture, error) {
	return nil, errNoCapture
}
func (*CaptureRenderer) CaptureWindow(*Window, int, int, float32) (*Capture, error) {
	return nil, errNoCapture
}
func ShareCaptures() (release func()) { return func() {} }

func NewCapture(*Workbench, int, int, float32) (*Capture, error)      { return nil, errNoCapture }
func NewWindowCapture(*Window, int, int, float32) (*Capture, error)   { return nil, errNoCapture }
func (*Capture) UI() *ui.UI                                           { return nil }
func (*Capture) Send(mouse []app.MouseEvent, ks []app.KeyEvent) error { return errNoCapture }
func (*Capture) Frame() error                                         { return errNoCapture }
func (*Capture) Image() (*image.RGBA, error)                          { return nil, errNoCapture }
func (*Capture) Save(string) error                                    { return errNoCapture }
func (*Capture) Close() error                                         { return nil }
