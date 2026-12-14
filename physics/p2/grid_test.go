package p2

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// scanAll makes every lookup in w test all bodies, as a plain loop would: it
// adds a list of bodies that is too long to be worth using.
func scanAll(w *World) *World {
	w.sizes = append(w.sizes, gridSize{k: -2, bodies: make([]int32, 1<<14)})
	return w
}

// twin is a world that uses its grid and one that does not, with the same
// bodies.
type twin struct {
	t         *testing.T
	grid, all *World
	ids       []BodyID
	r         *rand.Rand
	at        core.Vec2 // the middle of the level
}

func (w *twin) f(lo, hi float32) float32 { return lo + (hi-lo)*w.r.Float32() }

// pos is a place in the level, half the time on a half-unit lattice so that
// shapes often just touch.
func (w *twin) pos() core.Vec2 {
	p := core.V2(w.f(-60, 60), w.f(-20, 20))
	if w.r.Intn(2) == 0 {
		p = core.V2(math32.Round(p.X*2)/2, math32.Round(p.Y*2)/2)
	}
	return w.at.Add(p)
}

func (w *twin) shape() Shape {
	size := func() float32 {
		switch w.r.Intn(40) {
		case 0:
			return w.f(1, 12)
		case 1:
			return w.f(0.001, 0.05)
		case 2, 3, 4, 5, 6, 7, 8, 9, 10, 11:
			return w.f(0.1, 1.2)
		}
		return float32(1+w.r.Intn(4)) / 4
	}
	switch w.r.Intn(4) {
	case 0:
		return Circle(size())
	case 1:
		return Slope(size(), size(), w.r.Intn(2)*2-1)
	}
	return Box(size(), size())
}

// both runs fn, which must do the same to both worlds.
func (w *twin) both(fn func(w *World)) {
	fn(w.grid)
	fn(w.all)
}

func (w *twin) add() {
	s, p, l := w.shape(), w.pos(), Layer(1+w.r.Intn(3))
	kind, v := w.r.Intn(8), core.V2(w.f(-8, 8), w.f(-8, 8))
	w.both(func(world *World) {
		var id BodyID
		switch kind {
		case 0, 1:
			// Only against each other, and none a slope: a circle whose
			// centre is on a slope's surface is thrown to no number.
			if s.Kind == KindSlope {
				s = Circle(0.4)
			}
			id = world.AddDynamic(s, p, l|8, 1, Material{Friction: 0.5})
			world.SetCollideMask(id, 8)
			world.SetVelocity(id, v)
		case 2:
			id = world.AddArea(s, p, l, 3)
		case 3:
			id = world.AddOneWay(1.5, 0.1, p, l)
		case 4:
			id = world.AddPlatform(1.5, 0.2, p, l)
		default:
			id = world.Add(s, p, l)
		}
		if world == w.grid {
			w.ids = append(w.ids, id)
		}
	})
}

// edit changes the level at random.
func (w *twin) edit() {
	for range 40 {
		k := w.r.Intn(len(w.ids))
		id := w.ids[k]
		switch w.r.Intn(6) {
		case 0:
			w.add()
		case 1:
			w.both(func(w *World) { w.Remove(id) })
			w.ids[k] = w.ids[len(w.ids)-1]
			w.ids = w.ids[:len(w.ids)-1]
		case 2:
			s := w.shape()
			if s.Kind == KindSlope && w.grid.bodies[id.index].dynamic {
				break
			}
			w.both(func(w *World) { w.SetShape(id, s) })
		case 3:
			p := w.pos()
			w.both(func(w *World) { w.SetPos(id, p) })
		default: // a small step
			d := core.V2(w.f(-0.3, 0.3), w.f(-0.3, 0.3))
			w.both(func(w *World) {
				p, _ := w.Pos(id)
				w.SetPos(id, p.Add(d))
			})
		}
	}
}

// same runs fn in both worlds and requires equal results.
func (w *twin) same(what string, fn func(w *World) any) {
	w.t.Helper()
	// As text, a NaN is equal to itself.
	if got, want := fmt.Sprint(fn(w.grid)), fmt.Sprint(fn(w.all)); got != want {
		w.t.Fatalf("%s: got %v, testing every body gives %v", what, got, want)
	}
}

func (w *twin) query() int {
	found := 0
	p, r, half := w.pos(), w.f(0, 3), core.V2(w.f(0, 3), w.f(0, 3))
	if w.r.Intn(2) == 0 {
		r, half = 0.5, core.V2(0.5, 1)
	}
	mask := Layer(1 + w.r.Intn(3))
	a := w.f(-4, 4)
	d := core.V2(math32.Cos(a), math32.Sin(a))
	if w.r.Intn(3) == 0 {
		d = []core.Vec2{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {}}[w.r.Intn(5)]
	}
	dist := []float32{0, 1, 5, 20, 200, 1e6, math32.Inf(1)}[w.r.Intn(7)]
	collect := func(query func(visit func(BodyID))) any {
		var ids []BodyID
		query(func(id BodyID) { ids = append(ids, id) })
		found += len(ids)
		return ids
	}
	w.same(fmt.Sprint("point ", p), func(w *World) any {
		return collect(func(v func(BodyID)) { w.OverlapPoint(p, mask, v) })
	})
	w.same(fmt.Sprint("circle ", p, r), func(w *World) any {
		return collect(func(v func(BodyID)) { w.OverlapCircle(p, r, mask, v) })
	})
	w.same(fmt.Sprint("box ", p, half), func(w *World) any {
		return collect(func(v func(BodyID)) { w.OverlapBox(p, half, mask, v) })
	})
	w.same(fmt.Sprint("ray ", p, d, dist), func(w *World) any {
		h, ok := w.RayCast(p, d, dist, mask)
		return []any{h, ok}
	})
	return found
}

// checkGrid requires every live body to be listed once, in its own cell.
func checkGrid(t *testing.T, w *World) {
	t.Helper()
	n := 0
	for c, i := range w.cells {
		for prev := int32(-1); i >= 0; prev, i = i, w.bodies[i].next {
			b := &w.bodies[i]
			if !b.live || b.in != c || b.cell() != c || b.prev != prev {
				t.Fatalf("body %d (live %v) is listed in cell %x after %d; it belongs in %x after %d", i, b.live, c, prev, b.cell(), b.prev)
			}
			n++
		}
	}
	if n != w.Count() {
		t.Fatalf("%d bodies in the grid, %d in the world", n, w.Count())
	}
}

// TestGridMatchesScan: queries, areas and characters give exactly what
// testing every body gives, in the same order, in random levels whose bodies
// move, change shape, come and go between them.
func TestGridMatchesScan(t *testing.T) {
	for seed := int64(0); seed < 12; seed++ {
		w := &twin{t: t, grid: NewWorld(), all: scanAll(NewWorld()), r: rand.New(rand.NewSource(seed))}
		w.at = []core.Vec2{{}, {X: 3000, Y: -5000}, {X: -0.25}, {X: 4e4, Y: 1e4}}[seed%4]
		w.both(func(w *World) { w.Gravity = core.V2(0, -10) })
		for range 600 {
			w.add()
		}
		chars := [2][]*Character{}
		for range 6 {
			p := w.pos()
			for i, world := range []*World{w.grid, w.all} {
				chars[i] = append(chars[i], &Character{World: world, Pos: p, Half: core.V2(0.4, 0.9), Gravity: -30, JumpVel: 12, Speed: 8, SnapDown: 0.2})
			}
		}
		found, events, grounded := 0, 0, 0
		for step := range 60 {
			w.edit()
			if step%3 == 0 {
				w.both(func(w *World) { w.Step(stepDT) })
			}
			for range 8 {
				found += w.query()
			}
			w.same("areas", func(w *World) any {
				ev := w.Areas(nil)
				events += len(ev)
				return ev
			})
			for k := range chars[0] {
				in := Move{X: float32(w.r.Intn(3) - 1), Jump: w.r.Intn(8) == 0}
				drop := w.r.Intn(10) == 0
				var got [2]Character
				for i := range got {
					c := chars[i][k]
					if drop {
						c.DropThrough()
					}
					c.Step(in, stepDT)
					got[i] = *c
					got[i].World = nil
				}
				if fmt.Sprint(got[0]) != fmt.Sprint(got[1]) {
					t.Fatalf("seed %d step %d: character %d is %+v, testing every body gives %+v", seed, step, k, got[0], got[1])
				}
				if got[0].OnGround {
					grounded++
				}
			}
			checkGrid(t, w.grid)
		}
		if found == 0 || events == 0 || grounded == 0 {
			t.Errorf("seed %d: %d bodies found, %d area events, %d steps on ground: the level proves nothing", seed, found, events, grounded)
		}
		t.Logf("seed %d: %d bodies found, %d area events, %d steps on ground, %d tests for %d", seed, found, events, grounded, w.grid.Work.Tests, w.all.Work.Tests)
		if g, a := w.grid.Work, w.all.Work; w.at == (core.Vec2{}) && g.Tests*4 > a.Tests {
			t.Errorf("seed %d: the grid tested %d bodies, all are %d", seed, g.Tests, a.Tests)
		}
	}
}

// TestGridWidestInCell: a body almost as wide as its cell, with its centre at
// the cell's side, is found from its far end.
func TestGridWidestInCell(t *testing.T) {
	w := NewWorld()
	for i := range 100 {
		w.Add(Box(0.499, 0.499), core.V2(float32(i%10)*3+0.001, float32(i/10)*3+0.999), 1)
	}
	for _, d := range []core.Vec2{{X: 0.498}, {X: -0.498}, {Y: 0.498}, {Y: -0.498}} {
		w.Work = Work{}
		n := 0
		w.OverlapPoint(core.V2(9.001, 9.999).Add(d), 1, func(BodyID) { n++ })
		if n != 1 || w.Work.Tests > 4 {
			t.Errorf("%v from the centre: %d bodies found in %d tests, want 1 in at most 4", d, n, w.Work.Tests)
		}
	}
}

// TestPushedOutInOrder: a character deep inside a heap of solids is pushed
// out of them in body order, each looked for from where the push before it
// ended, though it was not near the character at first.
func TestPushedOutInOrder(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for n := range 300 {
		grid, all := NewWorld(), scanAll(NewWorld())
		for i := range 1500 {
			half := float32(0.2) // small ones, all round a few that push far
			if i%15 == 0 {
				half = 3
			}
			s, p := Box(half, half), core.V2(100*r.Float32(), 60*r.Float32())
			grid.Add(s, p, 1)
			all.Add(s, p, 1)
		}
		a := Character{World: grid, Pos: core.V2(100*r.Float32(), 60*r.Float32()), Half: core.V2(0.5, 0.5)}
		b := a
		b.World = all
		a.depenetrate()
		b.depenetrate()
		if a.Pos != b.Pos {
			t.Fatalf("heap %d: pushed out to %v, testing every body gives %v", n, a.Pos, b.Pos)
		}
		if grid.Work.Tests*2 > all.Work.Tests {
			t.Fatalf("heap %d: the grid was not used: %d tests, all are %d", n, grid.Work.Tests, all.Work.Tests)
		}
	}
}

// TestGridOddNumbers: bodies and queries at infinity, at no number, enormous
// or flat are answered as by testing every body.
func TestGridOddNumbers(t *testing.T) {
	nan, inf := math32.NaN(), math32.Inf(1)
	w := &twin{t: t, grid: NewWorld(), all: scanAll(NewWorld()), r: rand.New(rand.NewSource(1))}
	for range 60 {
		w.add()
	}
	odd := []float32{nan, inf, -inf, 0, 1, -1, 1e-40, 1e10, -1e20, 3e38}
	shapes := []Shape{Box(1, 1), Box(0, 0), Box(inf, 1), Box(nan, 1), Box(1e20, 1e20), Circle(1), Circle(0), Circle(nan), Circle(inf),
		Slope(5, 0, 1), Slope(0, 5, -1), Slope(50, 0.01, 1), Slope(1, 1, 1), Box(-1, -1), Circle(-1)}
	for _, s := range shapes {
		for _, x := range odd {
			p := core.V2(x, odd[w.r.Intn(len(odd))])
			w.both(func(w *World) { w.Add(s, p, 1) })
		}
	}
	checkGrid(t, w.grid)
	ids := func(query func(visit func(BodyID))) any {
		var out []BodyID
		query(func(id BodyID) { out = append(out, id) })
		return out
	}
	for _, x := range odd {
		for _, y := range odd {
			p := core.V2(x, y)
			w.same(fmt.Sprint("point ", p), func(w *World) any {
				return ids(func(v func(BodyID)) { w.OverlapPoint(p, 1, v) })
			})
			for _, r := range odd {
				w.same(fmt.Sprint("circle ", p, r), func(w *World) any {
					return ids(func(v func(BodyID)) { w.OverlapCircle(p, r, 1, v) })
				})
				w.same(fmt.Sprint("box ", p, r), func(w *World) any {
					return ids(func(v func(BodyID)) { w.OverlapBox(p, core.V2(r, 1), 1, v) })
				})
				w.same(fmt.Sprint("ray ", p, r), func(w *World) any {
					h, ok := w.RayCast(p, core.V2(0.6, -0.8), r, 1)
					return []any{h, ok}
				})
			}
		}
	}
}

// TestQueryChangesWorld: a visit that removes, moves and adds bodies, and
// asks for others, sees what it would in a loop over all of them.
func TestQueryChangesWorld(t *testing.T) {
	run := func(w *World) (log []string) {
		var ids []BodyID
		for i := 0; i < 100; i++ {
			ids = append(ids, w.Add(Box(0.5, 0.5), core.V2(float32(i%10), float32(i/10)), 1))
		}
		w.Remove(ids[60])
		n := 0
		w.OverlapCircle(core.V2(1, 1), 2, 1, func(id BodyID) {
			n++
			log = append(log, fmt.Sprint("visit ", id))
			w.OverlapPoint(core.V2(5, 5), 1, func(id BodyID) { log = append(log, fmt.Sprint("  point ", id)) })
			switch n {
			case 2:
				w.Remove(ids[10])                        // would have been next
				w.SetPos(ids[90], core.V2(1, 1))         // comes into the circle
				w.SetPos(ids[0], core.V2(1, 2))          // already visited
				w.Remove(ids[55])                        // what the point query finds
				w.Add(Box(0.5, 0.5), core.V2(1, 1), 1)   // takes the slot of 55
				w.Add(Box(0.5, 0.5), core.V2(1.5, 1), 1) // takes the slot of 10
				w.SetPos(ids[12], core.V2(50, 50))       // leaves
				w.Add(Circle(0.5), core.V2(1.5, 1.5), 1) // takes the slot of 60
				w.Add(Circle(0.5), core.V2(1.5, 1.5), 1) // after the end: not visited
			}
		})
		return log
	}
	got, want := run(NewWorld()), run(scanAll(NewWorld()))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if len(want) < 10 {
		t.Errorf("only %q: proves nothing", want)
	}
}

// TestCharacterWork: what a character's tick tests depends on what is near
// it, not on the size of the level, and it allocates nothing, slopes
// included. So too for areas.
func TestCharacterWork(t *testing.T) {
	for _, n := range []int{500, 8000} {
		w := tileLevel(n)
		for i := 0; i < 50; i++ {
			w.AddArea(Circle(0.3), core.V2(float32(i)*2, 1), 4, 1)
		}
		_, tick := runner(w)
		ev := w.Areas(nil)
		w.Work = Work{}
		const ticks = 600
		for range ticks {
			tick()
			ev = w.Areas(ev[:0])
		}
		if tests, areas := w.Work.Tests/ticks, w.Work.AreaTests/ticks; tests > 60 || areas > 50*12 {
			t.Errorf("%d bodies: %d tests a tick and %d for 50 areas, want at most 60 and 600", n, tests, areas)
		}
		if a := testing.AllocsPerRun(200, func() { tick(); ev = w.Areas(ev[:0]) }); a != 0 {
			t.Errorf("%d bodies: %v allocations in a tick", n, a)
		}
	}
}

// tileLevel is a level of about n unit boxes: a floor two deep, platforms of
// five above it at several heights, and a slope every twenty columns.
func tileLevel(n int) *World {
	w := NewWorld()
	for x := 0; w.Count() < n; x++ {
		fx := float32(x)
		w.Add(Box(0.5, 0.5), core.V2(fx, -0.5), 1)
		w.Add(Box(0.5, 0.5), core.V2(fx, -1.5), 1)
		if x%10 < 5 {
			w.Add(Box(0.5, 0.5), core.V2(fx, 3.5), 1)
			w.Add(Box(0.5, 0.5), core.V2(fx, 7.5), 1)
		}
		if x%20 == 15 {
			w.Add(Slope(0.5, 0.5, 1), core.V2(fx, 0.5), 1)
		}
	}
	return w
}

// runner is a character running right and jumping through a level, turned
// back at its end.
func runner(w *World) (c *Character, tick func()) {
	c = &Character{World: w, Pos: core.V2(5, 1), Half: core.V2(0.4, 0.9), Speed: 6, Gravity: -30, JumpVel: 12, SnapDown: 0.2}
	i := 0
	return c, func() {
		if i++; i%600 == 0 {
			c.Pos, c.Vel = core.V2(5, 1), core.Vec2{}
		}
		c.Step(Move{X: 1, Jump: i%50 == 0}, stepDT)
	}
}

// BenchmarkCharacter: a tick of a character in a tile level.
func BenchmarkCharacter(b *testing.B) {
	for _, n := range []int{20, 100, 500, 2000, 8000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			w := tileLevel(n)
			_, tick := runner(w)
			w.Work = Work{}
			b.ReportAllocs()
			for b.Loop() {
				tick()
			}
			b.ReportMetric(float64(w.Work.Tests)/float64(b.N), "tests/op")
			b.ReportMetric(float64(w.Work.Queries)/float64(b.N), "queries/op")
		})
	}
}

// BenchmarkQueries: one ray of ten units and one circle in a tile level.
func BenchmarkQueries(b *testing.B) {
	for _, n := range []int{20, 100, 500, 2000, 8000} {
		w := tileLevel(n)
		b.Run(fmt.Sprint("ray", n), func(b *testing.B) {
			for b.Loop() {
				w.RayCast(core.V2(3, 2), core.V2(0.8, 0.6), 10, LayerAll)
			}
		})
		b.Run(fmt.Sprint("circle", n), func(b *testing.B) {
			for b.Loop() {
				w.OverlapCircle(core.V2(5, 1), 2, LayerAll, func(BodyID) {})
			}
		})
	}
}

// BenchmarkAreas: coins along a tile level, one character body.
func BenchmarkAreas(b *testing.B) {
	for _, n := range [][2]int{{20, 500}, {100, 2000}, {500, 8000}} {
		b.Run(fmt.Sprintf("%din%d", n[0], n[1]), func(b *testing.B) {
			w := tileLevel(n[1])
			for i := 0; i < n[0]; i++ {
				w.AddArea(Circle(0.3), core.V2(float32(i)*2, 1), 4, 2)
			}
			p := w.Add(Box(0.4, 0.9), core.V2(0, 1), 2)
			var ev []AreaEvent
			i := 0
			w.Work = Work{}
			b.ReportAllocs()
			for b.Loop() {
				i++
				w.SetPos(p, core.V2(float32(i%400)*0.1, 1))
				ev = w.Areas(ev[:0])
			}
			b.ReportMetric(float64(w.Work.AreaTests)/float64(b.N), "tests/op")
		})
	}
}
