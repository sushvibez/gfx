// Package ply reads PLY files, the meshes of scanners and mesh programs: text
// and binary in both byte orders, with normals and colours of the points.
package ply

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Mesh is what a file holds.
type Mesh struct {
	// Origin is what all points are from: scans can be far from zero.
	Origin    [3]float64
	Points    [][3]float32
	Normals   [][3]float32 // nil for none
	Colors    [][3]uint8   // nil for none
	Triangles [][3]uint32

	Vertices int // in the file; Points has only those of triangles
	Faces    int // in the file
	Skipped  int // faces with a corner that is not there or is nowhere
	// FaceColors: the faces have colours of their own, which are not read.
	FaceColors bool
	// Pictures: the file names a picture for its surface.
	Pictures bool
	Comments []string // the first few
}

var (
	// ErrNot is for what is no PLY file.
	ErrNot = errors.New("ply: this is no PLY file")
	// ErrCut is for a file that ends too early.
	ErrCut = errors.New("ply: the end of the file is missing")
	// ErrLarge is for more triangles than were asked for.
	ErrLarge = errors.New("ply: the mesh is too large")
	// ErrPoints is for a file with points only.
	ErrPoints = errors.New("ply: the file has points but no faces")
	// ErrEmpty is for one without points.
	ErrEmpty = errors.New("ply: the file has no points")
)

const (
	maxHeader   = 1 << 20
	maxElements = 100
	maxProps    = 1000
	maxComments = 20
	maxList     = 1 << 24
	maxCorners  = 1000 // of a face that is cut into triangles with care
	farAway     = 1e12
)

type kind uint8

const (
	none kind = iota
	int8s
	uint8s
	int16s
	uint16s
	int32s
	uint32s
	float32s
	float64s
)

var kinds = map[string]kind{
	"char": int8s, "int8": int8s, "uchar": uint8s, "uint8": uint8s, "short": int16s, "int16": int16s, "ushort": uint16s, "uint16": uint16s,
	"int": int32s, "int32": int32s, "uint": uint32s, "uint32": uint32s, "float": float32s, "float32": float32s, "double": float64s, "float64": float64s,
}

var sizes = [...]int{int8s: 1, uint8s: 1, int16s: 2, uint16s: 2, int32s: 4, uint32s: 4, float32s: 4, float64s: 8}

type prop struct {
	name  string
	count kind // of a list's length, none for a single value
	kind  kind
}

type element struct {
	name  string
	count int
	props []prop
}

// least is how many bytes one of them takes at least.
func (e *element) least(text bool) (n int) {
	for _, p := range e.props {
		switch {
		case text:
			n += 2 // a digit and a blank
		case p.count != none:
			n += sizes[p.count]
		default:
			n += sizes[p.kind]
		}
	}
	return n
}

// reader takes values from the body. After the end it gives zeros and cut.
type reader struct {
	b     []byte
	order binary.ByteOrder // nil for text
	cut   bool
	bad   bool // a word that is no number
}

func (r *reader) value(k kind) float64 {
	if r.order == nil {
		i := 0
		for i < len(r.b) && r.b[i] <= ' ' {
			i++
		}
		j := i
		for j < len(r.b) && r.b[j] > ' ' {
			j++
		}
		word := r.b[i:j]
		r.b = r.b[j:]
		if len(word) == 0 {
			r.cut = true
			return 0
		}
		if len(word) < 10 { // small whole numbers are most of a file
			n, ok := 0, true
			for _, c := range word {
				if c < '0' || c > '9' {
					ok = false
					break
				}
				n = 10*n + int(c-'0')
			}
			if ok {
				return float64(n)
			}
		}
		if len(word) > 100 {
			r.bad = true
			return 0
		}
		v, err := strconv.ParseFloat(string(word), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			r.bad = true
		}
		return v
	}
	n := sizes[k]
	if len(r.b) < n {
		r.b, r.cut = nil, true
		return 0
	}
	b := r.b[:n]
	r.b = r.b[n:]
	switch k {
	case int8s:
		return float64(int8(b[0]))
	case uint8s:
		return float64(b[0])
	case int16s:
		return float64(int16(r.order.Uint16(b)))
	case uint16s:
		return float64(r.order.Uint16(b))
	case int32s:
		return float64(int32(r.order.Uint32(b)))
	case uint32s:
		return float64(r.order.Uint32(b))
	case float32s:
		return float64(math.Float32frombits(r.order.Uint32(b)))
	}
	return math.Float64frombits(r.order.Uint64(b))
}

func (r *reader) err() error {
	switch {
	case r.bad:
		return errors.New("ply: there is something else where a number should be")
	case r.cut:
		return ErrCut
	}
	return nil
}

// Read reads a file with at most so many triangles.
func Read(ctx context.Context, data []byte, triangles int) (*Mesh, error) {
	m := &Mesh{}
	elements, r, err := m.header(data)
	if err != nil {
		return nil, err
	}
	b := builder{m: m, ctx: ctx, most: triangles}
	seen := map[string]bool{}
	for i := range elements {
		e := &elements[i]
		if e.count == 0 || len(e.props) == 0 {
			continue
		}
		if e.count > len(r.b)/e.least(r.order == nil)+1 { // the last one of a text may have no blank after it
			return nil, ErrCut
		}
		known := !seen[e.name]
		seen[e.name] = true
		switch {
		case e.name == "vertex" && known:
			err = b.vertices(r, e)
		case e.name == "face" && known:
			err = b.faces(r, e)
		case e.name == "tristrips" && known:
			err = b.strips(r, e)
		default:
			err = b.skip(r, e)
		}
		if err != nil {
			return nil, err
		}
	}
	switch {
	case m.Vertices == 0:
		return nil, ErrEmpty
	case m.Faces == 0:
		return nil, ErrPoints
	}
	return m, b.finish()
}

// header reads what comes before the values.
func (m *Mesh) header(data []byte) ([]element, *reader, error) {
	if !bytes.HasPrefix(data, []byte("ply\n")) && !bytes.HasPrefix(data, []byte("ply\r")) {
		return nil, nil, ErrNot
	}
	var out []element
	r := &reader{}
	format := false
	rest := data
	for n := 0; ; n++ {
		i := bytes.IndexAny(rest[:min(len(rest), maxHeader)], "\r\n")
		if i < 0 || len(data)-len(rest) > maxHeader {
			return nil, nil, errors.New("ply: the header has no end")
		}
		line := string(rest[:i])
		if rest[i] == '\r' && i+1 < len(rest) && rest[i+1] == '\n' {
			i++
		}
		rest = rest[i+1:]
		w := strings.Fields(line)
		if n == 0 || len(w) == 0 {
			continue
		}
		wrong := fmt.Errorf("ply: line %d of the header is not understood", n+1)
		switch w[0] {
		case "format":
			if len(w) < 2 {
				return nil, nil, wrong
			}
			switch w[1] {
			case "ascii":
			case "binary_little_endian":
				r.order = binary.LittleEndian
			case "binary_big_endian":
				r.order = binary.BigEndian
			default:
				return nil, nil, wrong
			}
			format = true
		case "comment", "obj_info":
			s := strings.TrimSpace(strings.TrimPrefix(line, w[0]))
			if len(w) > 1 && strings.EqualFold(w[1], "TextureFile") {
				m.Pictures = true
			}
			if s != "" && len(m.Comments) < maxComments {
				m.Comments = append(m.Comments, s)
			}
		case "element":
			if len(w) < 3 {
				return nil, nil, wrong
			}
			c, err := strconv.Atoi(w[2])
			if err != nil || c < 0 || len(out) == maxElements {
				return nil, nil, wrong
			}
			out = append(out, element{name: w[1], count: c})
		case "property":
			if len(out) == 0 || len(out[len(out)-1].props) == maxProps {
				return nil, nil, wrong
			}
			var p prop
			switch {
			case len(w) >= 5 && w[1] == "list":
				p = prop{name: w[4], count: kinds[w[2]], kind: kinds[w[3]]}
				if p.count == none {
					return nil, nil, wrong
				}
			case len(w) >= 3:
				p = prop{name: w[2], kind: kinds[w[1]]}
			}
			if p.kind == none {
				return nil, nil, wrong
			}
			e := &out[len(out)-1]
			e.props = append(e.props, p)
		case "end_header":
			if !format {
				return nil, nil, errors.New("ply: the header does not say how the values are written")
			}
			r.b = rest
			return out, r, nil
		default:
			return nil, nil, wrong
		}
	}
}

// builder makes the mesh of the values.
type builder struct {
	m    *Mesh
	ctx  context.Context
	most int

	places  [][3]float64
	normals [][3]float32
	colors  [][3]uint8
	tris    [][3]uint32
	list    []float64
	face    []uint32
}

// pause is asked for each item, and seldom looks whether to give up.
func (b *builder) pause(i int, r *reader) error {
	if i&0xfff == 0 {
		if err := b.ctx.Err(); err != nil {
			return err
		}
	}
	return r.err()
}

// values reads a list into b.list.
func (b *builder) values(r *reader, p prop) error {
	n := r.value(p.count)
	if err := r.err(); err != nil {
		return err
	}
	size := sizes[p.kind]
	if r.order == nil {
		size = 1
	}
	if !(n >= 0) || n > float64(len(r.b)/size) {
		return ErrCut
	}
	if n > maxList {
		return ErrLarge
	}
	b.list = b.list[:0]
	for range int(n) {
		b.list = append(b.list, r.value(p.kind))
	}
	return r.err()
}

func (b *builder) skip(r *reader, e *element) error {
	for i := range e.count {
		for _, p := range e.props {
			if p.count == none {
				r.value(p.kind)
			} else if err := b.values(r, p); err != nil {
				return err
			}
		}
		if err := b.pause(i, r); err != nil {
			return err
		}
	}
	return nil
}

func find(e *element, names ...string) int {
	for i, p := range e.props {
		for _, n := range names {
			if p.count == none && p.name == n {
				return i
			}
		}
	}
	return -1
}

func (b *builder) vertices(r *reader, e *element) error {
	at := [3]int{find(e, "x"), find(e, "y"), find(e, "z")}
	if min(at[0], at[1], at[2]) < 0 {
		return errors.New("ply: the points have no x, y and z")
	}
	normal := [3]int{find(e, "nx", "normal_x"), find(e, "ny", "normal_y"), find(e, "nz", "normal_z")}
	color := [3]int{find(e, "red", "r", "diffuse_red"), find(e, "green", "g", "diffuse_green"), find(e, "blue", "b", "diffuse_blue")}
	hasNormal, hasColor := min(normal[0], normal[1], normal[2]) >= 0, min(color[0], color[1], color[2]) >= 0
	b.places = make([][3]float64, 0, e.count)
	if hasNormal {
		b.normals = make([][3]float32, 0, e.count)
	}
	if hasColor {
		b.colors = make([][3]uint8, 0, e.count)
	}
	row := make([]float64, len(e.props))
	for i := range e.count {
		for j, p := range e.props {
			if p.count == none {
				row[j] = r.value(p.kind)
			} else if err := b.values(r, p); err != nil {
				return err
			}
		}
		if err := b.pause(i, r); err != nil {
			return err
		}
		b.places = append(b.places, [3]float64{row[at[0]], row[at[1]], row[at[2]]})
		if hasNormal {
			b.normals = append(b.normals, [3]float32{float32(row[normal[0]]), float32(row[normal[1]]), float32(row[normal[2]])})
		}
		if hasColor {
			var c [3]uint8
			for k, j := range color {
				c[k] = shade(row[j], e.props[j].kind)
			}
			b.colors = append(b.colors, c)
		}
	}
	b.m.Vertices = e.count
	return nil
}

// shade is a part of a colour: 0 to 1 in floats, else up to what fits.
func shade(v float64, k kind) uint8 {
	switch k {
	case float32s, float64s:
		v *= 255
	case uint16s:
		v /= 257
	}
	if !(v > 0) {
		return 0
	}
	return uint8(min(v, 255) + 0.5)
}

func (b *builder) faces(r *reader, e *element) error {
	corners := -1
	for i, p := range e.props {
		if p.count != none && (p.name == "vertex_indices" || p.name == "vertex_index") && corners < 0 {
			corners = i
		}
		if p.name == "texcoord" || p.name == "texnumber" {
			b.m.Pictures = true
		}
	}
	if corners < 0 {
		return errors.New("ply: the faces don't name their corners")
	}
	b.m.FaceColors = find(e, "red") >= 0 && find(e, "green") >= 0 && find(e, "blue") >= 0
	if b.places == nil {
		return errors.New("ply: the faces come before the points")
	}
	for i := range e.count {
		for j, p := range e.props {
			if p.count == none {
				r.value(p.kind)
				continue
			}
			if err := b.values(r, p); err != nil {
				return err
			}
			if j == corners {
				b.polygon()
			}
		}
		if err := b.pause(i, r); err != nil {
			return err
		}
		if len(b.tris) > b.most {
			return ErrLarge
		}
	}
	b.m.Faces += e.count
	return nil
}

// corner is a point's number, if it is one with a place.
func (b *builder) corner(v float64) (uint32, bool) {
	if !(v >= 0 && v < float64(len(b.places))) || v != math.Trunc(v) {
		return 0, false
	}
	for _, x := range b.places[int(v)] {
		if !(math.Abs(x) < farAway) {
			return 0, false
		}
	}
	return uint32(v), true
}

// polygon makes triangles of the face in b.list.
func (b *builder) polygon() {
	b.face = b.face[:0]
	for _, v := range b.list {
		c, ok := b.corner(v)
		if !ok {
			b.m.Skipped++
			return
		}
		if n := len(b.face); n == 0 || b.face[n-1] != c {
			b.face = append(b.face, c)
		}
	}
	for n := len(b.face); n > 1 && b.face[0] == b.face[n-1]; n-- {
		b.face = b.face[:n-1]
	}
	f := b.face
	switch {
	case len(f) < 3: // a line, or nothing
	case len(f) == 3:
		b.tris = append(b.tris, [3]uint32{f[0], f[1], f[2]})
	default:
		b.cut(f)
	}
}

func sub(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func dot(a, b [3]float64) float64    { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func cross(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// cut makes triangles of a face with more than three corners. Such a face can
// have corners that point inward, where a fan would cover too much.
func (b *builder) cut(f []uint32) {
	at := func(i int) [3]float64 { return b.places[f[i]] }
	var up [3]float64 // the face's normal, by its area
	for i := 1; i+1 < len(f); i++ {
		n := cross(sub(at(i), at(0)), sub(at(i+1), at(0)))
		for k := range up {
			up[k] += n[k]
		}
	}
	turn := func(i, j, k int) float64 { return dot(cross(sub(at(j), at(i)), sub(at(k), at(j))), up) }
	round := true
	for i := range f {
		if turn(i, (i+1)%len(f), (i+2)%len(f)) < 0 {
			round = false
			break
		}
	}
	if round || len(f) > maxCorners {
		for i := 1; i+1 < len(f); i++ {
			b.tris = append(b.tris, [3]uint32{f[0], f[i], f[i+1]})
		}
		return
	}
	left := make([]int, len(f))
	for i := range left {
		left[i] = i
	}
	for len(left) > 3 {
		n, ear := len(left), -1
		for i := range left {
			p, q, r := left[(i+n-1)%n], left[i], left[(i+1)%n]
			if turn(p, q, r) <= 0 {
				continue
			}
			free := true
			for _, o := range left {
				if f[o] == f[p] || f[o] == f[q] || f[o] == f[r] {
					continue
				}
				if turn(p, q, o) >= 0 && turn(q, r, o) >= 0 && turn(r, p, o) >= 0 {
					free = false
					break
				}
			}
			if free {
				ear = i
				break
			}
		}
		if ear < 0 { // it crosses itself, or has no width: any corner will do
			ear = 1
		}
		b.tris = append(b.tris, [3]uint32{f[left[(ear+n-1)%n]], f[left[ear]], f[left[(ear+1)%n]]})
		left = append(left[:ear], left[ear+1:]...)
	}
	b.tris = append(b.tris, [3]uint32{f[left[0]], f[left[1]], f[left[2]]})
}

// strips reads bands of triangles; -1 ends a band.
func (b *builder) strips(r *reader, e *element) error {
	if b.places == nil {
		return errors.New("ply: the faces come before the points")
	}
	for i := range e.count {
		for _, p := range e.props {
			if p.count == none {
				r.value(p.kind)
				continue
			}
			if err := b.values(r, p); err != nil {
				return err
			}
			if p.name != "vertex_indices" && p.name != "vertex_index" {
				continue
			}
			from := 0
			for j, v := range b.list {
				if v < 0 {
					from = j + 1
				}
				if j-from < 2 {
					continue
				}
				b.m.Faces++
				var t [3]uint32
				ok := true
				for k := range 3 {
					var here bool
					t[k], here = b.corner(b.list[j-2+k])
					ok = ok && here
				}
				if (j-from)%2 == 1 {
					t[0], t[1] = t[1], t[0]
				}
				if !ok {
					b.m.Skipped++
				} else if t[0] != t[1] && t[1] != t[2] && t[0] != t[2] {
					b.tris = append(b.tris, t)
				}
			}
			if len(b.tris) > b.most {
				return ErrLarge
			}
		}
		if err := b.pause(i, r); err != nil {
			return err
		}
	}
	return nil
}

// finish keeps the points of the triangles, in the file's order.
func (b *builder) finish() error {
	m := b.m
	if len(b.tris) == 0 {
		return errors.New("ply: none of the faces has a surface")
	}
	to := make([]uint32, len(b.places))
	for _, t := range b.tris {
		for _, v := range t {
			to[v] = 1
		}
	}
	n := 0
	for i := range to {
		if to[i] != 0 {
			to[i] = uint32(n)
			n++
		} else {
			to[i] = math.MaxUint32
		}
	}
	m.Points = make([][3]float32, 0, n)
	if b.normals != nil {
		m.Normals = make([][3]float32, 0, n)
	}
	if b.colors != nil {
		m.Colors = make([][3]uint8, 0, n)
	}
	for i, p := range b.places {
		if to[i] == math.MaxUint32 {
			continue
		}
		if len(m.Points) == 0 {
			m.Origin = p
		}
		d := sub(p, m.Origin)
		m.Points = append(m.Points, [3]float32{float32(d[0]), float32(d[1]), float32(d[2])})
		if b.normals != nil {
			m.Normals = append(m.Normals, b.normals[i])
		}
		if b.colors != nil {
			m.Colors = append(m.Colors, b.colors[i])
		}
	}
	for i := range b.tris {
		for k := range 3 {
			b.tris[i][k] = to[b.tris[i][k]]
		}
	}
	m.Triangles = b.tris
	return b.ctx.Err()
}
