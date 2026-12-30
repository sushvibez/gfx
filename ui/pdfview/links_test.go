//go:build linux || windows

package pdfview

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestLinks(t *testing.T) {
	var opened []string
	openURL = func(u string) error { opened = append(opened, u); return nil }
	defer func() { openURL = app.OpenURL }()
	for _, theme := range []string{"dark", "light"} {
		opened = nil
		pages := numbered(40)
		pages[0] = "BT /F 14 Tf 30 340 Td (Chapter two, page 21) Tj 0 -40 Td (example.org) Tj 0 -40 Td (A program) Tj ET"
		data := bytes.Replace(sheets(pages...), []byte("/MediaBox"), []byte(`/Annots [
<< /Subtype /Link /Rect [30 335 180 355] /Dest [43 0 R /XYZ 0 200 0] >>
<< /Subtype /Link /Rect [30 295 180 315] /A << /S /URI /URI (https://example.org/a) >> >>
<< /Subtype /Link /Rect [30 255 180 275] /A << /S /URI /URI (file:///C:/x.exe) >> >>] /MediaBox`), 1)
		w := open(t, theme, data)
		v := w.v
		to := func(y float64) (float32, float32) { return w.at(0, 60, y) }

		// The hand and where it leads, before anything is clicked.
		x, y := to(55)
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
		w.settle()
		w.shows("To page 21")
		w.save("links_over_" + theme)
		was := v.y
		w.click(x, y)
		w.settle()
		if p := &v.pages[20]; v.current() != 20 || abs(v.y-(p.top+p.strip()+200*v.last-gap/2)) > 1 || v.hasSel() {
			t.Errorf("the link leads to page %d, %v", v.current()+1, v.y)
		}
		w.save("links_there_" + theme)
		w.press("Back to page 1")
		if abs(v.y-was) > 1 || len(v.back) != 0 {
			t.Errorf("back at %v, not %v", v.y, was)
		}
		w.click(to(55))
		w.key(app.KeyEvent{Key: app.KeyLeft, Alt: true})
		if abs(v.y-was) > 1 {
			t.Errorf("Alt+Left: at %v, not %v", v.y, was)
		}

		// An address is asked about, and not opened by a No.
		w.click(to(95))
		w.settle()
		w.shows("Open")
		w.save("links_ask_" + theme)
		w.press("Cancel")
		if len(opened) > 0 {
			t.Fatal("opened without a yes: ", opened)
		}
		w.click(to(95))
		w.settle()
		w.press("Open")
		if len(opened) != 1 || opened[0] != "https://example.org/a" {
			t.Errorf("opened: %v", opened)
		}
		w.click(to(135))
		w.settle()
		if len(opened) != 1 {
			t.Errorf("a program was opened: %v", opened)
		}

		// Drawing over a link selects its text.
		x0, y0 := w.at(0, 40, 55)
		x1, y1 := w.at(0, 120, 55)
		w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x0, Y: y0}})
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x1, Y: y1}})
		w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x1, Y: y1}})
		w.settle()
		if !v.hasSel() || v.current() != 0 {
			t.Errorf("drawing over a link: page %d, selected %v", v.current()+1, v.hasSel())
		}
	}
}
