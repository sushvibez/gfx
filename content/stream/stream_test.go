package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/sushvibez/gfx/content"
)

// fakeExec runs tasks only when told.
type fakeExec struct{ tasks []func() }

func (f *fakeExec) Go(t func()) { f.tasks = append(f.tasks, t) }
func (f *fakeExec) runAll() {
	for len(f.tasks) > 0 {
		t := f.tasks[0]
		f.tasks = f.tasks[1:]
		t()
	}
}

// fakeLoader records what each stage did; sizes are per resource.
type fakeLoader struct {
	mu       sync.Mutex
	sizes    map[content.ID]int64
	fail     map[content.ID]bool
	reads    []content.ID
	ctxs     map[content.ID]context.Context
	uploads  []content.ID
	freed    []content.ID
	decodes  int
	fallback string
}

func newFakeLoader() *fakeLoader {
	return &fakeLoader{sizes: map[content.ID]int64{}, fail: map[content.ID]bool{}, ctxs: map[content.ID]context.Context{}, fallback: "grey"}
}

func (l *fakeLoader) Read(ctx context.Context, id content.ID) ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reads = append(l.reads, id)
	l.ctxs[id] = ctx
	if l.fail[id] {
		return nil, errors.New("no such file")
	}
	return []byte(id.String()), nil
}

func (l *fakeLoader) Decode(id content.ID, data []byte) (any, int64, error) {
	l.mu.Lock()
	l.decodes++
	l.mu.Unlock()
	return "decoded:" + string(data), l.sizes[id], nil
}

func (l *fakeLoader) Upload(id content.ID, dec any) (any, error) {
	l.uploads = append(l.uploads, id)
	return "res:" + id.String()[:4], nil
}

func (l *fakeLoader) Free(id content.ID, _ any) { l.freed = append(l.freed, id) }
func (l *fakeLoader) Fallback(content.ID) any   { return l.fallback }

func ids(names ...string) []content.ID {
	var out []content.ID
	for _, n := range names {
		out = append(out, content.PathID(n))
	}
	return out
}

// TestStreamBoundedStages: at most Reads reads and Decodes decodes are in
// flight; requests start oldest first within a priority, lower priority
// values first.
func TestStreamBoundedStages(t *testing.T) {
	l, ex := newFakeLoader(), &fakeExec{}
	s := New(l, ex, Limits{Reads: 2, Decodes: 1, UploadBytes: 1 << 30})
	r := ids("a", "b", "c", "d", "e")
	for i, id := range r {
		s.Acquire(id, map[int]int{3: -1}[i]) // d first
	}
	s.Pump()
	if len(ex.tasks) != 2 || s.State(r[3]) != Reading || s.State(r[0]) != Reading || s.State(r[1]) != Queued {
		t.Fatalf("first pump: %d tasks; states d %v a %v b %v", len(ex.tasks), s.State(r[3]), s.State(r[0]), s.State(r[1]))
	}
	ex.runAll()
	s.Pump() // both reads done: one decode starts (limit 1), two more reads
	decoding, reading := 0, 0
	for _, id := range r {
		switch s.State(id) {
		case Decoding:
			decoding++
		case Reading:
			reading++
		}
	}
	if decoding != 1 || reading != 2 {
		t.Errorf("second pump: %d decoding, %d reading", decoding, reading)
	}
	for i := 0; i < 10 && !s.Idle(); i++ {
		ex.runAll()
		s.Pump()
	}
	if st := s.Stats(); st.Reads != 5 || st.Decodes != 5 || st.Uploads != 5 {
		t.Errorf("stats %+v", st)
	}
}

// TestStreamUploadBudget: a Pump uploads in order until the byte budget is
// spent; one resource larger than the budget goes up on a Pump of its own.
func TestStreamUploadBudget(t *testing.T) {
	l, ex := newFakeLoader(), &fakeExec{}
	s := New(l, ex, Limits{Reads: 10, Decodes: 10, UploadBytes: 4})
	r := ids("a", "b", "c", "big", "d")
	for i, sz := range []int64{3, 3, 1, 10, 1} {
		l.sizes[r[i]] = sz
		s.Acquire(r[i], 0)
	}
	s.Pump()
	ex.runAll()
	s.Pump()
	ex.runAll()
	var per []int64
	for i := 0; i < 6; i++ {
		s.Pump()
		per = append(per, s.Stats().PumpBytes)
	}
	want := []int64{3, 4, 10, 1, 0, 0}
	if fmt.Sprint(per) != fmt.Sprint(want) {
		t.Errorf("bytes per pump %v, want %v (uploads %v)", per, want, l.uploads)
	}
}

// TestStreamCancellation: dropping the last reference while a load is
// queued, reading or decoded cancels it — the read's context ends, no
// later stage runs — and a fresh request after a cancel is a new load
// that a stale result cannot satisfy.
func TestStreamCancellation(t *testing.T) {
	l, ex := newFakeLoader(), &fakeExec{}
	s := New(l, ex, Limits{Reads: 1, Decodes: 1, UploadBytes: 100})
	a, b := content.PathID("a"), content.PathID("b")
	s.Acquire(a, 0)
	s.Acquire(b, 0)
	s.Pump() // a reading, b queued
	s.Release(b)
	if s.State(b) != Absent || s.Stats().Cancelled != 1 {
		t.Fatalf("queued cancel: %v %+v", s.State(b), s.Stats())
	}
	s.Release(a) // while reading
	ex.runAll()
	if err := l.ctxs[a].Err(); err == nil {
		t.Error("the cancelled read's context is still live")
	}
	s.Acquire(a, 0) // again: a new load
	s.Pump()        // the stale result is ignored; the new read starts
	if s.State(a) != Reading || l.decodes != 0 {
		t.Fatalf("after re-acquire: %v, %d decodes", s.State(a), l.decodes)
	}
	ex.runAll()
	s.Pump() // read done, decoding
	ex.runAll()
	s.Release(a) // its decode finished but not collected: cancelled, never uploaded
	s.Pump()
	if len(l.uploads) != 0 || s.Stats().Cancelled != 3 {
		t.Errorf("uploads %v, stats %+v", l.uploads, s.Stats())
	}
}

// TestStreamFallbackFailureAndSharing: Get is the fallback until ready and
// after a failure (with its error); a resource two holders want is loaded
// once and freed when the second lets go.
func TestStreamFallbackFailureAndSharing(t *testing.T) {
	l, ex := newFakeLoader(), &fakeExec{}
	s := New(l, ex, Limits{})
	shared, bad := content.PathID("shared"), content.PathID("bad")
	l.fail[bad] = true
	s.Acquire(shared, 0)
	s.Acquire(shared, 0)
	s.Acquire(bad, 0)
	if v, ok := s.Get(shared); ok || v != "grey" {
		t.Errorf("before loading: %v %v", v, ok)
	}
	for i := 0; i < 5; i++ {
		s.Pump()
		ex.runAll()
	}
	if _, ok := s.Get(shared); !ok || len(l.reads) != 2 {
		t.Fatalf("shared not ready or read twice: reads %d", len(l.reads))
	}
	if v, ok := s.Get(bad); ok || v != "grey" || s.State(bad) != Failed || s.Err(bad) == nil {
		t.Errorf("failed: %v %v %v %v", v, ok, s.State(bad), s.Err(bad))
	}
	s.Release(shared)
	if len(l.freed) != 0 {
		t.Error("freed with a holder left")
	}
	s.Release(shared)
	if len(l.freed) != 1 || s.State(shared) != Absent {
		t.Errorf("not freed after the last holder: %v", l.freed)
	}
}

// diskLoader reads PNGs from a directory on real goroutines.
type diskLoader struct {
	dir   string
	names map[content.ID]string
	mu    sync.Mutex
	reads map[content.ID]int
	freed []string
}

func (l *diskLoader) Read(ctx context.Context, id content.ID) ([]byte, error) {
	l.mu.Lock()
	l.reads[id]++
	l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(l.dir, l.names[id]+".png"))
}

func (l *diskLoader) Decode(_ content.ID, data []byte) (any, int64, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, err
	}
	b := img.Bounds()
	return img, int64(b.Dx() * b.Dy() * 4), nil
}

func (l *diskLoader) Upload(_ content.ID, dec any) (any, error) { return dec, nil }
func (l *diskLoader) Free(id content.ID, _ any)                 { l.freed = append(l.freed, l.names[id]) }
func (l *diskLoader) Fallback(content.ID) any                   { return nil }

// TestStreamTraversal: a viewer walks from cell A across cell B and back,
// on real goroutines reading and decoding real files. The resource the
// cells share is read once; B's own are loaded on the way in and freed on
// the way back, A's freed while far and loaded again on return; nothing
// is read twice for one load.
func TestStreamTraversal(t *testing.T) {
	dir := t.TempDir()
	names := map[content.ID]string{}
	for _, n := range []string{"shared", "a1", "a2", "b1", "b2"} {
		img := image.NewRGBA(image.Rect(0, 0, 8, 8))
		img.Set(0, 0, color.RGBA{R: uint8(len(n)), A: 255})
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n+".png"), b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		names[content.PathID(n)] = n
	}
	l := &diskLoader{dir: dir, names: names, reads: map[content.ID]int{}}
	s := New(l, Go{}, Limits{Reads: 2, Decodes: 2, UploadBytes: 512})
	cells := &Cells{Stream: s, Enter: 2, Leave: 4, Cells: []Cell{
		{Name: "A", MinX: 0, MaxX: 10, MinZ: 0, MaxZ: 10, Resources: ids("shared", "a1", "a2")},
		{Name: "B", MinX: 10, MaxX: 20, MinZ: 0, MaxZ: 10, Resources: ids("shared", "b1", "b2")},
	}}
	settle := func() {
		deadline := time.Now().Add(5 * time.Second)
		for !s.Idle() {
			if time.Now().After(deadline) {
				t.Fatal("streaming did not settle")
			}
			s.Pump()
			time.Sleep(time.Millisecond)
		}
	}
	walk := func(from, to float64) {
		step := 0.5
		if to < from {
			step = -step
		}
		for x := from; (step > 0 && x <= to) || (step < 0 && x >= to); x += step {
			cells.Update(x, 5)
			s.Pump()
		}
		settle()
	}
	walk(1, 1)
	if fmt.Sprint(cells.Active()) != "[A]" {
		t.Fatalf("at the start: %v", cells.Active())
	}
	walk(1, 18) // into B, far enough that A goes
	if fmt.Sprint(cells.Active()) != "[B]" {
		t.Fatalf("in B: %v", cells.Active())
	}
	for _, n := range []string{"shared", "b1", "b2"} {
		if _, ok := s.Get(content.PathID(n)); !ok {
			t.Errorf("%s not loaded in B", n)
		}
	}
	walk(18, 1) // and back
	if fmt.Sprint(cells.Active()) != "[A]" {
		t.Fatalf("back in A: %v", cells.Active())
	}
	for _, n := range []string{"shared", "a1", "a2"} {
		if _, ok := s.Get(content.PathID(n)); !ok {
			t.Errorf("%s not loaded back in A", n)
		}
	}
	for _, n := range []string{"b1", "b2"} {
		if s.State(content.PathID(n)) != Absent {
			t.Errorf("%s still held after leaving B", n)
		}
	}
	if r := l.reads[content.PathID("shared")]; r != 1 {
		t.Errorf("the shared resource was read %d times", r)
	}
	for _, n := range []string{"a1", "a2"} {
		if r := l.reads[content.PathID(n)]; r != 2 {
			t.Errorf("%s read %d times (once out, once back)", n, r)
		}
	}
	if st := s.Stats(); st.Frees != 4 || st.UploadedBytes != 7*256 {
		t.Errorf("stats %+v (want a1, a2, b1, b2 freed, seven 256-byte uploads)", st)
	}
}
