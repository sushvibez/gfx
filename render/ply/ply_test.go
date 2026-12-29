package ply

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

const head = `ply
format ascii 1.0
comment made by hand
element vertex 5
property float x
property float y
property float z
property uchar red
property uchar green
property uchar blue
element face 2
property list uchar int vertex_indices
end_header
`

const text = head + `0 0 0 255 0 0
9 9 9 1 2 3
2 0 0 0 255 0
2 1 0 0 0 255
0 1 0 9 9 9
4 0 2 3 4
3 0 2 3
`

func read(s string) (*Mesh, error) { return Read(context.Background(), []byte(s), 1000) }

func TestText(t *testing.T) {
	for name, s := range map[string]string{"unix": text, "windows": strings.ReplaceAll(text, "\n", "\r\n"), "no last break": strings.TrimSpace(text)} {
		m, err := read(s)
		if err != nil {
			t.Fatal(name, err)
		}
		if m.Vertices != 5 || m.Faces != 2 || len(m.Points) != 4 || m.Normals != nil || m.Skipped != 0 || !slices.Equal(m.Comments, []string{"made by hand"}) {
			t.Errorf("%s: %+v", name, m)
		}
		if !slices.Equal(m.Triangles, [][3]uint32{{0, 1, 2}, {0, 2, 3}, {0, 1, 2}}) || m.Points[2] != [3]float32{2, 1, 0} || m.Colors[1] != [3]uint8{0, 255, 0} {
			t.Errorf("%s: %+v", name, m)
		}
	}
}

// packed is a file with doubles far from zero, normals, colours in floats, a
// list between, an element that nobody knows, and a strip.
func packed(o binary.ByteOrder, name string) []byte {
	b := []byte(`ply
format ` + name + ` 1.0
element vertex 4
property double x
property double y
property double z
property list uchar short spare
property float nx
property float ny
property float nz
property float red
property float green
property float blue
element camera 1
property float view
property list uint double more
element tristrips 1
property list int int vertex_indices
end_header
`)
	put := func(v any) {
		switch v := v.(type) {
		case uint8:
			b = append(b, v)
		case int16:
			b = append(b, 0, 0)
			o.PutUint16(b[len(b)-2:], uint16(v))
		case int32:
			b = append(b, 0, 0, 0, 0)
			o.PutUint32(b[len(b)-4:], uint32(v))
		case float32:
			b = append(b, 0, 0, 0, 0)
			o.PutUint32(b[len(b)-4:], math.Float32bits(v))
		case float64:
			b = append(b, make([]byte, 8)...)
			o.PutUint64(b[len(b)-8:], math.Float64bits(v))
		}
	}
	for _, p := range [][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		for _, v := range []any{4e6 + p[0], 5e6 + p[1], 0.125, uint8(2), int16(-7), int16(8), float32(0), float32(0), float32(1), float32(1), float32(0.5), float32(-3)} {
			put(v)
		}
	}
	for _, v := range []any{float32(1), int32(1), 2.5, int32(8), int32(0), int32(1), int32(2), int32(3), int32(-1), int32(2), int32(1), int32(9)} {
		put(v)
	}
	return b
}

func TestBinary(t *testing.T) {
	for name, o := range map[string]binary.ByteOrder{"binary_little_endian": binary.LittleEndian, "binary_big_endian": binary.BigEndian} {
		m, err := Read(context.Background(), packed(o, name), 1000)
		if err != nil {
			t.Fatal(name, err)
		}
		if m.Origin != [3]float64{4e6, 5e6, 0.125} || len(m.Points) != 4 || m.Points[3] != [3]float32{1, 1, 0} || m.Normals[1] != [3]float32{0, 0, 1} || m.Colors[0] != [3]uint8{255, 128, 0} {
			t.Errorf("%s: %+v", name, m)
		}
		// The second triangle of the strip is turned; the last names a corner
		// that is not there.
		if !slices.Equal(m.Triangles, [][3]uint32{{0, 1, 2}, {2, 1, 3}}) || m.Faces != 3 || m.Skipped != 1 {
			t.Errorf("%s: %v, %d faces, %d left out", name, m.Triangles, m.Faces, m.Skipped)
		}
	}
}

// TestPolygons: a face is covered once, also where corners point inward.
func TestPolygons(t *testing.T) {
	for name, x := range map[string]struct {
		at   [][2]float64
		area float64
	}{
		"arrow, from its tip":   {[][2]float64{{0, 0}, {4, -2}, {1, 0}, {4, 2}}, 2},
		"arrow, from its notch": {[][2]float64{{1, 0}, {4, 2}, {0, 0}, {4, -2}}, 2},
		"L":                     {[][2]float64{{0, 0}, {3, 0}, {3, 1}, {1, 1}, {1, 3}, {0, 3}}, 5},
		"comb":                  {[][2]float64{{0, 0}, {5, 0}, {5, 3}, {4, 3}, {4, 1}, {3, 1}, {3, 3}, {2, 3}, {2, 1}, {1, 1}, {1, 3}, {0, 3}}, 11},
		"with a middle":         {[][2]float64{{0, 0}, {1, 0}, {2, 0}, {2, 2}, {0, 2}}, 4},
	} {
		var b strings.Builder
		fmt.Fprintf(&b, "ply\nformat ascii 1.0\nelement vertex %d\nproperty float x\nproperty float y\nproperty float z\nelement face 1\nproperty list uchar int vertex_index\nend_header\n", len(x.at))
		for _, p := range x.at {
			fmt.Fprintf(&b, "%g %g %g\n", p[0], p[1], p[0]/2) // on a slope
		}
		fmt.Fprint(&b, len(x.at))
		for i := range x.at {
			fmt.Fprint(&b, " ", i)
		}
		m, err := read(b.String())
		if err != nil {
			t.Fatal(name, err)
		}
		sum := 0.0
		for _, tr := range m.Triangles {
			p, q, r := m.Points[tr[0]], m.Points[tr[1]], m.Points[tr[2]]
			a := float64((q[0]-p[0])*(r[1]-p[1])-(q[1]-p[1])*(r[0]-p[0])) / 2
			if a < 0 {
				t.Errorf("%s: a triangle looks backward", name)
			}
			sum += a
		}
		if len(m.Triangles) != len(x.at)-2 || math.Abs(sum-x.area) > 1e-6 {
			t.Errorf("%s: %d triangles over %g, want %g", name, len(m.Triangles), sum, x.area)
		}
	}
}

func TestReasons(t *testing.T) {
	big := func(o, n string) string { return strings.Replace(text, o, n, 1) }
	for _, x := range []struct {
		file string
		want string
	}{
		{"", ErrNot.Error()},
		{"solid cube\n", ErrNot.Error()},
		{"ply\nformat ascii 1.0\n", "the header has no end"},
		{big("format ascii 1.0\n", ""), "does not say how"},
		{big("ascii", "morse"), "line 2 of the header"},
		{big("uchar red", "colour red"), "line 8 of the header"},
		{big("vertex 5", "vertex -5"), "line 4 of the header"},
		{big("vertex 5", "vertex 4000000000000"), ErrCut.Error()},
		{big("\n4 0 2", "\n4000000 0 2"), ErrCut.Error()},
		{big("\n4 0 2", "\n-4 0 2"), ErrCut.Error()},
		{text[:len(text)-5], ErrCut.Error()},
		{big("9 9 9 1", "9 nine 9 1"), "where a number should be"},
		{big("float z", "float w"), "no x, y and z"},
		{big("vertex_indices", "corners"), "don't name their corners"},
		{big("face 2", "face 0"), ErrPoints.Error()},
		{big("vertex 5", "vertex 0"), "before the points"},
		{big("4 0 2 3 4\n3 0 2 3", "4 0 2 3 7\n3 0 nan 3"), "none of the faces"},
	} {
		if _, err := read(x.file); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%.80q: %v, want %q", x.file, err, x.want)
		}
	}
	if m, err := read(big("9 9 9 1", "nan 1e999 9 1")); err != nil || len(m.Triangles) != 3 {
		t.Errorf("a place that is nowhere and is not used: %v", err)
	}
	if m, err := read(big("4 0 2 3 4", "4 0 2 3 77")); err != nil || m.Skipped != 1 || len(m.Triangles) != 1 {
		t.Errorf("a face with a corner that is not there: %v %+v", err, m)
	}
	if _, err := Read(context.Background(), []byte(text), 2); !errors.Is(err, ErrLarge) {
		t.Errorf("too many: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := Read(ctx, []byte(text), 1000); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

func check(m *Mesh) error {
	n := len(m.Points)
	if m.Normals != nil && len(m.Normals) != n || m.Colors != nil && len(m.Colors) != n || len(m.Triangles) == 0 {
		return errors.New("lists that don't fit")
	}
	for _, t := range m.Triangles {
		if int(max(t[0], t[1], t[2])) >= n {
			return errors.New("a corner that is not there")
		}
	}
	for _, p := range m.Points {
		if s := float64(p[0]) + float64(p[1]) + float64(p[2]); math.IsNaN(s) || math.IsInf(s, 0) {
			return errors.New("a corner that is nowhere")
		}
	}
	return nil
}

// TestDamaged changes good files in thousands of ways, the same ones each
// time.
func TestDamaged(t *testing.T) {
	files := [][]byte{[]byte(text), packed(binary.LittleEndian, "binary_little_endian"), packed(binary.BigEndian, "binary_big_endian")}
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
		if m, err := Read(context.Background(), data, 1000); err == nil {
			shown++
			if err := check(m); err != nil {
				t.Fatalf("%v: %q", err, data)
			}
		}
	}
	t.Logf("%d of 9000 still read", shown)
}

func FuzzRead(f *testing.F) {
	f.Add([]byte(text))
	f.Add(packed(binary.LittleEndian, "binary_little_endian"))
	f.Add(packed(binary.BigEndian, "binary_big_endian"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if m, err := Read(context.Background(), data, 10000); err == nil {
			if err := check(m); err != nil {
				t.Error(err)
			}
		}
	})
}
