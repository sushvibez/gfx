package ui

import (
	"fmt"
	"testing"
)

// boxPage is a page of about 500 boxes: cards of rows in a wrapping row,
// sized by flex, with an anchored overlay of edges in each.
func boxPage(anchors bool) Element {
	page := Div().P(8).Gap(8)
	for i := 0; i < 10; i++ {
		row := Div().Row().Gap(8)
		for j := 0; j < 5; j++ {
			card := Div().Grow().P(4).Gap(4)
			for k := 0; k < 4; k++ {
				card.Children(Div().Row().Gap(2).Children(Div().Size(10, 10), Div().Grow()))
			}
			if anchors {
				card = Div().Grow().H(80).AnchorMode().Children(
					Anchored(Div(), "bg", Anchors{Fill: "parent"}),
					Anchored(Div().Size(10, 10), "a", Anchors{Left: &AnchorLink{Target: "parent", Edge: EdgeLeft}}),
					Anchored(Div().Size(10, 10), "b", Anchors{Left: &AnchorLink{Target: "a", Edge: EdgeRight}}),
					Anchored(Div().Size(10, 10), "", Anchors{CenterIn: "b"}),
				)
			}
			row.Children(card)
		}
		page.Children(row)
	}
	return page
}

// TestLayoutAllocs: laying out a tree already built allocates nothing,
// flex or anchors.
func TestLayoutAllocs(t *testing.T) {
	for _, anchors := range []bool{false, true} {
		layout := layoutPage(anchors)
		layout()
		if got := testing.AllocsPerRun(20, layout); got > 0 {
			t.Errorf("anchors %v: %v allocations a layout", anchors, got)
		}
	}
}

// TestScratch: what is lent is never written by what is lent after it, also
// when the block grows under it, and keeps nothing once given back.
func TestScratch(t *testing.T) {
	var s scratch[int]
	var use func(depth, n int)
	use = func(depth, n int) {
		a := s.take(n)
		defer s.give(a)
		a = a[:0]
		for i := 0; i < n; i++ {
			a = append(a, depth*1000+i)
			if depth < 6 {
				use(depth+1, n*2)
			}
		}
		for i, v := range a {
			if v != depth*1000+i {
				t.Fatalf("depth %d: slot %d holds %d", depth, i, v)
			}
		}
	}
	use(0, 3)
	if s.n != 0 {
		t.Errorf("%d still lent", s.n)
	}
	for _, v := range s.buf {
		if v != 0 {
			t.Fatal("a value was left behind")
		}
	}
}

// TestAnchorLayoutMany: a container with more anchored items than are kept
// in a list places them the same.
func TestAnchorLayoutMany(t *testing.T) {
	chain := func(n int) []float32 {
		root := Div().AnchorMode()
		var els []*AnchorEl
		for i := n - 1; i >= 0; i-- { // each waits for the one declared after it
			a := Anchors{Left: &AnchorLink{Target: "parent", Edge: EdgeLeft}}
			if i > 0 {
				a = Anchors{Left: &AnchorLink{Target: fmt.Sprint("i", i-1), Edge: EdgeRight}}
			}
			el := Anchored(Div().Size(3, 3), fmt.Sprint("i", i), a)
			els = append(els, el)
			root.Children(el)
		}
		root.layout(&Context{}, Rect{0, 0, 500, 100})
		var xs []float32
		for _, el := range els {
			xs = append(xs, el.bounds().X)
		}
		return xs
	}
	for _, n := range []int{30, 32, 33, 90} {
		for i, x := range chain(n) {
			if want := float32(3 * (n - 1 - i)); x != want {
				t.Fatalf("%d items: item %d at %v, want %v", n, n-1-i, x, want)
			}
		}
	}
}

func layoutPage(anchors bool) func() {
	root := boxPage(anchors)
	u := New(nil, nil, func() Element { return root })
	return func() { u.Layout(1000, 800) }
}

func BenchmarkLayoutBoxes(b *testing.B) {
	for _, c := range []struct {
		name    string
		anchors bool
	}{{"flex", false}, {"anchors", true}} {
		b.Run(c.name, func(b *testing.B) {
			layout := layoutPage(c.anchors)
			layout()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				layout()
			}
		})
	}
}
