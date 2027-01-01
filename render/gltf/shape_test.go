package gltf

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func floatBytes(v ...float32) (b []byte) {
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
	}
	return b
}

// shapeFile is an asset with a square of two triangles in every form that is
// told apart: accessor 0 places, 1 indices, 2 normals, 3 colours, 4 joints, 5
// weights, 6 places of a strip.
func shapeFile(rest string) string {
	var buf []byte
	var views, accs []string
	add := func(b []byte, comp, count int, typ, more string) {
		views = append(views, fmt.Sprintf(`{"buffer":0,"byteOffset":%d,"byteLength":%d}`, len(buf), len(b)))
		accs = append(accs, fmt.Sprintf(`{"bufferView":%d,"componentType":%d,"count":%d,"type":"%s"%s}`, len(accs), comp, count, typ, more))
		buf = append(buf, b...)
		for len(buf)%4 != 0 {
			buf = append(buf, 0)
		}
	}
	add(floatBytes(0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 0, 9, 9, 9), compFloat, 5, "VEC3", "") // the last one is not used
	add([]byte{0, 1, 2, 0, 2, 3}, compUint8, 6, "SCALAR", "")
	add(floatBytes(0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1), compFloat, 5, "VEC3", "")
	add([]byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 0, 0, 0, 255, 0, 0, 0, 0}, compUint8, 5, "VEC4", `,"normalized":true`)
	add([]byte{0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0}, compUint8, 5, "VEC4", "")
	add(floatBytes(1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0), compFloat, 5, "VEC4", "")
	add(floatBytes(0, 0, 0, 1, 0, 0, 0, 1, 0, 1, 1, 0), compFloat, 4, "VEC3", "")
	return fmt.Sprintf(`{"asset":{"version":"2.0"},%s,"accessors":[%s],"bufferViews":[%s],"buffers":[{"byteLength":%d,"uri":"data:application/octet-stream;base64,%s"}]}`,
		rest, strings.Join(accs, ","), strings.Join(views, ","), len(buf), base64.StdEncoding.EncodeToString(buf))
}

func shapeOf(t *testing.T, rest string) *Shape {
	t.Helper()
	s, err := ReadShape(context.Background(), []byte(shapeFile(rest)), nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// at is a point of a body in the asset's own places.
func (s *Shape) at(b, i int) (p [3]float64) {
	for c := range 3 {
		p[c] = s.Origin[c] + float64(s.Bodies[b].Points[i][c])
	}
	return p
}

const square = `{"primitives":[{"attributes":{"POSITION":0},"indices":1}]}`

func TestShapePlaces(t *testing.T) {
	s := shapeOf(t, `"scenes":[{"nodes":[0,0,1]}],"nodes":[
		{"name":"Board","translation":[1000000,0,0],"children":[1,2]},
		{"mesh":0,"translation":[0,2,0]},
		{"name":"Mirrored","mesh":0,"scale":[-1,1,1]},
		{"name":"In no scene","mesh":0}],
		"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":2},"indices":1}]}]`)
	if len(s.Bodies) != 2 || s.Bodies[0].Name != "Board" || s.Bodies[1].Name != "Mirrored" {
		t.Fatalf("%+v", s.Bodies)
	}
	if b := s.Bodies[0]; len(b.Points) != 4 || len(b.Triangles) != 2 || b.Color != nil || b.Colors != nil {
		t.Errorf("%+v", b)
	}
	if p := s.at(0, 2); p != [3]float64{1000001, 3, 0} {
		t.Errorf("a corner is at %v", p)
	}
	if p := s.at(1, 1); p != [3]float64{999999, 0, 0} {
		t.Errorf("a mirrored corner is at %v", p)
	}
	// Both look to the front, also the mirrored one.
	for i, b := range s.Bodies {
		for _, tr := range b.Triangles {
			p, q, r := b.Points[tr[0]], b.Points[tr[1]], b.Points[tr[2]]
			if z := (q[0]-p[0])*(r[1]-p[1]) - (q[1]-p[1])*(r[0]-p[0]); z <= 0 || b.Normals[tr[0]] != [3]float32{0, 0, 1} {
				t.Errorf("body %d looks backward", i)
			}
		}
	}
	// Without a scene, or without nodes, all of it shows.
	if s := shapeOf(t, `"nodes":[{"mesh":0},{"mesh":0}],"meshes":[`+square+`]`); len(s.Bodies) != 2 {
		t.Errorf("%d bodies without a scene", len(s.Bodies))
	}
	if s := shapeOf(t, `"meshes":[{"name":"Lone","primitives":[{"attributes":{"POSITION":0},"indices":1}]}]`); len(s.Bodies) != 1 || s.Bodies[0].Name != "Lone" {
		t.Errorf("%+v without nodes", s.Bodies)
	}
}

func TestShapeColours(t *testing.T) {
	s := shapeOf(t, `"nodes":[{"mesh":0},{"mesh":1},{"mesh":2},{"mesh":3}],"meshes":[
		{"primitives":[{"attributes":{"POSITION":0},"indices":1,"material":0}]},
		{"primitives":[{"attributes":{"POSITION":0},"indices":1,"material":0},{"attributes":{"POSITION":0},"indices":1}]},
		{"primitives":[{"attributes":{"POSITION":0,"COLOR_0":3},"indices":1}]},
		{"primitives":[{"attributes":{"POSITION":0},"indices":1,"material":1}]}],
		"materials":[{"alphaMode":"BLEND","pbrMetallicRoughness":{"baseColorFactor":[1,0.5,0,0.5]}},{"pbrMetallicRoughness":{"baseColorTexture":{"index":0}}}]`)
	if len(s.Bodies) != 4 || !s.Textures {
		t.Fatalf("%+v", s)
	}
	orange := [3]uint8{255, 188, 0} // 0.5 in linear light
	if c := s.Bodies[0].Color; c == nil || *c != orange {
		t.Errorf("a material's colour is %v", c)
	}
	if c := s.Bodies[1].Colors; len(c) != 8 || c[0] != orange || c[4] != Plain {
		t.Errorf("two materials: %v", c)
	}
	if c := s.Bodies[2].Colors; len(c) != 4 || c[0] != [3]uint8{255, 0, 0} || c[1] != [3]uint8{0, 255, 0} || c[3] != [3]uint8{} {
		t.Errorf("colours of points: %v", c)
	}
	if b := s.Bodies[3]; b.Color != nil || b.Colors != nil {
		t.Errorf("a picture's colour: %+v", b)
	}
	half, all := []uint8{128, 128, 128, 128}, []uint8{255, 255, 255, 255}
	for i, want := range [][]uint8{half, slices.Concat(half, all), nil, nil} {
		if got := s.Bodies[i].Alpha; !slices.Equal(got, want) {
			t.Errorf("body %d: there is %v of it, want %v", i, got, want)
		}
	}
	// Only a material that blends is seen through, and points without an alpha are not.
	s = shapeOf(t, `"nodes":[{"mesh":0},{"mesh":1}],"meshes":[
		{"primitives":[{"attributes":{"POSITION":0,"COLOR_0":3},"indices":1,"material":0}]},
		{"primitives":[{"attributes":{"POSITION":0,"COLOR_0":3},"indices":1,"material":1}]}],
		"materials":[{"pbrMetallicRoughness":{"baseColorFactor":[1,1,1,0.5]}},{"alphaMode":"BLEND"}]`)
	for i, b := range s.Bodies {
		if b.Alpha != nil {
			t.Errorf("body %d is seen through: %v", i, b.Alpha)
		}
	}
}

func TestShapeForms(t *testing.T) {
	s := shapeOf(t, `"nodes":[{"mesh":0},{"mesh":1},{"mesh":2}],"animations":[{}],"extensionsRequired":["KHR_materials_unlit","XX_new"],"meshes":[
		{"primitives":[{"attributes":{"POSITION":6},"mode":5}]},
		{"primitives":[{"attributes":{"POSITION":0},"mode":6}]},
		{"primitives":[{"attributes":{"POSITION":0},"mode":1},{"attributes":{"POSITION":0},"mode":0}]}]`)
	if len(s.Bodies) != 2 || s.Lines != 2 || !s.Moves || len(s.Unknown) != 1 || s.Unknown[0] != "XX_new" {
		t.Fatalf("%+v", s)
	}
	b := s.Bodies[0]
	if len(b.Triangles) != 2 || len(s.Bodies[1].Triangles) != 3 {
		t.Errorf("a strip of %d, a fan of %d", len(b.Triangles), len(s.Bodies[1].Triangles))
	}
	for _, tr := range b.Triangles {
		p, q, r := b.Points[tr[0]], b.Points[tr[1]], b.Points[tr[2]]
		if (q[0]-p[0])*(r[1]-p[1])-(q[1]-p[1])*(r[0]-p[0]) <= 0 {
			t.Error("a strip turns over")
		}
	}

	// A skin's joints put the points, not the node.
	s = shapeOf(t, `"nodes":[{"mesh":0,"skin":0,"translation":[50,0,0]},{"translation":[0,0,5]},{"translation":[0,0,7]}],"skins":[{"joints":[1,2]}],
		"meshes":[{"primitives":[{"attributes":{"POSITION":0,"JOINTS_0":4,"WEIGHTS_0":5},"indices":1}]}]`)
	if len(s.Bodies) != 1 || s.at(0, 0) != [3]float64{0, 0, 5} || s.at(0, 2) != [3]float64{1, 1, 7} {
		t.Errorf("a skin: %+v", s)
	}
}

func TestShapeBroken(t *testing.T) {
	s := shapeOf(t, `"nodes":[{"mesh":0},{"name":"Wheel","mesh":1},{"mesh":7},{"mesh":2},{"mesh":3,"scale":[1e30,1,1]}],"meshes":[`+square+`,
		{"primitives":[{"attributes":{"POSITION":6},"indices":77}]},{"primitives":[{"attributes":{"POSITION":0,"NORMAL":6},"indices":1}]},`+square+`]`)
	if len(s.Bodies) != 1 || s.Left != 4 || len(s.Broken) != 4 || !strings.HasPrefix(s.Broken[0], "Wheel: accessor 77") {
		t.Errorf("%d bodies, %d left out: %q", len(s.Bodies), s.Left, s.Broken)
	}
	for _, x := range []struct {
		rest string
		want error
	}{
		{`"extensionsRequired":["KHR_draco_mesh_compression"]`, ErrCompressed},
		{`"extensionsRequired":["EXT_meshopt_compression"]`, ErrCompressed},
		{`"nodes":[` + strings.Repeat(`{"mesh":0},`, 501) + `{"mesh":0}],"meshes":[` + square + `]`, ErrLarge},
		{`"nodes":[` + strings.Repeat(`{},`, maxObjects) + `{}]`, ErrLarge},
		{`"nodes":[{"mesh":0}],"meshes":[{"primitives":[` + strings.Repeat(`{"attributes":{"POSITION":0},"mode":6,"indices":9},`, 900) + `{}]}]`, nil},
	} {
		if _, err := ReadShape(context.Background(), []byte(shapeFile(x.rest)), nil, 1000); !errors.Is(err, x.want) {
			t.Errorf("%.60s: %v, want %v", x.rest, err, x.want)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := ReadShape(ctx, []byte(shapeFile(`"nodes":[{"mesh":0}],"meshes":[`+square+`]`)), nil, 1000); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// glb wraps an asset's JSON as a binary file.
func glb(json string) []byte {
	for len(json)%4 != 0 {
		json += " "
	}
	b := binary.LittleEndian.AppendUint32([]byte("glTF"), 2)
	b = binary.LittleEndian.AppendUint32(b, uint32(20+len(json)))
	b = binary.LittleEndian.AppendUint32(b, uint32(len(json)))
	return append(append(b, "JSON"...), json...)
}

func (s *Shape) check() error {
	for _, b := range s.Bodies {
		n := len(b.Points)
		if b.Normals != nil && len(b.Normals) != n || b.Colors != nil && len(b.Colors) != n || len(b.Triangles) == 0 {
			return errors.New("lists that don't fit")
		}
		for _, t := range b.Triangles {
			if int(max(t[0], t[1], t[2])) >= n {
				return errors.New("a corner that is not there")
			}
		}
		for _, p := range b.Points {
			if s := float64(p[0]) + float64(p[1]) + float64(p[2]); math.IsNaN(s) || math.IsInf(s, 0) {
				return errors.New("a corner that is nowhere")
			}
		}
	}
	return nil
}

const brokenRest = `"extensionsRequired":["KHR_mesh_quantization"],"scene":0,"scenes":[{"nodes":[0,3]}],"nodes":[{"mesh":0,"children":[1,2]},{"mesh":1,"skin":0,"rotation":[0,0,1,0]},{"translation":[0,0,5]},{"mesh":2,"matrix":[1,0,0,0,0,1,0,0,0,0,1,0,3,4,5,1]}],
	"skins":[{"joints":[1,2]}],"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":2,"COLOR_0":3},"indices":1,"material":0}]},
	{"primitives":[{"attributes":{"POSITION":0,"JOINTS_0":4,"WEIGHTS_0":5},"indices":1}]},{"primitives":[{"attributes":{"POSITION":6},"mode":5}]}],
	"materials":[{"pbrMetallicRoughness":{"baseColorFactor":[1,0.5,0,1]}}]`

// TestShapeDamaged changes a good file in thousands of ways, the same ones
// each time.
func TestShapeDamaged(t *testing.T) {
	good := shapeFile(brokenRest)
	if !json.Valid([]byte(good)) {
		t.Fatal("the good file is none")
	}
	r := rand.New(rand.NewPCG(1, 2))
	numbers := regexp.MustCompile(`-?\b\d+(\.\d+)?\b`).FindAllStringIndex(good[:strings.Index(good, "base64,")], -1)
	values := []string{"-1", "0", "1", "2", "3", "6", "7", "40", "4294967295", "9223372036854775807", "-9223372036854775808", "1e38", "1e300", "0.5", "null", "[]", "{}", `""`}
	shown := 0
	for i := range 6000 {
		var data []byte
		switch i % 3 {
		case 0, 1:
			x := numbers[r.IntN(len(numbers))]
			data = []byte(good[:x[0]] + values[r.IntN(len(values))] + good[x[1]:])
		default:
			data = glb(good)
			for range 1 + r.IntN(4) {
				data[r.IntN(len(data))] = byte(r.IntN(256))
			}
			if i%2 == 0 {
				data = data[:r.IntN(len(data))]
			}
		}
		s, err := ReadShape(context.Background(), data, nil, 1000)
		if err != nil {
			continue
		}
		shown++
		if err := s.check(); err != nil {
			t.Fatalf("%v: %q", err, data)
		}
	}
	t.Logf("%d of 6000 still read", shown)
}

func FuzzShape(f *testing.F) {
	f.Add([]byte(shapeFile(brokenRest)))
	f.Add(glb(shapeFile(brokenRest)))
	f.Fuzz(func(t *testing.T, data []byte) {
		if s, err := ReadShape(context.Background(), data, nil, 10000); err == nil {
			if err := s.check(); err != nil {
				t.Error(err)
			}
		}
	})
}
