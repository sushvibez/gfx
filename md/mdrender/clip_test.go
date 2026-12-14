package mdrender

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/md"
)

// mixed is a document of everything whose ops are not in order of height.
func mixed(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "# H %d\n\ntext with ![tall](t.png) a picture and more words that wrap x<sup>2</sup>\n\n"+
			"> quote\n>\n> > nested\n> > ```\n> > code\n> > ```\n>\n> more\n\n"+
			"| a | b |\n|---|---|\n| a cell of many words that wraps | 2 |\n| 3 | 4 |\n\n- [x] done\n- [ ] not\n\n", i)
	}
	return b.String()
}

// DrawIn's choice of ops is exactly the ops that reach into the view, in
// paint order, whatever order their heights are in.
func TestEachIn(t *testing.T) {
	docs := map[string]string{
		"mixed":     mixed(20),
		"one quote": "> " + strings.ReplaceAll(mixed(20), "\n", "\n> "),
		"one code":  "```\n" + strings.Repeat("line\n", 900) + "```",
		"one table": "| a | b |\n|---|---|\n" + strings.Repeat("| a cell of many words that wraps | 2 |\n", 300),
		"empty":     "",
	}
	for name, src := range docs {
		p := LayoutImages(md.Parse(src), 200, DarkStyle(10), cm, sizes{"t.png": {40, 90}})
		for top := float32(-200); top < p.H+200; top += 37 {
			bottom := top + 150
			var want, got []*Op
			for i := range p.Ops {
				o := &p.Ops[i]
				h := o.H
				if o.Kind == OpText {
					h = p.lineH(*o)
				}
				if o.Y+h >= top && o.Y <= bottom {
					want = append(want, o)
				}
			}
			p.eachIn(top, bottom, func(o *Op) { got = append(got, o) })
			// Every op that shows, in order; the others are its margin.
			j := 0
			for _, o := range got {
				if j < len(want) && o == want[j] {
					j++
				}
				if o.Y > bottom+30 || (o.Kind == OpText && o.Y+p.lineH(*o) < top-30) {
					t.Errorf("%s at %v: drew %+v, far out of view", name, top, *o)
				}
			}
			if j != len(want) {
				t.Fatalf("%s at %v: %d of the %d visible ops drawn", name, top, j, len(want))
			}
		}
		n := 0
		p.eachIn(-1e9, 1e9, func(*Op) { n++ })
		if n != len(p.Ops) {
			t.Errorf("%s: %d of %d ops with everything in view", name, n, len(p.Ops))
		}
	}
}

// The order of ops is the order of painting, not of height: were that to
// change, DrawIn could be a binary search.
func TestOpsAreNotInHeightOrder(t *testing.T) {
	for _, src := range []string{"> a\n>\n> b", "| a | b |\n|---|---|\n| a cell of many words that wraps here | 2 |"} {
		p := Layout(md.Parse(src), 100, DarkStyle(10), cm)
		sorted := true
		for i := 1; i < len(p.Ops); i++ {
			sorted = sorted && p.Ops[i].Y >= p.Ops[i-1].Y
		}
		if sorted {
			t.Errorf("%q laid out in height order", src)
		}
	}
}

// RectsIn is Rects without those out of view.
func TestRectsIn(t *testing.T) {
	p := Layout(md.Parse(mixed(10)), 200, DarkStyle(10), cm)
	a, _ := p.Start()
	b, _ := p.End()
	var want []Rect
	for _, r := range p.Rects(a, b) {
		if r.Y+r.H >= 300 && r.Y <= 400 {
			want = append(want, r)
		}
	}
	got := p.RectsIn(a, b, 300, 400)
	if len(want) == 0 || len(got) != len(want) {
		t.Fatalf("%d rects in view, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("rect %d is %v, want %v", i, got[i], want[i])
		}
	}
}
