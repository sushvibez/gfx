package threemf

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type reader struct {
	ctx   context.Context
	pkg   *pack
	most  int // triangles
	out   *Model
	files map[string]*file // by the name of the part

	things, listed, points, tris, colors int // read so far

	set   settings
	left  int // triangles that may still come out
	nodes int
	begun bool // Origin is set
}

func (r *reader) run() (*Model, error) {
	f, err := r.file(r.pkg.main)
	if err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	if len(f.build) == 0 {
		return nil, ErrEmpty
	}
	if err := r.settings(); err != nil {
		return nil, err
	}
	r.out.Unit = f.unit
	r.left = r.most
	scale := units[f.unit]
	size := place{{scale, 0, 0}, {0, scale, 0}, {0, 0, scale}, {}}
	for i := range f.build {
		if err := r.walk(f, &f.build[i], size, nil, 0, mark{}); err != nil {
			return nil, err
		}
	}
	for _, t := range f.objects {
		if !t.used {
			r.out.Unplaced++
		}
	}
	return r.out, nil
}

// walk shows an object where it is used, with all that is in it. An error ends
// the whole; an object that can't be shown is noted and left out.
func (r *reader) walk(f *file, u *use, around place, names []string, parent uint32, m mark) error {
	if r.nodes++; r.nodes > maxNodes {
		return ErrLarge
	}
	if r.nodes&0xff == 0 {
		if err := r.ctx.Err(); err != nil {
			return err
		}
	}
	name := m.name
	if name == "" && len(names) > 0 {
		name = names[len(names)-1]
	}
	if u.err != nil {
		r.broken(name, u.err)
		return nil
	}
	main := f
	if u.path != "" {
		var err error
		if f, err = r.file(u.path); err != nil {
			return err
		}
		switch {
		case f.err != nil:
			r.broken(name, f.err)
			return nil
		case f.unit != main.unit:
			r.broken(name, fmt.Errorf("it is in %s, in a part of the package that is in %s", main.unit, f.unit))
			return nil
		}
	}
	t := f.objects[u.id]
	if t == nil {
		r.broken(name, fmt.Errorf("object %d is not in the file", u.id))
		return nil
	}
	t.used = true
	own := t.name
	if own == "" {
		own = m.name
	}
	if own != "" {
		name = own
	}
	role := m.kind
	if !t.composed { // else those of its components count
		switch t.kind {
		case "support", "solidsupport":
			r.hide(name, Support)
			return nil
		case "other":
			r.hide(name, Other)
			return nil
		case "", "model", "surface":
		default:
			role = Unclear
		}
	}
	switch {
	case t.composed && t.mesh != nil:
		r.broken(name, errors.New("it has a mesh and components, of which only one is allowed"))
		return nil
	case t.active:
		r.broken(name, errors.New("it contains itself"))
		return nil
	case len(names) >= maxLevels:
		r.broken(name, errors.New("objects are nested too deep"))
		return nil
	}
	at := u.at.then(around)
	if t.mesh != nil {
		return r.place(f, t, at, name, names, role)
	}
	if len(t.uses) == 0 {
		why := "it has no shape"
		if t.shapeless != "" {
			why = fmt.Sprintf("its shape is a %.40q, which can't be read yet", t.shapeless)
		}
		r.broken(name, errors.New(why))
		return nil
	}
	t.active = true
	defer func() { t.active = false }()
	names = append(names[:len(names):len(names)], own)
	for i := range t.uses {
		c := &t.uses[i]
		// What a slicer wrote about the pieces of an object of the main file.
		// They go by the number of the component's object. Where several files
		// have an object of that number, it can't be told which is meant.
		var of mark
		if parent == 0 && f == r.files[r.pkg.main] && !t.mixed {
			of = r.set.uses[[2]uint32{t.id, c.id}]
		}
		if of.kind == "" {
			of.kind = role
		}
		if err := r.walk(f, c, at, names, t.id, of); err != nil {
			return err
		}
	}
	return nil
}

func (r *reader) hide(name string, kind Kind) {
	r.out.Helps++
	if len(r.out.Hidden) < maxBroken {
		r.out.Hidden = append(r.out.Hidden, Hidden{name, kind})
	}
}

// ---- parts ------------------------------------------------------------------

// piece is what becomes a part, before it has a place.
type piece struct {
	name   string
	kind   Kind
	points [][3]float32
	color  *[3]uint8
	colors [][3]uint8
	tris   [][3]uint32
}

func (r *reader) place(f *file, t *thing, at place, name string, names []string, role Kind) error {
	if !t.made {
		t.made = true
		r.cut(f, t)
	}
	switch {
	case at.flat():
		r.broken(name, errors.New("its place makes it flat"))
		return nil
	case len(t.pieces) == 0 && t.beams:
		r.broken(name, errors.New("it is a lattice of beams, which can't be read yet"))
		return nil
	case len(t.pieces) == 0:
		r.broken(name, errors.New("its mesh has no triangles"))
		return nil
	}
	var in []string
	for _, n := range names {
		if n != "" && n != name {
			in = append(in, n)
		}
	}
	mirrors := at.det() < 0
	for i := range t.pieces {
		p := &t.pieces[i]
		called := name
		if p.name != "" {
			called = p.name
		}
		is := role
		if p.kind != "" {
			is = p.kind
		}
		if r.left -= len(p.tris); r.left < 0 || len(r.out.Parts) == maxParts {
			return ErrLarge
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		out := Part{Name: called, In: in, Number: t.number, Surface: t.kind == "surface", Role: is, Color: p.color, Colors: p.colors, Triangles: p.tris, Points: make([][3]float32, len(p.points))}
		for j, q := range p.points {
			v := at.apply([3]float64{t.mesh.base[0] + float64(q[0]), t.mesh.base[1] + float64(q[1]), t.mesh.base[2] + float64(q[2])})
			if !(math.Abs(v[0]) < farAway && math.Abs(v[1]) < farAway && math.Abs(v[2]) < farAway) {
				r.broken(called, errors.New("it lies too far away"))
				out.Points = nil
				break
			}
			if !r.begun {
				r.out.Origin, r.begun = v, true
			}
			for k := range v {
				out.Points[j][k] = float32(v[k] - r.out.Origin[k])
			}
		}
		if out.Points == nil {
			continue
		}
		if mirrors {
			out.Triangles = make([][3]uint32, len(p.tris))
			for j, x := range p.tris {
				out.Triangles[j] = [3]uint32{x[0], x[2], x[1]}
			}
		}
		r.out.Parts = append(r.out.Parts, out)
	}
	return nil
}

// cut makes the pieces of a mesh: one, unless a slicer has put several into it.
func (r *reader) cut(f *file, t *thing) {
	g := t.mesh
	marks := r.set.ranges[t.id]
	if f != r.files[r.pkg.main] {
		marks = nil
	}
	next := 0
	for _, m := range marks { // they are only believed if they fit
		if m.from != next || m.to < m.from || m.to > len(g.tris) {
			next = -1
			break
		}
		next = m.to
	}
	if len(marks) == 0 || next != len(g.tris) {
		marks = []stretch{{to: len(g.tris)}}
	}
	c := cutter{r: r, f: f, t: t, first: make([]int32, len(g.points))}
	for _, m := range marks {
		if p := c.piece(m); len(p.tris) > 0 {
			t.pieces = append(t.pieces, p)
		}
	}
	g.points, g.tris, g.props = nil, nil, nil // pieces have all of it
}

type cutter struct {
	r     *reader
	f     *file
	t     *thing
	first []int32 // the piece's first point for each of the mesh's, and 1
	next  []int32 // another point at the same place in another colour, and 1
}

func (c *cutter) piece(m stretch) piece {
	g := c.t.mesh
	out := piece{name: m.name, kind: m.kind}
	clear(c.first)
	c.next = c.next[:0]

	// One colour for all of it, or one for each corner.
	var one [3]uint8
	has, some, same := false, false, true
	for i := m.from; i < m.to; i++ {
		for k := range 3 {
			col, ok := c.color(i, k)
			if i == m.from && k == 0 {
				one, has = col, ok
			}
			same = same && col == one && ok == has
			some = some || ok
		}
		if g.props == nil {
			break // all are as the first
		}
	}
	if same && has {
		out.color = &one
	}
	many := !same && some

	for i := m.from; i < m.to; i++ {
		x := g.tris[i]
		fits := true
		for _, v := range x {
			if int64(v) >= int64(len(g.points)) || g.points[v][0]+g.points[v][1]+g.points[v][2] != g.points[v][0]+g.points[v][1]+g.points[v][2] {
				fits = false
			}
		}
		if !fits {
			c.r.out.Skipped++
			continue
		}
		if x[0] == x[1] || x[1] == x[2] || x[0] == x[2] {
			continue // a line
		}
		var to [3]uint32
		for k, v := range x {
			col := Plain
			if many {
				if own, ok := c.color(i, k); ok {
					col = own
				}
			}
			n := c.first[v]
			for n != 0 && many && out.colors[n-1] != col {
				n = c.next[n-1]
			}
			if n == 0 {
				out.points = append(out.points, g.points[v])
				if many {
					out.colors = append(out.colors, col)
				}
				n = int32(len(out.points))
				c.next = append(c.next, c.first[v])
				c.first[v] = n
			}
			to[k] = uint32(n - 1)
		}
		out.tris = append(out.tris, to)
	}
	return out
}

// color is that of a corner of a triangle.
func (c *cutter) color(i, k int) (out [3]uint8, ok bool) {
	pid, index := c.t.pid, c.t.pindex
	if g := c.t.mesh; g.props != nil && g.props[i].p[k] >= 0 {
		if index = g.props[i].p[k]; g.props[i].pid != 0 {
			pid = g.props[i].pid
		}
	}
	if pid == 0 || index < 0 {
		return out, false
	}
	g := c.f.groups[pid]
	if g == nil || g.kind == unclear {
		c.r.out.Lost = true
		return out, false
	}
	switch g.kind {
	case materials:
		if p := c.t.mesh.props; p != nil && p[i].p[0] >= 0 {
			index = p[i].p[0]
		}
	case pictures:
		c.r.out.Textures = true
		return out, false
	case mixtures:
		c.r.out.Mixed = true
		return out, false
	}
	if int(index) >= len(g.colors) {
		c.r.out.Lost = true
		return out, false
	}
	v := g.colors[index]
	if v[3] < 255 && g.kind == materials { // those of a colour group are opaque
		c.r.out.Transparent = true
	}
	return [3]uint8{v[0], v[1], v[2]}, true
}

// ---- what slicers write beside the model ------------------------------------

// mark is what a slicer's own file says about a piece of an object.
type mark struct {
	name string
	kind Kind // empty for a part
}

type stretch struct {
	from, to int // triangles
	mark
}

// settings are from files that slicers put into the package. They are the only
// place that says which pieces of an object are no part of it: in the model
// itself these look like all others. But they are not in the 3MF specification,
// and no other one is public. So nothing is left out for what they say: it
// becomes the Role of a part.
type settings struct {
	ranges map[uint32][]stretch // by object: stretches of its mesh
	uses   map[[2]uint32]mark   // by object and the object that is a component of it
}

var kinds = map[string]Kind{
	"": "", "modelpart": "", "normal_part": "", "parametermodifier": Modifier, "modifier_part": Modifier, "negativevolume": Negative, "negative_part": Negative,
	"supportenforcer": Support, "support_enforcer": Support, "supportblocker": Support, "support_blocker": Support,
}

func kindOf(word string) Kind {
	if k, ok := kinds[strings.ToLower(word)]; ok {
		return k
	}
	return Unclear
}

func (r *reader) settings() error {
	r.set = settings{ranges: map[uint32][]stretch{}, uses: map[[2]uint32]mark{}}
	for _, name := range []string{"/metadata/slic3r_pe_model.config", "/metadata/model_settings.config"} {
		if len(r.pkg.files[name]) == 0 {
			continue
		}
		if err := r.setting(name); err != nil {
			if errors.Is(err, ErrLarge) || r.ctx.Err() != nil {
				return err
			}
			r.broken("The slicer's settings", err)
		}
	}
	return nil
}

// setting reads <object id> with <volume firstid lastid> or <part id subtype>,
// each with <metadata key value>.
func (r *reader) setting(name string) error {
	var stack []string
	var id, piece uint32
	var now *mark
	var from, to uint32
	total := 0
	flush := func() {
		if now == nil {
			return
		}
		if piece != 0 {
			r.set.uses[[2]uint32{id, piece}] = *now
		} else {
			r.set.ranges[id] = append(r.set.ranges[id], stretch{int(from), int(to) + 1, *now})
		}
		now = nil
	}
	return r.pkg.scan(name, maxSmall, func(_ *scan, e xml.StartElement) error {
		in := ""
		if len(stack) > 0 {
			in = stack[len(stack)-1]
		}
		stack = append(stack, e.Name.Local)
		switch e.Name.Local {
		case "object":
			id, _ = number(attr(e, "id"))
		case "volume", "part":
			if in != "object" {
				return nil
			}
			if total++; total > maxObjects {
				return ErrLarge
			}
			now, piece = &mark{}, 0
			if e.Name.Local == "part" {
				piece, _ = number(attr(e, "id"))
				now.kind = kindOf(attr(e, "subtype"))
				if piece == 0 {
					now = nil
				}
				return nil
			}
			a, err1 := strconv.ParseUint(attr(e, "firstid"), 10, 31)
			b, err2 := strconv.ParseUint(attr(e, "lastid"), 10, 31)
			if from, to = uint32(a), uint32(b); err1 != nil || err2 != nil {
				now = nil
			}
		case "metadata":
			if now == nil || in != "volume" && in != "part" {
				return nil
			}
			switch attr(e, "key") {
			case "name":
				now.name = short(attr(e, "value"))
			case "volume_type":
				now.kind = kindOf(attr(e, "value"))
			case "modifier":
				if attr(e, "value") == "1" && now.kind == "" {
					now.kind = Modifier
				}
			}
		}
		return nil
	}, func(e xml.EndElement) {
		stack = stack[:len(stack)-1]
		if e.Name.Local == "volume" || e.Name.Local == "part" {
			flush()
		}
	})
}
