//go:build linux || windows

package model

import (
	"math"
	"slices"
	"testing"
	"time"
)

// waves is a model of n parts, each a sheet of cells x cells squares.
func waves(n, cells int) *Model {
	m := &Model{Unit: "mm"}
	for k := range n {
		p := Part{Name: "sheet"}
		for i := range cells + 1 {
			for j := range cells + 1 {
				x, y := 100*float64(i)/float64(cells), 100*float64(j)/float64(cells)
				p.Points = append(p.Points, [3]float32{float32(x), float32(y), float32(float64(20*k) + 3*math.Sin(x/9)*math.Cos(y/7))})
				if i < cells && j < cells {
					a := uint32(i*(cells+1) + j)
					b := a + uint32(cells) + 1
					p.Triangles = append(p.Triangles, [3]uint32{a, b, b + 1}, [3]uint32{a, b + 1, a + 1})
				}
			}
		}
		m.Parts = append(m.Parts, p)
	}
	return m
}

func (w *window) until(what string, ok func() bool) {
	w.t.Helper()
	for end := time.Now().Add(time.Minute); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			w.t.Fatal("within a minute not: ", what)
		}
		w.send(nil)
	}
	w.send(nil)
}

// TestLargeModel: 2.5 million triangles come to the graphics card in portions,
// also after they were let go, and half of them may be let go too. No frame
// takes long; the limit is generous, for slow computers.
func TestLargeModel(t *testing.T) {
	w := openWith(t, "dark", false, give(waves(5, 500)))
	drawn := func() bool { return w.v != nil && w.v.scene != nil && w.v.paint != nil && !w.v.fresh && !w.v.dirty }
	w.until("the model", drawn)
	before := w.image()
	limit := func(when string) {
		t.Helper()
		if t.Logf("%s: %v", when, w.c.Longest.Round(time.Millisecond)); w.c.Longest > 700*time.Millisecond {
			t.Errorf("%s: a frame took %v", when, w.c.Longest)
		}
		w.c.Longest = 0
	}
	limit("opening")

	w.v.LetGo()
	if err := w.v.MakeAgain(); err != nil {
		t.Fatal(err)
	}
	w.until("the model again", drawn)
	limit("again")
	if !slices.Equal(before.Pix, w.image().Pix) {
		t.Error("the picture is another one")
	}

	// A part of it is there, and goes.
	w.v.LetGo()
	w.v.scene.build()
	w.v.scene.sent = false
	p, err := newPainter(w.v.ctx.App.Device, w.v.ctx.App.R2)
	if err != nil {
		t.Fatal(err)
	}
	all := len(w.v.scene.batches)
	if done, err := p.send(w.v.scene); done || err != nil || len(p.batches) == 0 || len(p.batches) == all {
		t.Fatalf("done %v, %v, %d of %d batches", done, err, len(p.batches), all)
	}
	p.release()
	if len(w.v.scene.batches) != all {
		t.Fatal("the scene has lost what was not sent")
	}
	if err := w.v.MakeAgain(); err != nil {
		t.Fatal(err)
	}
	w.until("the model a third time", drawn)
	if !slices.Equal(before.Pix, w.image().Pix) {
		t.Error("the picture is another one")
	}
}
