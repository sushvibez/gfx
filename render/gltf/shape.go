package gltf

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/core"
)

// Shape is what an asset looks like at rest: the triangles of the scene that
// shows, each where its node puts it, in metres with Y up.
type Shape struct {
	// Origin is what all points are from.
	Origin [3]float64
	Bodies []Body

	// What the file has and the bodies do not.
	Textures  bool // of the base colour; other maps are not told
	Moves     bool // animations or morph targets
	Lines     int  // primitives of lines or points
	Instances int  // nodes that EXT_mesh_gpu_instancing repeats, shown once
	Unknown   []string
	// Broken says which meshes were left out, and why: the first few.
	Broken []string
	// Left is how many were.
	Left int
}

// Body is the mesh of one node.
type Body struct {
	Name      string // of the node, its mesh or the nearest node above
	Points    [][3]float32
	Normals   [][3]float32 // nil for none; one that is zero is not known
	Color     *[3]uint8    // sRGB, nil for none
	Colors    [][3]uint8   // one to each point where they differ, else nil
	Alpha     []uint8      // one to each point if something is seen through, else nil
	Triangles [][3]uint32
}

// Plain is the colour in Body.Colors of points that have none.
var Plain = [3]uint8{0xb4, 0xba, 0xc4}

var (
	// ErrLarge is for an asset with more than ReadShape takes.
	ErrLarge = errors.New("gltf: the asset is too large")
	// ErrCompressed is for one whose meshes are compressed.
	ErrCompressed = errors.New("gltf: the meshes are compressed in a way that is not read")
)

const (
	maxObjects = 1 << 20 // in the JSON
	maxValues  = 1 << 22
	maxBroken  = 40
	farAway    = 1e12
)

// ReadShape reads an asset from outside for a viewer: no picture is decoded,
// a broken mesh does not hide the others, and at most triangles come out. It
// calls resolve only for buffers.
func ReadShape(ctx context.Context, data []byte, resolve func(uri string) ([]byte, error), triangles int) (*Shape, error) {
	p, err := open(data, resolve, true)
	if err != nil {
		return nil, err
	}
	doc := &Document{}
	if err := p.nodes(doc); err != nil {
		return nil, err
	}
	r := &shaper{p: p, doc: doc, ctx: ctx, left: triangles, points: 6 * triangles, out: &Shape{}, uses: make([]int, len(p.j.Meshes)), meshes: map[int]*rawMesh{}, skins: map[int][]place{}}
	for _, name := range p.j.ExtensionsRequired {
		if !harmless(name) && len(r.out.Unknown) < maxBroken {
			r.out.Unknown = append(r.out.Unknown, name)
		}
	}
	r.out.Moves = len(p.j.Animations) > 0
	if err := r.run(); err != nil {
		return nil, err
	}
	return r.out, nil
}

// harmless reports whether an extension changes nothing in a Shape that is
// not told otherwise.
func harmless(name string) bool {
	for _, s := range []string{"KHR_materials_", "KHR_texture_", "EXT_texture_", "KHR_lights_", "EXT_lights_"} {
		if strings.HasPrefix(name, s) {
			return true
		}
	}
	return name == "KHR_mesh_quantization" || name == "EXT_mesh_gpu_instancing"
}

// place is a transform: three columns and what it moves by.
type place [4][3]float64

func placeOf(m core.Mat4) (out place) {
	for c := range 4 {
		for r := range 3 {
			out[c][r] = float64(m[c*4+r])
		}
	}
	return out
}

func (a place) apply(v [3]float64) (out [3]float64) {
	for r := range 3 {
		out[r] = a[0][r]*v[0] + a[1][r]*v[1] + a[2][r]*v[2] + a[3][r]
	}
	return out
}

func (a place) mul(b place) (out place) {
	turn := a
	turn[3] = [3]float64{}
	for c := range 3 {
		out[c] = turn.apply(b[c])
	}
	out[3] = a.apply(b[3])
	return out
}

func cross(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// normals is the transform for normals, and whether the place mirrors.
func (a place) normals() (out place, mirrors bool) {
	out = place{cross(a[1], a[2]), cross(a[2], a[0]), cross(a[0], a[1])}
	mirrors = a[0][0]*out[0][0]+a[0][1]*out[0][1]+a[0][2]*out[0][2] < 0
	if mirrors {
		for c := range 3 {
			for r := range 3 {
				out[c][r] = -out[c][r]
			}
		}
	}
	return out, mirrors
}

// rawPrim is a primitive as it is in the file, with only the points that its
// triangles use.
type rawPrim struct {
	points  [][3]float32
	normals [][3]float32
	colors  [][4]float32
	joints  [][4]uint16
	weights [][4]float32
	tris    [][3]uint32

	color *[4]float32 // the material's, linear
}

type rawMesh struct {
	prims []rawPrim
	err   error
}

type shaper struct {
	p    *parser
	doc  *Document
	ctx  context.Context
	out  *Shape
	left int // triangles
	// points that may still be read; a file can use the same ones often
	points int
	worlds []place
	uses   []int
	meshes map[int]*rawMesh
	skins  map[int][]place
	binds  []Skin
	set    bool // Shape.Origin is
}

type shownNode struct {
	node int
	name string
}

func (r *shaper) run() error {
	nodes := r.doc.Nodes
	child := make([]bool, len(nodes))
	for i := range nodes {
		for _, c := range nodes[i].Children {
			child[c] = true
		}
	}
	one := place{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	r.worlds = make([]place, len(nodes))
	var walk func(i int, at place)
	walk = func(i int, at place) { // no deeper than MaxNodeDepth
		r.worlds[i] = at.mul(placeOf(nodes[i].Local))
		for _, c := range nodes[i].Children {
			walk(c, r.worlds[i])
		}
	}
	roots := slices.Clone(r.doc.Roots)
	for i := range nodes {
		if !child[i] {
			walk(i, one)
			if len(r.p.j.Scenes) == 0 { // then all of it is shown
				roots = append(roots, i)
			}
		}
	}

	var shown []shownNode
	seen := make([]bool, len(nodes))
	var list func(i int, above string)
	list = func(i int, above string) {
		if seen[i] {
			return
		}
		seen[i] = true
		n := &nodes[i]
		name := n.Name
		if n.Mesh >= 0 {
			if n.Mesh < len(r.uses) {
				r.uses[n.Mesh]++
				if name == "" {
					name = r.p.j.Meshes[n.Mesh].Name
				}
			}
			if name == "" {
				name = above
			}
			shown = append(shown, shownNode{i, name})
		} else if name == "" {
			name = above
		}
		if r.p.j.Nodes[i].Extensions.Instancing != nil {
			r.out.Instances++
		}
		for _, c := range n.Children {
			list(c, name)
		}
	}
	for _, i := range roots {
		list(i, "")
	}
	if len(nodes) == 0 { // a library of meshes
		for i := range r.p.j.Meshes {
			r.uses[i]++
			r.doc.Nodes = append(r.doc.Nodes, Node{Mesh: i, Skin: -1})
			r.worlds = append(r.worlds, one)
			shown = append(shown, shownNode{i, r.p.j.Meshes[i].Name})
		}
	}
	for _, s := range shown {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		err := r.place(s)
		if ctx := r.ctx.Err(); ctx != nil {
			return ctx
		}
		if errors.Is(err, ErrLarge) {
			return err
		}
		if err != nil {
			r.out.Left++
			if len(r.out.Broken) < maxBroken {
				why := strings.TrimPrefix(err.Error(), "gltf: ")
				if s.name != "" {
					why = s.name + ": " + why
				}
				r.out.Broken = append(r.out.Broken, why)
			}
		}
	}
	return nil
}

// mesh reads a mesh once, and forgets it after its last use.
func (r *shaper) mesh(i int) (*rawMesh, error) {
	if i < 0 || i >= len(r.p.j.Meshes) {
		return nil, fmt.Errorf("mesh %d is not there", i)
	}
	m := r.meshes[i]
	if m == nil {
		m = &rawMesh{}
		for k := range r.p.j.Meshes[i].Primitives {
			q, err := r.prim(i, k)
			if errors.Is(err, ErrLarge) || r.ctx.Err() != nil {
				return nil, err
			}
			if err != nil {
				m.err = err
				break
			}
			if len(q.tris) > 0 {
				m.prims = append(m.prims, q)
			}
		}
		r.meshes[i] = m
	}
	if r.uses[i]--; r.uses[i] <= 0 {
		delete(r.meshes, i)
	}
	return m, m.err
}

// count checks an accessor of a primitive and says how many values it has.
func (r *shaper) count(i int) (int, error) {
	_, _, n, _, _, err := r.p.accessor(i)
	if err != nil {
		return 0, err
	}
	if r.p.j.Accessors[i].Sparse != nil {
		return 0, errors.New("sparse accessors are not read")
	}
	return n, nil
}

func (r *shaper) prim(mesh, k int) (out rawPrim, err error) {
	if err := r.ctx.Err(); err != nil {
		return out, err
	}
	js := &r.p.j.Meshes[mesh].Primitives[k]
	mode := 4
	if js.Mode != nil {
		mode = *js.Mode
	}
	if mode < 4 || mode > 6 {
		r.out.Lines++
		return out, nil
	}
	at, ok := js.Attributes["POSITION"]
	if !ok {
		return out, errors.New("it has no places")
	}
	n, err := r.count(at)
	if err != nil {
		return out, err
	}
	count := n
	if js.Indices != nil {
		if count, err = r.count(*js.Indices); err != nil {
			return out, err
		}
	}
	if n > r.points || count > r.points-n {
		return out, ErrLarge
	}
	r.points -= n + count
	places, err := r.p.floats(at, 3)
	if err != nil {
		return out, err
	}
	var index []uint32
	if js.Indices != nil {
		if index, err = r.p.indices(*js.Indices); err != nil {
			return out, err
		}
	}

	// Only what the triangles use is kept.
	to := make([]uint32, n) // the new number, from 1
	var from []uint32
	corner := func(i int) (uint32, error) {
		v := uint32(i)
		if index != nil {
			v = index[i]
		}
		if int64(v) >= int64(n) {
			return 0, errors.New("a triangle has a corner that is not there")
		}
		if to[v] == 0 {
			from = append(from, v)
			to[v] = uint32(len(from))
		}
		return to[v] - 1, nil
	}
	step := 1
	if mode == 4 {
		step = 3
	}
	for i := 0; i+2 < count; i += step {
		a, b, c := i, i+1, i+2
		switch {
		case mode == 5 && i%2 == 1:
			a, b = b, a
		case mode == 6:
			a = 0
		}
		var t [3]uint32
		for j, v := range [3]int{a, b, c} {
			if t[j], err = corner(v); err != nil {
				return out, err
			}
		}
		if t[0] != t[1] && t[1] != t[2] && t[0] != t[2] {
			out.tris = append(out.tris, t)
		}
	}
	if len(out.tris) == 0 {
		return out, nil
	}
	out.points = make([][3]float32, len(from))
	for i, v := range from {
		copy(out.points[i][:], places[3*int(v):])
	}

	// more finds another attribute, which has as many values as there are
	// places.
	more := func(name string) (int, bool, error) {
		i, ok := js.Attributes[name]
		if !ok {
			return 0, false, nil
		}
		m, err := r.count(i)
		if err == nil && m != n {
			err = fmt.Errorf("%s does not fit the places", name)
		}
		return i, err == nil, err
	}
	i, ok, err := more("NORMAL")
	if err != nil {
		return out, err
	}
	if ok {
		f, err := r.p.floats(i, 3)
		if err != nil {
			return out, err
		}
		out.normals = make([][3]float32, len(from))
		for i, v := range from {
			copy(out.normals[i][:], f[3*int(v):])
		}
	}
	if i, ok, err = more("COLOR_0"); err != nil {
		return out, err
	}
	if ok {
		w := typeComponents(r.p.j.Accessors[i].Type)
		if w != 3 && w != 4 {
			return out, errors.New("its colours are of an unknown kind")
		}
		f, err := r.p.floats(i, w)
		if err != nil {
			return out, err
		}
		out.colors = make([][4]float32, len(from))
		for i, v := range from {
			out.colors[i][3] = 1
			copy(out.colors[i][:w], f[w*int(v):])
		}
	}
	if i, ok, err = more("JOINTS_0"); err != nil {
		return out, err
	}
	if ok {
		j, ok, err := more("WEIGHTS_0")
		if err != nil {
			return out, err
		}
		if ok {
			a, err := r.p.joints4(i)
			if err != nil {
				return out, err
			}
			b, err := r.p.weights4(j)
			if err != nil {
				return out, err
			}
			out.joints, out.weights = make([][4]uint16, len(from)), make([][4]float32, len(from))
			for i, v := range from {
				out.joints[i], out.weights[i] = a[v], b[v]
			}
		}
	}
	if len(js.Targets) > 0 {
		r.out.Moves = true
	}
	out.color = r.material(js.Material)
	return out, nil
}

// opaque stands for the alpha of a material that has none, whatever its points say.
const opaque = 2

// material is the colour of one, nil for none of its own.
func (r *shaper) material(i *int) *[4]float32 {
	if i == nil || *i < 0 || *i >= len(r.p.j.Materials) {
		return nil
	}
	m := &r.p.j.Materials[*i]
	c, picture := [4]float32{1, 1, 1, 1}, false
	switch {
	case m.PBR != nil:
		if m.PBR.BaseColorFactor != nil {
			c = *m.PBR.BaseColorFactor
		}
		picture = m.PBR.BaseColorTexture != nil
	case m.Extensions != nil && m.Extensions.SpecGloss != nil:
		if s := m.Extensions.SpecGloss; s.DiffuseFactor != nil {
			c = *s.DiffuseFactor
		}
		picture = m.Extensions.SpecGloss.DiffuseTexture != nil
	}
	if m.AlphaMode != "BLEND" {
		c[3] = opaque
	}
	if picture {
		r.out.Textures = true
		if c[0] == 1 && c[1] == 1 && c[2] == 1 && c[3] >= 1 {
			return nil // the picture is all there is to say about it
		}
	}
	return &c
}

// palette is where a skin's joints put its points.
func (r *shaper) palette(i int) ([]place, error) {
	if at, ok := r.skins[i]; ok {
		return at, nil
	}
	if r.binds == nil {
		s, err := r.p.parseSkins()
		if err != nil {
			return nil, err
		}
		r.binds = s
	}
	if i >= len(r.binds) {
		return nil, fmt.Errorf("skin %d is not there", i)
	}
	s := r.binds[i]
	at := make([]place, len(s.Joints))
	for k, j := range s.Joints {
		if j < 0 || j >= len(r.worlds) {
			return nil, fmt.Errorf("a joint of skin %d is not there", i)
		}
		at[k] = r.worlds[j].mul(placeOf(s.InverseBind[k]))
	}
	r.skins[i] = at
	return at, nil
}

// place adds a node's mesh to the bodies.
func (r *shaper) place(s shownNode) error {
	n := &r.doc.Nodes[s.node]
	m, err := r.mesh(n.Mesh)
	if err != nil {
		return err
	}
	points, tris, normals, mixed, clear := 0, 0, false, false, false
	for i := range m.prims {
		q := &m.prims[i]
		points, tris = points+len(q.points), tris+len(q.tris)
		normals = normals || q.normals != nil
		mixed = mixed || q.colors != nil || !same(q.color, m.prims[0].color)
		for k := 0; k < len(q.points) && !clear; k++ {
			clear = q.alphaOf(k) < 255
			if q.colors == nil {
				break // all are as the first
			}
		}
	}
	if tris == 0 {
		return nil
	}
	if r.left -= tris; r.left < 0 {
		return ErrLarge
	}
	b := Body{Name: s.name, Points: make([][3]float32, 0, points), Triangles: make([][3]uint32, 0, tris)}
	if normals {
		b.Normals = make([][3]float32, 0, points)
	}
	if mixed {
		b.Colors = make([][3]uint8, 0, points)
	} else if c := m.prims[0].color; c != nil {
		b.Color = &[3]uint8{srgb(c[0]), srgb(c[1]), srgb(c[2])}
	}
	origin, set := r.out.Origin, r.set
	for i := range m.prims {
		q := &m.prims[i]
		at := r.worlds[s.node]
		var joints []place
		if n.Skin >= 0 && q.joints != nil { // its node's own place does not count then
			if joints, err = r.palette(n.Skin); err != nil {
				return err
			}
		}
		turn, mirrors := at.normals()
		base := uint32(len(b.Points))
		for k, v := range q.points {
			if joints != nil {
				if at, err = blend(joints, q.joints[k], q.weights[k]); err != nil {
					return err
				}
				turn, mirrors = at.normals()
			}
			p := at.apply([3]float64{float64(v[0]), float64(v[1]), float64(v[2])})
			if !set {
				origin, set = p, true
			}
			var f [3]float32
			for c := range 3 {
				if !(math.Abs(p[c]) < farAway) || !(math.Abs(origin[c]) < farAway) {
					return errors.New("it has places that are too far away")
				}
				f[c] = float32(p[c] - origin[c])
			}
			b.Points = append(b.Points, f)
			if normals {
				var f [3]float32
				if q.normals != nil {
					v := q.normals[k]
					w := turn.apply([3]float64{float64(v[0]), float64(v[1]), float64(v[2])})
					if l := math.Sqrt(w[0]*w[0] + w[1]*w[1] + w[2]*w[2]); l > 0 && !math.IsInf(l, 0) {
						f = [3]float32{float32(w[0] / l), float32(w[1] / l), float32(w[2] / l)}
					}
				}
				b.Normals = append(b.Normals, f)
			}
			if mixed {
				b.Colors = append(b.Colors, q.colorOf(k))
			}
			if clear {
				b.Alpha = append(b.Alpha, q.alphaOf(k))
			}
		}
		for _, t := range q.tris {
			if mirrors {
				t[1], t[2] = t[2], t[1]
			}
			b.Triangles = append(b.Triangles, [3]uint32{base + t[0], base + t[1], base + t[2]})
		}
	}
	r.out.Origin, r.set = origin, set
	r.out.Bodies = append(r.out.Bodies, b)
	return nil
}

func same(a, b *[4]float32) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (q *rawPrim) colorOf(i int) [3]uint8 {
	if q.colors == nil && q.color == nil {
		return Plain
	}
	c := [4]float32{1, 1, 1, 1}
	if q.color != nil {
		c = *q.color
	}
	if q.colors != nil {
		for k := range 3 {
			c[k] *= q.colors[i][k]
		}
	}
	return [3]uint8{srgb(c[0]), srgb(c[1]), srgb(c[2])}
}

// alphaOf is how much of a point's colour there is: 255 unless its material blends.
func (q *rawPrim) alphaOf(i int) uint8 {
	if q.color == nil || q.color[3] == opaque {
		return 255
	}
	a := q.color[3]
	if q.colors != nil {
		a *= q.colors[i][3]
	}
	switch {
	case !(a > 0):
		return 0
	case a >= 1:
		return 255
	}
	return uint8(a*255 + 0.5)
}

// srgb is a linear value as a screen has it.
func srgb(x float32) uint8 {
	v := float64(x)
	switch {
	case !(v > 0):
		return 0
	case v >= 1:
		return 255
	case v <= 0.0031308:
		v *= 12.92
	default:
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	return uint8(v*255 + 0.5)
}

// blend is where up to four joints put a point.
func blend(at []place, joints [4]uint16, weights [4]float32) (out place, err error) {
	if weights == ([4]float32{}) {
		weights[0] = 1
	}
	for k, w := range weights {
		if w == 0 {
			continue
		}
		if int(joints[k]) >= len(at) {
			return out, errors.New("a point belongs to a joint that is not there")
		}
		for c := range 4 {
			for r := range 3 {
				out[c][r] += float64(w) * at[joints[k]][c][r]
			}
		}
	}
	return out, nil
}
