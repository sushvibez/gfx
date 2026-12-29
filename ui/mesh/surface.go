package mesh

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/sushvibez/gfx/ui/model"
)

// maxChecked is how many triangles a model may have for its surfaces to be
// looked at: about a second's work.
const maxChecked = 1 << 20

// surface is what a printer cares about in a mesh.
type surface struct {
	open   int  // edges with a triangle on one side only
	odd    int  // edges where more than two meet, or two that look opposite ways
	inside bool // it is closed, and all of it looks inward
}

func (s surface) String() string {
	switch {
	case s.open > 0:
		return "Open at " + count(s.open, "edge", "edges")
	case s.odd > 0:
		return "Closed, but faces look opposite ways at " + count(s.odd, "edge", "edges")
	case s.inside:
		return "Closed, but inside out"
	}
	return "Closed"
}

// surfaceOf looks at the edges of a mesh. Corners at the same place count as one,
// whatever the file does. An edge is sound when as many triangles go along it one
// way as the other.
func surfaceOf(p *model.Part) (out surface) {
	place := together(p.Points)
	edges := make([]uint64, 0, 3*len(p.Triangles))
	volume := 0.0
	for _, t := range p.Triangles {
		a, b, c := place[t[0]], place[t[1]], place[t[2]]
		if a == b || b == c || a == c {
			continue
		}
		for _, e := range [3][2]uint32{{a, b}, {b, c}, {c, a}} {
			back := uint64(0)
			if e[0] > e[1] {
				e[0], e[1], back = e[1], e[0], 1
			}
			edges = append(edges, uint64(e[0])<<32|uint64(e[1])<<1|back)
		}
		volume += six(p.Points[p.Triangles[0][0]], p.Points[t[0]], p.Points[t[1]], p.Points[t[2]])
	}
	slices.Sort(edges)
	for i := 0; i < len(edges); {
		j, ways := i, [2]int{}
		for ; j < len(edges) && edges[j]>>1 == edges[i]>>1; j++ {
			ways[edges[j]&1]++
		}
		if ways[0] != ways[1] {
			if j-i == 1 {
				out.open++
			} else {
				out.odd++
			}
		}
		i = j
	}
	out.inside = out.open == 0 && out.odd == 0 && volume < 0
	return out
}

// six is six times the volume of the tetrahedron from o to a triangle.
func six(o, a, b, c [3]float32) float64 {
	var u, v, w [3]float64
	for k := range 3 {
		u[k], v[k], w[k] = float64(a[k]-o[k]), float64(b[k]-o[k]), float64(c[k]-o[k])
	}
	return u[0]*(v[1]*w[2]-v[2]*w[1]) + u[1]*(v[2]*w[0]-v[0]*w[2]) + u[2]*(v[0]*w[1]-v[1]*w[0])
}

// together gives points at the same place the number of the first one there.
// Numbers fit in 31 bits.
func together(points [][3]float32) []uint32 {
	size := 64
	for size < 2*len(points) {
		size *= 2
	}
	slots, out := make([]uint32, size), make([]uint32, len(points))
	for i, p := range points {
		h := uint64(0)
		for _, v := range p {
			if v == 0 {
				v = 0 // not -0
			}
			h = (h ^ uint64(math.Float32bits(v))) * 0x9e3779b97f4a7c15
			h ^= h >> 32
		}
		k := h & uint64(size-1)
		for slots[k] != 0 && points[slots[k]-1] != p {
			k = (k + 1) & uint64(size-1)
		}
		if slots[k] == 0 {
			slots[k] = uint32(i + 1)
		}
		out[i] = slots[k] - 1
	}
	return out
}

// bare is told of a part that is meant to be a surface, so it may be open.
var bare = model.Fact{Name: "Kind", Value: "Surface, not a solid"}

// surfaces says of each part of a model for printing whether it is closed, unless
// that takes too long.
func surfaces(ctx context.Context, m *model.Model) error {
	n := 0
	for i := range m.Parts {
		n += len(m.Parts[i].Triangles)
	}
	if n > maxChecked {
		return nil
	}
	bad, last := 0, surface{}
	for i := range m.Parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		s := surfaceOf(&m.Parts[i])
		if last = s; s != (surface{}) && !slices.Contains(m.Parts[i].Facts, bare) {
			bad++
		}
		m.Parts[i].Facts = append(m.Parts[i].Facts, model.Fact{Name: "Surface", Value: s.String()})
	}
	says := ""
	switch {
	case len(m.Parts) == 1:
		says = last.String()
	case bad == 0:
		says = "All sound"
	default:
		says = strconv.Itoa(bad) + " of " + strconv.Itoa(len(m.Parts)) + " parts are not sound: click one to see why"
	}
	m.Facts = append(m.Facts, model.Fact{Name: "Surface", Value: says})
	return nil
}
