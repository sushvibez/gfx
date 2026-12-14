package ui

import (
	"math/rand"
	"testing"
)

// pathRec is one element of a tree in the plain form of the diff: by path.
type pathRec struct {
	rect, sub Rect
	sig       uint64
	el        Element
	clean     bool
}

// pathDiff is the diff spelled out with maps: a record per path from the
// root, looked up in last frame's.
func pathDiff(prev map[string]pathRec, root Element) (cur map[string]pathRec, damage Rect) {
	cur = map[string]pathRec{}
	add := func(r Rect) { damage = unionRect(damage, r) }
	var walk func(e Element, path string) pathRec
	walk = func(e Element, path string) pathRec {
		rec := pathRec{rect: paintBoundsOf(e), el: e}
		was, had := prev[path]
		if ps, ok := e.(interface{ paintSig() uint64 }); ok {
			rec.sig = ps.paintSig()
			rec.clean = had && was.sig == rec.sig
		} else {
			rec.clean = had && was.el == e
		}
		rec.clean = rec.clean && was.rect == rec.rect
		if !rec.clean {
			add(rec.rect)
			add(was.rect)
		}
		rec.sub = rec.rect
		for i, c := range Children(e) {
			if c == nil {
				continue
			}
			in := walk(c, path+"/"+string(rune('0'+i)))
			rec.sub = unionRect(rec.sub, in.sub)
			rec.clean = rec.clean && in.clean
		}
		cur[path] = rec
		return rec
	}
	walk(root, "")
	for path, rec := range prev {
		if _, ok := cur[path]; !ok {
			add(rec.sub)
		}
	}
	return cur, damage
}

// TestDiffMatchesPaths changes a tree at random, boxes added, removed, moved
// and recoloured, kept or rebuilt, and holds the diff to the plain form: the
// same damage, and the same subtrees clean.
func TestDiffMatchesPaths(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var gen func(depth int) Element
	gen = func(depth int) Element {
		switch n := rng.Intn(9); {
		case n == 0:
			return &gapsEl{kids: []Element{gen(0), nil, gen(0), nil}}
		case n == 1:
			return &countingLeaf{n: new(int), sig: uint64(rng.Intn(3))}
		}
		d := Div().Size(float32(5+rng.Intn(40)), float32(5+rng.Intn(40))).Bg(RGB(uint32(rng.Intn(3))))
		for i := rng.Intn(5); i > 0 && depth > 0; i-- {
			c := gen(depth - 1)
			if rng.Intn(4) == 0 {
				c = Anchored(c, "", Anchors{})
			}
			d.Children(c)
		}
		return d
	}
	// mutate changes one place in the tree.
	var mutate func(e Element, depth int)
	mutate = func(e Element, depth int) {
		if g, ok := e.(*gapsEl); ok {
			if i := rng.Intn(len(g.kids)); g.kids[i] == nil {
				g.kids[i] = gen(1)
			} else {
				g.kids[i] = nil
			}
			return
		}
		d, ok := e.(*DivEl)
		if !ok {
			if c := Children(e); len(c) > 0 {
				mutate(c[0], depth)
			}
			return
		}
		if n := len(d.children); n > 0 && rng.Intn(3) > 0 {
			mutate(d.children[rng.Intn(n)], depth-1)
			return
		}
		switch at := rng.Intn(len(d.children) + 1); rng.Intn(4) {
		case 0:
			d.Bg(RGB(uint32(rng.Intn(3))))
		case 1:
			d.Size(float32(5+rng.Intn(40)), 20)
		case 2:
			if depth > 0 {
				kids := append([]Element(nil), d.children[:at]...)
				d.children = append(append(kids, gen(depth-1)), d.children[at:]...)
			}
		case 3:
			if at < len(d.children) {
				d.children = append(append([]Element(nil), d.children[:at]...), d.children[at+1:]...)
			}
		}
	}
	for round := 0; round < 60; round++ {
		root := gen(4)
		u := New(nil, nil, func() Element { return root })
		u.EnableDamage(true)
		var prev map[string]pathRec
		for step := 0; step < 30; step++ {
			switch rng.Intn(12) {
			case 0: // nothing changes
			case 1:
				root = gen(4)
			default:
				mutate(root, 4)
			}
			u.Layout(300, 300)
			u.PrepareDamage()
			cur, want := pathDiff(prev, root)
			if got := u.dmg.rect; got != want {
				t.Fatalf("round %d step %d: damage %v, want %v", round, step, got, want)
			}
			if len(u.dmg.cur) != len(cur) {
				t.Fatalf("round %d step %d: %d records, want %d", round, step, len(u.dmg.cur), len(cur))
			}
			for path, w := range cur {
				got := u.dmg.record(w.el)
				if got == nil || got.el != w.el || got.sub != w.sub || got.clean != w.clean {
					t.Fatalf("round %d step %d at %q: %+v, want %+v", round, step, path, got, w)
				}
			}
			prev = cur
		}
	}
}

// gapsEl is a container some of whose children are nil.
type gapsEl struct {
	countingLeaf
	kids []Element
}

func (g *gapsEl) childElems() []Element { return g.kids }
func (g *gapsEl) layout(ctx *Context, r Rect) {
	g.rect = r
	for i, c := range g.kids {
		if c != nil {
			c.layout(ctx, Rect{r.X + float32(i*10), r.Y, 10, 10})
		}
	}
}

// TestDiffUsesNoMap: the elements a page is made of are found by their
// index, and a diff allocates nothing.
func TestDiffUsesNoMap(t *testing.T) {
	root := Div().Col().Children(Text("a", RGB(1)), Div().Children(Div(), &ImageEl{}), &SVGEl{}, Grid(1, 1))
	u := New(nil, nil, func() Element { return root })
	u.EnableDamage(true)
	u.Layout(100, 100)
	u.PrepareDamage()
	if n := len(u.dmg.info); n != 0 {
		t.Errorf("%d elements looked up in a map", n)
	}
	if n := testing.AllocsPerRun(20, u.PrepareDamage); n > 0 {
		t.Errorf("a diff allocates %v times", n)
	}
}

func BenchmarkDiff(b *testing.B) {
	rows := make([]Element, 1250)
	for i := range rows {
		rows[i] = Div().Row().Children(Div().Size(8, 8).Bg(RGB(1)), Div().Size(9, 9).HoverBg(RGB(3)), Div().Size(5, 5))
	}
	root := Div().Col().Children(rows...)
	u := New(nil, nil, func() Element { return root })
	u.EnableDamage(true)
	u.Layout(400, 400)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		u.PrepareDamage()
	}
}
