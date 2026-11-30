package stream

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
)

// classLoader: resources named "mesh:…" or "tex:…", each of a given size.
type classLoader struct {
	size  map[content.ID]int64
	name  map[content.ID]string
	live  map[content.ID]bool
	reads int
}

func newClassLoader() *classLoader {
	return &classLoader{size: map[content.ID]int64{}, name: map[content.ID]string{}, live: map[content.ID]bool{}}
}

func (l *classLoader) add(name string, size int64) content.ID {
	id := content.PathID(name)
	l.size[id], l.name[id] = size, name
	return id
}

func (l *classLoader) Class(id content.ID) string {
	c, _, _ := strings.Cut(l.name[id], ":")
	return c
}
func (l *classLoader) Read(_ context.Context, id content.ID) ([]byte, error) {
	l.reads++
	return []byte(l.name[id]), nil
}
func (l *classLoader) Decode(id content.ID, _ []byte) (any, int64, error) { return id, l.size[id], nil }
func (l *classLoader) Upload(id content.ID, _ any) (any, error) {
	if l.live[id] {
		return nil, fmt.Errorf("%s uploaded twice", l.name[id])
	}
	l.live[id] = true
	return l.name[id], nil
}
func (l *classLoader) Free(id content.ID, _ any) { delete(l.live, id) }
func (l *classLoader) Fallback(content.ID) any   { return "fallback" }

const mb = 1 << 20

// TestResidencyTravelWithinBudget (roadmap G3-17): rapid travel back and
// forth along ten cells, with budgets far smaller than the world, keeps
// each class's resident bytes within its budget after every frame (and
// what the loader holds equal to what is counted), shows fallbacks while
// over-subscribed, serves revisits from the cache, and once the viewer
// stops, the nearest cell's resources are all loaded.
func TestResidencyTravelWithinBudget(t *testing.T) {
	l := newClassLoader()
	shared := l.add("tex:ground", 1*mb)
	var cells []Cell
	for i := 0; i < 10; i++ {
		cells = append(cells, Cell{Name: fmt.Sprint(i), MinX: float64(20 * i), MaxX: float64(20*i + 10), MinZ: 0, MaxZ: 10,
			Resources: []content.ID{l.add(fmt.Sprintf("mesh:%d", i), 1*mb), l.add(fmt.Sprintf("tex:%d", i), 2*mb), shared}})
	}
	budgets := map[string]int64{"mesh": 3 * mb, "tex": 6 * mb}
	s := New(l, Inline{}, Limits{Reads: 4, Decodes: 4, UploadBytes: 3 * mb, Budgets: budgets, Cache: true})
	c := &Cells{Stream: s, Cells: cells, Enter: 15, Leave: 25}
	fallbacks := 0
	frame := func(x float64) {
		c.Update(x, 5)
		s.Pump()
		res := s.Residency()
		var counted int64
		for class, r := range res {
			if r.Budget > 0 && r.Bytes > r.Budget {
				t.Fatalf("at x %.0f: %s resident %d bytes over its budget %d", x, class, r.Bytes, r.Budget)
			}
			counted += r.Bytes
		}
		var held int64
		for id := range l.live {
			held += l.size[id]
		}
		if held != counted {
			t.Fatalf("at x %.0f: the loader holds %d bytes, residency counts %d", x, held, counted)
		}
		for i, a := range c.active {
			if a {
				for _, id := range cells[i].Resources {
					if _, ok := s.Get(id); !ok {
						fallbacks++
					}
				}
			}
		}
	}
	for lap := 0; lap < 3; lap++ {
		for x := 0.0; x <= 190; x += 7 {
			frame(x)
		}
		for x := 190.0; x >= 0; x -= 7 {
			frame(x)
		}
	}
	// Stop at cell 4 and dwell.
	for i := 0; i < 30; i++ {
		frame(85)
	}
	for _, id := range cells[4].Resources {
		if v, ok := s.Get(id); !ok || v == "fallback" {
			t.Errorf("stopped at cell 4: %s not loaded (%v)", l.name[id], s.State(id))
		}
	}
	st := s.Stats()
	if fallbacks == 0 || st.CacheHits == 0 || st.Evicted == 0 {
		t.Errorf("fallbacks %d, cache hits %d, evicted %d: the budget was never felt", fallbacks, st.CacheHits, st.Evicted)
	}
	t.Logf("reads %d, uploads %d, evicted %d, demoted %d, cache hits %d, fallback frames %d; residency %+v",
		l.reads, st.Uploads, st.Evicted, st.Demoted, st.CacheHits, fallbacks, s.Residency())
}

// TestResidencyEvictionOrder: room is made from cached resources first,
// least recently released first, then from held ones of worse priority,
// which go back to the queue and load again when room allows; a
// resource of better priority is never evicted for a worse one.
func TestResidencyEvictionOrder(t *testing.T) {
	l := newClassLoader()
	a, b, c, d := l.add("mesh:a", 2), l.add("mesh:b", 2), l.add("mesh:c", 2), l.add("mesh:d", 2)
	s := New(l, Inline{}, Limits{Reads: 8, Decodes: 8, Budgets: map[string]int64{"mesh": 6}, Cache: true})
	load := func() {
		for i := 0; i < 4; i++ {
			s.Pump()
		}
	}
	s.Acquire(a, 1)
	s.Acquire(b, 1)
	s.Acquire(c, 5)
	load()
	s.Release(a) // cached first
	s.Release(b) // cached second
	s.Acquire(d, 3)
	load()
	if s.State(a) != Absent || s.State(b) != Ready || s.State(d) != Ready {
		t.Fatalf("after d: a %v (want evicted), b %v, d %v", s.State(a), s.State(b), s.State(d))
	}
	// Now a better-priority request evicts b (cached), then demotes c
	// (held, priority 5) — but never d (priority 3, better than 4).
	e := l.add("mesh:e", 4)
	s.Acquire(e, 4)
	load()
	if s.State(b) != Absent || s.State(c) == Ready || s.State(d) != Ready || s.State(e) != Ready {
		t.Fatalf("after e: b %v, c %v, d %v, e %v", s.State(b), s.State(c), s.State(d), s.State(e))
	}
	if v, _ := s.Get(c); v != "fallback" {
		t.Errorf("the demoted resource shows %v, want its fallback", v)
	}
	// Room again: c comes back.
	s.Release(e)
	s.SetPriority(c, 0)
	load()
	if s.State(c) != Ready {
		t.Errorf("c after room was made: %v", s.State(c))
	}
	if st := s.Stats(); st.Demoted != 1 || st.Evicted < 2 {
		t.Errorf("stats %+v", st)
	}
}

// TestResidencyOversize: a resource larger than its whole budget fails,
// saying so, and evicts nothing.
func TestResidencyOversize(t *testing.T) {
	l := newClassLoader()
	small, big := l.add("tex:small", 2), l.add("tex:big", 9)
	s := New(l, Inline{}, Limits{Budgets: map[string]int64{"tex": 8}})
	s.Acquire(small, 1)
	s.Acquire(big, 0)
	for i := 0; i < 4; i++ {
		s.Pump()
	}
	if s.State(big) != Failed || !strings.Contains(fmt.Sprint(s.Err(big)), "budget") || s.State(small) != Ready {
		t.Errorf("big %v (%v), small %v", s.State(big), s.Err(big), s.State(small))
	}
}
