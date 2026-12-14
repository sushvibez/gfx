package core

import (
	"fmt"
	"math/rand"
	"testing"
)

// fan is n properties bound to src, each reading it twice.
func fan(src *Property[int], n int) []*Property[int] {
	deps := make([]*Property[int], n)
	for i := range deps {
		p := &Property[int]{}
		p.Bind(func() int { return src.Get() + src.Get() })
		deps[i] = p
	}
	return deps
}

// BenchmarkFan is one property many others are bound to: wiring them up, a
// write of it with the flush that follows, and taking them away.
func BenchmarkFan(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprint("wire/", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				fan(&Property[int]{}, n)
			}
		})
		b.Run(fmt.Sprint("set/", n), func(b *testing.B) {
			src := &Property[int]{}
			fan(src, n)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				src.Set(i + 1)
				FlushBindings()
			}
		})
		b.Run(fmt.Sprint("drop/", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				deps := fan(&Property[int]{}, n)
				b.StartTimer()
				for _, p := range deps {
					p.Set(0)
				}
			}
		})
	}
}

// checkEdges holds both ends of every dependency of the bindings on props
// to each other.
func checkEdges(t *testing.T, props []*Property[int]) {
	t.Helper()
	for i, p := range props {
		for k, e := range p.subs.edges {
			if int(e.src) >= len(e.b.sources) || e.b.sources[e.src] != (source{d: &p.subs, at: int32(k)}) {
				t.Fatalf("property %d: edge %d and its binding's source do not match", i, k)
			}
		}
		if p.binding == nil {
			continue
		}
		for k, s := range p.binding.sources {
			if int(s.at) >= len(s.d.edges) || s.d.edges[s.at] != (edge{b: p.binding, src: int32(k)}) {
				t.Fatalf("property %d: source %d and its property's edge do not match", i, k)
			}
		}
	}
}

// TestEdges binds, sets and re-binds properties at random, to closures that
// read many others, some twice and some only sometimes, and checks the
// values against the same formulas computed plainly.
func TestEdges(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	const n = 24
	props := make([]*Property[int], n)
	formula := make([][]int, n) // the properties below i that i adds up; nil: set
	value := make([]int, n)
	for i := range props {
		props[i] = &Property[int]{}
	}
	var want func(i int) int
	want = func(i int) int {
		if formula[i] == nil {
			return value[i]
		}
		sum := 0
		for _, j := range formula[i] {
			if v := want(j); v%3 != 0 { // a branch: what is read changes
				sum += v + want(j/2)
			}
		}
		return sum % 1000
	}
	for step := 0; step < 4000; step++ {
		i := rng.Intn(n)
		if i == 0 || rng.Intn(3) > 0 {
			value[i], formula[i] = rng.Intn(50), nil
			props[i].Set(value[i])
		} else {
			reads := make([]int, 1+rng.Intn(5))
			for k := range reads {
				reads[k] = rng.Intn(i)
			}
			formula[i] = reads
			props[i].Bind(func() int {
				sum := 0
				for _, j := range reads {
					if v := props[j].Get(); v%3 != 0 {
						sum += v + props[j/2].Get()
					}
				}
				return sum % 1000
			})
		}
		if rng.Intn(2) == 0 {
			FlushBindings()
		}
		checkEdges(t, props)
		if step%7 == 0 {
			for i, p := range props {
				if got := p.Get(); got != want(i) {
					t.Fatalf("step %d: property %d is %d, want %d", step, i, got, want(i))
				}
			}
		}
	}
	for _, p := range props {
		p.Set(0)
	}
	for i, p := range props {
		if len(p.subs.edges) != 0 {
			t.Errorf("property %d keeps %d edges with nothing bound", i, len(p.subs.edges))
		}
	}
}

// TestFanAllocs: a write of a property many are bound to, and the flush,
// reuse the memory of the last, and a binding holds a property it reads
// twice once.
func TestFanAllocs(t *testing.T) {
	src := &Property[int]{}
	deps := fan(src, 500)
	if n := len(src.subs.edges); n != 500 {
		t.Errorf("%d edges for 500 bindings", n)
	}
	i := 0
	if n := testing.AllocsPerRun(20, func() {
		i++
		src.Set(i)
		FlushBindings()
	}); n > 0 {
		t.Errorf("a write and flush allocate %v times", n)
	}
	if got := deps[499].Get(); got != 2*i {
		t.Errorf("a dependent is %d, want %d", got, 2*i)
	}
}

// TestFlushInsideFlush: a flush started by a handler during a flush has a
// queue of its own.
func TestFlushInsideFlush(t *testing.T) {
	a, c := &Property[int]{}, &Property[int]{}
	onA, onC := fan(a, 5), fan(c, 5)
	onA[1].Changed().Connect(func(v int) {
		c.Set(v)
		FlushBindings()
	})
	for i := 1; i < 5; i++ {
		a.Set(i)
		FlushBindings()
		for k := range onA {
			if onA[k].value != 2*i || onC[k].value != 4*i {
				t.Fatalf("round %d: %d and %d, want %d and %d", i, onA[k].value, onC[k].value, 2*i, 4*i)
			}
		}
	}
}
