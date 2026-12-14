package ui

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/sushvibez/gfx/core"
)

// TestImageLoadsTakeTurns: no more decodes run at once than may (one in the
// browser, whose frames they hold up), and each is collected by a layout. It
// needs no GPU, so it runs on every platform.
func TestImageLoadsTakeTurns(t *testing.T) {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 300, 200))); err != nil {
		t.Fatal(err)
	}
	cells := make([]ImageCell, 10)
	row := Div().Row()
	for i := range cells {
		cells[i].Data = b.Bytes()
		row.Children(LazyImage(&cells[i], 10, 10))
	}
	u := New(nil, nil, func() Element { return row })
	u.Layout(200, 50)
	for i := range cells {
		cells[i].ask(20)
	}
	for frame := 0; core.ExternalAnimating(); frame++ {
		if frame > 1000 {
			t.Fatal("the decodes do not end")
		}
		if n := len(imageLoads.running); n > maxImageLoads() {
			t.Fatalf("%d decodes at once, want at most %d", n, maxImageLoads())
		}
		time.Sleep(time.Millisecond) // between two frames the others run
		u.Layout(200, 50)
	}
	for i := range cells {
		if ld := cells[i].ready; ld == nil || ld.pix == nil || ld.pix.Rect.Dx() != 20 || ld.atSource {
			t.Errorf("image %d: not decoded for its box", i)
		}
	}
}
