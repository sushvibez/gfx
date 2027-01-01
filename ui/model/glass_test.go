//go:build linux || windows

package model

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// TestGlass: a part, or one of its faces, can be seen through, also in a section and
// by X-ray; a part is the same wherever it stands in the list.
func TestGlass(t *testing.T) {
	scene := func(order ...int) *Model {
		box := block("case", Point{0, 0, 0}, Point{60, 40, 30})
		box.Color = ui.RGBA{R: 0.2, G: 0.4, B: 0.9, A: 0.3}
		in := block("core", Point{20, 10, 5}, Point{40, 30, 25})
		in.Color = ui.RGB(0xd04020)
		lid := block("lid", Point{80, 0, 0}, Point{120, 40, 30})
		lid.Color = ui.RGB(0x40a060)
		lid.Alpha = make([]uint8, len(lid.Points))
		for i := range lid.Alpha {
			lid.Alpha[i] = 255
		}
		top := lid.Faces[1] // at the top
		for _, tri := range lid.Triangles[top.From:top.To] {
			for _, k := range tri {
				lid.Alpha[k] = 60
			}
		}
		all := []Part{box, in, lid}
		m := &Model{Unit: "mm"}
		for _, i := range order {
			m.Parts = append(m.Parts, all[i])
		}
		return m
	}
	red := func(c [3]int) bool { return c[0] > c[2]+15 }
	through, clear := Point{30, 20, 25}, Point{55, 36, 30} // the core's top, and a place of the case without it
	var first [3]int
	for i, order := range [][]int{{0, 1, 2}, {2, 1, 0}} {
		w := open(t, "dark", give(scene(order...)))
		if len(w.v.scene.glass) != 2 {
			t.Fatalf("seen through are %v", w.v.scene.glass)
		}
		w.key('g', 0)
		w.key('0', 0)
		on, beside := w.pixel(through), w.pixel(clear)
		if !red(on) || red(beside) || on == beside {
			t.Errorf("order %v: over the core %v, beside it %v", order, on, beside)
		}
		if i == 0 {
			first = on
			w.save("model-glass-dark")
		} else if d := on[0] - first[0]; d > 3 || d < -3 {
			t.Errorf("it looks otherwise in another order: %v, %v", on, first)
		}
		if i > 0 {
			continue
		}
		side, top := w.pixel(Point{120, 20, 15}), w.pixel(Point{100, 20, 30})
		if side == top {
			t.Errorf("the lid's top looks like its side: %v", top)
		}
		w.press("case")
		if c := w.pixel(through); c[0] <= w.pixel(clear)[0]+10 {
			t.Error("what is chosen hides what is in it")
		}
		w.save("model-glass-chosen-dark")
		w.key(0, app.KeyEscape)
		w.key('s', 0)
		w.press("Section across Y")
		core := 0
		for _, x := range []float64{22, 26, 30, 34, 38} { // the cut of the core is over that of the case
			if red(w.pixel(Point{x, 20, 14.3})) {
				core++
			}
		}
		if core < 4 { // one may be on its hatching
			t.Errorf("of the core's cut %d places in 5 show", core)
		}
		w.click(Point{30, 20, 15}, 1, false)
		if l := w.v.sel; len(l) != 1 || l[0].part != 1 {
			t.Errorf("a click on it selects %v", l)
		}
		w.key(0, app.KeyEscape)
		w.save("model-glass-section-dark")
		w.key('s', 0)
		w.key('x', 0)
		w.save("model-glass-xray-dark")
		w.key('x', 0)
		w.s.SetTheme("light")
		w.send(nil)
		w.save("model-glass-light")
	}
}
