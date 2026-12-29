package mesh

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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

// block is the corners and triangles of a box from the origin.
func block(x, y, z float64) (at [8][3]float64, tris [][3]int) {
	for i := range at {
		at[i] = [3]float64{x * float64(i&1), y * float64(i>>1&1), z * float64(i>>2&1)}
	}
	for _, f := range [6][4]int{{0, 2, 3, 1}, {4, 5, 7, 6}, {0, 1, 5, 4}, {2, 6, 7, 3}, {0, 4, 6, 2}, {1, 3, 7, 5}} {
		tris = append(tris, [3]int{f[0], f[1], f[2]}, [3]int{f[0], f[2], f[3]})
	}
	return at, tris
}

func solid(name string, x, y, z float64) string {
	at, tris := block(x, y, z)
	var b strings.Builder
	fmt.Fprintf(&b, "solid %s\n", name)
	for _, t := range tris {
		b.WriteString("facet normal 0 0 0\nouter loop\n")
		for _, i := range t {
			fmt.Fprintf(&b, "vertex %g %g %g\n", at[i][0], at[i][1], at[i][2])
		}
		b.WriteString("endloop\nendfacet\n")
	}
	return b.String() + "endsolid\n"
}

// grid is a box as 3MF has it; tops is what its two top triangles have more.
func grid(x, y, z float64, tops string) string {
	at, tris := block(x, y, z)
	var b strings.Builder
	b.WriteString("<mesh><vertices>")
	for _, p := range at {
		fmt.Fprintf(&b, `<vertex x="%g" y="%g" z="%g"/>`, p[0], p[1], p[2])
	}
	b.WriteString("</vertices><triangles>")
	for i, t := range tris {
		more := ""
		if i == 2 || i == 3 {
			more = tops
		}
		fmt.Fprintf(&b, `<triangle v1="%d" v2="%d" v3="%d"%s/>`, t[0], t[1], t[2], more)
	}
	b.WriteString("</triangles></mesh>")
	return b.String()
}

func threeMF(t testing.TB, attrs, resources, build string) string {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range [][2]string{
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Target="/3D/3dmodel.model" Id="r" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`},
		{"3D/3dmodel.model", `<model xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02" ` + attrs + `><resources>` + resources + `</resources><build>` + build + `</build></model>`},
	} {
		w, err := z.Create(f[0])
		if err == nil {
			_, err = io.WriteString(w, f[1])
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// plateFile is a plate with two pegs, one of them turned and with a red top, a
// support, and an object that is not built.
func plateFile(t testing.TB, attrs string) string {
	return threeMF(t, attrs, `<basematerials id="1"><base name="blue" displaycolor="#2F6FD0"/><base name="red" displaycolor="#D03A2F"/></basematerials>`+
		`<object id="2" name="Plate">`+grid(80, 50, 6, "")+`</object><object id="3" name="Peg" pid="1" pindex="0">`+grid(20, 10, 15, ` pid="1" p1="1"`)+`</object>`+
		`<object id="4" name="Holder"><components><component objectid="2"/><component objectid="3" transform="1 0 0 0 1 0 0 0 1 10 20 6"/><component objectid="3" transform="0 1 0 -1 0 0 0 0 1 65 15 6"/></components></object>`+
		`<object id="5" name="Leg" type="support">`+grid(5, 5, 5, "")+`</object><object id="6" name="Spare">`+grid(5, 5, 5, "")+`</object>`,
		`<item objectid="4"/><item objectid="5" transform="1 0 0 0 1 0 0 0 1 0 0 -5"/>`)
}

func fact(l []model.Fact, name string) string {
	for _, f := range l {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

func TestPrintFiles(t *testing.T) {
	m, err := parse(t, "Box.STL", solid("", 1, 2, 3))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Parts) != 1 || m.Parts[0].Name != "Box" || m.Unit != "" || len(m.Units) == 0 || fact(m.Facts, "Surface") != "Closed" || len(m.Missing) != 0 {
		t.Errorf("%+v", m)
	}
	if m, err = parse(t, "two.stl", solid("a", 1, 2, 3)+solid("", 1, 1, 1)); err != nil || len(m.Parts) != 2 || m.Parts[0].Name != "a" || m.Parts[1].Name != "" || fact(m.Facts, "Surface") != "All sound" {
		t.Errorf("%v, %+v", err, m)
	}
	if m, err = parse(t, "a.3mf", plateFile(t, "")); err != nil {
		t.Fatal(err)
	}
	if len(m.Parts) != 3 || m.Unit != "mm" || m.Note != "" || m.Parts[1].Name != "Peg" || fact(m.Parts[1].Facts, "In") != "Holder" || m.Parts[0].Color.A != 0 || len(m.Parts[1].Colors) != len(m.Parts[1].Points) {
		t.Errorf("%+v", m)
	}
	if !slices.Equal(m.Missing, []string{"Leg: support for printing, not shown", "1 object that is not on the build plate"}) {
		t.Errorf("%q", m.Missing)
	}
	if m, err = parse(t, "a.3mf", plateFile(t, `unit="inch" requiredextensions="x" xmlns:x="http://example.com/x"`)); err != nil || m.Note == "" || !slices.Contains(m.Missing, "What the extension http://example.com/x adds") || fact(m.Facts, "Unit") != "inch in the file" {
		t.Errorf("%v, %+v", err, m)
	}
}

// TestPrintNotes: what may be another shape than it is meant to be says so.
func TestPrintNotes(t *testing.T) {
	const slice = `xmlns:s="http://schemas.microsoft.com/3dmanufacturing/slice/2015/07" `
	open := strings.Replace(grid(1, 1, 1, ""), `<triangle v1="0" v2="2" v3="3"/>`, "", 1)
	for name, x := range map[string][4]string{ // attributes of the model and of the object, the note, what is missing
		"plain":       {"", "", "", ""},
		"slices":      {slice, `s:slicestackid="1"`, "in layers", "Layers for the printer"},
		"coarse":      {slice, `s:slicestackid="1" s:meshresolution="lowres"`, "coarse or altered", "Layers for the printer"},
		"recommended": {slice + `recommendedextensions="s"`, "", "", "What the recommended extension http://schemas.microsoft.com/3dmanufacturing/slice/2015/07"},
		"odd type":    {"", `name="Arm" type="tool"`, "", "Arm: it may be no part: the file uses an unknown word for it. It shows"},
		"no colour":   {"", `pid="4" pindex="0"`, "", "Some colours"},
	} {
		m, err := parse(t, "a.3mf", threeMF(t, x[0], `<object id="1" `+x[1]+`>`+grid(1, 1, 1, "")+`</object>`, `<item objectid="1"/>`))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if (m.Note == "") != (x[2] == "") || !strings.Contains(m.Note, x[2]) || (len(m.Missing) == 0) != (x[3] == "") || !strings.Contains(strings.Join(m.Missing, "; "), x[3]) {
			t.Errorf("%s: %q, %q", name, m.Note, m.Missing)
		}
	}
	// A surface may be open.
	m, err := parse(t, "a.3mf", threeMF(t, "", `<object id="1">`+grid(1, 1, 1, "")+`</object><object id="2" type="surface" partnumber="A-7">`+open+`</object>`, `<item objectid="1"/><item objectid="2"/>`))
	if err != nil || fact(m.Facts, "Surface") != "All sound" || fact(m.Parts[1].Facts, "Surface") != "Open at 3 edges" || fact(m.Parts[1].Facts, "Part number") != "A-7" {
		t.Errorf("%v, %+v", err, m)
	}
}

// TestPrintSamples makes pictures of the files that MESH_SAMPLES lists.
func TestPrintSamples(t *testing.T) {
	list, out := filepath.SplitList(os.Getenv("MESH_SAMPLES")), os.Getenv("MESH_SHOTS")
	if len(list) == 0 || out == "" {
		t.Skip("MESH_SAMPLES lists no files, or MESH_SHOTS names no folder")
	}
	for _, path := range list {
		s := workbench.New(workbench.Options{Name: "tests", Project: filepath.Dir(path), Theme: "light", Sync: true, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(Viewer())}})
		c, err := workbench.NewCapture(s, 1300, 800, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		s.OpenFile(path)
		for range 3 {
			if err := c.Send(nil, nil); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Save(filepath.Join(out, "sample-"+title(path)+".png")); err != nil {
			t.Error(err)
		}
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
}

func TestSurfaces(t *testing.T) {
	good := solid("a", 1, 2, 3)
	facets := strings.SplitAfter(good, "endfacet\n")
	turn := func(s string) string {
		l := strings.SplitAfter(s, "\n")
		for i := range l {
			if strings.HasPrefix(l[i], "outer loop") {
				l[i+1], l[i+2] = l[i+2], l[i+1]
			}
		}
		return strings.Join(l, "")
	}
	for name, x := range map[string][2]string{
		"a box":               {good, "Closed"},
		"a side less":         {strings.Replace(good, facets[5], "", 1), "Open at 3 edges"},
		"a side turned round": {strings.Replace(good, facets[5], turn(facets[5]), 1), "Closed, but faces look opposite ways at 3 edges"},
		"a side twice":        {strings.Replace(good, facets[5], facets[5]+facets[5], 1), "Closed, but faces look opposite ways at 3 edges"},
		"inside out":          {turn(good), "Closed, but inside out"},
	} {
		m, err := parse(t, "a.stl", x[0])
		if err != nil || fact(m.Parts[0].Facts, "Surface") != x[1] || fact(m.Facts, "Surface") != x[1] {
			t.Errorf("%s: %v, %+v", name, err, m.Facts)
		}
	}
	m, err := parse(t, "a.stl", good+strings.Replace(good, facets[5], "", 1))
	if err != nil || fact(m.Facts, "Surface") != "1 of 2 parts are not sound: click one to see why" {
		t.Errorf("%v, %+v", err, m.Facts)
	}
}

func TestPrintReasons(t *testing.T) {
	good := plateFile(t, "")
	for _, x := range [][3]string{
		{"a.stl", "ply", "This is no STL file"},
		{"a.stl", solid("a", 1, 1, 1)[:300], "its end is missing"},
		{"a.stl", "solid a\nendsolid a\n", "no triangles"},
		{"a.stl", strings.Replace(solid("a", 1, 1, 1), "endloop", "endlop", 1), "This file is damaged: line"},
		{"a.3mf", solid("a", 1, 1, 1), "This is no 3MF file"},
		{"a.3mf", good[:len(good)/2], "its end is missing"},
		{"a.3mf", threeMF(t, "", "", ""), "nothing on its build plate"},
		{"a.3mf", threeMF(t, "", `<object id="1" type="support">`+grid(1, 1, 1, "")+`</object>`, `<item objectid="1"/>`), "only supports"},
		{"a.3mf", threeMF(t, "", `<object id="1" name="Odd"/>`, `<item objectid="1"/>`), "None of its objects can be shown. Odd: it has no shape"},
		{"a.3mf", threeMF(t, `unit="ell"`, "", ""), "This file is damaged"},
	} {
		if _, err := parse(t, x[0], x[1]); err == nil || !strings.Contains(err.Error(), x[2]) {
			t.Errorf("%.40q: %v, want %q", x[1], err, x[2])
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	for name, data := range map[string]string{"a.stl": solid("a", 1, 1, 1), "a.3mf": good} {
		if _, err := read(ctx, name, []byte(data), func(string) {}); !errors.Is(err, context.Canceled) {
			t.Errorf("%s stopped: %v", name, err)
		}
	}
}

// TestPrintViewer opens both kinds in a window.
func TestPrintViewer(t *testing.T) {
	dir := t.TempDir()
	open := solid("Block", 40, 30, 20)
	open = open[:strings.LastIndex(open, "facet normal")] + "endsolid\n"
	for name, data := range map[string]string{"holder.3mf": plateFile(t, `requiredextensions="x" xmlns:x="http://example.com/x"`), "block.stl": open} {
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
	show := func(file, picture, theme string, want ...string) {
		t.Helper()
		s.SetTheme(theme)
		s.OpenFile(filepath.Join(dir, file))
		for range 2 {
			if err := c.Send(nil, nil); err != nil {
				t.Fatal(err)
			}
		}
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
	show("holder.3mf", "mesh-3mf-dark", "dark", "Size 80 x 50 x 21 mm", "Triangles 36", "Hide Plate", "Hide Peg", "Surface All sound", "Leg: support for printing, not shown")
	show("holder.3mf", "mesh-3mf-light", "light")
	show("block.stl", "mesh-stl-dark", "dark", "Size 40 x 30 x 20", "Triangles 11", "Hide Block", "Surface Open at 3 edges", "Unit The file names no unit")
	show("block.stl", "mesh-stl-light", "light")
	press := func(name string) {
		t.Helper()
		var find func(n *ui.AccessNode) *ui.AccessNode
		find = func(n *ui.AccessNode) *ui.AccessNode {
			if n.Name == name {
				return n
			}
			for _, x := range n.Children {
				if hit := find(x); hit != nil {
					return hit
				}
			}
			return nil
		}
		n := find(c.UI().AccessTree())
		if n == nil {
			t.Fatalf("there is no %q", name)
		}
		x, y := n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2
		if err := c.Send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}, {Kind: app.MouseDown, Button: 1, X: x, Y: y}, {Kind: app.MouseUp, Button: 1, X: x, Y: y}}, nil); err != nil {
			t.Fatal(err)
		}
	}
	press("The numbers are in")
	show("block.stl", "mesh-stl-inch", "light", "Size 40 x 30 x 20 in")
}
