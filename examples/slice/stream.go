//go:build linux || windows

package main

import (
	"context"
	"fmt"
	"time"

	"github.com/sushvibez/gfx/content"
	cstream "github.com/sushvibez/gfx/content/stream"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/gltf"
)

// meshLoader streams cooked meshes: read and parse on workers, build the
// GPU model on the frame's goroutine.
type meshLoader struct {
	c  *cooked
	r3 *render.Renderer3D
}

func (l *meshLoader) Read(_ context.Context, id content.ID) ([]byte, error) {
	l.c.mu.Lock()
	e, ok := l.c.pack.Entry(id)
	l.c.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("content %s is not in the package", id)
	}
	return []byte(e.Source), nil
}

func (l *meshLoader) Decode(_ content.ID, source []byte) (any, int64, error) {
	doc, err := l.c.gltfDoc(string(source))
	if err != nil {
		return nil, 0, err
	}
	var size int64
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			size += int64(len(p.Positions))*48 + int64(len(p.Indices))*4
		}
	}
	return doc, size, nil
}

func (l *meshLoader) Upload(_ content.ID, dec any) (any, error) {
	return l.r3.BuildModel(dec.(*gltf.Document))
}

func (l *meshLoader) Free(_ content.ID, res any) { res.(*render.Model).Release() }
func (l *meshLoader) Fallback(content.ID) any    { return nil }

// stream is the slice's streamer.
type stream struct{ s *cstream.Streamer }

func newStream(c *cooked, r3 *render.Renderer3D) *stream {
	return &stream{s: cstream.New(&meshLoader{c: c, r3: r3}, cstream.Go{}, cstream.Limits{Reads: 2, Decodes: 2, UploadBytes: 256 << 10})}
}

func (s *stream) pump() { s.s.Pump() }

// settle pumps until nothing is on its way (route checkpoints).
func (s *stream) settle() {
	deadline := time.Now().Add(10 * time.Second)
	for !s.s.Idle() && time.Now().Before(deadline) {
		s.s.Pump()
		time.Sleep(time.Millisecond)
	}
}

func (s *stream) model(id content.ID) (*render.Model, bool) {
	v, ok := s.s.Get(id)
	if !ok {
		return nil, false
	}
	return v.(*render.Model), true
}

// cellSet is the level's cells over the streamer.
type cellSet struct {
	s            *stream
	enter, leave float64
	cells        *cstream.Cells
}

func (c *cellSet) add(name string, min, max [2]float64, ids []content.ID) {
	if c.cells == nil {
		c.cells = &cstream.Cells{Stream: c.s.s, Enter: c.enter, Leave: c.leave}
	}
	c.cells.Cells = append(c.cells.Cells, cstream.Cell{Name: name, MinX: min[0], MinZ: min[1], MaxX: max[0], MaxZ: max[1], Resources: ids})
}

func (c *cellSet) update(x, z float64) { c.cells.Update(x, z) }
func (c *cellSet) active() []string    { return c.cells.Active() }
