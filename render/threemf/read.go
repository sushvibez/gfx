package threemf

import (
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

const (
	nsCore       = "http://schemas.microsoft.com/3dmanufacturing/core/2015/02"
	nsProduction = "http://schemas.microsoft.com/3dmanufacturing/production/2015/06"
	nsMaterial   = "http://schemas.microsoft.com/3dmanufacturing/material/2015/02"
	nsBeams      = "http://schemas.microsoft.com/3dmanufacturing/beamlattice/2017/02"
	nsBalls      = "http://schemas.microsoft.com/3dmanufacturing/beamlattice/balls/2020/07"
	nsSlice      = "http://schemas.microsoft.com/3dmanufacturing/slice/2015/07"
	nsSecure     = "http://schemas.microsoft.com/3dmanufacturing/securecontent/2019/04"
	nsSets       = "http://schemas.microsoft.com/3dmanufacturing/trianglesets/2021/07"
)

// nsAlternatives is of the Production extension, too.
const nsAlternatives = "http://schemas.microsoft.com/3dmanufacturing/production/alternatives/2021/04"

// known are the extensions that are read, or change no shape: of materials only
// plain colours are read and the rest is told, what is encrypted is refused, and
// sets only group triangles.
var known = []string{nsCore, nsProduction, nsMaterial, nsSecure, nsSets}

var units = map[string]float64{"micron": 0.001, "millimeter": 1, "centimeter": 10, "inch": 25.4, "foot": 304.8, "meter": 1000}

// tag is a tag that means something where it stands.
type tag uint8

const (
	foreign tag = iota
	model
	resources
	build
	item
	object
	mesh
	vertices
	vertex
	triangles
	triangle
	components
	component
	basematerials
	base
	colorgroup
	color
)

type nested struct {
	in    tag
	space string
	name  string
}

var tags = map[nested]tag{
	{foreign, nsCore, "model"}: model, {model, nsCore, "resources"}: resources, {model, nsCore, "build"}: build, {build, nsCore, "item"}: item,
	{resources, nsCore, "object"}: object, {object, nsCore, "mesh"}: mesh, {mesh, nsCore, "vertices"}: vertices, {vertices, nsCore, "vertex"}: vertex,
	{mesh, nsCore, "triangles"}: triangles, {triangles, nsCore, "triangle"}: triangle, {object, nsCore, "components"}: components, {components, nsCore, "component"}: component,
	{resources, nsCore, "basematerials"}: basematerials, {basematerials, nsCore, "base"}: base,
	{resources, nsMaterial, "colorgroup"}: colorgroup, {colorgroup, nsMaterial, "color"}: color,
}

// file is one model part of the package.
type file struct {
	err     error // it could not be read
	unit    string
	objects map[uint32]*thing
	groups  map[uint32]*group
	build   []use
}

// thing is an object: a mesh, or uses of other ones.
type thing struct {
	id        uint32
	name      string
	kind      string // as the file has it
	pid       uint32 // 0 for none
	pindex    int32
	number    string // the part number
	mesh      *grid
	uses      []use
	composed  bool   // it has a list of components
	mixed     bool   // these are in several parts of the package
	beams     bool   // its mesh has a lattice of beams
	shapeless string // the tag that stands where its shape should

	made   bool
	pieces []piece
	active bool // while it is walked through
	used   bool
}

type use struct {
	id   uint32
	path string // of another part of the package, or empty
	at   place
	err  error
}

// grid is a mesh as the file has it.
type grid struct {
	base   [3]float64
	points [][3]float32 // from base; one that is nowhere is NaN
	tris   [][3]uint32
	props  []prop // one to each triangle, or none
}

// prop says where a triangle's colours are.
type prop struct {
	pid uint32
	p   [3]int32 // -1 for none
}

type groupKind uint8

const (
	plainColors groupKind = iota
	materials             // one to a triangle, never a gradient
	pictures
	mixtures
	unclear // two groups have its number
)

type group struct {
	kind   groupKind
	colors [][4]uint8
}

// place is a transformation as the format has it: rows for x, y, z and what it
// moves by, for points that are rows, too.
type place [4][3]float64

var here = place{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}, {}}

func (a place) apply(v [3]float64) (out [3]float64) {
	for k := range 3 {
		out[k] = v[0]*a[0][k] + v[1]*a[1][k] + v[2]*a[2][k] + a[3][k]
	}
	return out
}

// then is a, and b after it.
func (a place) then(b place) (out place) {
	turn := b
	turn[3] = [3]float64{}
	for i := range 3 {
		out[i] = turn.apply(a[i])
	}
	out[3] = b.apply(a[3])
	return out
}

func (a place) det() float64 {
	return a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) - a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) + a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
}

// flat reports whether it leaves nothing of a solid.
func (a place) flat() bool {
	size := 1.0
	for i := range 3 {
		size *= math.Sqrt(a[i][0]*a[i][0] + a[i][1]*a[i][1] + a[i][2]*a[i][2])
	}
	return !(math.Abs(a.det()) > 1e-9*size)
}

func placeOf(s string) (out place, err error) {
	if s == "" {
		return here, nil
	}
	f := strings.Fields(s[:min(len(s), 10_000)])
	if len(f) != 12 {
		return out, errors.New("its place is not 12 numbers")
	}
	for i, w := range f {
		v, err := strconv.ParseFloat(w, 64)
		if err != nil || !(math.Abs(v) < farAway) {
			return out, errors.New("its place can't be read")
		}
		out[i/3][i%3] = v
	}
	if out.flat() {
		return out, errors.New("its place makes it flat")
	}
	return out, nil
}

func (r *reader) broken(name string, why error) {
	r.out.Left++
	if len(r.out.Broken) < maxBroken {
		if name == "" {
			name = "An object without a name"
		}
		r.out.Broken = append(r.out.Broken, name+": "+strings.TrimPrefix(why.Error(), "threemf: "))
	}
}

// file reads a part of the package, once.
func (r *reader) file(name string) (*file, error) {
	if f := r.files[name]; f != nil {
		return f, nil
	}
	f := &file{objects: map[uint32]*thing{}, groups: map[uint32]*group{}}
	r.files[name] = f
	p := &parser{r: r, f: f, main: name == r.pkg.main}
	f.err = r.pkg.scan(name, maxText, p.start, p.end)
	if f.err == nil && f.unit == "" {
		f.err = fmt.Errorf("threemf: %s: it is no 3MF model", name)
	}
	if f.err != nil && (errors.Is(f.err, ErrLarge) || r.ctx.Err() != nil) {
		return nil, f.err
	}
	return f, nil
}

// parser makes a file of the tags.
type parser struct {
	r     *reader
	f     *file
	main  bool // it is the package's main model
	stack []tag
	thing *thing
	group *group
}

func (p *parser) end(xml.EndElement) { p.stack = p.stack[:len(p.stack)-1] }

func (p *parser) start(_ *scan, e xml.StartElement) error {
	in := foreign
	if n := len(p.stack); n > 0 {
		in = p.stack[n-1]
	}
	is := foreign
	if in != foreign || len(p.stack) == 0 {
		is = tags[nested{in, e.Name.Space, e.Name.Local}]
	}
	p.stack = append(p.stack, is)
	switch is {
	case foreign:
		return p.foreign(in, e)
	case vertex:
		return p.vertex(e)
	case triangle:
		return p.triangle(e)
	case model:
		return p.model(e)
	case object:
		return p.object(e)
	case mesh:
		if p.thing.mesh != nil {
			return fmt.Errorf("object %d has two meshes", p.thing.id)
		}
		p.thing.mesh = &grid{}
	case component, item:
		u, err := p.use(e)
		if err != nil {
			return err
		}
		if is == item {
			p.f.build = append(p.f.build, u)
		} else {
			t := p.thing
			t.mixed = t.mixed || len(t.uses) > 0 && t.uses[0].path != u.path
			t.uses = append(t.uses, u)
		}
	case components:
		p.thing.composed = true
	case basematerials:
		return p.newGroup(e, materials)
	case colorgroup:
		return p.newGroup(e, plainColors)
	case base:
		return p.color(attr(e, "displaycolor"))
	case color:
		return p.color(attr(e, "color"))
	}
	return nil
}

// foreign looks at tags that are not read for what they are.
func (p *parser) foreign(in tag, e xml.StartElement) error {
	switch {
	case len(p.stack) == 1 && e.Name.Local == "model":
		return fmt.Errorf("it is no 3MF model of a kind that is known: %.100q", e.Name.Space)
	case len(p.stack) == 1:
		return errors.New("it is no 3MF model")
	case in == resources && e.Name.Space == nsMaterial:
		switch e.Name.Local {
		case "texture2dgroup":
			return p.newGroup(e, pictures)
		case "compositematerials", "multiproperties":
			return p.newGroup(e, mixtures)
		}
	case in == object && e.Name.Space == nsAlternatives:
		p.r.out.StandIns = true
	case in == object && e.Name.Space != nsCore && p.thing.shapeless == "":
		p.thing.shapeless = short(e.Name.Local)
	case in == mesh && (e.Name.Space == nsBeams || e.Name.Space == nsBalls):
		p.r.out.Beams, p.thing.beams = true, true
	}
	return nil
}

func (p *parser) model(e xml.StartElement) error {
	p.f.unit = attr(e, "unit")
	if p.f.unit == "" {
		p.f.unit = "millimeter"
	}
	if units[p.f.unit] == 0 {
		return fmt.Errorf("its unit %.20q is not known", p.f.unit)
	}
	extensions(e, "requiredextensions", &p.r.out.Required)
	extensions(e, "recommendedextensions", &p.r.out.Recommended)
	return nil
}

// extensions adds those of a list, which has their prefixes, that are not read.
func extensions(e xml.StartElement, list string, out *[]string) {
	for _, prefix := range strings.Fields(attr(e, list)) {
		name := prefix
		for _, a := range e.Attr {
			if a.Name.Space == "xmlns" && a.Name.Local == prefix {
				name = a.Value
			}
		}
		if name = short(name); !slices.Contains(known, name) && !slices.Contains(*out, name) && len(*out) < maxBroken {
			*out = append(*out, name)
		}
	}
}

// short is a text to keep: what it was cut from can be megabytes.
func short(s string) string {
	s = strings.TrimSpace(s)
	return strings.Clone(strings.ToValidUTF8(s[:min(len(s), 1000)], ""))
}

// number reads one that counts. The schema allows blanks around numbers.
func number(s string) (uint32, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 31)
	return uint32(n), err == nil
}

func (p *parser) object(e xml.StartElement) error {
	id, ok := number(attr(e, "id"))
	if !ok || id == 0 {
		return errors.New("an object has no number")
	}
	if p.f.objects[id] != nil {
		return fmt.Errorf("two objects have the number %d", id)
	}
	if p.r.things++; p.r.things > maxObjects {
		return ErrLarge
	}
	t := &thing{id: id, name: short(attr(e, "name")), kind: short(attr(e, "type")), number: short(attr(e, "partnumber")), pindex: -1}
	if pid, ok := number(attr(e, "pid")); ok {
		t.pid = pid
		if i, ok := number(attr(e, "pindex")); ok {
			t.pindex = int32(i)
		}
	}
	for i := range e.Attr {
		switch a := &e.Attr[i]; {
		case a.Name.Space == nsSlice && a.Name.Local == "slicestackid":
			p.r.out.Slices = true
		case a.Name.Space == nsSlice && a.Name.Local == "meshresolution" && a.Value != "fullres",
			a.Name.Space == nsAlternatives && a.Name.Local == "modelresolution" && a.Value != "fullres":
			p.r.out.StandIns = true
		}
	}
	p.f.objects[id], p.thing = t, t
	return nil
}

func (p *parser) use(e xml.StartElement) (use, error) {
	if p.r.listed++; p.r.listed > maxNodes {
		return use{}, ErrLarge
	}
	var u use
	id, ok := number(attr(e, "objectid"))
	if !ok {
		u.err = errors.New("the file does not say which object it is")
	}
	u.id = id
	for i := range e.Attr {
		if a := &e.Attr[i]; a.Name.Space == nsProduction && a.Name.Local == "path" {
			u.path = clean(short(a.Value))
			if !p.main && u.err == nil {
				u.err = errors.New("it is in another part of the package, which only the main model may refer to")
			}
		}
	}
	if attr(e, "printable") == "0" {
		p.r.out.Off++
	}
	at, err := placeOf(attr(e, "transform"))
	if err != nil && u.err == nil {
		u.err = err
	}
	u.at = at
	return u, nil
}

func (p *parser) newGroup(e xml.StartElement, kind groupKind) error {
	p.group = &group{kind: kind}
	id, ok := number(attr(e, "id"))
	switch {
	case !ok:
		return nil
	case p.f.groups[id] != nil:
		p.f.groups[id] = &group{kind: unclear}
		return nil
	}
	if p.r.things++; p.r.things > maxObjects {
		return ErrLarge
	}
	p.f.groups[id] = p.group
	return nil
}

// color adds a colour, #RRGGBB or #RRGGBBAA. What is neither is Plain, so that
// the ones after it keep their numbers.
func (p *parser) color(s string) error {
	if p.r.colors++; p.r.colors > maxColors {
		return ErrLarge
	}
	c := [4]uint8{Plain[0], Plain[1], Plain[2], 255}
	if s = strings.TrimSpace(s); (len(s) == 7 || len(s) == 9) && s[0] == '#' {
		if v, err := strconv.ParseUint(s[1:], 16, 32); err == nil {
			if len(s) == 7 {
				v = v<<8 | 255
			}
			c = [4]uint8{uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v)}
		}
	}
	p.group.colors = append(p.group.colors, c)
	return nil
}

func (p *parser) vertex(e xml.StartElement) error {
	if p.r.points++; p.r.points > 3*p.r.most+1000 {
		return ErrLarge
	}
	var v [3]float64
	for k := range v {
		v[k] = math.NaN()
	}
	for i := range e.Attr {
		a := &e.Attr[i]
		if a.Name.Space != "" || len(a.Name.Local) != 1 || a.Name.Local[0] < 'x' || a.Name.Local[0] > 'z' {
			continue
		}
		if x, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64); err == nil && math.Abs(x) < farAway {
			v[a.Name.Local[0]-'x'] = x
		}
	}
	g := p.thing.mesh
	if len(g.points) == 0 && !math.IsNaN(v[0]+v[1]+v[2]) {
		g.base = v
	}
	g.points = append(g.points, [3]float32{float32(v[0] - g.base[0]), float32(v[1] - g.base[1]), float32(v[2] - g.base[2])})
	return nil
}

func (p *parser) triangle(e xml.StartElement) error {
	if p.r.tris++; p.r.tris > p.r.most {
		return ErrLarge
	}
	const none = math.MaxUint32
	t := [3]uint32{none, none, none}
	c := prop{p: [3]int32{-1, -1, -1}}
	colored := false
	for i := range e.Attr {
		a := &e.Attr[i]
		if a.Name.Space != "" {
			continue
		}
		n, ok := number(a.Value)
		if !ok {
			continue
		}
		switch a.Name.Local {
		case "v1":
			t[0] = n
		case "v2":
			t[1] = n
		case "v3":
			t[2] = n
		case "pid":
			c.pid, colored = n, true
		case "p1":
			c.p[0], colored = int32(n), true
		case "p2":
			c.p[1] = int32(n)
		case "p3":
			c.p[2] = int32(n)
		}
	}
	g := p.thing.mesh
	if colored && g.props == nil {
		g.props = make([]prop, len(g.tris), len(g.tris)+64)
		for i := range g.props {
			g.props[i].p = [3]int32{-1, -1, -1}
		}
	}
	g.tris = append(g.tris, t)
	if g.props != nil {
		// Without the first the triangle is as the object, and without one of
		// the others all of it as the first.
		if c.p[0] < 0 || c.p[1] < 0 || c.p[2] < 0 {
			c.p[1], c.p[2] = c.p[0], c.p[0]
		}
		g.props = append(g.props, c)
	}
	return nil
}
