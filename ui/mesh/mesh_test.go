package mesh

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/model"
	"github.com/sushvibez/gfx/ui/workbench"
)

func TestMain(m *testing.M) {
	release := workbench.ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}

// box is a block of 60 x 20 x 40 mm: 8 corners, then 36 indices.
func box() (b []byte) {
	for i := range 8 {
		for k, l := range []float32{0.06, 0.02, 0.04} {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(l*float32(i>>k&1)))
		}
	}
	for _, f := range [6][4]byte{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}} {
		b = append(b, f[0], f[1], f[2], f[0], f[2], f[3])
	}
	return b
}

func embedded() string {
	return "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(box())
}

// frame is an asset with a grey plate and an orange block on it.
func frame(uri, more string) string {
	return `{"asset":{"version":"2.0"},"nodes":[{"name":"Plate","mesh":0,"scale":[2,1,2]},{"name":"Block","mesh":1,"translation":[0.03,0.02,0.02]}],
	"meshes":[{"primitives":[{"attributes":{"POSITION":0},"indices":1}]},{"primitives":[{"attributes":{"POSITION":0},"indices":1,"material":0}]}],
	"materials":[{"pbrMetallicRoughness":{"baseColorFactor":[0.8,0.25,0.03,1]}}],
	"accessors":[{"bufferView":0,"componentType":5126,"count":8,"type":"VEC3"},{"bufferView":1,"componentType":5121,"count":36,"type":"SCALAR"}],
	"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":96},{"buffer":0,"byteOffset":96,"byteLength":36}],` + more + `
	"buffers":[{"byteLength":132,"uri":"` + uri + `"}]}`
}

// glass is the frame with a block that is seen through.
func glass(uri string, alpha float64) string {
	return strings.Replace(frame(uri, ""), `{"pbrMetallicRoughness":{"baseColorFactor":[0.8,0.25,0.03,1]}}`,
		fmt.Sprintf(`{"alphaMode":"BLEND","pbrMetallicRoughness":{"baseColorFactor":[0.8,0.25,0.03,%g]}}`, alpha), 1)
}

// ball is a PLY file: a bumpy ball in colours, of 40 x 40 x 40 or a bit more.
func ball() string {
	const n, k = 48, 96
	var b strings.Builder
	fmt.Fprintf(&b, "ply\nformat ascii 1.0\nelement vertex %d\nproperty float x\nproperty float y\nproperty float z\nproperty uchar red\nproperty uchar green\nproperty uchar blue\n", (n+1)*k)
	fmt.Fprintf(&b, "element face %d\nproperty list uchar int vertex_indices\nend_header\n", n*k)
	for i := range n + 1 {
		for j := range k {
			a, c := math.Pi*float64(i)/n, 2*math.Pi*float64(j)/k
			h := math.Sin(5*a) * math.Sin(5*c) * math.Sin(a)
			r := 20 + 2*h
			fmt.Fprintf(&b, "%.4f %.4f %.4f %d %d %d\n", r*math.Sin(a)*math.Cos(c), r*math.Sin(a)*math.Sin(c), r*math.Cos(a), int(128+120*h), int(170-60*h), int(128-120*h))
		}
	}
	for i := range n {
		for j := range k {
			fmt.Fprintf(&b, "4 %d %d %d %d\n", i*k+j, (i+1)*k+j, (i+1)*k+(j+1)%k, i*k+(j+1)%k)
		}
	}
	return b.String()
}

func parse(t *testing.T, name, data string) (*model.Model, error) {
	t.Helper()
	return read(context.Background(), filepath.Join(t.TempDir(), name), []byte(data), func(string) {})
}

func TestModels(t *testing.T) {
	m, err := parse(t, "frame.gltf", frame(embedded(), `"animations":[{}],"extensionsRequired":["XX_odd"],`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Parts) != 2 || m.Parts[0].Name != "Plate" || m.Unit != "mm" || !m.YUp || m.Parts[0].Color.A != 0 || m.Parts[1].Color.A != 1 {
		t.Errorf("%+v", m)
	}
	if !slices.Equal(m.Missing, []string{"Movements: the model shows at rest", "What the extension XX_odd adds"}) {
		t.Errorf("%q", m.Missing)
	}
	if m, err = parse(t, "glass.gltf", glass(embedded(), 0)); err != nil {
		t.Fatal(err)
	}
	if a := m.Parts[1].Alpha; m.Parts[0].Alpha != nil || len(a) == 0 || a[0] != faint || len(m.Missing) != 0 {
		t.Errorf("what is seen through: %v, %v, missing %q", m.Parts[0].Alpha, a, m.Missing)
	}
	if m, err = parse(t, "Scan.PLY", ball()); err != nil {
		t.Fatal(err)
	}
	if len(m.Parts) != 1 || m.Parts[0].Name != "Scan" || m.Unit != "" || len(m.Units) == 0 || len(m.Parts[0].Colors) != len(m.Parts[0].Points) || len(m.Missing) != 0 {
		t.Errorf("%d parts, unit %q, missing %q", len(m.Parts), m.Unit, m.Missing)
	}
}

func TestReasons(t *testing.T) {
	points := "ply\nformat ascii 1.0\nelement vertex 1\nproperty float x\nproperty float y\nproperty float z\nend_header\n0 0 0\n"
	for _, x := range [][3]string{
		{"a.gltf", "solid", "This is no glTF file, or it is damaged"},
		{"a.glb", "glTF", "This is no glTF file, or it is damaged"},
		{"a.gltf", `{"nodes":[{}]}`, "no surfaces to show"},
		{"a.gltf", `{"extensionsRequired":["KHR_draco_mesh_compression"]}`, "compressed"},
		{"a.gltf", strings.ReplaceAll(frame(embedded(), ""), `"indices":1`, `"indices":7`), "None of its meshes can be shown. Plate: accessor 7"},
		{"a.gltf", strings.ReplaceAll(frame(embedded(), ""), `"indices":1`, `"mode":1`), "only lines or points"},
		{"a.ply", "solid", "This is no PLY file"},
		{"a.ply", points, "Point clouds"},
		{"a.ply", points[:len(points)-4], "its end is missing"},
		{"a.ply", strings.Replace(points, "ascii", "odd", 1), "This file is damaged: line 2"},
	} {
		if _, err := parse(t, x[0], x[1]); err == nil || !strings.Contains(err.Error(), x[2]) {
			t.Errorf("%.40q: %v, want %q", x[1], err, x[2])
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	for name, data := range map[string]string{"a.gltf": frame(embedded(), ""), "a.ply": ball()} {
		if _, err := read(ctx, name, []byte(data), func(string) {}); !errors.Is(err, context.Canceled) {
			t.Errorf("%s stopped: %v", name, err)
		}
	}
}

// TestFolder: a .gltf reads the files beside it, and none elsewhere.
func TestFolder(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "in")
	for _, d := range []string{filepath.Join(dir, "sub"), filepath.Join(dir, "folder.bin")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(top, "secret.bin")
	for _, f := range []string{outside, filepath.Join(dir, "my box.bin"), filepath.Join(dir, "sub", "box.bin")} {
		if err := os.WriteFile(f, box(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for uri, want := range map[string]string{
		"my%20box.bin": "", "my box.bin": "", "sub/box.bin": "", "./sub/../my box.bin": "",
		"../secret.bin": "not in the file's own folder", "sub/../../secret.bin": "not in the file's own folder", "%2e%2e/secret.bin": "not in the file's own folder",
		filepath.ToSlash(outside): "not in the file's own folder", "file:///" + filepath.ToSlash(outside): "not in the file's own folder",
		"https://example.com/a.bin": "not in the file's own folder", "/secret.bin": "not in the file's own folder", `//server/share/a.bin`: "not in the file's own folder",
		"none.bin": "none.bin, which is missing", "folder.bin": "can't be read",
	} {
		m, err := read(context.Background(), filepath.Join(dir, "a.gltf"), []byte(frame(uri, "")), func(string) {})
		if want == "" && (err != nil || len(m.Parts) != 2) || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", uri, err)
		}
	}
	link := filepath.Join(dir, "link.bin")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := read(context.Background(), filepath.Join(dir, "a.gltf"), []byte(frame("link.bin", "")), func(string) {}); err == nil {
			t.Error("a link leads out of the folder")
		}
	}
	f := &folder{dir: dir, left: 200, had: map[string][]byte{}}
	defer f.close()
	if _, err := f.read("my box.bin"); err != nil {
		t.Error(err)
	}
	if _, err := f.read("my box.bin"); err != nil {
		t.Error("a second time: ", err)
	}
	if _, err := f.read("sub/box.bin"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("more than may be read: %v", err)
	}
}

// TestFiles reads the assets of this repository, which come from other
// programs as well.
func TestFiles(t *testing.T) {
	for _, f := range []string{"../../render/testdata/biped.glb", "../../render/fbx/testdata/chain.glb", "../../examples/slice/content/chars/walker.gltf",
		"../../examples/slice/content/props/crate.gltf", "../../examples/slice/content/props/lamp.gltf"} {
		data, err := os.ReadFile(filepath.FromSlash(f))
		if err != nil {
			t.Error(err)
			continue
		}
		m, err := read(context.Background(), filepath.FromSlash(f), data, func(string) {})
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		n := 0
		for i := range m.Parts {
			n += len(m.Parts[i].Triangles)
		}
		t.Logf("%s: %d parts, %d triangles, missing %q", f, len(m.Parts), n, m.Missing)
	}
}

func names(n *ui.AccessNode, on map[string]bool) {
	if n == nil {
		return
	}
	on[n.Name] = true
	for _, c := range n.Children {
		names(c, on)
	}
}

// TestViewer opens each kind in a window. MESH_SHOTS names a folder for
// pictures.
func TestViewer(t *testing.T) {
	dir := t.TempDir()
	scan := ball()
	biped, err := os.ReadFile(filepath.FromSlash("../../render/testdata/biped.glb"))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"frame.gltf": frame("frame.bin", ""), "frame.bin": string(box()), "glass.gltf": glass("frame.bin", 0.35), "scan.ply": scan, "far.gltf": frame("../frame.bin", ""), "biped.glb": string(biped)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: "dark", Sync: true, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(Viewer())}})
	c, err := workbench.NewCapture(s, 1300, 800, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}()
	draw := func(ks ...app.KeyEvent) {
		if err := c.Send(nil, ks); err != nil {
			t.Fatal(err)
		}
	}
	show := func(file, picture, theme string, want ...string) {
		t.Helper()
		s.SetTheme(theme)
		s.OpenFile(filepath.Join(dir, file))
		draw()
		draw()
		on := map[string]bool{}
		names(c.UI().AccessTree(), on)
		for _, w := range want {
			if !on[w] {
				t.Errorf("%s: %q does not show", file, w)
			}
		}
		if out := os.Getenv("MESH_SHOTS"); out != "" {
			if err := c.Save(filepath.Join(out, picture+".png")); err != nil {
				t.Fatal(err)
			}
		}
	}
	show("frame.gltf", "mesh-gltf-dark", "dark", "Size 120 x 40 x 80 mm", "Triangles 24", "Hide Plate", "Hide Block", "Unit Metres in the file")
	show("frame.gltf", "mesh-gltf-light", "light")
	show("glass.gltf", "mesh-glass-dark", "dark", "Hide Block")
	show("glass.gltf", "mesh-glass-light", "light")
	show("scan.ply", "mesh-ply-dark", "dark", "Triangles 9,216", "Hide scan", "Unit The file names no unit")
	draw(app.KeyEvent{Down: true, Rune: 'w'})
	show("scan.ply", "mesh-ply-wire-light", "light")
	show("biped.glb", "mesh-biped-dark", "dark", "Triangles 108", "Movements: the model shows at rest")
	show("far.gltf", "mesh-far-dark", "dark", "The model can't be shown.", "Its shapes are in ../frame.bin, which is not in the file's own folder. It is not opened.")
}
