package render

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render/particles"
)

// The emitter resource (roadmap G3-30): a particle emitter's description
// (particles.EmitterParams) as a source file a designer edits and diffs,
// and the cooked file a game loads from its package.
//
// The source is a JSON object in a file named <name>.emitter.json, one
// field a line, the fields named as EmitterParams' are (in lower camel
// case) and in its order, with a version first and the kind as a word:
//
//	{
//	  "version": 1,
//	  "seed": 7,
//	  "capacity": 4096,
//	  "tick": 0,
//	  "rate": 900,
//	  …
//	  "kind": "glow",
//	  …
//	  "boundsLo": [-4, 0, -4],
//	  "boundsHi": [4, 6, 4]
//	}
//
// The rules:
//
//   - A field left out is zero, which for capacity and tick is the
//     emitter's default (EmitterParams). The version is not optional.
//   - A file is taken whole or not at all. DecodeEmitter refuses, naming
//     the field: one it does not know, a value of the wrong type or a
//     vector of the wrong length, a null anywhere, a number that is not
//     finite or is too large for its type, and whatever ValidateEmitter
//     refuses. A number nearer zero than the smallest float32 (1e-50) is
//     not refused: it is zero, as it would be in any float32.
//   - A file is small: one whose text, without the space round it, is
//     over EmitterFileMaxBytes is refused before it is parsed.
//   - EncodeEmitter writes the one form of a description: decoding it
//     gives the same EmitterParams to the bit, and two files that differ
//     in spacing, in field order or in fields left out encode alike.
//   - EmitterCooker cooks a source into that form without the spacing
//     (emitter.json, kind "emitter" in the manifest); DecodeEmitter reads
//     both.
//
// It builds on every platform and touches no GPU: an emitter is made of
// the decoded description by Renderer3D.NewEmitter.

// EmitterFileVersion is the emitter file format DecodeEmitter reads and
// EncodeEmitter writes.
const EmitterFileVersion = 1

// EmitterFileMaxBytes is the most text an emitter file may be, not
// counting space before and after it. A description is under a kilobyte
// in the one form; the bound keeps a file that is something else (or is
// hostile) from being parsed at all.
const EmitterFileMaxBytes = 64 << 10

// What a cook makes of an emitter source: the kind its manifest entry
// has, the suffix a source file's name ends in and the name of its one
// output.
const (
	EmitterKind         = "emitter"
	EmitterSourceSuffix = ".emitter.json"
	EmitterOutput       = "emitter.json"
)

// emitterKinds are the words for EmitterParams.Kind, by value.
var emitterKinds = [...]string{particles.Puff: "puff", particles.Chip: "chip", particles.Glow: "glow"}

// emitterField is one field of the file: its name and where it is in a
// description.
type emitterField struct {
	name string
	at   func(p *particles.EmitterParams) any
}

// emitterFields are the file's fields after the version, in the order
// they are written: EmitterParams' own.
var emitterFields = [...]emitterField{
	{"seed", func(p *particles.EmitterParams) any { return &p.Seed }},
	{"capacity", func(p *particles.EmitterParams) any { return &p.Capacity }},
	{"tick", func(p *particles.EmitterParams) any { return &p.Tick }},
	{"rate", func(p *particles.EmitterParams) any { return &p.Rate }},
	{"burst", func(p *particles.EmitterParams) any { return &p.Burst }},
	{"pos", func(p *particles.EmitterParams) any { return &p.Pos }},
	{"extent", func(p *particles.EmitterParams) any { return &p.Extent }},
	{"dir", func(p *particles.EmitterParams) any { return &p.Dir }},
	{"cone", func(p *particles.EmitterParams) any { return &p.Cone }},
	{"speed", func(p *particles.EmitterParams) any { return &p.Speed }},
	{"life", func(p *particles.EmitterParams) any { return &p.Life }},
	{"gravity", func(p *particles.EmitterParams) any { return &p.Gravity }},
	{"wind", func(p *particles.EmitterParams) any { return &p.Wind }},
	{"drag", func(p *particles.EmitterParams) any { return &p.Drag }},
	{"hasGround", func(p *particles.EmitterParams) any { return &p.HasGround }},
	{"ground", func(p *particles.EmitterParams) any { return &p.Ground }},
	{"bounce", func(p *particles.EmitterParams) any { return &p.Bounce }},
	{"kind", func(p *particles.EmitterParams) any { return &p.Kind }},
	{"size", func(p *particles.EmitterParams) any { return &p.Size }},
	{"color", func(p *particles.EmitterParams) any { return &p.Color }},
	{"emit", func(p *particles.EmitterParams) any { return &p.Emit }},
	{"additive", func(p *particles.EmitterParams) any { return &p.Additive }},
	{"boundsLo", func(p *particles.EmitterParams) any { return &p.BoundsLo }},
	{"boundsHi", func(p *particles.EmitterParams) any { return &p.BoundsHi }},
}

// ValidateEmitter is what an emitter file may hold, beyond its syntax. It
// refuses, naming the field:
//
//   - a number that is not finite;
//   - a capacity under zero or over EmitterMaxCapacity (zero is the
//     default, particles.EmitterDefaultCapacity);
//   - a negative tick, rate, burst, cone, drag or bounce, and a negative
//     life, size or emission;
//   - a kind that is none of Puff, Chip and Glow;
//   - bounds that are inverted: a BoundsLo over its BoundsHi on any axis.
//     (Equal on every axis is no box: the emitter is then never culled.)
//
// A description it passes is one NewEmitter takes, and one that runs in
// bounded time whatever its numbers: no rate, burst, speed, life or tick
// is refused for being large, because the rules in particles hold for any
// finite description (a step writes at most a particle a slot, on the CPU
// as in the compute pass; the spawn count stops at the largest uint64 and
// never goes down; the width of the speed range is at most the largest
// float32; lifetimes and ticks are clamped where they become counts).
//
// It does not judge the look: a rate the capacity cannot hold (the oldest
// are replaced; from Capacity particles a tick on, every slot is born
// again every tick, and a rate over 2^32 a tick, 2.6e11 a second at 60
// Hz, fills the spawn count within the life of the tick counter, after
// which the emitter spawns nothing until it is restarted), a Drag the
// explicit step swings on, bounds the particles leave, a Tick so short
// that frames drop most of the steps asked for (EmitterMaxPending), or
// numbers so large that positions and colours leave a float32's range in
// flight (nothing checks those).
func ValidateEmitter(p particles.EmitterParams) error {
	bad := func(field, why string, v any) error {
		return fmt.Errorf("render: emitter: %s %v %s", field, v, why)
	}
	for i := range emitterFields {
		f := &emitterFields[i]
		var nums []float32
		switch v := f.at(&p).(type) {
		case *float32:
			nums = []float32{*v}
		case *[2]float32:
			nums = v[:]
		case *[3]float32:
			nums = v[:]
		case *[2][4]float32:
			nums = append(v[0][:len(v[0]):len(v[0])], v[1][:]...)
		}
		for _, n := range nums {
			if math.IsNaN(float64(n)) || math.IsInf(float64(n), 0) {
				return bad(f.name, "is not finite", n)
			}
		}
	}
	switch {
	case p.Capacity < 0:
		return bad("capacity", "is negative", p.Capacity)
	case p.Capacity > EmitterMaxCapacity:
		return bad("capacity", fmt.Sprintf("is over the most an emitter can have, %d", EmitterMaxCapacity), p.Capacity)
	case p.Tick < 0:
		return bad("tick", "is negative", p.Tick)
	case p.Rate < 0:
		return bad("rate", "is negative", p.Rate)
	case p.Burst < 0:
		return bad("burst", "is negative", p.Burst)
	case p.Cone < 0:
		return bad("cone", "is negative", p.Cone)
	case p.Drag < 0:
		return bad("drag", "is negative", p.Drag)
	case p.Bounce < 0:
		return bad("bounce", "is negative", p.Bounce)
	case p.Life[0] < 0 || p.Life[1] < 0:
		return bad("life", "is negative", p.Life)
	case p.Size[0] < 0 || p.Size[1] < 0:
		return bad("size", "is negative", p.Size)
	case p.Emit[0] < 0 || p.Emit[1] < 0:
		return bad("emit", "is negative", p.Emit)
	case int(p.Kind) >= len(emitterKinds):
		return bad("kind", "is not a kind of particle", p.Kind)
	}
	for a := 0; a < 3; a++ {
		if p.BoundsLo[a] > p.BoundsHi[a] {
			return fmt.Errorf("render: emitter: the bounds are inverted: boundsLo %v is over boundsHi %v on %s", p.BoundsLo, p.BoundsHi, "xyz"[a:a+1])
		}
	}
	return nil
}

// DecodeEmitter reads an emitter file, a source or a cooked one. On any
// error it returns no description.
func DecodeEmitter(b []byte) (particles.EmitterParams, error) {
	p, err := decodeEmitter(b)
	if err != nil {
		return particles.EmitterParams{}, err
	}
	return p, nil
}

func decodeEmitter(b []byte) (p particles.EmitterParams, err error) {
	// The text without the space round it (JSON's own four characters),
	// so that the bound is on what is parsed.
	b = bytes.Trim(b, " \t\r\n")
	if len(b) > EmitterFileMaxBytes {
		return p, fmt.Errorf("render: emitter: %d bytes of text (an emitter file is at most %d)", len(b), EmitterFileMaxBytes)
	}
	// Token by token, so that a field written twice is seen.
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return p, errors.New("render: emitter: not a JSON object")
	}
	raw := map[string]json.RawMessage{}
	for dec.More() {
		tok, err := dec.Token()
		name, isName := tok.(string)
		if err != nil || !isName {
			return p, fmt.Errorf("render: emitter: not a JSON object: %v", err)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return p, fmt.Errorf("render: emitter: %s: %w", name, err)
		}
		if _, twice := raw[name]; twice {
			return p, fmt.Errorf("render: emitter: %s is there twice", name)
		}
		raw[name] = v
	}
	if _, err := dec.Token(); err != nil {
		return p, fmt.Errorf("render: emitter: not a JSON object: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return p, errors.New("render: emitter: text after the object")
	}
	v, ok := raw["version"]
	if !ok {
		return p, errors.New("render: emitter: no version")
	}
	var version int
	if err := decodeEmitterValue(v, &version); err != nil {
		return p, fmt.Errorf("render: emitter: version: %w", err)
	}
	if version != EmitterFileVersion {
		return p, fmt.Errorf("render: emitter: version %d (this build reads %d)", version, EmitterFileVersion)
	}
	delete(raw, "version")
	for i := range emitterFields {
		f := &emitterFields[i]
		v, ok := raw[f.name]
		if !ok {
			continue
		}
		if err := decodeEmitterValue(v, f.at(&p)); err != nil {
			return p, fmt.Errorf("render: emitter: %s: %w", f.name, err)
		}
		delete(raw, f.name)
	}
	if len(raw) > 0 {
		var unknown []string
		for name := range raw {
			unknown = append(unknown, fmt.Sprintf("%q", name))
		}
		// One is enough to say; the least, so that the message is the same
		// each time.
		least := unknown[0]
		for _, u := range unknown[1:] {
			least = min(least, u)
		}
		return p, fmt.Errorf("render: emitter: unknown field %s", least)
	}
	return p, ValidateEmitter(p)
}

// decodeEmitterValue reads one field's value into dst, strictly: no null,
// in a vector either (encoding/json takes a null for "leave it as it
// is", which in a list of numbers is a zero nobody wrote), a vector of
// exactly its length, a kind by its word.
func decodeEmitterValue(raw json.RawMessage, dst any) error {
	null := func(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }
	if null(raw) {
		return errors.New("null")
	}
	vec := func(raw json.RawMessage, dst []float32) error {
		if null(raw) {
			return errors.New("null, want a list of numbers")
		}
		var s []*float32
		if err := json.Unmarshal(raw, &s); err != nil {
			return emitterValueErr(err)
		}
		if len(s) != len(dst) {
			return fmt.Errorf("%d numbers, want %d", len(s), len(dst))
		}
		for i, v := range s {
			if v == nil {
				return fmt.Errorf("null where number %d of %d is wanted", i+1, len(dst))
			}
			dst[i] = *v
		}
		return nil
	}
	switch d := dst.(type) {
	case *[2]float32:
		return vec(raw, d[:])
	case *[3]float32:
		return vec(raw, d[:])
	case *[2][4]float32:
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return emitterValueErr(err)
		}
		if len(rows) != len(d) {
			return fmt.Errorf("%d colours, want %d (at birth and at the end)", len(rows), len(d))
		}
		for i := range d {
			if err := vec(rows[i], d[i][:]); err != nil {
				return err
			}
		}
		return nil
	case *particles.Kind:
		var word string
		if err := json.Unmarshal(raw, &word); err != nil {
			return emitterValueErr(err)
		}
		for k, w := range emitterKinds {
			if w == word {
				*d = particles.Kind(k)
				return nil
			}
		}
		return fmt.Errorf("%q is not a kind of particle (%s)", word, strings.Join(emitterKinds[:], ", "))
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return emitterValueErr(err)
	}
	return nil
}

// emitterValueErr says what a value was and what was wanted, without the
// Go type names encoding/json's own message carries.
func emitterValueErr(err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		// A number that the type cannot hold comes as "number 1e40": it is
		// a number, and the message says what is wrong with it.
		num, isNum := strings.CutPrefix(te.Value, "number ")
		want := "a number"
		switch te.Type.Kind().String() {
		case "bool":
			want = "true or false"
		case "string":
			want = "a word in quotes"
		case "slice":
			want = "a list of numbers"
		case "int", "uint32":
			want = "a whole number that fits"
			if isNum {
				return fmt.Errorf("%s is not a whole number this field can hold", num)
			}
		case "float32", "ptr":
			if isNum {
				return fmt.Errorf("%s is too large for a float32 (at most %g)", num, float32(math.MaxFloat32))
			}
		}
		return fmt.Errorf("%s, want %s", te.Value, want)
	}
	return err
}

// EncodeEmitter validates a description and writes it as a source file:
// one field a line.
func EncodeEmitter(p particles.EmitterParams) ([]byte, error) {
	return encodeEmitter(p, "{\n  ", ": ", ",\n  ", "\n}\n")
}

// encodeEmitter writes the fields between open and end, sep between a
// name and its value and next between two fields.
func encodeEmitter(p particles.EmitterParams, open, sep, next, end string) ([]byte, error) {
	if err := ValidateEmitter(p); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `%s"version"%s%d`, open, sep, EmitterFileVersion)
	for i := range emitterFields {
		f := &emitterFields[i]
		v := f.at(&p)
		if k, ok := v.(*particles.Kind); ok {
			v = emitterKinds[*k]
		}
		val, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("render: emitter: %s: %w", f.name, err)
		}
		fmt.Fprintf(&b, `%s"%s"%s%s`, next, f.name, sep, val)
	}
	b.WriteString(end)
	return b.Bytes(), nil
}

// EmitterCooker cooks emitter sources (files named *.emitter.json) into
// emitter.json: the description validated and written in its one form,
// without the spacing, so a source that would not load fails the cook
// and two sources that say the same cook to the same bytes. It is not
// among content.DefaultCookers (content cannot import render): a cook
// that has emitters names it, before content.DataCooker, which would
// otherwise take the file as plain data:
//
//	content.Options{Cookers: append([]content.Cooker{render.EmitterCooker{}}, content.DefaultCookers()...)}
type EmitterCooker struct{}

func (EmitterCooker) Kind() string { return EmitterKind }
func (EmitterCooker) Name() string { return "emitter" }
func (EmitterCooker) Version() int { return 1 }
func (EmitterCooker) Match(rel string) bool {
	return strings.HasSuffix(strings.ToLower(rel), EmitterSourceSuffix)
}
func (EmitterCooker) Deps(content.Asset) ([]string, error) { return nil, nil }

// Cook implements content.Cooker.
func (EmitterCooker) Cook(a content.Asset) (map[string][]byte, error) {
	p, err := DecodeEmitter(a.Data)
	if err != nil {
		return nil, err
	}
	out, err := encodeEmitter(p, "{", ":", ",", "}\n")
	if err != nil {
		return nil, err
	}
	return map[string][]byte{EmitterOutput: out}, nil
}
