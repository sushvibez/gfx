package p2

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// allPairs is the reference for findPairs and touching: the contacts found
// by testing every pair of bodies, as Step did in each of its nine passes.
func allPairs(w *World) []contact {
	var out []contact
	for i := range w.bodies {
		a := &w.bodies[i]
		if !a.live || a.area || a.oneWay {
			continue
		}
		for j := i + 1; j < len(w.bodies); j++ {
			b := &w.bodies[j]
			if !b.live || b.area || b.oneWay || (!a.dynamic && !b.dynamic) {
				continue
			}
			if a.collideMask()&b.layer == 0 || b.collideMask()&a.layer == 0 {
				continue
			}
			n, depth, ok := collide(a, b)
			if !ok {
				continue
			}
			out = append(out, contact{a: a, b: b, n: n, depth: depth, invMassSum: a.invMass + b.invMass,
				friction:    math32.Sqrt(a.mat.Friction * b.mat.Friction),
				restitution: math32.Max(a.mat.Restitution, b.mat.Restitution)})
		}
	}
	return out
}

// stepAllPairs is Step as it was with allPairs.
func stepAllPairs(w *World, dt float32) {
	for i := range w.bodies {
		if b := &w.bodies[i]; b.live && b.dynamic {
			b.vel = b.vel.Add(w.Gravity.Scale(dt))
		}
	}
	cs := allPairs(w)
	for i := range cs {
		c := &cs[i]
		if vn := c.b.vel.Sub(c.a.vel).Dot(c.n); -vn > RestitutionThreshold {
			c.bias = -c.restitution * vn
		}
	}
	for it := 0; it < Iterations; it++ {
		for i := range cs {
			c := &cs[i]
			rel := c.b.vel.Sub(c.a.vel)
			vn := rel.Dot(c.n)
			j := (c.bias - vn) / c.invMassSum
			old := c.jn
			c.jn = math32.Max(old+j, 0)
			j = c.jn - old
			c.a.vel = c.a.vel.Sub(c.n.Scale(j * c.a.invMass))
			c.b.vel = c.b.vel.Add(c.n.Scale(j * c.b.invMass))
			rel = c.b.vel.Sub(c.a.vel)
			t := core.V2(-c.n.Y, c.n.X)
			vt := rel.Dot(t)
			jt := -vt / c.invMassSum
			oldT := c.jt
			lim := c.friction * c.jn
			c.jt = clamp(oldT+jt, -lim, lim)
			jt = c.jt - oldT
			c.a.vel = c.a.vel.Sub(t.Scale(jt * c.a.invMass))
			c.b.vel = c.b.vel.Add(t.Scale(jt * c.b.invMass))
		}
		w.solveJointVelocities(dt)
	}
	for i := range w.bodies {
		if b := &w.bodies[i]; b.live && b.dynamic {
			b.pos = b.pos.Add(b.vel.Scale(dt))
		}
	}
	for pass := 0; pass < 8; pass++ {
		for _, c := range allPairs(w) {
			if c.depth <= contactSlop {
				continue
			}
			push := c.n.Scale((c.depth - contactSlop) * correction / c.invMassSum)
			c.a.pos = c.a.pos.Sub(push.Scale(c.a.invMass))
			c.b.pos = c.b.pos.Add(push.Scale(c.b.invMass))
		}
		w.correctJointPositions()
	}
}

// pairScene builds a world and, optionally, what the game does to it
// before each step.
type pairScene struct {
	name  string
	build func(w *World) (before func(step int))
}

func pairScenes() []pairScene {
	floor := func(w *World) {
		w.SetMaterial(w.Add(Box(20, 1), core.V2(0, -1), 1), Material{Friction: 0.6})
	}
	m := Material{Friction: 0.5, Restitution: 0.2}
	scenes := []pairScene{
		{"stack", func(w *World) func(int) {
			floor(w)
			for i := 0; i < 8; i++ {
				w.AddDynamic(Box(0.5, 0.5), core.V2(0, 0.5+float32(i)*1.01), 1, 1, m)
			}
			return nil
		}},
		{"dynamic added before static, pushed deep", func(w *World) func(int) {
			for i := 0; i < 12; i++ { // all in one spot: corrections throw them far
				w.AddDynamic(Circle(0.4), core.V2(float32(i)*0.01, 0.5), 1, 1, m)
			}
			floor(w)
			w.Add(Box(0.5, 4), core.V2(-2, 4), 1)
			w.Add(Box(0.5, 4), core.V2(2, 4), 1)
			return nil
		}},
		{"slopes", func(w *World) func(int) {
			floor(w)
			w.Add(Slope(3, 1, 1), core.V2(6, 1), 1)
			w.Add(Slope(3, 2, -1), core.V2(-6, 2), 1)
			for i := 0; i < 8; i++ {
				x := float32(i)*2 - 7
				w.AddDynamic(Circle(0.3), core.V2(x, 5), 1, 1, m)
				w.AddDynamic(Box(0.3, 0.2), core.V2(x+0.1, 6), 1, 2, m)
			}
			return nil
		}},
		{"moving platform", func(w *World) func(int) {
			floor(w)
			p := w.AddPlatform(2, 0.25, core.V2(0, 0.5), 1)
			for i := 0; i < 5; i++ {
				w.AddDynamic(Box(0.3, 0.3), core.V2(float32(i)-2, 2), 1, 1, m)
			}
			return func(i int) { // up and down, then a jump into the boxes
				y := 1 + math32.Sin(float32(i)*0.1)
				if i%90 == 89 {
					y += 1
				}
				w.SetPos(p, core.V2(math32.Sin(float32(i)*0.03), y))
			}
		}},
		{"joints", func(w *World) func(int) {
			floor(w)
			prev := w.Add(Box(1, 0.5), core.V2(0, 8), 1)
			for i := 0; i < 6; i++ {
				b := w.AddDynamic(Circle(0.3), core.V2(float32(i+1)*0.9, 8), 1, 1, m)
				// One link much too long, so the joint passes drag it in.
				l := float32(0.9)
				if i == 4 {
					l = 0.2
				}
				w.AddDistanceJoint(prev, b, core.Vec2{}, core.Vec2{}, l)
				prev = b
			}
			for i := 0; i < 6; i++ {
				w.AddDynamic(Box(0.4, 0.4), core.V2(float32(i%2), 0.5+float32(i)), 1, 1, m)
			}
			return nil
		}},
		{"fast hits", func(w *World) func(int) {
			floor(w)
			for i := 0; i < 6; i++ {
				w.AddDynamic(Box(0.5, 0.5), core.V2(float32(i)*1.2, 0.5), 1, 0.2, Material{Restitution: 1})
			}
			b := w.AddDynamic(Circle(0.5), core.V2(-8, 0.6), 1, 50, Material{Restitution: 1})
			w.SetVelocity(b, core.V2(60, 0))
			return nil
		}},
		{"masks, areas and edits", func(w *World) func(int) {
			floor(w)
			area := w.AddArea(Box(3, 3), core.V2(0, 1), 1, LayerAll)
			one := w.Add(Box(2, 0.1), core.V2(0, 2), 1)
			w.bodies[one.index].oneWay = true
			ledge := w.Add(Box(1, 0.2), core.V2(-3, 2), 2)
			var ids []BodyID
			for i := 0; i < 16; i++ {
				b := w.AddDynamic(Box(0.3, 0.3), core.V2(float32(i%8)-4, 3+float32(i/8)), Layer(1)<<(i%3), 1, m)
				w.SetCollideMask(b, Layer(i%8))
				ids = append(ids, b)
			}
			return func(i int) {
				switch i {
				case 40:
					w.Remove(ledge)
				case 50:
					w.AddDynamic(Circle(0.5), core.V2(-3, 4), 1, 1, m) // the ledge's slot
					w.SetShape(ids[0], Circle(0.8))
				case 60:
					w.SetCollideMask(ids[1], LayerAll)
					w.SetLayer(ids[2], 7)
					w.Remove(ids[3])
				case 70:
					w.Remove(area)
					for j := 0; j < 30; j++ { // grow the body slice
						w.AddDynamic(Circle(0.2), core.V2(float32(j%6)-3, 5+float32(j/6)*0.3), 1, 1, m)
					}
				}
			}
		}},
	}
	for seed := int64(0); seed < 16; seed++ {
		scenes = append(scenes, pairScene{fmt.Sprintf("random %d", seed), func(w *World) func(int) {
			r := rand.New(rand.NewSource(seed))
			f := func(lo, hi float32) float32 { return lo + (hi-lo)*r.Float32() }
			at := core.V2(0, 0)
			if seed%4 == 3 {
				at = core.V2(5000, -3000) // float32 positions are coarse here
			}
			for i := 0; i < 40; i++ {
				s := Circle(f(0.1, 0.8))
				switch r.Intn(3) {
				case 0:
					s = Box(f(0.1, 1), f(0.1, 1))
				case 1:
					s = Slope(f(0.3, 2), f(0.1, 1), r.Intn(2)*2-1)
				}
				p := at.Add(core.V2(f(-4, 4), f(-5, 5)))
				if s.Kind == KindSlope || r.Intn(3) == 0 {
					w.SetMaterial(w.Add(s, p, Layer(1+r.Intn(3))), Material{f(0, 1), f(0, 1)})
					continue
				}
				b := w.AddDynamic(s, p, Layer(1+r.Intn(3)), f(0.1, 5), Material{f(0, 1), f(0, 1)})
				w.SetVelocity(b, core.V2(f(-20, 20), f(-20, 20)))
				w.SetCollideMask(b, Layer(r.Intn(4)))
			}
			return nil
		}})
	}
	return scenes
}

// TestStepMatchesAllPairs: every body is, bit for bit, where testing every
// pair in every pass puts it, after each step of every scene.
func TestStepMatchesAllPairs(t *testing.T) {
	const steps = 150
	for _, sc := range pairScenes() {
		w, ref := NewWorld(), NewWorld()
		w.Gravity, ref.Gravity = core.V2(0, -10), core.V2(0, -10)
		bw, br := sc.build(w), sc.build(ref)
		met := 0
	run:
		for i := 0; i < steps; i++ {
			if bw != nil {
				bw(i)
				br(i)
			}
			w.Step(stepDT)
			stepAllPairs(ref, stepDT)
			met += len(allPairs(ref))
			for k := range w.bodies {
				a, b := &w.bodies[k], &ref.bodies[k]
				if a.pos != b.pos || a.vel != b.vel {
					t.Errorf("%s: step %d body %d at %v moving %v, want %v moving %v", sc.name, i, k, a.pos, a.vel, b.pos, b.vel)
					break run
				}
			}
		}
		if met == 0 {
			t.Errorf("%s: nothing touched: the scene proves nothing", sc.name)
		}
		// A level with a wedged body must not make a list in every pass.
		if perStep := float64(w.step.finds) / steps; perStep > 3 {
			t.Errorf("%s: %.2f pair lists a step, want at most 3", sc.name, perStep)
		}
		t.Logf("%s: %d contacts, %.2f pair lists and %.0f shape tests a step", sc.name, met, float64(w.step.finds)/steps, float64(w.step.collides)/steps)
	}
}

// boxesOnStatics is a row of dynamic boxes, apart from each other, resting
// on a block of static ones.
func boxesOnStatics(dynamics, statics int) *World {
	w := NewWorld()
	w.Gravity = core.V2(0, -10)
	const cols = 100
	for i := 0; i < statics; i++ {
		w.Add(Box(0.5, 0.5), core.V2(float32(i%cols), -0.5-float32(i/cols)), 1)
	}
	for i := 0; i < dynamics; i++ {
		w.AddDynamic(Box(0.4, 0.4), core.V2(5+90*float32(i)/float32(dynamics), 0.4), 1, 1, Material{Friction: 0.5})
	}
	for i := 0; i < 5; i++ {
		w.Step(stepDT)
	}
	return w
}

// TestStepWork: the shapes tested in a step depend on what is near the
// dynamic bodies, not on the size of the level, and a step allocates
// nothing.
func TestStepWork(t *testing.T) {
	for _, n := range []int{500, 2000} {
		w := boxesOnStatics(10, n)
		w.step.finds, w.step.collides = 0, 0
		w.Step(stepDT)
		// Each box stands on one static box; its neighbours are in reach of
		// none. Nine passes over ten pairs (testing every pair: 45405 tests
		// on 500 static boxes, 180405 on 2000).
		if w.step.collides > 200 || w.step.finds != 1 {
			t.Errorf("%d static boxes: %d shape tests and %d pair lists in a step, want at most 200 and 1", n, w.step.collides, w.step.finds)
		}
		if a := testing.AllocsPerRun(20, func() { w.Step(stepDT) }); a != 0 {
			t.Errorf("%d static boxes: %v allocations in a step", n, a)
		}
	}
}

// BenchmarkStep: dynamic boxes resting on blocks of static ones.
func BenchmarkStep(b *testing.B) {
	for _, n := range [][2]int{{10, 500}, {10, 2000}, {10, 8000}, {100, 8000}} {
		b.Run(fmt.Sprintf("%don%d", n[0], n[1]), func(b *testing.B) {
			w := boxesOnStatics(n[0], n[1])
			w.step.collides = 0
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				w.Step(stepDT)
			}
			b.ReportMetric(float64(w.step.collides)/float64(b.N), "collides/op")
		})
	}
}
