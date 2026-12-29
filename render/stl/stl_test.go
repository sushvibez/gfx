package stl

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// wedge is a tetrahedron, outward.
var wedge = [4][3][3]float32{
	{{0, 0, 0}, {0, 2, 0}, {3, 0, 0}}, {{0, 0, 0}, {3, 0, 0}, {0, 0, 1}},
	{{3, 0, 0}, {0, 2, 0}, {0, 0, 1}}, {{0, 2, 0}, {0, 0, 0}, {0, 0, 1}},
}

func normal(t [3][3]float32) (n [3]float32) {
	var u, v [3]float32
	for k := range 3 {
		u[k], v[k] = t[1][k]-t[0][k], t[2][k]-t[0][k]
	}
	n = [3]float32{u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]}
	l := float32(math.Sqrt(float64(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])))
	return [3]float32{n[0] / l, n[1] / l, n[2] / l}
}

func packed(header string, spare ...uint16) []byte {
	b := make([]byte, 80)
	copy(b, header)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(wedge)))
	for i, t := range wedge {
		for _, p := range [4][3]float32{normal(t), t[0], t[1], t[2]} {
			for _, v := range p {
				b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
			}
		}
		var s uint16
		if i < len(spare) {
			s = spare[i]
		}
		b = binary.LittleEndian.AppendUint16(b, s)
	}
	return b
}

func solid(name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "solid %s\n", name)
	for _, t := range wedge {
		n := normal(t)
		fmt.Fprintf(&b, "  facet normal %e %e %e\n    outer loop\n", n[0], n[1], n[2])
		for _, p := range t {
			fmt.Fprintf(&b, "      vertex %g %g %g\n", p[0], p[1], p[2])
		}
		b.WriteString("    endloop\n  endfacet\n")
	}
	fmt.Fprintf(&b, "endsolid %s\n", name)
	return b.String()
}

func read[T string | []byte](s T) (*Mesh, error) { return Read(context.Background(), []byte(s), 1000) }

func volume(p *Part) (v float64) {
	for _, t := range p.Triangles {
		a, b, c := p.Points[t[0]], p.Points[t[1]], p.Points[t[2]]
		v += float64(a[0]*(b[1]*c[2]-b[2]*c[1])+a[1]*(b[2]*c[0]-b[0]*c[2])+a[2]*(b[0]*c[1]-b[1]*c[0])) / 6
	}
	return v
}

func TestRead(t *testing.T) {
	for name, x := range map[string]struct {
		file string
		text bool
		want []string // of the parts
	}{
		"binary":                      {string(packed("made by hand")), false, []string{""}},
		"binary that begins as text":  {string(packed("solid facet normal")), false, []string{""}},
		"text":                        {solid("My wedge"), true, []string{"My wedge"}},
		"text of windows":             {strings.ReplaceAll(solid("a b"), "\n", "\r\n"), true, []string{"a b"}},
		"large letters":               {strings.ToUpper(solid("a")), true, []string{"A"}},
		"several solids":              {solid("one") + "\n" + solid("two") + solid(""), true, []string{"one", "two", ""}},
		"an empty solid between":      {solid("one") + "solid none\nendsolid none\n" + solid("two"), true, []string{"one", "two"}},
		"a mark before the text":      {"\xef\xbb\xbf" + solid("a"), true, []string{"a"}},
		"names of a facet":            {solid("facet normal"), true, []string{"facet normal"}},
		"no break at the end or name": {strings.TrimSpace(solid("")), true, []string{""}},
	} {
		m, err := read(x.file)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var got []string
		for i := range m.Parts {
			p := &m.Parts[i]
			got = append(got, p.Name)
			if len(p.Points) != 4 || len(p.Triangles) != 4 || p.Color != nil || p.Colors != nil || math.Abs(volume(p)-1) > 1e-6 {
				t.Errorf("%s: %+v", name, p)
			}
		}
		if m.Text != x.text || !slices.Equal(got, x.want) || m.Against != 0 || m.Skipped != 0 || m.Miscounted || m.Trailing != 0 || m.Spare {
			t.Errorf("%s: %q, %+v", name, got, m)
		}
	}
}

// TestNormals: the corners say how a triangle looks, whatever its normal says.
func TestNormals(t *testing.T) {
	file := solid("")
	for name, x := range map[string]struct {
		file string
		want int
	}{
		"none":    {strings.ReplaceAll(file, "facet normal", "facet normal 0 0 0 outer loop vertex 9 9 9 vertex 9 9 9 vertex 9 9 9 endloop endfacet\nfacet normal"), 0},
		"turned":  {strings.Replace(file, "-1.000000e+00", "1", 1), 1},
		"nowhere": {strings.Replace(file, "-1.000000e+00", "nan", 1), 0},
	} {
		if m, err := read(x.file); err != nil || m.Against != x.want || math.Abs(volume(&m.Parts[0])-1) > 1e-6 {
			t.Errorf("%s: %v, %+v", name, err, m)
		}
	}
}

func TestColours(t *testing.T) {
	const red, green, blue = 31, 31 << 5, 31 << 10
	magics := "COLOR=\x10\x20\x30\xff,MATERIAL=\x01\x02\x03\x04"
	m, err := read(packed(magics, red, green, blue, 0x8000|red))
	if err != nil || m.Spare || len(m.Parts[0].Colors) != 12 || m.Parts[0].Color != nil {
		t.Fatalf("%v, %+v", err, m)
	}
	p := &m.Parts[0]
	for i, want := range [][3]uint8{{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {16, 32, 48}} {
		for _, k := range p.Triangles[i] {
			if p.Colors[k] != want {
				t.Errorf("triangle %d is %v, want %v", i, p.Colors[k], want)
			}
		}
	}
	for name, spare := range map[string][]uint16{"nothing of their own": nil, "all as the whole": {0x8000, 0x8000, 0x8000, 0x8000}} {
		if m, err = read(packed(magics, spare...)); err != nil || m.Parts[0].Colors != nil || m.Parts[0].Color == nil || *m.Parts[0].Color != [3]uint8{16, 32, 48} || len(m.Parts[0].Points) != 4 {
			t.Errorf("%s: %v, %+v", name, err, m)
		}
	}
	if m, err = read(packed("something else", 0x8000|red, 5)); err != nil || !m.Spare || m.Parts[0].Colors != nil || m.Parts[0].Color != nil {
		t.Errorf("bytes that nothing explains: %v, %+v", err, m)
	}
}

func TestCounts(t *testing.T) {
	said := func(n uint32, more string) string {
		b := packed("x")
		binary.LittleEndian.PutUint32(b[80:], n)
		return string(b) + more
	}
	for name, x := range map[string]struct {
		file      string
		triangles int
		counted   bool
		trailing  int
	}{
		"never filled in":      {said(0, ""), 4, false, 0},
		"all ones":             {said(math.MaxUint32, ""), 4, false, 0},
		"something after it":   {said(4, "the end"), 4, true, 7},
		"fewer than there are": {said(2, ""), 2, true, 100},
	} {
		m, err := read(x.file)
		if err != nil || len(m.Parts[0].Triangles) != x.triangles || m.Miscounted == x.counted || m.Trailing != x.trailing {
			t.Errorf("%s: %v, %+v", name, err, m)
		}
	}
}

func TestReasons(t *testing.T) {
	file, bin := solid("a"), string(packed("x"))
	empty := strings.Repeat("\x00", 84)
	for _, x := range []struct{ file, want string }{
		{"", ErrNot.Error()},
		{"ply\nformat ascii 1.0\n", ErrNot.Error()},
		{strings.Repeat("\x89PNG and other things ", 100), ErrNot.Error()},
		{strings.Repeat("This is a letter, not a model. ", 100), ErrNot.Error()},
		{empty, ErrEmpty.Error()},
		{"solid a\nendsolid a\n", ErrEmpty.Error()},
		{"solid a", ErrCut.Error()},
		{bin[:len(bin)-1], ErrCut.Error()},
		{bin[:150], ErrCut.Error()},
		{file[:len(file)-14], ErrCut.Error()},
		{file[:len(file)-40], ErrCut.Error()},
		{strings.Replace(file, "outer loop", "outer ring", 1), `line 3: there should be "loop"`},
		{strings.Replace(file, "vertex 0 0 0", "vertex 0 0,5 0", 1), "line 4: there should be a number"},
		{strings.Replace(file, "    endloop", "      vertex 1 1 1\n    endloop", 1), `line 7: there should be "endloop"`},
		{file + "more", `there should be "solid"`},
		{strings.ReplaceAll(strings.ReplaceAll(file, "vertex 0", "vertex nan"), "vertex 3", "vertex inf"), "none of the triangles has a place"},
	} {
		if _, err := read(x.file); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%.60q: %v, want %q", x.file, err, x.want)
		}
	}
	for _, f := range []string{file, bin} {
		if _, err := Read(context.Background(), []byte(f), 3); !errors.Is(err, ErrLarge) {
			t.Errorf("too many: %v", err)
		}
	}
	if m, err := read(strings.Replace(file, "vertex 0 0 0", "vertex 1e300 0 0", 1)); err != nil || m.Skipped != 1 || len(m.Parts[0].Triangles) != 3 {
		t.Errorf("a corner that is nowhere: %v, %+v", err, m)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := Read(ctx, []byte(strings.Repeat(file, 2000)), 1e6); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// TestFar: a part far from zero keeps its shape.
func TestFar(t *testing.T) {
	m, err := read(strings.NewReplacer("vertex 0 ", "vertex 4000000.125 ", "vertex 3 ", "vertex 4000003.125 ").Replace(solid("")))
	if err != nil || m.Origin != [3]float64{4000000.125, 0, 0} || math.Abs(volume(&m.Parts[0])-1) > 1e-6 {
		t.Errorf("%v, %+v", err, m)
	}
	m, err = read(strings.Replace(solid(""), "vertex 0 0 0", "vertex -0 0 -0", 1))
	if err != nil || len(m.Parts[0].Points) != 4 {
		t.Errorf("a zero with a sign is another point: %v, %+v", err, m)
	}
}

func check(m *Mesh) error {
	if len(m.Parts) == 0 {
		return errors.New("nothing in it")
	}
	for _, p := range m.Parts {
		n := len(p.Points)
		if p.Colors != nil && len(p.Colors) != n || len(p.Triangles) == 0 {
			return errors.New("lists that don't fit")
		}
		for _, t := range p.Triangles {
			if int(max(t[0], t[1], t[2])) >= n {
				return errors.New("a corner that is not there")
			}
		}
		for _, q := range p.Points {
			if s := float64(q[0]) + float64(q[1]) + float64(q[2]); math.IsNaN(s) || math.IsInf(s, 0) {
				return errors.New("a corner that is nowhere")
			}
		}
	}
	return nil
}

func TestDamaged(t *testing.T) {
	files := [][]byte{[]byte(solid("a") + solid("b")), packed("COLOR=abcd", 1, 2, 3), packed("solid")}
	r := rand.New(rand.NewPCG(3, 4))
	digits := []byte("0123456789-. en\n")
	shown := 0
	for i := range 9000 {
		data := slices.Clone(files[i%3])
		for range 1 + r.IntN(4) {
			if r.IntN(2) == 0 {
				data[r.IntN(len(data))] = digits[r.IntN(len(digits))]
			} else {
				data[r.IntN(len(data))] = byte(r.IntN(256))
			}
		}
		if r.IntN(5) == 0 {
			data = data[:r.IntN(len(data))]
		}
		if m, err := read(data); err == nil {
			shown++
			if err := check(m); err != nil {
				t.Fatalf("%v: %q", err, data)
			}
		}
	}
	t.Logf("%d of 9000 still read", shown)
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(solid("a") + solid("b")))
	f.Add(packed("COLOR=abcd", 1, 2, 3))
	f.Add(packed("solid"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if m, err := Read(context.Background(), data, 10000); err == nil {
			if err := check(m); err != nil {
				t.Error(err)
			}
		}
	})
}
