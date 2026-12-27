//go:build linux && !android

package app

import (
	"errors"
	"image"
	"image/color"
	"unsafe"
)

// SetIcon sets the window's icon (_NET_WM_ICON: the taskbar and the
// window switcher read it), which may be given in several sizes.
func (w *Window) SetIcon(sizes ...image.Image) error {
	// Format-32 property data is C longs (8 bytes here): for each size its
	// width, height, then one unpremultiplied ARGB pixel per long.
	var data []uint64
	for _, img := range sizes {
		b := img.Bounds()
		if b.Empty() {
			return errors.New("app: empty icon")
		}
		data = append(data, uint64(b.Dx()), uint64(b.Dy()))
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				data = append(data, uint64(c.A)<<24|uint64(c.R)<<16|uint64(c.G)<<8|uint64(c.B))
			}
		}
	}
	if len(data) == 0 {
		return errors.New("app: no icon")
	}
	prop := xInternAtom(w.display, "_NET_WM_ICON", 0)
	const xaCardinal = 6
	xChangeProperty(w.display, w.win, prop, xaCardinal, 32, 0 /*PropModeReplace*/, uintptr(unsafe.Pointer(&data[0])), int32(len(data)))
	xFlush(w.display)
	return nil
}
