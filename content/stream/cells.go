package stream

import (
	"math"

	"github.com/sushvibez/gfx/content"
)

// Cell is a coarse region of a world and the resources it needs.
type Cell struct {
	Name                   string
	MinX, MinZ, MaxX, MaxZ float64 // its footprint on the ground plane
	Resources              []content.ID
}

// Cells keeps the cells near a viewer loaded through a Streamer: a cell
// is acquired when the viewer comes within Enter of its footprint and
// released when it is farther than Leave (Leave > Enter, so walking along
// a boundary does not load and unload it every step). Its resources are
// acquired with the distance as priority, nearer first.
type Cells struct {
	Stream       *Streamer
	Cells        []Cell
	Enter, Leave float64
	active       []bool
}

// Update moves the viewer to (x, z).
func (c *Cells) Update(x, z float64) {
	if len(c.active) != len(c.Cells) {
		c.active = make([]bool, len(c.Cells))
	}
	for i, cell := range c.Cells {
		d := cell.distance(x, z)
		switch {
		case !c.active[i] && d <= c.Enter:
			c.active[i] = true
			for _, id := range cell.Resources {
				c.Stream.Acquire(id, int(d))
			}
		case c.active[i] && d > c.Leave:
			c.active[i] = false
			for _, id := range cell.Resources {
				c.Stream.Release(id)
			}
		}
	}
}

// Active reports which cells are held.
func (c *Cells) Active() []string {
	var out []string
	for i, a := range c.active {
		if a {
			out = append(out, c.Cells[i].Name)
		}
	}
	return out
}

// distance is from (x, z) to the footprint (0 inside).
func (cell Cell) distance(x, z float64) float64 {
	dx := math.Max(0, math.Max(cell.MinX-x, x-cell.MaxX))
	dz := math.Max(0, math.Max(cell.MinZ-z, z-cell.MaxZ))
	return math.Hypot(dx, dz)
}
