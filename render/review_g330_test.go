package render

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render/particles"
)

// Reviewer's tests for roadmap G3-30, round 1: the emitter file's decoder
// against hostile input, the one form it writes, the table that names the
// fields, and what a description ValidateEmitter passes costs the code
// that runs it. None needs a GPU.

// rvDecode decodes with a panic turned into an error, so that a table can
// go on and say which input it was.
func rvDecode(b []byte) (p particles.EmitterParams, err error, panicked any) {
	defer func() {
		if r := recover(); r != nil {
			panicked = r
		}
	}()
	p, err = DecodeEmitter(b)
	return p, err, nil
}

// rvWith is fileSparksText with one field's line replaced.
func rvWith(field, value string) string {
	lines := strings.Split(fileSparksText, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, `  "`+field+`":`) {
			comma := ","
			if i == len(lines)-3 {
				comma = ""
			}
			lines[i] = `  "` + field + `": ` + value + comma
			return strings.Join(lines, "\n")
		}
	}
	panic("no field " + field)
}

// TestReviewG330FieldTable: the table that names the file's fields is
// EmitterParams, field for field: the same count, the same order, each
// name the Go field's in lower camel case, each accessor that field. (The
// implementer's guard is a literal 24 and a fixture with every field set
// by hand: a field added to EmitterParams and to neither would be dropped
// by every save without a test failing. This one fails.)
func TestReviewG330FieldTable(t *testing.T) {
	var p particles.EmitterParams
	v := reflect.ValueOf(&p).Elem()
	if v.NumField() != len(emitterFields) {
		t.Fatalf("EmitterParams has %d fields, the file's table %d: a save would drop the others", v.NumField(), len(emitterFields))
	}
	for i := range emitterFields {
		f := &emitterFields[i]
		name := []rune(v.Type().Field(i).Name)
		name[0] = unicode.ToLower(name[0])
		if string(name) != f.name {
			t.Errorf("field %d of EmitterParams is %s, of the file %q", i, v.Type().Field(i).Name, f.name)
		}
		if got, want := reflect.ValueOf(f.at(&p)).Pointer(), v.Field(i).Addr().Pointer(); got != want {
			t.Errorf("%s: the table's accessor is not EmitterParams.%s", f.name, v.Type().Field(i).Name)
		}
	}
}

// TestReviewG330HostileTable: every one of these is refused with an error
// of the package's ("render: emitter: …"), returns no description and does
// not panic.
func TestReviewG330HostileTable(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }
	cases := []struct{ name, text string }{
		{"a byte order mark", "\xef\xbb\xbf" + fileSparksText},
		{"a UTF-16 file", "\xff\xfe{\x00}\x00"},
		{"only spaces", " \n\t "},
		{"null", "null"},
		{"a number", "1"},
		{"a string", `"version"`},
		{"an unclosed object", `{"version": 1`},
		{"an unclosed object after a comma", `{"version": 1,`},
		{"a trailing comma", `{"version": 1,}`},
		{"a comment", "{\"version\": 1 // one\n}"},
		{"a second object", `{"version": 1}{"version": 1}`},
		{"a letter after", fileSparksText + "x"},
		{"a NUL after", fileSparksText + "\x00"},
		{"a key that is no string", `{1: 2, "version": 1}`},
		{"version as text", rvWith("version", `"1"`)},
		{"version one point five", rvWith("version", `1.5`)},
		{"version zero", rvWith("version", `0`)},
		{"version negative", rvWith("version", `-1`)},
		{"version huge", rvWith("version", `99999999999999999999`)},
		{"version true", rvWith("version", `true`)},
		{"version twice", strings.Replace(fileSparksText, `"version": 1,`, `"version": 1, "version": 1,`, 1)},
		{"rate twice, once by an escape", strings.Replace(fileSparksText, `"rate": 900,`, `"rate": 900, "r\u0061te": 450,`, 1)},
		{"Rate with a capital", strings.Replace(fileSparksText, `"rate"`, `"Rate"`, 1)},
		{"NaN", rvWith("rate", "NaN")},
		{"Infinity", rvWith("rate", "Infinity")},
		{"-Infinity", rvWith("rate", "-Infinity")},
		{"a hex number", rvWith("rate", "0x10")},
		{"a comma decimal", rvWith("rate", "1,5")},
		{"1e40", rvWith("rate", "1e40")},
		{"-1e40", rvWith("ground", "-1e40")},
		{"1e400", rvWith("rate", "1e400")},
		{"rate true", rvWith("rate", "true")},
		{"rate a list", rvWith("rate", "[900]")},
		{"rate an object", rvWith("rate", `{"v": 900}`)},
		{"capacity zero point five", rvWith("capacity", "0.5")},
		{"capacity over an int", rvWith("capacity", "9223372036854775808")},
		{"capacity a million and a half", rvWith("capacity", "1500000")},
		{"seed negative", rvWith("seed", "-1")},
		{"seed over 32 bits", rvWith("seed", "4294967296")},
		{"seed a fraction", rvWith("seed", "1.5")},
		{"burst negative", rvWith("burst", "-3")},
		{"hasGround a number", rvWith("hasGround", "1")},
		{"hasGround a word", rvWith("hasGround", `"true"`)},
		{"additive null", rvWith("additive", "null")},
		{"kind empty", rvWith("kind", `""`)},
		{"kind in capitals", rvWith("kind", `"GLOW"`)},
		{"kind null", rvWith("kind", "null")},
		{"bounds a number", rvWith("boundsLo", "-4")},
		{"bounds an object", rvWith("boundsLo", `{"x": -4, "y": 0, "z": 2}`)},
		{"bounds empty", rvWith("boundsHi", "[]")},
		{"bounds of words", rvWith("boundsHi", `["4","4","10"]`)},
		{"bounds nested", rvWith("boundsHi", "[[4,4,10]]")},
		{"bounds inverted on z", rvWith("boundsHi", "[4,4,1]")},
		{"bounds with a null in them", rvWith("boundsLo", "[null,0,2]")},
		{"a colour with a null in it", rvWith("color", "[[1,null,0.35,1],[1,0.25,0.05,0.1]]")},
		{"a colour that is null", rvWith("color", "[null,[1,0.25,0.05,0.1]]")},
		{"life with a null in it", rvWith("life", "[null,2.5]")},
		{"colour flat", rvWith("color", "[1,0.75,0.35,1,1,0.25,0.05,0.1]")},
		{"three colours", rvWith("color", "[[1,0.75,0.35,1],[1,0.25,0.05,0.1],[0,0,0,0]]")},
		{"no colours", rvWith("color", "[]")},
		{"a negative second life", rvWith("life", "[1,-2.5]")},
		{"a negative first size", rvWith("size", "[-0.025,0.012]")},
		{"a negative second emission", rvWith("emit", "[3,-1]")},
		{"bounds inverted on x", rvWith("boundsLo", "[5,0,2]")},
		{"negative size", rvWith("size", "[0.025,-0.012]")},
		{"negative emission", rvWith("emit", "[-3,1]")},
		{"negative cone", rvWith("cone", "-0.35")},
		{"negative drag", rvWith("drag", "-0.4")},
		{"negative bounce", rvWith("bounce", "-0.45")},
		{"negative burst", rvWith("burst", "-12")},
		{"a value nested ten thousand deep", rvWith("pos", deep(10001))},
		{"a value nested a million deep", rvWith("pos", deep(1000000))},
		{"an unknown field nested a million deep", strings.Replace(fileSparksText, "{\n", "{\n  \"x\": "+deep(1000000)+",\n", 1)},
		{"objects a hundred thousand deep", strings.Repeat(`{"version":`, 100000) + "1" + strings.Repeat("}", 100000)},
	}
	for _, c := range cases {
		start := time.Now()
		p, err, panicked := rvDecode([]byte(c.text))
		switch {
		case panicked != nil:
			t.Errorf("%s: DecodeEmitter panicked: %v", c.name, panicked)
		case err == nil:
			t.Errorf("%s: taken, as %+v", c.name, p)
		case !strings.HasPrefix(err.Error(), "render: emitter: "):
			t.Errorf("%s: the error is not the package's: %v", c.name, err)
		case p != (particles.EmitterParams{}):
			t.Errorf("%s: refused, yet a description came back: %+v", c.name, p)
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: %v to refuse", c.name, d)
		}
	}
	// What is taken, to have it said: CRLF line ends, a file with nothing
	// but its version, a number below the smallest float32 (which is zero).
	for name, text := range map[string]string{
		"CRLF":               strings.ReplaceAll(fileSparksText, "\n", "\r\n"),
		"the version alone":  `{"version": 1}`,
		"a rate of 1e-60":    rvWith("rate", "1e-60"),
		"a tick of 1e-46":    rvWith("tick", "1e-46"),
		"an exponent's rate": rvWith("rate", "9E+2"),
	} {
		p, err, panicked := rvDecode([]byte(text))
		if panicked != nil || err != nil {
			t.Errorf("%s: refused: %v %v", name, err, panicked)
			continue
		}
		t.Logf("%s: taken (rate %v, tick %v)", name, p.Rate, p.Tick)
	}
}

// TestReviewG330LargeInput: a 16 MB file is refused or taken in time and
// memory that follow its size: an unknown field with a 16 MB string, a
// vector of four million numbers, 16 MB of spaces round a good file, and
// a million unknown fields.
func TestReviewG330LargeInput(t *testing.T) {
	const size = 16 << 20
	many := func() string {
		var b strings.Builder
		b.WriteString(`{"version": 1`)
		for i := 0; b.Len() < size; i++ {
			fmt.Fprintf(&b, `,"f%d":0`, i)
		}
		b.WriteString("}")
		return b.String()
	}
	for _, c := range []struct {
		name, text string
		ok         bool
	}{
		{"an unknown field of 16 MB", strings.Replace(fileSparksText, "{\n", "{\n  \"note\": \""+strings.Repeat("a", size)+"\",\n", 1), false},
		{"a vector of four million numbers", rvWith("pos", "["+strings.Repeat("0,", size/4)+"0]"), false},
		{"16 MB of spaces", strings.Repeat(" ", size/2) + fileSparksText + strings.Repeat("\n", size/2), true},
		{"a million unknown fields", many(), false},
	} {
		data := []byte(c.text)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		start := time.Now()
		_, err, panicked := rvDecode(data)
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		alloc := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s (%d MB): %v, %d MB allocated, err %.80v", c.name, len(data)>>20, took.Round(time.Millisecond), alloc>>20, err)
		if panicked != nil || (err == nil) != c.ok {
			t.Errorf("%s: err %v, panic %v", c.name, err, panicked)
		}
		if took > 20*time.Second {
			t.Errorf("%s: %v", c.name, took)
		}
		if alloc > 64*uint64(len(data)) {
			t.Errorf("%s: %d MB allocated for %d MB of input", c.name, alloc>>20, len(data)>>20)
		}
	}
}

// TestReviewG330EncodeRefuses: EncodeEmitter writes nothing for a
// description ValidateEmitter refuses, whatever the fault (the
// implementer's test tries the faults JSON itself cannot write, NaN and
// infinity; a kind out of range would index past the table of words).
func TestReviewG330EncodeRefuses(t *testing.T) {
	for name, change := range map[string]func(p *particles.EmitterParams){
		"a negative rate":     func(p *particles.EmitterParams) { p.Rate = -1 },
		"bounds inside out":   func(p *particles.EmitterParams) { p.BoundsLo[2] = 11 },
		"too many slots":      func(p *particles.EmitterParams) { p.Capacity = EmitterMaxCapacity + 1 },
		"a kind out of range": func(p *particles.EmitterParams) { p.Kind = 3 },
		"the last kind":       func(p *particles.EmitterParams) { p.Kind = 255 },
		"a negative burst":    func(p *particles.EmitterParams) { p.Burst = -1 },
	} {
		p := fileSparks()
		change(&p)
		var b []byte
		var err error
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: EncodeEmitter panicked: %v", name, r)
				}
			}()
			b, err = EncodeEmitter(p)
		}()
		if err == nil || b != nil {
			t.Errorf("%s was written: %q (%v)", name, b, err)
		}
	}
}

// rvBitsEqual compares two descriptions bit for bit (== takes -0 for 0).
func rvBitsEqual(a, b particles.EmitterParams) bool {
	for i := range emitterFields {
		x, y := emitterFields[i].at(&a), emitterFields[i].at(&b)
		var fx, fy []float32
		switch v := x.(type) {
		case *float32:
			fx, fy = []float32{*v}, []float32{*y.(*float32)}
		case *[2]float32:
			fx, fy = v[:], y.(*[2]float32)[:]
		case *[3]float32:
			fx, fy = v[:], y.(*[3]float32)[:]
		case *[2][4]float32:
			w := y.(*[2][4]float32)
			fx, fy = append(v[0][:4:4], v[1][:]...), append(w[0][:4:4], w[1][:]...)
		default:
			if !reflect.DeepEqual(x, y) {
				return false
			}
		}
		for k := range fx {
			if math.Float32bits(fx[k]) != math.Float32bits(fy[k]) {
				return false
			}
		}
	}
	return true
}

// rvRandomValid is a description ValidateEmitter passes whose numbers are
// random bit patterns: denormals, the largest values, negative zeros.
func rvRandomValid(r *rand.Rand) particles.EmitterParams {
	f := func() float32 {
		for {
			v := math.Float32frombits(r.Uint32())
			if !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) {
				return v
			}
		}
	}
	pos := func() float32 { return float32(math.Abs(float64(f()))) }
	var p particles.EmitterParams
	p.Seed = r.Uint32()
	p.Capacity = r.Intn(4097)
	p.Tick, p.Rate, p.Cone, p.Drag, p.Bounce = pos(), pos(), pos(), pos(), pos()
	p.Burst = int(r.Int63())
	p.Ground = f()
	p.HasGround, p.Additive = r.Intn(2) == 0, r.Intn(2) == 0
	p.Kind = particles.Kind(r.Intn(3))
	for a := 0; a < 3; a++ {
		p.Pos[a], p.Extent[a], p.Dir[a], p.Gravity[a], p.Wind[a] = f(), f(), f(), f(), f()
		lo, hi := f(), f()
		p.BoundsLo[a], p.BoundsHi[a] = min(lo, hi), max(lo, hi)
	}
	for k := 0; k < 2; k++ {
		p.Speed[k], p.Life[k], p.Size[k], p.Emit[k] = f(), pos(), pos(), pos()
		for c := 0; c < 4; c++ {
			p.Color[k][c] = f()
		}
	}
	return p
}

// TestReviewG330OneFormToTheBit: what EncodeEmitter writes reads back to
// the bit, encodes again to the same bytes, and cooks to bytes that read
// back to the bit and cook again to themselves: for the values a float
// format gets wrong first (0.1, 1e-7, -0, the smallest and the largest
// float32, an integer past 2^24) and for 3000 descriptions of random bits.
func TestReviewG330OneFormToTheBit(t *testing.T) {
	check := func(name string, p particles.EmitterParams) {
		t.Helper()
		if err := ValidateEmitter(p); err != nil {
			t.Fatalf("%s: the test's own description: %v", name, err)
		}
		text, err := EncodeEmitter(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := DecodeEmitter(text)
		if err != nil || !rvBitsEqual(got, p) {
			t.Fatalf("%s: read back %+v (%v), want %+v\n%s", name, got, err, p, text)
		}
		if again, _ := EncodeEmitter(got); !bytes.Equal(again, text) {
			t.Fatalf("%s: encoded twice differs:\n%s\n%s", name, text, again)
		}
		out, err := EmitterCooker{}.Cook(content.Asset{Source: "x.emitter.json", Data: text})
		if err != nil || len(out) != 1 {
			t.Fatalf("%s: cook: %v", name, err)
		}
		cooked := out[EmitterOutput]
		if got, err := DecodeEmitter(cooked); err != nil || !rvBitsEqual(got, p) {
			t.Fatalf("%s: the cooked file reads back %+v (%v)", name, got, err)
		}
		if out2, err := (EmitterCooker{}).Cook(content.Asset{Source: "x.emitter.json", Data: cooked}); err != nil || !bytes.Equal(out2[EmitterOutput], cooked) {
			t.Fatalf("%s: the cooked file cooks to other bytes (%v)", name, err)
		}
	}
	p := fileSparks()
	negZero := float32(math.Copysign(0, -1))
	p.Rate, p.Drag, p.Ground, p.Cone = 0.1, 1e-7, negZero, math.SmallestNonzeroFloat32
	p.Pos = [3]float32{16777216, 16777218, -math.MaxFloat32}
	p.BoundsLo, p.BoundsHi = [3]float32{-math.MaxFloat32, negZero, negZero}, [3]float32{math.MaxFloat32, 0, negZero}
	p.Size = [2]float32{negZero, 1e21}
	p.Burst, p.Seed = math.MaxInt64, math.MaxUint32
	check("the special values", p)
	text, _ := EncodeEmitter(p)
	for _, want := range []string{`"rate": 0.1,`, `"drag": 1e-7,`, `"ground": -0,`, `"burst": 9223372036854775807,`, `"seed": 4294967295,`} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the special values are written without %s:\n%s", want, text)
		}
	}
	r := rand.New(rand.NewSource(330))
	for i := 0; i < 3000; i++ {
		check(fmt.Sprintf("random %d", i), rvRandomValid(r))
	}
}

// TestReviewG330RandomDamage: forty thousand damaged copies of a good
// file (bytes flipped, cut, doubled, lines swapped and repeated, pieces of
// other JSON put in). None panics; one that is taken passes
// ValidateEmitter, encodes, and reads back to the bit.
func TestReviewG330RandomDamage(t *testing.T) {
	r := rand.New(rand.NewSource(20261224))
	base := []byte(fileSparksText)
	lines := strings.SplitAfter(fileSparksText, "\n")
	bits := []string{"null", "[", "]", "{", "}", ",", ":", `"`, "-", "1e39", "1e-50", "true", "0", `\u0000`, "\xff", "9999999999999999999999", "[null]", `""`, "NaN", ".", "e", " "}
	taken, refused := 0, 0
	deadline := time.Now().Add(60 * time.Second)
	for i := 0; i < 40000; i++ {
		if time.Now().After(deadline) {
			t.Fatalf("%d copies in a minute", i)
		}
		b := append([]byte(nil), base...)
		for n := 1 + r.Intn(3); n > 0; n-- {
			at := r.Intn(len(b) + 1)
			switch r.Intn(7) {
			case 0:
				if at < len(b) {
					b[at] ^= 1 << r.Intn(8)
				}
			case 1:
				if at < len(b) {
					b = append(b[:at], b[at+1+r.Intn(min(8, len(b)-at)):]...)
				}
			case 2:
				b = append(b[:at:at], append([]byte(bits[r.Intn(len(bits))]), b[at:]...)...)
			case 3:
				b = b[:at]
			case 4:
				l := lines[1+r.Intn(len(lines)-3)]
				b = append(b[:at:at], append([]byte(l), b[at:]...)...)
			case 5:
				if at < len(b) {
					b[at] = byte(r.Intn(256))
				}
			case 6:
				// A digit changed: most of these stay good files.
				for k := at; k < len(b); k++ {
					if b[k] >= '0' && b[k] <= '9' {
						b[k] = byte('0' + r.Intn(10))
						break
					}
				}
			}
		}
		p, err, panicked := rvDecode(b)
		if panicked != nil {
			t.Fatalf("DecodeEmitter panicked (%v) on\n%q", panicked, b)
		}
		if err != nil {
			refused++
			if p != (particles.EmitterParams{}) || !strings.HasPrefix(err.Error(), "render: emitter: ") {
				t.Fatalf("refused (%v), yet %+v came back, for\n%q", err, p, b)
			}
			continue
		}
		taken++
		if err := ValidateEmitter(p); err != nil {
			t.Fatalf("taken, and ValidateEmitter refuses it (%v):\n%q", err, b)
		}
		text, err := EncodeEmitter(p)
		if err != nil {
			t.Fatalf("taken, and not written again (%v):\n%q", err, b)
		}
		if back, err := DecodeEmitter(text); err != nil || !rvBitsEqual(back, p) {
			t.Fatalf("taken, written and read back as another (%v):\n%q", err, b)
		}
	}
	t.Logf("%d taken, %d refused", taken, refused)
	if taken < 1000 || refused < 10000 {
		t.Errorf("the damage is one-sided: %d taken, %d refused", taken, refused)
	}
}

// rvWithin runs fn and reports whether it came back within d. A fn that
// does not is left running: the test has failed by then.
func rvWithin(d time.Duration, fn func()) bool {
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// rvExtremes are descriptions ValidateEmitter passes with the largest
// numbers a file can hold, by name.
func rvExtremes() map[string]particles.EmitterParams {
	named := map[string]func(p *particles.EmitterParams){
		"the largest rate":         func(p *particles.EmitterParams) { p.Rate = math.MaxFloat32 },
		"a rate of 1e18":           func(p *particles.EmitterParams) { p.Rate = 1e18 },
		"a rate of 1e21":           func(p *particles.EmitterParams) { p.Rate = 1e21 },
		"a rate of 1e15, 1M slots": func(p *particles.EmitterParams) { p.Rate, p.Capacity = 1e15, EmitterMaxCapacity },
		"the largest burst":        func(p *particles.EmitterParams) { p.Burst = math.MaxInt64 },
		"the largest life":         func(p *particles.EmitterParams) { p.Life = [2]float32{0, math.MaxFloat32} },
		"the largest tick":         func(p *particles.EmitterParams) { p.Tick = math.MaxFloat32 },
		"the smallest tick":        func(p *particles.EmitterParams) { p.Tick = math.SmallestNonzeroFloat32 },
		"one slot, a rate of 1e9":  func(p *particles.EmitterParams) { p.Capacity, p.Rate = 1, 1e9 },
		"largest rate, life, burst": func(p *particles.EmitterParams) {
			p.Rate, p.Life[1], p.Burst = math.MaxFloat32, math.MaxFloat32, math.MaxInt64
		},
		"largest life, 1M slots, a rate of 1e12": func(p *particles.EmitterParams) {
			p.Life, p.Capacity, p.Rate = [2]float32{math.MaxFloat32, math.MaxFloat32}, EmitterMaxCapacity, 1e12
		},
	}
	out := map[string]particles.EmitterParams{}
	for name, change := range named {
		p := fileSparks()
		change(&p)
		out[name] = p
	}
	r := rand.New(rand.NewSource(3301))
	for i := 0; i < 300; i++ {
		out[fmt.Sprintf("random %d", i)] = rvRandomValid(r)
	}
	return out
}

var rvTicks = []uint32{0, 1, 2, 3, 7, 600, 1100, 2210, 2214, 2220, 100000, 1 << 31, math.MaxUint32 - 9}

// rvThroughFile is a description as a file gives it: validated, written
// and read back.
func rvThroughFile(t *testing.T, name string, p particles.EmitterParams) particles.EmitterParams {
	t.Helper()
	text, err := EncodeEmitter(p)
	if err != nil {
		t.Fatalf("%s: the test's own description: %v", name, err)
	}
	if p, err = DecodeEmitter(text); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	p.Capacity = p.Slots()
	return p
}

// TestReviewG330ValidExtremesFrameWork: what a renderer does every frame
// with a description on the GPU path (Emitter3D.simulate and
// prepareEmitters: the sim block, the replaced count of each step, the
// draw block; Stats: the spawn total) comes back at once and without a
// panic for descriptions ValidateEmitter passes, whatever their numbers.
func TestReviewG330ValidExtremesFrameWork(t *testing.T) {
	for name, p := range rvExtremes() {
		p := rvThroughFile(t, name, p)
		for _, tick := range rvTicks {
			var panicked any
			ok := rvWithin(10*time.Second, func() {
				defer func() { panicked = recover() }()
				_ = p.SimBlock(tick, particles.EmitterMaxTicks, false)
				for s := uint32(0); s < particles.EmitterMaxTicks; s++ {
					_ = p.ReplacedInStep(tick + s)
				}
				_ = p.SpawnTotal(tick)
				_ = p.DrawBlock(tick, [3]float32{})
			})
			if !ok || panicked != nil {
				t.Fatalf("%s: tick %d: a frame's CPU work for the emitter has not come back in 10 s (%v), or panicked (%v): %+v", name, tick, !ok, panicked, p)
			}
		}
	}
}

// TestReviewG330ValidExtremesLive: Emitter3D.Live (particles.LiveAt, "at
// most Capacity" hashes by its comment) comes back for descriptions
// ValidateEmitter passes, at ticks an emitter reaches in half an hour. It
// does not for a rate whose spawn count passes 2^64 within the run: the
// count then goes down from one tick to the next (the conversion to
// uint64 is out of range), and LiveAt walks the difference spawn by spawn.
func TestReviewG330ValidExtremesLive(t *testing.T) {
	all := rvExtremes()
	for _, name := range []string{"the largest rate", "the largest burst", "the largest life", "the largest tick", "one slot, a rate of 1e9",
		"largest rate, life, burst", "largest life, 1M slots, a rate of 1e12", "a rate of 1e15, 1M slots", "a rate of 1e18", "a rate of 1e21"} {
		p := rvThroughFile(t, name, all[name])
		for _, tick := range rvTicks {
			if tick > 100000 {
				continue
			}
			var panicked any
			ok := rvWithin(2*time.Second, func() {
				defer func() { panicked = recover() }()
				_ = p.LiveAt(tick)
			})
			if !ok || panicked != nil {
				t.Fatalf("%s: LiveAt(%d) has not come back in 2 s (%v), or panicked (%v); rate %v, tick %v s, %d slots: the spawn totals at ticks %d, %d, %d are %d, %d, %d",
					name, tick, !ok, panicked, p.Rate, p.TickSeconds(), p.Capacity, tick-2, tick-1, tick, p.SpawnTotal(tick-2), p.SpawnTotal(tick-1), p.SpawnTotal(tick))
			}
		}
	}
}

// TestReviewG330ValidBlocksAreFinite: a description ValidateEmitter passes
// (every number finite) gives the compute pass a block of finite numbers.
func TestReviewG330ValidBlocksAreFinite(t *testing.T) {
	p := fileSparks()
	p.Speed = [2]float32{-3e38, 3e38}
	if err := ValidateEmitter(p); err != nil {
		t.Fatal(err)
	}
	blk := p.SimBlock(0, 1, false)
	for _, v := range blk.Speed {
		if math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
			t.Errorf("speed %v passes ValidateEmitter and gives the compute pass a speed range of %v", p.Speed, blk.Speed)
			break
		}
	}
}

// TestReviewG330CPUStepCostFollowsRate: the CPU emitter (the oracle, and
// what an Emitter3D runs on a device without compute pipelines) takes a
// step of a description ValidateEmitter passes in a time that follows the
// capacity, not the rate: 64 slots at 3e8 a second is 64 particles a
// tick, whatever the rate asked for. ReplacedInStep has that bound
// already; Emitter.Step writes every spawn of the step into its slot, one
// after another, so a file with "rate": 1e30 never comes back from it.
func TestReviewG330CPUStepCostFollowsRate(t *testing.T) {
	p := fileSparks()
	p.Capacity, p.Burst = 64, 0
	cost := func(rate float32) time.Duration {
		p.Rate = rate
		if err := ValidateEmitter(p); err != nil {
			t.Fatal(err)
		}
		e := particles.NewEmitter(p)
		start := time.Now()
		e.Step()
		e.Step()
		return time.Since(start)
	}
	slow, fast := cost(3e4), cost(3e8)
	t.Logf("two steps of 64 slots: %v at 30,000 a second, %v at 300,000,000 a second", slow, fast)
	if fast > 50*time.Millisecond && fast > 100*slow {
		t.Errorf("two steps of a 64-slot CPU emitter take %v at a rate of 3e8 (%v at 3e4): the time follows the rate, and ValidateEmitter passes any finite rate", fast, slow)
	}
}

// TestReviewG330SameMeaningSameBytes: sources that say the same cook to
// the same bytes: fields in another order, fields left out against fields
// written as zero, numbers written another way (9e2, 900.0, 0.10 and the
// float32 nearest 0.1 written out).
func TestReviewG330SameMeaningSameBytes(t *testing.T) {
	cook := func(text string) []byte {
		t.Helper()
		out, err := EmitterCooker{}.Cook(content.Asset{Source: "x.emitter.json", Data: []byte(text)})
		if err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		return out[EmitterOutput]
	}
	want := cook(`{"version": 1, "rate": 900, "drag": 0.1, "kind": "puff", "boundsLo": [0,0,0], "boundsHi": [0,0,0]}`)
	for name, text := range map[string]string{
		"another order":      `{"drag": 0.1, "version": 1, "rate": 900}`,
		"numbers otherwise":  `{"version": 1, "rate": 9e2, "drag": 0.10}`,
		"900.0":              "{\"version\": 1,\r\n\t\"rate\": 900.0, \"drag\": 1E-1}",
		"the float32 itself": `{"version": 1, "rate": 900, "drag": 0.100000001490116119384765625}`,
		"zeros written":      `{"version": 1, "rate": 900, "drag": 0.1, "seed": 0, "capacity": 0, "tick": 0, "hasGround": false, "color": [[0,0,0,0],[0,0,0,0]]}`,
	} {
		if got := cook(text); !bytes.Equal(got, want) {
			t.Errorf("%s cooks to\n%s\nwant\n%s", name, got, want)
		}
	}
	if !bytes.HasSuffix(want, []byte("}\n")) || bytes.Count(want, []byte("\n")) != 1 {
		t.Errorf("the cooked form: %q", want)
	}
}

// ---- Round 2 (the fix round, 0b5968c..4078b0d) ----

// rvRealEffect is a description in the range effects use: up to 2048
// slots, up to some tens of thousands a second (several times the slots a
// tick at the small capacities, so overflow is in it), bursts up to three
// times the slots, the ticks games step at, lives of a few ticks to a few
// seconds.
func rvRealEffect(r *rand.Rand) particles.EmitterParams {
	p := fileSparks()
	p.Seed = r.Uint32()
	p.Capacity = []int{1, 7, 64, 100, 256, 2048}[r.Intn(6)]
	p.Rate = []float32{0, 0.5, 30, 240, 450, 3840, 12345.678, 50000}[r.Intn(8)] * (0.5 + r.Float32())
	p.Burst = []int{0, 0, 1, 7, p.Capacity, 3*p.Capacity + 5}[r.Intn(6)]
	p.Tick = []float32{0, 1.0 / 60, 1.0 / 120, 0.01, 0.05}[r.Intn(5)]
	lo := 0.02 + r.Float32()*1.5
	p.Life = [2]float32{lo, lo + r.Float32()*2}
	p.Speed = [2]float32{r.Float32() * 5, 5 + r.Float32()*5}
	if r.Intn(8) == 0 {
		p.Speed[0], p.Speed[1] = p.Speed[1], p.Speed[0]
	}
	p.HasGround = r.Intn(2) == 0
	p.Cone = r.Float32() * 3
	p.Drag = r.Float32()
	return p
}

// TestReviewG330R2RuleUnchangedForRealEffects: the fix round rewrote
// G3-29's rule (Emitter.Step, SpawnTotal, ReplacedInStep, birthOf, the
// block's speed range). For 150 descriptions in the range effects use,
// 120 steps each, everything the rule gives (every slot of every step to
// the bit, the counts, LiveAt, ReplacedInStep, the compute pass's block
// and the draw's) hashes to the number the code before the fix round
// gives: that number was taken by running this test with
// render/particles/emitter.go and emitter_wgsl.go as they are at 0b5968c
// (go test -overlay), not from a copy of the old rule.
func TestReviewG330R2RuleUnchangedForRealEffects(t *testing.T) {
	const before = "bdd69df2d475978f" // at 0b5968c, through -overlay
	r := rand.New(rand.NewSource(33002))
	h := fnv.New64a()
	put := func(v any) {
		if err := binary.Write(h, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	overflowed, replaced := 0, uint64(0)
	for i := 0; i < 150; i++ {
		p := rvRealEffect(r)
		e := particles.NewEmitter(p)
		over := false
		for s := uint32(0); s < 120; s++ {
			e.Step()
			put(e.Parts)
			put(e.Spawned)
			put(e.Replaced)
			put(p.SpawnTotal(s + 1))
			put(p.ReplacedInStep(s))
			if s%10 == 9 {
				put(int64(p.LiveAt(e.Tick)))
				put(p.SimBlock(e.Tick, 1+int(s/10)%8, s%20 == 9))
				put(p.DrawBlock(e.Tick, [3]float32{1, 2, 3}))
			}
			over = over || p.SpawnTotal(s+1)-p.SpawnTotal(s) > uint64(p.Slots())
		}
		if over {
			overflowed++
		}
		replaced += e.Replaced
	}
	got := fmt.Sprintf("%016x", h.Sum64())
	t.Logf("150 descriptions, 120 steps each: hash %s; %d of them ask for more spawns in a step than they have slots; %d replaced in all", got, overflowed, replaced)
	if overflowed < 10 || replaced == 0 {
		t.Errorf("the descriptions do not exercise overflow (%d over, %d replaced)", overflowed, replaced)
	}
	if got != before {
		t.Errorf("the rule gives %s for these descriptions; before the fix round it gave %s", got, before)
	}
}

// TestReviewG330R2CountsPastU32AStep: of more than 2^32-1 spawns in a
// step the first 2^32-1 are the candidates for the slots (the fix round's
// rule, as the compute pass has it). LiveAt and ReplacedInStep, which an
// Emitter3D on the GPU reports (Live, Stats().Replaced), are worked out
// from the seed; do they follow the same rule, that is, do they give what
// the stepped emitter holds? With lives of one to four ticks, where which
// spawn sits in a slot decides whether it is still alive. Under 2^32 a
// step they must; over it what they give is logged.
func TestReviewG330R2CountsPastU32AStep(t *testing.T) {
	for _, c := range []struct {
		name string
		rate float32
	}{
		{"under 2^32 a tick (1e11 a second)", 1e11},
		{"over 2^32 a tick (1e12 a second)", 1e12},
		{"1e18 a second", 1e18},
		{"1e21 a second (full at the second step)", 1e21},
	} {
		p := fileSparks()
		p.Capacity, p.Tick, p.Burst = 64, 1.0/60, 0
		p.Rate = c.rate
		p.Life = [2]float32{1.0 / 60, 4.0 / 60}
		p = rvThroughFile(t, c.name, p)
		e := particles.NewEmitter(p)
		liveOff, replacedOff := 0, 0
		var firstLive, firstReplaced string
		for s := uint32(0); s < 40; s++ {
			was := e.Replaced
			e.Step()
			if got, want := p.LiveAt(e.Tick), e.Live(); got != want {
				if liveOff == 0 {
					firstLive = fmt.Sprintf("tick %d: LiveAt says %d, %d slots are live", e.Tick, got, want)
				}
				liveOff++
			}
			if got, want := p.ReplacedInStep(s), e.Replaced-was; got != want {
				if replacedOff == 0 {
					firstReplaced = fmt.Sprintf("step %d: ReplacedInStep says %d, the step replaced %d", s, got, want)
				}
				replacedOff++
			}
		}
		switch {
		case liveOff+replacedOff == 0:
		case float64(c.rate)/60 < 1<<32:
			t.Errorf("%s: of 40 steps LiveAt is off in %d (%s) and ReplacedInStep in %d (%s)", c.name, liveOff, firstLive, replacedOff, firstReplaced)
		default:
			// Past 2^32-1 spawns a step: recorded, not failed (a nit in
			// the note: no effect has such a rate, and the counts are off
			// by a few in 1e10).
			t.Logf("%s: of 40 steps LiveAt is off in %d (%s) and ReplacedInStep in %d (%s)", c.name, liveOff, firstLive, replacedOff, firstReplaced)
		}
	}
}

// TestReviewG330R2HandBuilt: an EmitterParams made in code, past the
// validator, with numbers no file can hold (NaN, the infinities, the
// largest and smallest integers). Nothing that runs it may hang or
// panic, and the spawn count may not go down.
func TestReviewG330R2HandBuilt(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for name, change := range map[string]func(p *particles.EmitterParams){
		"rate NaN":                     func(p *particles.EmitterParams) { p.Rate = nan },
		"rate +Inf":                    func(p *particles.EmitterParams) { p.Rate = inf },
		"rate -Inf":                    func(p *particles.EmitterParams) { p.Rate = -inf },
		"tick NaN":                     func(p *particles.EmitterParams) { p.Tick = nan },
		"tick +Inf":                    func(p *particles.EmitterParams) { p.Tick = inf },
		"tick +Inf, rate 1e-30":        func(p *particles.EmitterParams) { p.Tick, p.Rate = inf, 1e-30 },
		"life NaN":                     func(p *particles.EmitterParams) { p.Life = [2]float32{nan, nan} },
		"life +Inf":                    func(p *particles.EmitterParams) { p.Life = [2]float32{inf, inf} },
		"life -Inf to +Inf":            func(p *particles.EmitterParams) { p.Life = [2]float32{-inf, inf} },
		"speed -Inf to +Inf":           func(p *particles.EmitterParams) { p.Speed = [2]float32{-inf, inf} },
		"speed NaN":                    func(p *particles.EmitterParams) { p.Speed = [2]float32{nan, nan} },
		"burst the smallest":           func(p *particles.EmitterParams) { p.Burst = math.MinInt64 },
		"burst the largest, rate +Inf": func(p *particles.EmitterParams) { p.Burst, p.Rate = math.MaxInt64, inf },
		"capacity negative":            func(p *particles.EmitterParams) { p.Capacity = -5 },
		"everything NaN": func(p *particles.EmitterParams) {
			p.Rate, p.Tick, p.Life, p.Speed, p.Cone, p.Drag = nan, nan, [2]float32{nan, nan}, [2]float32{nan, nan}, nan, nan
			p.Pos, p.Dir, p.Gravity, p.BoundsLo, p.BoundsHi = [3]float32{nan, nan, nan}, [3]float32{nan, nan, nan}, [3]float32{nan, nan, nan}, [3]float32{nan, nan, nan}, [3]float32{nan, nan, nan}
		},
	} {
		p := fileSparks()
		p.Capacity = 64
		change(&p)
		var panicked any
		ok := rvWithin(5*time.Second, func() {
			defer func() { panicked = recover() }()
			e := particles.NewEmitter(p)
			last := uint64(0)
			for s := 0; s < 12; s++ {
				e.Step()
				if e.Spawned < last {
					t.Errorf("%s: the spawn count goes down at step %d", name, s)
				}
				last = e.Spawned
				p.ReplacedInStep(uint32(s))
			}
			if n := e.Live(); n > e.P.Slots() {
				t.Errorf("%s: %d live in %d slots", name, n, e.P.Slots())
			}
			for _, tick := range rvTicks {
				p.SimBlock(tick, 8, false)
				p.DrawBlock(tick, [3]float32{})
				p.SpawnTotal(tick)
				if tick <= 100000 {
					p.ReplacedInStep(tick)
					p.LiveAt(tick)
				}
			}
		})
		if !ok {
			t.Errorf("%s: not back within 5 s", name)
		}
		if panicked != nil {
			t.Errorf("%s: panic: %v", name, panicked)
		}
	}
}

// TestReviewG330R2LiveWalk: LiveAt walks back a tick at a time through
// the ticks of the longest life (left as it is by the fix round, and
// listed as open). What that is for an effect whose particles stay (a
// burst that lives for hours) after an hour and after a day at 60 Hz: the
// time one Emitter3D.Live call takes then. Bounded here only loosely: the
// figures are for the note.
func TestReviewG330R2LiveWalk(t *testing.T) {
	p := fileSparks()
	p.Capacity, p.Tick, p.Rate, p.Burst = 256, 1.0/60, 0, 200
	p.Life = [2]float32{1e6, 1e6}
	p = rvThroughFile(t, "a burst that stays", p)
	for _, c := range []struct {
		name string
		tick uint32
	}{{"a minute", 3600}, {"an hour", 216000}, {"a day", 5184000}} {
		start := time.Now()
		live := p.LiveAt(c.tick)
		d := time.Since(start)
		t.Logf("a burst of 200 that stays, after %s (tick %d): LiveAt %d in %v", c.name, c.tick, live, d)
		if live != 200 {
			t.Errorf("%s: %d live, want 200", c.name, live)
		}
		if d > 2*time.Second {
			t.Errorf("%s: one LiveAt took %v", c.name, d)
		}
	}
}

// TestReviewG330R2FileSize: the bound on a file's text. The longest file
// EncodeEmitter can write (every number at its longest spelling) is far
// under it; a file over it is refused by its size, by DecodeEmitter and
// by the cooker, and the cook's error names the file; so is a cooked
// form over it.
func TestReviewG330R2FileSize(t *testing.T) {
	long := float32(-1.1754944e-38) // 14 characters, as long as a float32 is written
	p := particles.EmitterParams{
		Seed: math.MaxUint32, Capacity: EmitterMaxCapacity, Tick: -long, Rate: -long, Burst: math.MaxInt64,
		Pos: [3]float32{long, long, long}, Extent: [3]float32{long, long, long}, Dir: [3]float32{long, long, long}, Cone: -long,
		Speed: [2]float32{long, long}, Life: [2]float32{-long, -long},
		Gravity: [3]float32{long, long, long}, Wind: [3]float32{long, long, long}, Drag: -long,
		HasGround: true, Ground: long, Bounce: -long,
		Kind: particles.Glow, Size: [2]float32{-long, -long}, Emit: [2]float32{-long, -long},
		Color:    [2][4]float32{{-long, -long, -long, -long}, {-long, -long, -long, -long}},
		Additive: true,
		BoundsLo: [3]float32{long, long, long}, BoundsHi: [3]float32{-long, -long, -long},
	}
	text, err := EncodeEmitter(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("the longest file EncodeEmitter writes: %d bytes (the bound is %d)", len(text), EmitterFileMaxBytes)
	if len(text) > EmitterFileMaxBytes/16 {
		t.Errorf("the longest file is %d bytes, over a sixteenth of the bound", len(text))
	}
	if got, err := DecodeEmitter(text); err != nil || !rvBitsEqual(got, p) {
		t.Errorf("the longest file does not read back: %v", err)
	}
	// Over the bound: a good file with a field of 70,000 spaces in it.
	over := []byte(strings.Replace(fileSparksText, `"rate": 900`, `"rate":`+strings.Repeat(" ", 70000)+`900`, 1))
	if _, err := DecodeEmitter(over); err == nil || !strings.Contains(err.Error(), "bytes of text") {
		t.Errorf("a file of %d bytes: %v", len(over), err)
	}
	if _, err := (EmitterCooker{}).Cook(content.Asset{Source: "fx/big.emitter.json", Data: over}); err == nil {
		t.Error("the cooker took a source over the bound")
	}
	for file, c := range map[string]struct{ text, want string }{
		"big.emitter.json":  {string(over), "bytes of text"},
		"null.emitter.json": {rvWith("boundsLo", "[null,0,2]"), "null where number 1 of 3"},
	} {
		src, out := t.TempDir(), t.TempDir()
		writeFile(t, filepath.Join(src, "fx", file), c.text)
		_, rep, err := cookEmitters(t, src, out, true)
		if err == nil {
			t.Fatalf("a cook of %s: no error (%+v)", file, rep)
		}
		t.Logf("the cook's error: %v", err)
		if !strings.Contains(err.Error(), "fx/"+file) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("the cook's error does not name fx/%s and say %q", file, c.want)
		}
	}
}
