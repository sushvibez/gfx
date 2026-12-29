package threemf

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const rels = `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
	`<Relationship Target="/3D/3dmodel.model" Id="r0" Type="http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"/></Relationships>`

// packed is a package with these files, name and contents in turn.
func packed(t testing.TB, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		w, err := z.Create(files[i])
		if err == nil {
			_, err = io.WriteString(w, files[i+1])
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func with(t testing.TB, model string, more ...string) []byte {
	return packed(t, append([]string{"_rels/.rels", rels, "3D/3dmodel.model", model}, more...)...)
}

const head = `<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
	`<model unit="millimeter" xmlns="http://schemas.microsoft.com/3dmanufacturing/core/2015/02" xmlns:p="http://schemas.microsoft.com/3dmanufacturing/production/2015/06" xmlns:m="http://schemas.microsoft.com/3dmanufacturing/material/2015/02">`

// wedge is the mesh of a tetrahedron with the volume 1; more are the attributes
// of its triangles.
func wedge(more ...string) string {
	var b strings.Builder
	b.WriteString(`<mesh><vertices><vertex x="0" y="0" z="0"/><vertex x="3" y="0" z="0"/><vertex x="0" y="2" z="0"/><vertex x="0" y="0" z="1"/></vertices><triangles>`)
	for i, f := range [4][3]int{{0, 2, 1}, {0, 1, 3}, {1, 2, 3}, {2, 0, 3}} {
		s := ""
		if i < len(more) {
			s = more[i]
		}
		fmt.Fprintf(&b, `<triangle v1="%d" v2="%d" v3="%d" %s/>`, f[0], f[1], f[2], s)
	}
	b.WriteString(`</triangles></mesh>`)
	return b.String()
}

func whole(resources, build string) string {
	return head + "<resources>" + resources + "</resources><build>" + build + "</build></model>"
}

func read(data []byte) (*Model, error) { return Read(context.Background(), data, 1000) }

func must(t *testing.T, data []byte) *Model {
	t.Helper()
	m, err := read(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// size is a part's volume and its box.
func size(m *Model, p *Part) (v float64, lo, hi [3]float64) {
	for k := range 3 {
		lo[k], hi[k] = math.Inf(1), math.Inf(-1)
	}
	for _, q := range p.Points {
		for k := range 3 {
			lo[k], hi[k] = min(lo[k], m.Origin[k]+float64(q[k])), max(hi[k], m.Origin[k]+float64(q[k]))
		}
	}
	for _, t := range p.Triangles {
		a, b, c := p.Points[t[0]], p.Points[t[1]], p.Points[t[2]]
		v += float64(a[0]*(b[1]*c[2]-b[2]*c[1])+a[1]*(b[2]*c[0]-b[0]*c[2])+a[2]*(b[0]*c[1]-b[1]*c[0])) / 6
	}
	return v, lo, hi
}

func at(t *testing.T, m *Model, i int, volume float64, lo, hi [3]float64) {
	t.Helper()
	v, a, b := size(m, &m.Parts[i])
	off := math.Abs(v - volume)
	for k := range 3 {
		off = max(off, math.Abs(a[k]-lo[k]), math.Abs(b[k]-hi[k]))
	}
	if off > 1e-4 {
		t.Errorf("part %d %q: volume %g from %v to %v, want %g from %v to %v", i, m.Parts[i].Name, v, a, b, volume, lo, hi)
	}
}

func TestPlaces(t *testing.T) {
	m := must(t, with(t, whole(
		`<object id="1" name="Wedge">`+wedge()+`</object>`+
			`<object id="2" name="Pair"><components><component objectid="1"/><component objectid="1" transform="0 1 0 -1 0 0 0 0 1 10 0 0"/></components></object>`+
			`<object id="3" name="Top"><components><component objectid="2" transform="1 0 0 0 1 0 0 0 1 0 0 5"/></components></object>`+
			`<object id="9" name="Spare">`+wedge()+`</object>`,
		`<item objectid="3" transform="2 0 0 0 2 0 0 0 2 100 0 0"/><item objectid="1" transform="1 0 0 0 -1 0 0 0 1 0 0 0"/>`)))
	if len(m.Parts) != 3 || m.Unplaced != 1 || m.Left != 0 || m.Unit != "millimeter" {
		t.Fatalf("%+v", m)
	}
	// By hand: the second one turns by 90 degrees, x to y and y to -x, moves by
	// 10, then up by 5, then doubles, then moves by 100.
	at(t, m, 0, 8, [3]float64{100, 0, 10}, [3]float64{106, 4, 12})
	at(t, m, 1, 8, [3]float64{116, 0, 10}, [3]float64{120, 6, 12})
	at(t, m, 2, 1, [3]float64{0, -2, 0}, [3]float64{3, 0, 1}) // mirrored, and still outward
	if p := m.Parts[1]; p.Name != "Wedge" || !slices.Equal(p.In, []string{"Top", "Pair"}) {
		t.Errorf("%q in %q", p.Name, p.In)
	}
}

func TestUnits(t *testing.T) {
	for unit, mm := range map[string]float64{"micron": 0.001, "millimeter": 1, "centimeter": 10, "inch": 25.4, "foot": 304.8, "meter": 1000} {
		m := must(t, with(t, strings.Replace(whole(`<object id="1">`+wedge()+`</object>`, `<item objectid="1" transform="1 0 0 0 1 0 0 0 1 1 0 0"/>`), "millimeter", unit, 1)))
		_, lo, hi := size(m, &m.Parts[0])
		if m.Unit != unit || math.Abs(lo[0]-mm) > 1e-4*mm || math.Abs(hi[0]-4*mm) > 1e-4*mm {
			t.Errorf("%s: x from %g to %g", unit, lo[0], hi[0])
		}
	}
	if m := must(t, with(t, strings.Replace(whole(`<object id="1">`+wedge()+`</object>`, `<item objectid="1"/>`), ` unit="millimeter"`, "", 1))); m.Unit != "millimeter" {
		t.Errorf("without a unit it is %q", m.Unit)
	}
}

func TestColours(t *testing.T) {
	const groups = `<basematerials id="5"><base name="a" displaycolor="#FF0000"/><base name="b" displaycolor="#00FF0080"/></basematerials>` +
		`<m:colorgroup id="6"><m:color color="#0000FF"/><m:color color="#10203080"/></m:colorgroup><m:texture2dgroup id="7" texid="1"><m:tex2coord u="0" v="0"/></m:texture2dgroup>` +
		`<m:multiproperties id="8" pids="5 6"><m:multi pindices="0 0"/></m:multiproperties>`
	object := func(attrs string, tris ...string) string {
		return whole(groups+`<object id="1" `+attrs+`>`+wedge(tris...)+`</object>`, `<item objectid="1"/>`)
	}
	red, green, blue, dark := [3]uint8{255, 0, 0}, [3]uint8{0, 255, 0}, [3]uint8{0, 0, 255}, [3]uint8{16, 32, 48}
	for name, x := range map[string]struct {
		model string
		one   *[3]uint8
		each  [][3][3]uint8 // of the triangles' corners
		says  string
	}{
		"none":                    {object(""), nil, nil, ""},
		"of the object":           {object(`pid="5" pindex="0"`), &red, nil, ""},
		"transparent":             {object(`pid="5" pindex="1"`), &green, nil, "transparent"},
		"all triangles the same":  {object(`pid="5" pindex="0"`, `pid="6" p1="0"`, `pid="6" p1="0"`, `pid="6" p1="0"`, `pid="6" p1="0"`), &blue, nil, ""},
		"of some triangles":       {object(`pid="5" pindex="0"`, `pid="6" p1="1"`, `p1="0"`), nil, [][3][3]uint8{{dark, dark, dark}, {red, red, red}, {red, red, red}, {red, red, red}}, ""},
		"of corners":              {object("", `pid="6" p1="0" p2="1" p3="0"`), nil, [][3][3]uint8{{blue, dark, blue}, {Plain, Plain, Plain}, {Plain, Plain, Plain}, {Plain, Plain, Plain}}, ""},
		"a picture":               {object(`pid="7" pindex="0"`), nil, nil, "textures"},
		"a mixture":               {object(`pid="8" pindex="0"`), nil, nil, "mixed"},
		"one that is not there":   {object(`pid="5" pindex="77"`), nil, nil, "lost"},
		"a group that is missing": {object(`pid="55" pindex="0"`), nil, nil, "lost"},
		"two groups of a number":  {strings.Replace(object(`pid="6" pindex="0"`), `id="5"`, `id="6"`, 1), nil, nil, "lost"},
		"two of three corners":    {object(`pid="6" pindex="0"`, `p1="1" p2="0"`), nil, [][3][3]uint8{{dark, dark, dark}, {blue, blue, blue}}, ""},
		"not the first corner":    {object(`pid="6" pindex="0"`, `pid="5" p2="0" p3="1"`), &blue, nil, ""},
		"a gradient of materials": {object(`pid="6" pindex="0"`, `pid="5" p1="0" p2="1" p3="1"`), nil, [][3][3]uint8{{red, red, red}, {blue, blue, blue}}, ""},
		"with components":         {whole(groups+`<object id="1">`+wedge()+`</object><object id="2" pid="5" pindex="0"><components><component objectid="1"/></components></object>`, `<item objectid="2"/>`), nil, nil, ""},
	} {
		m := must(t, with(t, x.model))
		p := &m.Parts[0]
		says := ""
		for s, on := range map[string]bool{"transparent": m.Transparent, "textures": m.Textures, "mixed": m.Mixed, "lost": m.Lost} {
			if on {
				says += s
			}
		}
		if (p.Color == nil) != (x.one == nil) || p.Color != nil && *p.Color != *x.one || (p.Colors == nil) != (x.each == nil) || says != x.says {
			t.Errorf("%s: %v, %v, says %q", name, p.Color, p.Colors, says)
			continue
		}
		for i, c := range x.each {
			for k := range 3 {
				if got := p.Colors[p.Triangles[i][k]]; got != c[k] {
					t.Errorf("%s: corner %d of triangle %d is %v, want %v", name, k, i, got, c[k])
				}
			}
		}
		at(t, m, 0, 1, [3]float64{}, [3]float64{3, 2, 1})
	}
}

// TestProduction: objects in other parts of the package.
func TestProduction(t *testing.T) {
	other := whole(`<object id="1" name="Inner">`+wedge()+`</object><object id="2"><components><component objectid="1"/></components></object>`, "")
	main := func(path string) string {
		return whole(`<object id="1" name="Outer"><components><component p:path="`+path+`" objectid="2" transform="1 0 0 0 1 0 0 0 1 7 0 0"/></components></object>`,
			`<item objectid="1"/><item p:path="`+path+`" objectid="1"/>`)
	}
	m := must(t, with(t, main("/3D/Objects/a b.model"), "3D/Objects/A b.model", other))
	if len(m.Parts) != 2 || m.Left != 0 || m.Parts[0].Name != "Inner" || !slices.Equal(m.Parts[0].In, []string{"Outer"}) {
		t.Fatalf("%+v", m)
	}
	at(t, m, 0, 1, [3]float64{7, 0, 0}, [3]float64{10, 2, 1})
	at(t, m, 1, 1, [3]float64{}, [3]float64{3, 2, 1})
	for name, x := range map[string]struct {
		path, name, file, why string
	}{
		"missing":          {"/3D/none.model", "3D/a.model", other, "not in the package"},
		"outside":          {"/../../../etc/passwd", "3D/a.model", other, "not in the package"},
		"in another unit":  {"/3D/a.model", "3D/a.model", strings.Replace(other, "millimeter", "inch", 1), "in a part of the package that is in inch"},
		"damaged":          {"/3D/a.model", "3D/a.model", other[:len(other)-40], "unexpected EOF"},
		"something else":   {"/3D/a.model", "3D/a.model", "<html/>", "no 3MF model"},
		"the model itself": {"/3D/3dmodel.model", "3D/a.model", other, "object 2 is not in the file"},
	} {
		m, err := read(with(t, main(x.path), x.name, x.file))
		if err != nil || len(m.Broken) == 0 || !strings.Contains(strings.Join(m.Broken, "; "), x.why) {
			t.Errorf("%s: %v, %+v", name, err, m)
		}
	}
	// The format has names with %20 in the ZIP file, too.
	if m := must(t, with(t, main("/3D/a%20b.model"), "3D/a%20b.model", other)); len(m.Parts) != 2 {
		t.Errorf("%+v", m)
	}
	// What another file builds does not count, and only the main one may refer
	// to other files.
	far := strings.Replace(strings.Replace(other, "<build>", `<build><item objectid="1"/>`, 1), `<component `, `<component p:path="/3D/b.model" `, 1)
	if m := must(t, with(t, main("/3D/a.model"), "3D/a.model", far, "3D/b.model", other)); len(m.Parts) != 1 || m.Left != 1 || !strings.Contains(m.Broken[0], "only the main model") {
		t.Errorf("%+v", m)
	}
	// Two parts of one name: programs differ in which they take.
	if m, err := read(with(t, main("/3D/a.model"), "3D/a.model", other, "3d/A.model", other)); err != nil || len(m.Parts) != 0 || m.Left != 2 {
		t.Errorf("twice the same name: %v, %+v", err, m)
	}
}

// TestHidden: what helps to print is named and is no part.
func TestHidden(t *testing.T) {
	m := must(t, with(t, whole(
		`<object id="1" name="Part">`+wedge()+`</object><object id="2" name="Leg" type="support">`+wedge()+`</object><object id="3" name="Block" type="other">`+wedge()+`</object>`+
			`<object id="4" name="Shell" type="surface">`+wedge()+`</object><object id="5" type="solidsupport" name="Raft"><components><component objectid="1"/></components></object>`,
		`<item objectid="1"/><item objectid="2"/><item objectid="3"/><item objectid="4"/><item objectid="5"/>`)))
	// The type of an object with components says nothing: theirs count.
	if len(m.Parts) != 3 || m.Parts[0].Surface || !m.Parts[1].Surface || m.Parts[2].In[0] != "Raft" || m.Helps != 2 || !slices.Equal(m.Hidden, []Hidden{{"Leg", Support}, {"Block", Other}}) {
		t.Errorf("%+v", m)
	}

	// Pieces in one mesh, told apart in a file beside the model.
	two := strings.Replace(strings.Replace(wedge(), `</vertices>`, `<vertex x="9" y="0" z="0"/><vertex x="12" y="0" z="0"/><vertex x="9" y="2" z="0"/><vertex x="9" y="0" z="1"/></vertices>`, 1),
		`</triangles>`, `<triangle v1="4" v2="6" v3="5"/><triangle v1="4" v2="5" v3="7"/><triangle v1="5" v2="6" v3="7"/><triangle v1="6" v2="4" v3="7"/></triangles>`, 1)
	model := whole(`<object id="1" name="Both">`+two+`</object>`, `<item objectid="1"/>`)
	config := func(last int) string {
		return fmt.Sprintf(`<config><object id="1"><metadata type="object" key="name" value="Both"/><volume firstid="0" lastid="3"><metadata type="volume" key="name" value="Body"/><metadata type="volume" key="volume_type" value="ModelPart"/></volume>`+
			`<volume firstid="4" lastid="%d"><metadata type="volume" key="name" value="Denser"/><metadata type="volume" key="volume_type" value="ParameterModifier"/></volume></object></config>`, last)
	}
	m = must(t, with(t, model, "Metadata/Slic3r_PE_model.config", config(7)))
	if len(m.Parts) != 2 || len(m.Hidden) != 0 || m.Parts[0].Name != "Body" || m.Parts[0].Role != "" || m.Parts[1].Name != "Denser" || m.Parts[1].Role != Modifier {
		t.Fatalf("%+v", m)
	}
	at(t, m, 0, 1, [3]float64{}, [3]float64{3, 2, 1})
	at(t, m, 1, 1, [3]float64{9, 0, 0}, [3]float64{12, 2, 1})
	m = must(t, with(t, model, "Metadata/Slic3r_PE_model.config", strings.Replace(config(7), "ParameterModifier", "SomethingNew", 1)))
	if len(m.Parts) != 2 || m.Parts[1].Role != Unclear {
		t.Errorf("%+v", m)
	}
	for _, last := range []int{6, 8, 2} { // it does not fit the mesh, so it is not believed
		m = must(t, with(t, model, "Metadata/Slic3r_PE_model.config", config(last)))
		if len(m.Parts) != 1 || len(m.Hidden) != 0 {
			t.Fatalf("up to %d: %+v", last, m)
		}
		at(t, m, 0, 2, [3]float64{}, [3]float64{12, 2, 1})
	}

	// Components, told apart in the same way.
	model = whole(`<object id="1">`+wedge()+`</object><object id="2">`+wedge()+`</object><object id="3" name="All"><components><component objectid="1"/><component objectid="2"/></components></object>`, `<item objectid="3"/>`)
	m = must(t, with(t, model, "Metadata/model_settings.config", `<config><object id="3"><metadata key="name" value="All"/><part id="1" subtype="normal_part"><metadata key="name" value="Lid"/></part><part id="2" subtype="negative_part"><metadata key="name" value="Slot"/></part></object></config>`))
	if len(m.Parts) != 2 || len(m.Hidden) != 0 || m.Parts[0].Name != "Lid" || m.Parts[0].Role != "" || m.Parts[1].Name != "Slot" || m.Parts[1].Role != Negative {
		t.Errorf("%+v", m)
	}
	// Two files with an object 1 each: which of them is no part can't be told.
	const inner = "3D/a.model"
	m = must(t, with(t, whole(`<object id="1">`+wedge()+`</object><object id="3"><components><component objectid="1"/><component objectid="1" p:path="/3D/a.model"/></components></object>`, `<item objectid="3"/>`),
		inner, whole(`<object id="1">`+wedge()+`</object>`, ""), "Metadata/model_settings.config", `<config><object id="3"><part id="1" subtype="negative_part"/></object></config>`))
	if len(m.Parts) != 2 || m.Parts[0].Role != "" || m.Parts[1].Role != "" {
		t.Errorf("%+v", m)
	}
	m = must(t, with(t, model, "Metadata/model_settings.config", `<config><object`))
	if len(m.Parts) != 2 || m.Left != 1 || !strings.Contains(m.Broken[0], "settings") {
		t.Errorf("%+v", m)
	}
}

func TestSaid(t *testing.T) {
	model := whole(`<object id="1">`+wedge()+`</object>`, `<item objectid="1"/>`)
	said := func(old, new string) *Model { return must(t, with(t, strings.Replace(model, old, new, 1))) }
	const more = ` xmlns:b="http://schemas.microsoft.com/3dmanufacturing/beamlattice/2017/02" xmlns:s="http://schemas.microsoft.com/3dmanufacturing/slice/2015/07" xmlns:x="http://example.com/x"`
	if m := said(` xmlns:p`, more+` requiredextensions="p b x y" recommendedextensions="s m" xmlns:p`); !slices.Equal(m.Required, []string{nsBeams, "http://example.com/x", "y"}) || !slices.Equal(m.Recommended, []string{nsSlice}) || m.Beams {
		t.Errorf("%+v", m)
	}
	const alt = ` xmlns:pa="http://schemas.microsoft.com/3dmanufacturing/production/alternatives/2021/04"`
	if m := said(`<object id="1"`, `<object id="1" pa:modelresolution="lowres"`+alt); !m.StandIns || len(m.Parts) != 1 {
		t.Errorf("%+v", m)
	}
	if m := said(`<object id="1">`, `<object id="1" pa:modelresolution="fullres"`+alt+`>`); m.StandIns {
		t.Errorf("%+v", m)
	}
	if m := said(`<object id="1">`, `<object id="1"`+alt+`><pa:alternatives><pa:alternative objectid="1"/></pa:alternatives>`); !m.StandIns || len(m.Parts) != 1 {
		t.Errorf("%+v", m)
	}
	if m := said(`<object id="1">`, `<object id="1" type="thing" partnumber=" A-7 "><metadatagroup/>`); len(m.Parts) != 1 || m.Parts[0].Role != Unclear || m.Parts[0].Number != "A-7" {
		t.Errorf("%+v", m)
	}
	if m := said(`<item `, `<item printable="0" `); m.Off != 1 || len(m.Parts) != 1 {
		t.Errorf("%+v", m)
	}
	if m := said(`<object id="1"`, `<object id="1" s:meshresolution="lowres" xmlns:s="http://schemas.microsoft.com/3dmanufacturing/slice/2015/07"`); !m.StandIns {
		t.Errorf("%+v", m)
	}
	if m := said(wedge(), `<mesh><vertices/><triangles/><b:beamlattice xmlns:b="http://schemas.microsoft.com/3dmanufacturing/beamlattice/2017/02"/></mesh>`); len(m.Parts) != 0 || m.Left != 1 || !strings.Contains(m.Broken[0], "a lattice of beams") {
		t.Errorf("%+v", m)
	}
	// Blanks around numbers are allowed.
	m := said(`x="3" y="0"`, "x=\" 3 \" y=\"\n0\"")
	at(t, m, 0, 1, [3]float64{}, [3]float64{3, 2, 1})
	m = said(`<item objectid="1"`, "<item objectid=\" 1 \" transform=\"\n 1 0 0  0 1 0 0 0 +1.0e0 .5 0 0 \"")
	at(t, m, 0, 1, [3]float64{0.5, 0, 0}, [3]float64{3.5, 2, 1})
	if m := said("</triangles>", `</triangles><b:beamlattice xmlns:b="http://schemas.microsoft.com/3dmanufacturing/beamlattice/2017/02"><b:beams/></b:beamlattice>`); !m.Beams || len(m.Parts) != 1 {
		t.Errorf("%+v", m)
	}
	if m := said(`<object id="1"`, `<object id="1" s:slicestackid="4" xmlns:s="http://schemas.microsoft.com/3dmanufacturing/slice/2015/07"`); !m.Slices || len(m.Parts) != 1 {
		t.Errorf("%+v", m)
	}
	if m := said(wedge(), `<o:booleanshape xmlns:o="http://schemas.3mf.io/3dmanufacturing/booleanoperations/2023/07" objectid="1"/>`); len(m.Parts) != 0 || !strings.Contains(m.Broken[0], "booleanshape") {
		t.Errorf("%+v", m)
	}
	// Tags of others with the same names are not the format's.
	if m := said("<triangles>", `<triangles><x:triangle xmlns:x="http://example.com/x" v1="0" v2="1" v3="2"/><x:a xmlns:x="http://example.com/x"><triangle v1="0" v2="1" v3="2"/></x:a>`); len(m.Parts[0].Triangles) != 4 {
		t.Errorf("%d triangles", len(m.Parts[0].Triangles))
	}
	if m := said(`<triangle v1="0" v2="2" v3="1" />`, `<triangle v1="0" v2="2" v3="4" /><triangle v1="0" v2="0" v3="1"/><triangle v1="0" v2="-2" v3="1"/>`); m.Skipped != 2 || len(m.Parts[0].Triangles) != 3 {
		t.Errorf("%+v", m)
	}
	if m := said(`x="3"`, `x="inf"`); m.Skipped != 3 {
		t.Errorf("%+v", m)
	}
}

func TestReasons(t *testing.T) {
	object := `<object id="1">` + wedge() + `</object>`
	good := whole(object, `<item objectid="1"/>`)
	data := with(t, good)
	wrong := stored(t, "_rels/.rels", rels, "3D/3dmodel.model", good)
	wrong[bytes.Index(wrong, []byte(`y="2"`))+3] = '5' // the check sum is that of the 2
	keys := strings.Replace(rels, "</Relationships>", `<Relationship Target="/Secure/keystore.xml" Id="r1" Type="http://schemas.microsoft.com/3dmanufacturing/2019/04/keystore"/></Relationships>`, 1)
	for name, x := range map[string]struct {
		data []byte
		want string
	}{
		"nothing":            {nil, ErrNot.Error()},
		"text":               {[]byte("solid a"), ErrNot.Error()},
		"cut":                {data[:len(data)-60], ErrCut.Error()},
		"cut early":          {data[:len(data)/2], ErrCut.Error()},
		"another package":    {packed(t, "word/document.xml", "<a/>"), ErrNot.Error()},
		"no model named":     {packed(t, "_rels/.rels", strings.Replace(rels, "3dmodel\"/>", "other\"/>", 1)), ErrNot.Error()},
		"no model":           {packed(t, "_rels/.rels", rels), "3dmodel.model: it is not in the package"},
		"encrypted":          {packed(t, "_rels/.rels", keys, "3D/3dmodel.model", "?", "Secure/keystore.xml", `<keystore><resourcedatagroup><resourcedata path="/3D/3dmodel.model"/></resourcedatagroup></keystore>`), ErrLocked.Error()},
		"no XML":             {with(t, "hello"), "nothing in it"},
		"an odd unit":        {with(t, strings.Replace(good, "millimeter", "ell", 1)), `unit "ell"`},
		"another namespace":  {with(t, strings.Replace(good, "core/2015/02", "core/2099/02", 1)), "no 3MF model"},
		"nothing built":      {with(t, whole(object, "")), ErrEmpty.Error()},
		"two of a number":    {with(t, whole(object+object, `<item objectid="1"/>`)), "two objects have the number 1"},
		"entities":           {with(t, `<!DOCTYPE a [<!ENTITY b "bbbb"><!ENTITY c "&b;&b;">]>`+good[strings.Index(good, "<model"):]), "document type"},
		"an unknown entity":  {with(t, strings.Replace(good, `id="1"`, `id="&c;"`, 1)), "invalid character entity"},
		"tags in each other": {with(t, strings.Replace(good, "<resources>", "<resources>"+strings.Repeat("<a>", 70), 1)), "nested too deep"},
		"another encoding":   {with(t, strings.Replace(good, "UTF-8", "UTF-16", 1)), "encoding"},
		"a wrong check sum":  {wrong, "checksum"},
		"two main models":    {packed(t, "_rels/.rels", strings.Replace(rels, "</Relationships>", `<Relationship Target="/3D/b.model" Id="r1" Type="`+relModel+`"/></Relationships>`, 1), "3D/3dmodel.model", good, "3D/b.model", good), "two main models"},
		"a model outside":    {packed(t, "_rels/.rels", strings.Replace(rels, "<Relationship ", `<Relationship TargetMode="External" `, 1), "3D/3dmodel.model", good), ErrNot.Error()},
	} {
		if m, err := read(x.data); err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: %v, want %q; %+v", name, err, x.want, m)
		}
	}
	for name, x := range map[string]struct{ resources, build, want string }{
		"no object":        {object, `<item objectid="7"/>`, "object 7 is not in the file"},
		"no number":        {object, `<item/>`, "does not say which object"},
		"a bad place":      {object, `<item objectid="1" transform="1 0 0"/>`, "not 12 numbers"},
		"a place of words": {object, `<item objectid="1" transform="1 0 0 0 1 0 0 0 1 a b c"/>`, "can't be read"},
		"flat":             {object, `<item objectid="1" transform="1 0 0 0 1 0 0 0 0 0 0 0"/>`, "flat"},
		"empty":            {`<object id="1"/>`, `<item objectid="1"/>`, "no shape"},
		"an empty mesh":    {`<object id="1"><mesh/></object>`, `<item objectid="1"/>`, "no triangles"},
		"mesh and more":    {`<object id="2">` + wedge() + `</object><object id="1">` + wedge() + `<components><component objectid="2"/></components></object>`, `<item objectid="1"/>`, "a mesh and components"},
		"in itself":        {`<object id="1"><components><component objectid="2"/></components></object><object id="2"><components><component objectid="1"/></components></object>`, `<item objectid="1"/>`, "contains itself"},
	} {
		if m, err := read(with(t, whole(x.resources, x.build))); err != nil || len(m.Parts) != 0 || m.Left != 1 || !strings.Contains(m.Broken[0], x.want) {
			t.Errorf("%s: %v, %+v", name, err, m)
		}
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if _, err := Read(ctx, data, 1000); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// TestLarge: small files that would become large ones end soon, and take little.
func TestLarge(t *testing.T) {
	object := `<object id="1">` + wedge() + `</object>`
	doubled := object
	for i := range 40 {
		doubled += fmt.Sprintf(`<object id="%d"><components><component objectid="%d"/><component objectid="%d"/></components></object>`, i+2, i+1, i+1)
	}
	chain := object
	for i := range 100 {
		chain += fmt.Sprintf(`<object id="%d"><components><component objectid="%d"/></components></object>`, i+2, i+1)
	}
	empty := strings.Replace(doubled, wedge(), "<mesh/>", 1)
	many := make([]string, 0, 2*maxEntries+2)
	for i := range maxEntries + 1 {
		many = append(many, fmt.Sprint(i), "")
	}
	for name, x := range map[string]struct {
		data func() []byte
		want string // in Broken, or empty for ErrLarge
	}{
		"doubled forty times":         {func() []byte { return with(t, whole(doubled, `<item objectid="41"/>`)) }, ""},
		"nothing doubled forty times": {func() []byte { return with(t, whole(empty, `<item objectid="41"/>`)) }, ""},
		"a hundred levels":            {func() []byte { return with(t, whole(chain, `<item objectid="101"/>`)) }, "nested too deep"},
		"a gigabyte of blanks":        {func() []byte { return bomb(t, head+"<metadata>", " ", maxText+maxText/8) }, ""},
		"many tags":                   {func() []byte { return bomb(t, head, "<a/>", 1<<27) }, ""},
		"many triangles": {func() []byte {
			return bomb(t, head+`<resources><object id="1"><mesh><triangles>`, `<triangle v1="1" v2="2" v3="3"/>`, 1<<28)
		}, ""},
		"many points": {func() []byte {
			return bomb(t, head+`<resources><object id="1"><mesh><vertices>`, `<vertex x="1" y="2" z="3"/>`, 1<<28)
		}, ""},
		"many files": {func() []byte { return packed(t, many...) }, ""},
	} {
		data := x.data()
		begin := time.Now()
		m, err := read(data)
		took := time.Since(begin)
		if x.want == "" && !errors.Is(err, ErrLarge) || x.want != "" && (err != nil || !strings.Contains(m.Broken[0], x.want)) {
			t.Errorf("%s: %v, %+v", name, err, m)
		}
		t.Logf("%s: %d bytes, %v", name, len(data), took)
	}
}

// bomb is a file whose model goes on with the same for so many bytes.
func bomb(t testing.TB, begin, more string, size int) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, err := z.Create("_rels/.rels")
	if err == nil {
		_, err = io.WriteString(w, rels)
	}
	if err == nil {
		w, err = z.Create("3D/3dmodel.model")
	}
	if err == nil {
		_, err = io.WriteString(w, begin)
	}
	block := []byte(strings.Repeat(more, 1<<20/len(more)))
	for i := 0; i < size && err == nil; i += len(block) {
		_, err = w.Write(block)
	}
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func check(m *Model) error {
	for i := range m.Parts {
		p := &m.Parts[i]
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

// stored is a package that is not compressed, so that damage reaches the model.
func stored(t testing.TB, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		w, err := z.CreateHeader(&zip.FileHeader{Name: files[i], Method: zip.Store})
		if err == nil {
			_, err = io.WriteString(w, files[i+1])
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestSamples reads the files below THREEMF_SAMPLES, a copy of the 3MF
// Consortium's 3mf-samples, and says what is in them.
func TestSamples(t *testing.T) {
	root := os.Getenv("THREEMF_SAMPLES")
	if root == "" {
		t.Skip("THREEMF_SAMPLES names no folder")
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".3mf" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		m, err := Read(context.Background(), data, 1<<22)
		if err != nil {
			t.Logf("%s: REFUSED %v", d.Name(), err)
			if !strings.HasPrefix(d.Name(), "MUSTFAIL") {
				t.Errorf("%s: %v", d.Name(), err)
			}
			return nil
		}
		if err := check(m); err != nil {
			t.Errorf("%s: %v", d.Name(), err)
		}
		tris, volume, lo, hi := 0, 0.0, [3]float64{}, [3]float64{}
		for i := range m.Parts {
			v, a, b := size(m, &m.Parts[i])
			for k := range 3 {
				if i == 0 || a[k] < lo[k] {
					lo[k] = a[k]
				}
				if i == 0 || b[k] > hi[k] {
					hi[k] = b[k]
				}
			}
			tris, volume = tris+len(m.Parts[i].Triangles), volume+v
		}
		said := *m
		said.Parts = nil
		t.Logf("%s: %d parts, %d triangles, volume %.4f, %.4f to %.4f; %+v", d.Name(), len(m.Parts), tris, volume, lo, hi, said)
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}

func rich() string {
	return whole(`<basematerials id="5"><base name="a" displaycolor="#FF0000"/></basematerials><m:colorgroup id="6"><m:color color="#0000FF"/></m:colorgroup>`+
		`<object id="1" name="W" pid="5" pindex="0">`+wedge(`pid="6" p1="0"`)+`</object><object id="2"><components><component objectid="1"/><component p:path="/3D/3dmodel.model" objectid="1" transform="0 1 0 -1 0 0 0 0 1 10 0 0"/></components></object>`,
		`<item objectid="2"/><item objectid="1" transform="1 0 0 0 1 0 0 0 1 0 0 9"/>`)
}

func TestDamaged(t *testing.T) {
	good := rich()
	config := `<config><object id="1"><volume firstid="0" lastid="1"/><volume firstid="2" lastid="3"><metadata key="volume_type" value="ParameterModifier"/></volume></object></config>`
	r := rand.New(rand.NewPCG(3, 4))
	digits := []byte("0123456789-. \"<>/en")
	shown, whole := 0, stored(t, "_rels/.rels", rels, "3D/3dmodel.model", good, "Metadata/Slic3r_PE_model.config", config)
	for i := range 6000 {
		var data []byte
		if i%3 == 0 { // the package itself
			data = slices.Clone(whole)
			for range 1 + r.IntN(4) {
				data[r.IntN(len(data))] = byte(r.IntN(256))
			}
			if r.IntN(5) == 0 {
				data = data[:r.IntN(len(data))]
			}
		} else { // what is in it, with the right check sums
			s, c := []byte(good), []byte(config)
			for range 1 + r.IntN(3) {
				s[len(head)+r.IntN(len(s)-len(head))] = digits[r.IntN(len(digits))]
				c[r.IntN(len(c))] = digits[r.IntN(len(digits))]
			}
			data = stored(t, "_rels/.rels", rels, "3D/3dmodel.model", string(s), "Metadata/Slic3r_PE_model.config", string(c))
		}
		if m, err := read(data); err == nil {
			shown++
			if err := check(m); err != nil {
				t.Fatalf("%v: %q", err, data)
			}
		}
	}
	t.Logf("%d of 6000 still read", shown)
}

func FuzzRead(f *testing.F) {
	f.Add(stored(f, "_rels/.rels", rels, "3D/3dmodel.model", rich()))
	f.Add(with(f, rich()))
	f.Fuzz(func(t *testing.T, data []byte) {
		if m, err := Read(context.Background(), data, 10000); err == nil {
			if err := check(m); err != nil {
				t.Error(err)
			}
		}
	})
}

// FuzzModel changes the model within a sound package.
func FuzzModel(f *testing.F) {
	f.Add(rich(), "")
	f.Add(rich(), `<config><object id="1"><volume firstid="0" lastid="1"/><volume firstid="2" lastid="3"/></object></config>`)
	f.Fuzz(func(t *testing.T, model, config string) {
		if m, err := Read(context.Background(), stored(t, "_rels/.rels", rels, "3D/3dmodel.model", model, "Metadata/Slic3r_PE_model.config", config), 10000); err == nil {
			if err := check(m); err != nil {
				t.Error(err)
			}
		}
	})
}

// BenchmarkRead is of 500,000 triangles, 20 MB of text.
func BenchmarkRead(b *testing.B) {
	var s strings.Builder
	s.WriteString(head + `<resources><object id="1"><mesh><vertices>`)
	const n = 500
	for i := range n {
		for j := range n {
			fmt.Fprintf(&s, `<vertex x="%.6f" y="%.6f" z="%.6f"/>`, float64(i)/7, float64(j)/7, math.Sin(float64(i*j)))
		}
	}
	s.WriteString(`</vertices><triangles>`)
	for i := range n - 1 {
		for j := range n - 1 {
			k := i*n + j
			fmt.Fprintf(&s, `<triangle v1="%d" v2="%d" v3="%d"/><triangle v1="%d" v2="%d" v3="%d"/>`, k, k+n, k+n+1, k, k+n+1, k+1)
		}
	}
	s.WriteString(`</triangles></mesh></object></resources><build><item objectid="1"/></build></model>`)
	data := with(b, s.String())
	b.SetBytes(int64(s.Len()))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Read(context.Background(), data, 1<<22); err != nil {
			b.Fatal(err)
		}
	}
}
