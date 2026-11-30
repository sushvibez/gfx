// Package stream loads content asynchronously through bounded stages
// (roadmap G3-05): a read queue (I/O), a decode queue (CPU work) and an
// upload stage that runs on the caller's goroutine (the GPU's) within a
// byte budget per frame. Resources are reference counted by content ID,
// so a resource two cells share is loaded once; dropping the last
// reference cancels a load in flight or releases what was loaded.
//
// The rules:
//
//   - Acquire adds a reference and queues the resource if it is neither
//     loaded nor on its way; Release drops one. Get returns the loaded
//     resource, or the Loader's fallback while it is loading or after it
//     failed.
//   - Pump, called once a frame on the owning goroutine, starts reads up
//     to Limits.Reads in flight (oldest request first, lower Priority
//     first), starts decodes of finished reads up to Limits.Decodes, and
//     uploads finished decodes in order until Limits.UploadBytes is
//     spent (one that alone exceeds the budget goes up on a frame of its
//     own).
//   - A resource whose last reference goes while it is queued or in
//     flight is cancelled: its read is told so (the context), and any
//     result is dropped without starting the next stage. Each stage runs
//     at most once per load: a resource requested again while on its way
//     joins that load.
//   - A loaded resource whose last reference goes is released through
//     the Loader at once.
//   - Work runs on an Executor: goroutines (Go), or, in tests, a fake
//     that runs tasks only when told, so every interleaving is
//     reproducible. On js/wasm, which has no threads, Inline runs work
//     during Pump.
package stream

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/sushvibez/gfx/content"
)

// Loader does the stages' work for one kind of resource.
type Loader interface {
	// Read fetches the source bytes (any goroutine; ctx is cancelled when
	// nothing wants the resource any more).
	Read(ctx context.Context, id content.ID) ([]byte, error)
	// Decode turns bytes into an uploadable value and its upload size in
	// bytes (any goroutine).
	Decode(id content.ID, data []byte) (any, int64, error)
	// Upload makes the decoded value a resource (the Pump goroutine).
	Upload(id content.ID, decoded any) (any, error)
	// Free releases an uploaded resource (the Pump goroutine).
	Free(id content.ID, resource any)
	// Fallback is what Get returns until the resource is ready (nil is
	// fine).
	Fallback(id content.ID) any
}

// Executor runs a task somewhere.
type Executor interface{ Go(task func()) }

// Go runs each task on its own goroutine.
type Go struct{}

func (Go) Go(task func()) { go task() }

// Inline runs each task at once, on the calling goroutine (inside Pump):
// the policy for js/wasm, which has no threads.
type Inline struct{}

func (Inline) Go(task func()) { task() }

// Limits bound the stages.
type Limits struct {
	Reads       int   // reads in flight (0: 2)
	Decodes     int   // decodes in flight (0: 2)
	UploadBytes int64 // upload bytes a Pump may spend (0: 4 MiB)
}

// State is where a resource is.
type State int

const (
	Absent State = iota
	Queued
	Reading
	ReadDone // waiting for a decode slot
	Decoding
	Decoded // waiting for upload budget
	Ready
	Failed
)

func (s State) String() string {
	return [...]string{"absent", "queued", "reading", "read", "decoding", "decoded", "ready", "failed"}[s]
}

// Stats count the work done, for budgets and tests.
type Stats struct {
	Reads, Decodes, Uploads, Frees int
	Cancelled                      int   // loads dropped before they were ready
	UploadedBytes                  int64 // in all
	PumpBytes                      int64 // in the last Pump
}

type entry struct {
	id       content.ID
	refs     int
	state    State
	prio     int
	seq      int // request order
	gen      int // load generation: results of an older load are stale
	cancel   context.CancelFunc
	data     []byte
	decoded  any
	size     int64
	resource any
	err      error
}

type result struct {
	id   content.ID
	gen  int
	read bool // a read finished (else a decode)
	data []byte
	dec  any
	size int64
	err  error
}

// Streamer is the scheduler. Its methods belong to one goroutine (the
// one that calls Pump); only the Executor's tasks run elsewhere.
type Streamer struct {
	loader  Loader
	exec    Executor
	limits  Limits
	entries map[content.ID]*entry
	seq     int
	reading int
	decode  int
	stats   Stats

	mu   sync.Mutex
	done []result
}

// New makes a streamer.
func New(l Loader, exec Executor, lim Limits) *Streamer {
	if lim.Reads <= 0 {
		lim.Reads = 2
	}
	if lim.Decodes <= 0 {
		lim.Decodes = 2
	}
	if lim.UploadBytes <= 0 {
		lim.UploadBytes = 4 << 20
	}
	return &Streamer{loader: l, exec: exec, limits: lim, entries: map[content.ID]*entry{}}
}

// Acquire adds a reference to a resource, queuing it if needed. Lower
// priority values load first.
func (s *Streamer) Acquire(id content.ID, priority int) {
	e := s.entries[id]
	if e == nil {
		e = &entry{id: id}
		s.entries[id] = e
	}
	e.refs++
	if e.prio > priority || e.refs == 1 {
		e.prio = priority
	}
	if e.state == Absent {
		s.seq++
		// seq is unique per load, so a result from a cancelled load can
		// never pass for the new one's.
		e.state, e.seq, e.gen, e.err = Queued, s.seq, s.seq, nil
	}
}

// Release drops a reference; the last one cancels a load or frees the
// resource.
func (s *Streamer) Release(id content.ID) {
	e := s.entries[id]
	if e == nil || e.refs == 0 {
		return
	}
	e.refs--
	if e.refs > 0 {
		return
	}
	switch e.state {
	case Ready:
		s.loader.Free(id, e.resource)
		s.stats.Frees++
	case Queued, Reading, ReadDone, Decoding, Decoded:
		s.stats.Cancelled++
		if e.cancel != nil {
			e.cancel()
		}
		if e.state == Reading {
			s.reading--
		}
		if e.state == Decoding {
			s.decode--
		}
	}
	delete(s.entries, id)
}

// Get is the resource if ready, else the fallback (ok false).
func (s *Streamer) Get(id content.ID) (any, bool) {
	if e := s.entries[id]; e != nil && e.state == Ready {
		return e.resource, true
	}
	return s.loader.Fallback(id), false
}

// State is where a resource is (Absent when nothing holds it).
func (s *Streamer) State(id content.ID) State {
	if e := s.entries[id]; e != nil {
		return e.state
	}
	return Absent
}

// Err is why a resource failed (nil otherwise).
func (s *Streamer) Err(id content.ID) error {
	if e := s.entries[id]; e != nil {
		return e.err
	}
	return nil
}

// Stats is the work done so far.
func (s *Streamer) Stats() Stats { return s.stats }

// Idle reports whether nothing is queued or on its way.
func (s *Streamer) Idle() bool {
	for _, e := range s.entries {
		switch e.state {
		case Queued, Reading, ReadDone, Decoding, Decoded:
			return false
		}
	}
	return true
}

func (s *Streamer) finish(r result) {
	s.mu.Lock()
	s.done = append(s.done, r)
	s.mu.Unlock()
}

// Pump advances the stages: collects finished work, starts reads and
// decodes within their limits, and uploads within the byte budget.
func (s *Streamer) Pump() {
	s.mu.Lock()
	done := s.done
	s.done = nil
	s.mu.Unlock()
	for _, r := range done {
		e := s.entries[r.id]
		if r.read {
			if e != nil && e.gen == r.gen && e.state == Reading {
				s.reading--
				s.stats.Reads++
				if r.err != nil {
					e.state, e.err = Failed, fmt.Errorf("stream: read %s: %w", r.id, r.err)
					continue
				}
				e.state, e.data = ReadDone, r.data
			}
			continue
		}
		if e != nil && e.gen == r.gen && e.state == Decoding {
			s.decode--
			s.stats.Decodes++
			e.data = nil
			if r.err != nil {
				e.state, e.err = Failed, fmt.Errorf("stream: decode %s: %w", r.id, r.err)
				continue
			}
			e.state, e.decoded, e.size = Decoded, r.dec, r.size
		}
	}

	waiting := func(st State) []*entry {
		var out []*entry
		for _, e := range s.entries {
			if e.state == st {
				out = append(out, e)
			}
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].prio != out[j].prio {
				return out[i].prio < out[j].prio
			}
			return out[i].seq < out[j].seq
		})
		return out
	}
	for _, e := range waiting(ReadDone) {
		if s.decode >= s.limits.Decodes {
			break
		}
		s.decode++
		e.state = Decoding
		id, gen, data := e.id, e.gen, e.data
		s.exec.Go(func() {
			dec, size, err := s.loader.Decode(id, data)
			s.finish(result{id: id, gen: gen, dec: dec, size: size, err: err})
		})
	}
	for _, e := range waiting(Queued) {
		if s.reading >= s.limits.Reads {
			break
		}
		s.reading++
		e.state = Reading
		ctx, cancel := context.WithCancel(context.Background())
		e.cancel = cancel
		id, gen := e.id, e.gen
		s.exec.Go(func() {
			data, err := s.loader.Read(ctx, id)
			s.finish(result{id: id, gen: gen, read: true, data: data, err: err})
		})
	}
	s.stats.PumpBytes = 0
	for _, e := range waiting(Decoded) {
		if s.stats.PumpBytes > 0 && s.stats.PumpBytes+e.size > s.limits.UploadBytes {
			break
		}
		res, err := s.loader.Upload(e.id, e.decoded)
		e.decoded = nil
		s.stats.Uploads++
		s.stats.PumpBytes += e.size
		s.stats.UploadedBytes += e.size
		if err != nil {
			e.state, e.err = Failed, fmt.Errorf("stream: upload %s: %w", e.id, err)
			continue
		}
		e.state, e.resource = Ready, res
		if e.cancel != nil {
			e.cancel() // the read's context is done with
			e.cancel = nil
		}
		if s.stats.PumpBytes >= s.limits.UploadBytes {
			break
		}
	}
}
