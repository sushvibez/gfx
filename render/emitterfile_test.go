package render

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render/particles"
)

// The emitter resource (roadmap G3-30): the file a designer edits, what
// it refuses, and what a cook makes of it. None of this needs a GPU.

// fileSparks is an emitter with every field set to something that is not
// its zero.
func fileSparks() particles.EmitterParams {
	return particles.EmitterParams{
		Seed: 7, Capacity: 4096, Tick: 1.0 / 120, Rate: 900, Burst: 12,
		Pos: [3]float32{0, 0.15, 6}, Extent: [3]float32{0.3, 0.01, 0.3}, Dir: [3]float32{0.1, 1, -0.2}, Cone: 0.35,
		Speed: [2]float32{3, 6}, Life: [2]float32{1, 2.5},
		Gravity: [3]float32{0, -9.8, 0}, Wind: [3]float32{1.5, 0, -0.25}, Drag: 0.4,
		HasGround: true, Ground: 0.03, Bounce: 0.45,
		Kind: particles.Glow, Size: [2]float32{0.025, 0.012}, Emit: [2]float32{3, 1},
		Color:    [2][4]float32{{1, 0.75, 0.35, 1}, {1, 0.25, 0.05, 0.1}},
		Additive: true,
		BoundsLo: [3]float32{-4, 0, 2}, BoundsHi: [3]float32{4, 4, 10},
	}
}

const fileSparksText = `{
  "version": 1,
  "seed": 7,
  "capacity": 4096,
  "tick": 0.008333334,
  "rate": 900,
  "burst": 12,
  "pos": [0,0.15,6],
  "extent": [0.3,0.01,0.3],
  "dir": [0.1,1,-0.2],
  "cone": 0.35,
  "speed": [3,6],
  "life": [1,2.5],
  "gravity": [0,-9.8,0],
  "wind": [1.5,0,-0.25],
  "drag": 0.4,
  "hasGround": true,
  "ground": 0.03,
  "bounce": 0.45,
  "kind": "glow",
  "size": [0.025,0.012],
  "color": [[1,0.75,0.35,1],[1,0.25,0.05,0.1]],
  "emit": [3,1],
  "additive": true,
  "boundsLo": [-4,0,2],
  "boundsHi": [4,4,10]
}
`

// The file is the text above, field for field, and reading it back gives
// the description to the bit; so does a file with its fields in another
// order, spaced otherwise, and a file that leaves fields out has them
// zero.
func TestEmitterFileRoundTrip(t *testing.T) {
	p := fileSparks()
	text, err := EncodeEmitter(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(text) != fileSparksText {
		t.Fatalf("the file is\n%s\nwant\n%s", text, fileSparksText)
	}
	got, err := DecodeEmitter(text)
	if err != nil || got != p {
		t.Fatalf("read back %+v (%v), want %+v", got, err, p)
	}
	// Every field of EmitterParams is in the file: a description with
	// every field set differs from the zero one in each, so a field the
	// file dropped would come back zero and fail the comparison above;
	// and the count is the type's.
	if n := strings.Count(string(text), "\n") - 3; n != 24 || len(emitterFields) != 24 {
		t.Fatalf("%d fields in the file, %d in the table; EmitterParams has 24", n, len(emitterFields))
	}
	for _, k := range []particles.Kind{particles.Puff, particles.Chip, particles.Glow} {
		q := p
		q.Kind = k
		b, err := EncodeEmitter(q)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := DecodeEmitter(b); err != nil || got.Kind != k {
			t.Fatalf("kind %d read back as %d (%v)", k, got.Kind, err)
		}
	}

	other := []byte(` {"boundsHi":[4, 4, 10],   "rate" : 9e2, "version":1,
		"boundsLo":[-4,0,2], "kind":"glow"}`)
	sparse, err := DecodeEmitter(other)
	want := particles.EmitterParams{Rate: 900, Kind: particles.Glow, BoundsLo: p.BoundsLo, BoundsHi: p.BoundsHi}
	if err != nil || sparse != want {
		t.Fatalf("the sparse file read as %+v (%v), want %+v", sparse, err, want)
	}
	if sparse.Slots() != particles.EmitterDefaultCapacity || sparse.TickSeconds() != 1.0/60 {
		t.Fatalf("a capacity and a tick left out are %d slots and %v s, want the defaults", sparse.Slots(), sparse.TickSeconds())
	}
}

// What a file is refused for, each with the field's name in the message,
// and nothing of the description returned.
func TestEmitterFileRefuses(t *testing.T) {
	// with is the full file with one line replaced or added.
	with := func(field, value string) string {
		lines := strings.Split(fileSparksText, "\n")
		for i, l := range lines {
			if strings.HasPrefix(l, `  "`+field+`":`) {
				lines[i] = `  "` + field + `": ` + value + `,`
				if i == len(lines)-3 {
					lines[i] = strings.TrimSuffix(lines[i], ",")
				}
				return strings.Join(lines, "\n")
			}
		}
		return strings.Replace(fileSparksText, "{\n", "{\n  \""+field+"\": "+value+",\n", 1)
	}
	if _, err := DecodeEmitter([]byte(with("rate", "450"))); err != nil {
		t.Fatalf("the helper's own file: %v", err)
	}
	cases := []struct{ name, text, want string }{
		{"unknown field", with("rat", "900"), `unknown field "rat"`},
		{"negative rate", with("rate", "-1"), "rate -1 is negative"},
		{"inverted bounds", with("boundsLo", "[-4,5,2]"), "the bounds are inverted: boundsLo [-4 5 2] is over boundsHi [4 4 10] on y"},
		{"bounds that do not fit a float", with("boundsHi", "[4,1e39,10]"), "boundsHi: 1e39 is too large for a float32 (at most 3.4028235e+38)"},
		{"a rate that does not fit a float", with("rate", "1e40"), "rate: 1e40 is too large for a float32 (at most 3.4028235e+38)"},
		{"a ground that does not fit a float", with("ground", "-1e40"), "ground: -1e40 is too large for a float32"},
		{"a null in the bounds", with("boundsLo", "[null,0,2]"), "boundsLo: null where number 1 of 3 is wanted"},
		{"a null in a life", with("life", "[1,null]"), "life: null where number 2 of 2 is wanted"},
		{"a null in a colour", with("color", "[[1,null,0.35,1],[1,0.25,0.05,0.1]]"), "color: null where number 2 of 4 is wanted"},
		{"a null for a colour", with("color", "[null,[1,0.25,0.05,0.1]]"), "color: null, want a list of numbers"},
		{"a seed over 32 bits", with("seed", "4294967296"), "seed: 4294967296 is not a whole number this field can hold"},
		{"a file over the size", with("note", `"`+strings.Repeat("a", EmitterFileMaxBytes)+`"`), "bytes of text (an emitter file is at most 65536)"},
		{"capacity over the limit", with("capacity", "1048577"), "capacity 1048577 is over the most an emitter can have, 1048576"},
		{"negative capacity", with("capacity", "-1"), "capacity -1 is negative"},
		{"capacity not whole", with("capacity", "40.5"), "capacity: 40.5 is not a whole number this field can hold"},
		{"bounds of two numbers", with("boundsLo", "[-4,0]"), "boundsLo: 2 numbers, want 3"},
		{"bounds of four numbers", with("boundsHi", "[4,4,10,1]"), "boundsHi: 4 numbers, want 3"},
		{"one colour", with("color", "[[1,1,1,1]]"), "color: 1 colours, want 2"},
		{"a colour of three", with("color", "[[1,1,1],[1,1,1,1]]"), "color: 3 numbers, want 4"},
		{"rate in quotes", with("rate", `"900"`), "rate: string, want a number"},
		{"null rate", with("rate", "null"), "rate: null"},
		{"rate twice", strings.Replace(fileSparksText, `"rate": 900,`, `"rate": 900, "rate": 450,`, 1), "rate is there twice"},
		{"unknown kind", with("kind", `"spark"`), `kind: "spark" is not a kind of particle (puff, chip, glow)`},
		{"kind by number", with("kind", "2"), "kind: number, want a word in quotes"},
		{"no version", strings.Replace(fileSparksText, "  \"version\": 1,\n", "", 1), "no version"},
		{"a later version", with("version", "2"), "version 2 (this build reads 1)"},
		{"negative life", with("life", "[-1,2]"), "life [-1 2] is negative"},
		{"negative tick", with("tick", "-0.01"), "tick -0.01 is negative"},
		{"not an object", `[1, 2]`, "not a JSON object"},
		{"empty", ``, "not a JSON object"},
		{"cut short", fileSparksText[:200], "render: emitter:"},
		{"text after", fileSparksText + "{}", "text after the object"},
	}
	for _, c := range cases {
		p, err := DecodeEmitter([]byte(c.text))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "render: emitter: ") {
			t.Errorf("%s: error %v, want one that says %q", c.name, err, c.want)
		}
		if p != (particles.EmitterParams{}) {
			t.Errorf("%s: a refused file gave %+v", c.name, p)
		}
	}

	// The size is the text's, not the space round it; and a number nearer
	// zero than a float32 holds is zero, not refused.
	padded := strings.Repeat(" \r\n\t", EmitterFileMaxBytes) + with("rate", "1e-50") + strings.Repeat("\n", EmitterFileMaxBytes)
	if p, err := DecodeEmitter([]byte(padded)); err != nil || p.Rate != 0 || p.Seed != fileSparks().Seed {
		t.Errorf("a file in %d bytes of space with a rate of 1e-50: rate %v, %v", len(padded), p.Rate, err)
	}
	text := func(s string) int { return len(strings.TrimSpace(s)) }
	atLimit := with("pos", "[0,0,0"+strings.Repeat(" ", EmitterFileMaxBytes-text(with("pos", "[0,0,0]")))+"]")
	if _, err := DecodeEmitter([]byte(atLimit)); err != nil || text(atLimit) != EmitterFileMaxBytes {
		t.Errorf("a file of %d bytes of text: %v", text(atLimit), err)
	}
	over := strings.Replace(atLimit, "[0,0,0 ", "[0,0,0  ", 1)
	if _, err := DecodeEmitter([]byte(over)); err == nil || text(over) != EmitterFileMaxBytes+1 {
		t.Errorf("a file of %d bytes of text was taken (%v)", text(over), err)
	}

	// What JSON cannot say and a program can: not a number, infinite.
	inf := float32(math.Inf(1))
	nan := float32(math.NaN())
	for name, change := range map[string]func(p *particles.EmitterParams){
		"rate":     func(p *particles.EmitterParams) { p.Rate = nan },
		"boundsHi": func(p *particles.EmitterParams) { p.BoundsHi[2] = inf },
		"boundsLo": func(p *particles.EmitterParams) { p.BoundsLo[0] = -inf },
		"color":    func(p *particles.EmitterParams) { p.Color[1][3] = nan },
		"gravity":  func(p *particles.EmitterParams) { p.Gravity[1] = inf },
	} {
		p := fileSparks()
		change(&p)
		err := ValidateEmitter(p)
		if err == nil || !strings.Contains(err.Error(), name+" ") || !strings.Contains(err.Error(), "is not finite") {
			t.Errorf("a %s that is not finite: %v", name, err)
		}
		if b, err := EncodeEmitter(p); err == nil || b != nil {
			t.Errorf("a %s that is not finite was written: %q", name, b)
		}
	}
	p := fileSparks()
	p.Kind = 3
	if err := ValidateEmitter(p); err == nil || !strings.Contains(err.Error(), "kind 3 is not a kind of particle") {
		t.Errorf("kind 3: %v", err)
	}
	// The limits themselves pass: the most slots, a flat box, no box.
	p = fileSparks()
	p.Capacity = EmitterMaxCapacity
	p.BoundsLo[1] = p.BoundsHi[1]
	if err := ValidateEmitter(p); err != nil {
		t.Errorf("the most slots and a flat box: %v", err)
	}
	p.BoundsLo, p.BoundsHi = [3]float32{}, [3]float32{}
	if err := ValidateEmitter(p); err != nil {
		t.Errorf("no box: %v", err)
	}
}

// cookEmitters cooks a source tree with the emitter cooker in front of
// the built-in ones.
func cookEmitters(t *testing.T, src, out string, full bool) (*content.Manifest, content.Report, error) {
	t.Helper()
	return content.CookReport(src, out, content.Options{Profile: "desktop", NoMetaWrite: true, Full: full,
		Cookers: append([]content.Cooker{EmitterCooker{}}, content.DefaultCookers()...)})
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The cooker in content's pipeline: the emitter gets the ID of its path,
// kind "emitter" and one output that reads back as the description; two
// clean cooks give the same bytes, and so does a source that says the
// same in another layout; an unchanged source is reused by the next cook
// and a changed one is cooked again, alone, into other bytes; a source
// that would not load fails the cook by name and leaves the last good
// output; the output is in a package's file list and loads from the
// package by its ID.
func TestEmitterCooker(t *testing.T) {
	src := t.TempDir()
	const rel = "fx/sparks.emitter.json"
	writeFile(t, filepath.Join(src, rel), fileSparksText)
	writeFile(t, filepath.Join(src, "level.json"), `{"emitter": "fx/sparks.emitter.json"}`)

	out := t.TempDir()
	m, rep, err := cookEmitters(t, src, out, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Cooked) != 2 || len(m.Entries) != 2 {
		t.Fatalf("cooked %v of %d entries, want the emitter and the level", rep.Cooked, len(m.Entries))
	}
	id := content.PathID(rel)
	e := m.Find(id)
	if e == nil || e.Kind != EmitterKind || e.Cooker != "emitter@1" || e.Source != rel ||
		len(e.Outputs) != 1 || e.Outputs[0].Path != id.String()+"/"+EmitterOutput {
		t.Fatalf("the emitter's entry: %+v", e)
	}
	if lv := m.Find(content.PathID("level.json")); lv == nil || lv.Kind != "data" {
		t.Fatalf("the level beside it: %+v", lv)
	}
	cooked, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(e.Outputs[0].Path)))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeEmitter(cooked); err != nil || got != fileSparks() {
		t.Fatalf("the cooked file reads as %+v (%v)", got, err)
	}
	if bytes.Equal(cooked, []byte(fileSparksText)) || bytes.ContainsAny(cooked[:len(cooked)-1], " \n") {
		t.Fatalf("the cooked file is not the form without spacing: %q", cooked)
	}

	// A second clean cook, elsewhere: the same bytes and the same manifest.
	out2 := t.TempDir()
	m2, _, err := cookEmitters(t, src, out2, true)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(filepath.Join(out2, filepath.FromSlash(e.Outputs[0].Path)))
	if !bytes.Equal(again, cooked) || !bytes.Equal(m2.Encode(), m.Encode()) {
		t.Fatalf("a second clean cook differs: %q, then %q", cooked, again)
	}

	// Nothing changed: reused.
	if _, rep, err = cookEmitters(t, src, out, false); err != nil || len(rep.Cooked) != 0 || len(rep.Reused) != 2 {
		t.Fatalf("an unchanged tree: cooked %v, reused %v (%v)", rep.Cooked, rep.Reused, err)
	}
	// The same description laid out otherwise: the source's hash changed,
	// so it is cooked again, into the same bytes.
	p := fileSparks()
	compact, err := encodeEmitter(p, "{", ":", ",", "}")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, rel), "\n\t"+string(compact)+"\n")
	m3, rep, err := cookEmitters(t, src, out, false)
	if err != nil || strings.Join(rep.Cooked, ",") != rel {
		t.Fatalf("a source laid out otherwise: cooked %v (%v)", rep.Cooked, err)
	}
	if e3 := m3.Find(id); e3.Outputs[0].Hash != e.Outputs[0].Hash || e3.SourceHash == e.SourceHash {
		t.Fatalf("the same description cooked to other bytes: %+v, was %+v", e3, e)
	}

	// A designer's change: the rate and the bounds. The emitter alone is
	// cooked again, its ID kept, its output changed.
	p.Rate, p.BoundsLo, p.BoundsHi = 450, [3]float32{-2, 0, -2}, [3]float32{2, 3, 2}
	edited, err := EncodeEmitter(p)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, rel), string(edited))
	m4, rep, err := cookEmitters(t, src, out, false)
	if err != nil || strings.Join(rep.Cooked, ",") != rel || strings.Join(rep.Reused, ",") != "level.json" {
		t.Fatalf("after the edit: cooked %v, reused %v (%v)", rep.Cooked, rep.Reused, err)
	}
	e4 := m4.Find(id)
	if e4 == nil || e4.Outputs[0].Hash == e.Outputs[0].Hash || e4.Outputs[0].Path != e.Outputs[0].Path {
		t.Fatalf("the edited emitter's entry: %+v, was %+v", e4, e)
	}
	good, _ := os.ReadFile(filepath.Join(out, filepath.FromSlash(e4.Outputs[0].Path)))
	if got, err := DecodeEmitter(good); err != nil || got != p {
		t.Fatalf("the edited emitter cooked as %+v (%v), want %+v", got, err, p)
	}

	// A source that would not load: the cook says which, and the output
	// and the manifest stay as the last good cook wrote them.
	writeFile(t, filepath.Join(src, rel), strings.Replace(string(edited), `"rate": 450`, `"rate": -450`, 1))
	if _, _, err := cookEmitters(t, src, out, false); err == nil || !strings.Contains(err.Error(), rel) || !strings.Contains(err.Error(), "rate -450 is negative") {
		t.Fatalf("a negative rate cooked: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, filepath.FromSlash(e4.Outputs[0].Path))); !bytes.Equal(b, good) {
		t.Fatal("the failed cook changed the output")
	}
	writeFile(t, filepath.Join(src, rel), string(edited))

	// Into a package like the others: data/ is the cook's output; the
	// package lists the emitter's file, verifies, and the pack inside
	// gives the description by ID.
	pkg := t.TempDir()
	writeFile(t, filepath.Join(pkg, "bin", "game"), "an executable")
	if err := os.CopyFS(filepath.Join(pkg, "data"), os.DirFS(out)); err != nil {
		t.Fatal(err)
	}
	info, err := content.WritePackageInfo(pkg, content.PackageInfo{Name: "game", Exe: "bin/game", Content: "data"})
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, f := range info.Files {
		listed = listed || f.Path == "data/"+e4.Outputs[0].Path && f.Hash == e4.Outputs[0].Hash
	}
	if !listed {
		t.Fatalf("the package's files lack the cooked emitter: %+v", info.Files)
	}
	if _, err := content.VerifyPackage(pkg); err != nil {
		t.Fatal(err)
	}
	pack, err := content.OpenPack(filepath.Join(pkg, "data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := pack.Require(id); err != nil {
		t.Fatal(err)
	}
	h, err := pack.Acquire(id, EmitterOutput)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if got, err := DecodeEmitter(h.Data); err != nil || got != p {
		t.Fatalf("from the package: %+v (%v), want %+v", got, err, p)
	}
	// A package whose emitter was changed after the cook does not verify.
	writeFile(t, filepath.Join(pkg, "data", filepath.FromSlash(e4.Outputs[0].Path)), string(cooked))
	if _, err := content.VerifyPackage(pkg); err == nil || !strings.Contains(err.Error(), EmitterOutput) {
		t.Fatalf("a package with another emitter in it verified: %v", err)
	}
}

// The cooker takes files named *.emitter.json and no others, so the data
// cooker behind it still takes the level.
func TestEmitterCookerMatch(t *testing.T) {
	for rel, want := range map[string]bool{
		"fx/sparks.emitter.json": true, "Sparks.Emitter.JSON": true,
		"level.json": false, "emitter.json": false, "fx/sparks.emitter.json.meta": false, "fx/emitter.json.txt": false,
	} {
		if got := (EmitterCooker{}).Match(rel); got != want {
			t.Errorf("Match(%q) = %v", rel, got)
		}
	}
}
