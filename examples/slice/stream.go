//go:build linux || windows

package main

import (
	"time"

	"github.com/sushvibez/gfx/content"
	cstream "github.com/sushvibez/gfx/content/stream"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/play"
)

// stream is the slice's streamer.
type stream struct{ s *cstream.Streamer }

func newStream(c *cooked, r3 *render.Renderer3D) *stream {
	return &stream{s: cstream.New(&play.Models{Pack: c.pack, R3: r3}, cstream.Go{}, cstream.Limits{Reads: 2, Decodes: 2, UploadBytes: 256 << 10})}
}

func (s *stream) pump() { s.s.Pump() }

// settle pumps until nothing is on its way (route checkpoints).
func (s *stream) settle() { s.s.Settle(10 * time.Second) }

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
