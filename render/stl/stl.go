// Package stl reads STL files, the triangles that 3D printing and CAD programs
// exchange: binary, and text with one or several solids.
package stl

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

// Mesh is what a file holds. STL has no unit.
type Mesh struct {
	// Origin is what all points are from.
	Origin [3]float64
	Parts  []Part // one of a binary file, one to each solid of a text

	Text   bool
	Header string // of a binary file, what of it can be read

	Skipped int // triangles with a corner that is nowhere
	// Against counts the triangles whose normal in the file looks the other
	// way than their corners say. The corners count: normals are not given out.
	Against int
	// Miscounted: a binary file says another number of triangles than it has.
	Miscounted bool
	Trailing   int // bytes after the last triangle, which are not read
	// Spare: the triangles have something in their two spare bytes that the
	// header does not explain. Some programs keep colours there, in two ways
	// that can't be told apart.
	Spare bool
}

// Part is a solid. Corners at the same place are one point, unless they differ
// in colour.
type Part struct {
	Name      string // empty for none
	Points    [][3]float32
	Color     *[3]uint8  // of the whole part, nil for none
	Colors    [][3]uint8 // one to each point where triangles differ, else nil
	Triangles [][3]uint32
}

var (
	// ErrNot is for what is no STL file.
	ErrNot = errors.New("stl: this is no STL file")
	// ErrCut is for a file that ends too early.
	ErrCut = errors.New("stl: the end of the file is missing")
	// ErrLarge is for more triangles or solids than were asked for.
	ErrLarge = errors.New("stl: the mesh is too large")
	// ErrEmpty is for a file without a triangle.
	ErrEmpty = errors.New("stl: the file has no triangles")
)

const (
	head     = 84 // bytes before the first triangle: 80 of text and the count
	record   = 50 // bytes of a triangle
	maxParts = 100_000
	farAway  = 1e12
)

// Read reads a file with at most so many triangles.
func Read(ctx context.Context, data []byte, triangles int) (*Mesh, error) {
	b := &builder{m: &Mesh{}, ctx: ctx, most: triangles}
	count, isText, err := b.kind(data)
	if err != nil {
		return nil, err
	}
	if isText {
		b.m.Text = true
		err = b.text(data)
	} else {
		err = b.binary(data, count)
	}
	if err != nil {
		return nil, err
	}
	if len(b.m.Parts) == 0 {
		if b.m.Skipped > 0 {
			return nil, errors.New("stl: none of the triangles has a place")
		}
		return nil, ErrEmpty
	}
	return b.m, nil
}

// kind tells the two ways to write a file apart, and how many triangles a binary
// one has. Its first word does not: many binary files begin with "solid", too.
func (b *builder) kind(data []byte) (count int, text bool, err error) {
	said := -1
	if len(data) >= head {
		said = int(binary.LittleEndian.Uint32(data[80:]))
		if len(data)-head == said*record {
			return said, false, nil
		}
	}
	if looksText(data) {
		return 0, true, nil
	}
	if said < 0 || !likely(data[head:]) {
		return 0, false, ErrNot
	}
	have := (len(data) - head) / record
	switch {
	case (len(data)-head)%record == 0 && (said == 0 || said == math.MaxUint32): // written before it was known
		b.m.Miscounted = true
		return have, false, nil
	case said > have:
		return 0, false, ErrCut
	case said == 0:
		return 0, false, ErrEmpty
	}
	b.m.Trailing = len(data) - head - said*record
	return said, false, nil
}

// looksText looks for the words that follow each other in a text.
func looksText(data []byte) bool {
	s := scanner{b: data[:min(len(data), 1<<16)]}
	s.b = bytes.TrimPrefix(s.b, []byte("\xef\xbb\xbf"))
	if !s.is(s.word(), "solid") {
		return false
	}
	if bytes.IndexByte(s.b, 0) >= 0 {
		return false
	}
	for w := s.word(); w != nil; w = s.word() { // the name can have any words in it
		if s.is(w, "facet") || s.is(w, "endsolid") {
			return true
		}
	}
	return len(data) < head // a short beginning of a text
}

// likely reports whether the first records could be triangles.
func likely(rec []byte) bool {
	n := min(len(rec)/record, 4)
	for i := range n {
		r := rec[i*record:]
		long := 0.0
		for k := range 12 {
			v := float64(math.Float32frombits(binary.LittleEndian.Uint32(r[4*k:])))
			if k < 3 {
				long += v * v
			} else if !(math.Abs(v) < farAway) || v != 0 && math.Abs(v) < 1e-30 {
				return false
			}
		}
		if !(long < 1.1) && !math.IsNaN(long) { // a normal is 1 long, or left out
			return false
		}
	}
	return n > 0
}

// ---- making parts -----------------------------------------------------------

type builder struct {
	m     *Mesh
	ctx   context.Context
	most  int
	total int
	begun bool // Origin is set

	part  *Part
	slots []uint32 // of the points, by their hash: the number and 1
}

func (b *builder) begin(name string) error {
	if len(b.m.Parts) == maxParts {
		return ErrLarge
	}
	b.part = &Part{Name: name}
	b.slots = nil
	return nil
}

func (b *builder) end() {
	if b.part != nil && len(b.part.Triangles) > 0 {
		b.m.Parts = append(b.m.Parts, *b.part)
	}
	b.part = nil
}

func hash(p [3]float32, c [3]uint8) uint64 {
	h := uint64(math.Float32bits(p[0]))<<32 | uint64(math.Float32bits(p[1]))
	h = (h ^ h>>29) * 0xbf58476d1ce4e5b9
	h ^= uint64(math.Float32bits(p[2]))<<24 | uint64(c[0])<<16 | uint64(c[1])<<8 | uint64(c[2])
	h = (h ^ h>>32) * 0x94d049bb133111eb
	return h ^ h>>31
}

// point is the number of a point, a new one if there is none like it.
func (b *builder) point(p [3]float32, c *[3]uint8) uint32 {
	x := b.part
	if 2*(len(x.Points)+1) > len(b.slots) {
		b.slots = make([]uint32, max(64, 2*len(b.slots)))
		for i, q := range x.Points {
			var of [3]uint8
			if x.Colors != nil {
				of = x.Colors[i]
			}
			k := hash(q, of) & uint64(len(b.slots)-1)
			for b.slots[k] != 0 {
				k = (k + 1) & uint64(len(b.slots)-1)
			}
			b.slots[k] = uint32(i + 1)
		}
	}
	var of [3]uint8
	if c != nil {
		of = *c
	}
	k := hash(p, of) & uint64(len(b.slots)-1)
	for ; b.slots[k] != 0; k = (k + 1) & uint64(len(b.slots)-1) {
		if i := b.slots[k] - 1; x.Points[i] == p && (c == nil || x.Colors[i] == of) {
			return i
		}
	}
	x.Points = append(x.Points, p)
	if c != nil {
		x.Colors = append(x.Colors, of)
	}
	b.slots[k] = uint32(len(x.Points))
	return uint32(len(x.Points) - 1)
}

func (b *builder) triangle(normal [3]float64, at *[3][3]float64, c *[3]uint8) error {
	if b.total++; b.total > b.most {
		return ErrLarge
	}
	if b.total&0xfff == 0 {
		if err := b.ctx.Err(); err != nil {
			return err
		}
	}
	for _, p := range at {
		for _, v := range p {
			if !(math.Abs(v) < farAway) {
				b.m.Skipped++
				return nil
			}
		}
	}
	if !b.begun {
		b.m.Origin, b.begun = at[0], true
	}
	var t [3]uint32
	for i, p := range at {
		var q [3]float32
		for k := range p {
			q[k] = float32(p[k]-b.m.Origin[k]) + 0 // no -0
		}
		t[i] = b.point(q, c)
	}
	if t[0] == t[1] || t[1] == t[2] || t[0] == t[2] {
		return nil // a line
	}
	b.part.Triangles = append(b.part.Triangles, t)
	var u, v [3]float64
	for k := range 3 {
		u[k], v[k] = at[1][k]-at[0][k], at[2][k]-at[0][k]
	}
	n := [3]float64{u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]}
	if d := n[0]*normal[0] + n[1]*normal[1] + n[2]*normal[2]; d < 0 && d*d > 0.01*(n[0]*n[0]+n[1]*n[1]+n[2]*n[2]) {
		b.m.Against++
	}
	return nil
}

// ---- binary -----------------------------------------------------------------

func (b *builder) binary(data []byte, count int) error {
	if count > b.most {
		return ErrLarge
	}
	b.m.Header = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, string(data[:80])))
	rest := data[head : head+count*record]

	// Magics writes "COLOR=" and four bytes for the whole, and then a triangle's
	// own colour where the highest of its spare bits is not set.
	var whole *[3]uint8
	own, spare := false, false
	for i := 0; i < len(rest) && !(own && spare); i += record {
		v := binary.LittleEndian.Uint16(rest[i+48:])
		spare = spare || v != 0
		own = own || v&0x8000 == 0
	}
	if i := bytes.Index(data[:80], []byte("COLOR=")); i >= 0 && i+9 <= 80 {
		whole = &[3]uint8{data[i+6], data[i+7], data[i+8]}
		own = own && spare // all zero: nothing was put there
	} else {
		own = false
		b.m.Spare = spare
	}

	if err := b.begin(""); err != nil {
		return err
	}
	for i := 0; i < len(rest); i += record {
		r := rest[i : i+record]
		value := func(k int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(r[4*k:]))) }
		var at [3][3]float64
		for k := range 9 {
			at[k/3][k%3] = value(3 + k)
		}
		var c *[3]uint8
		if own {
			c = whole
			if v := binary.LittleEndian.Uint16(r[48:]); v&0x8000 == 0 {
				five := func(x uint16) uint8 { return uint8((uint32(x&31)*255 + 15) / 31) }
				c = &[3]uint8{five(v), five(v >> 5), five(v >> 10)}
			}
		}
		if err := b.triangle([3]float64{value(0), value(1), value(2)}, &at, c); err != nil {
			return err
		}
	}
	if !own {
		b.part.Color = whole
	}
	b.end()
	return nil
}

// ---- text -------------------------------------------------------------------

type scanner struct {
	b    []byte
	line int
}

// word is the next word, nil at the end.
func (s *scanner) word() []byte {
	i := 0
	for i < len(s.b) && s.b[i] <= ' ' {
		if s.b[i] == '\n' {
			s.line++
		}
		i++
	}
	j := i
	for j < len(s.b) && s.b[j] > ' ' {
		j++
	}
	w := s.b[i:j]
	s.b = s.b[j:]
	if len(w) == 0 {
		return nil
	}
	return w
}

// rest is what is left of the line.
func (s *scanner) rest() string {
	i := bytes.IndexAny(s.b, "\r\n")
	if i < 0 {
		i = len(s.b)
	}
	w := s.b[:i]
	s.b = s.b[i:]
	return strings.TrimSpace(strings.ToValidUTF8(string(w[:min(len(w), 1000)]), ""))
}

func (s *scanner) is(w []byte, want string) bool {
	return len(w) == len(want) && strings.EqualFold(string(w), want)
}

func (s *scanner) wrong(want string) error {
	if len(bytes.TrimSpace(s.b)) == 0 {
		return ErrCut
	}
	return fmt.Errorf("stl: line %d: there should be %s", s.line+1, want)
}

// words takes words that have to follow.
func (s *scanner) words(want ...string) error {
	for _, w := range want {
		got := s.word()
		if got == nil {
			return ErrCut
		}
		if !s.is(got, w) {
			return s.wrong(strconv.Quote(w))
		}
	}
	return nil
}

func (s *scanner) numbers() (out [3]float64, err error) {
	for k := range out {
		w := s.word()
		if w == nil {
			return out, ErrCut
		}
		if len(w) > 100 {
			return out, s.wrong("a number")
		}
		out[k], err = strconv.ParseFloat(string(w), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return out, s.wrong("a number")
		}
	}
	return out, nil
}

func (b *builder) text(data []byte) error {
	s := &scanner{b: bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))}
	for {
		w := s.word()
		if w == nil {
			return nil
		}
		if !s.is(w, "solid") {
			return fmt.Errorf(`stl: line %d: there should be "solid"`, s.line+1)
		}
		if err := b.begin(s.rest()); err != nil {
			return err
		}
		for {
			w := s.word()
			if w == nil {
				return ErrCut
			}
			if s.is(w, "endsolid") {
				s.rest() // the name again
				break
			}
			if !s.is(w, "facet") {
				return s.wrong(`"facet" or "endsolid"`)
			}
			if err := s.words("normal"); err != nil {
				return err
			}
			n, err := s.numbers()
			if err != nil {
				return err
			}
			if err := s.words("outer", "loop"); err != nil {
				return err
			}
			var at [3][3]float64
			for i := range at {
				if err := s.words("vertex"); err != nil {
					return err
				}
				if at[i], err = s.numbers(); err != nil {
					return err
				}
			}
			if err := s.words("endloop", "endfacet"); err != nil {
				return err
			}
			if err := b.triangle(n, &at, nil); err != nil {
				return err
			}
		}
		b.end()
	}
}
