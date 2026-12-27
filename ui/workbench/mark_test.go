//go:build linux || windows

package workbench

import (
	"image"
	"image/color"
	"slices"
	"testing"
)

// TestMark: a picture as the logo is asked for in the size that is drawn.
func TestMark(t *testing.T) {
	var asked []int
	s := New(Options{Sync: true, Mark: func(px int) image.Image {
		asked = append(asked, px)
		img := image.NewNRGBA(image.Rect(0, 0, px, px))
		for i := range px * px {
			img.SetNRGBA(i%px, i/px, color.NRGBA{R: 250, G: 100, B: 10, A: 255})
		}
		return img
	}})
	c, err := NewCapture(s, 900, 600, 1.5)
	if err != nil {
		t.Skip("no graphics: ", err)
	}
	defer c.Close()
	for range 3 {
		s.Redraw()
		c.Frame()
	}
	img, err := c.Image()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []int{30}) {
		t.Errorf("asked for %v, want one of 30", asked)
	}
	r, g, b, _ := img.At(30, titleH*3/4).RGBA()
	if r>>8 != 250 || g>>8 != 100 || b>>8 != 10 {
		t.Errorf("the title bar has %d %d %d there", r>>8, g>>8, b>>8)
	}
}
