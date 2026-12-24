//go:build linux || windows

package main

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/particles"
)

// sliceRouteTicks is the length of the slice's fixed route
// (examples/slice/content/route.json): the tick its -check ends at.
const sliceRouteTicks = 1240

// slotsHash is the hash examples/slice prints of an emitter's slots:
// FNV-1a over each slot's spawn index, birth tick and life, little
// endian. Written out again here, so that what the packaged program
// prints is held against the CPU rule by a second hand.
func slotsHash(slots []particles.EmitterParticle) (hash uint64, live int, lo, hi [3]float32) {
	h := fnv.New64a()
	inf := float32(math.Inf(1))
	lo, hi = [3]float32{inf, inf, inf}, [3]float32{-inf, -inf, -inf}
	for i := range slots {
		q := &slots[i]
		var b []byte
		for _, v := range []uint32{q.Index, q.Birth, q.Life} {
			b = append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
		}
		h.Write(b)
		if q.Life == 0 {
			continue
		}
		live++
		for a := 0; a < 3; a++ {
			lo[a], hi[a] = min(lo[a], q.Pos[a]), max(hi[a], q.Pos[a])
		}
	}
	return h.Sum64(), live, lo, hi
}

// wgpuLib is the library path a packaged run is given (a clean directory
// has no build/ above it to find one in).
func wgpuLib() string {
	if p := os.Getenv("GFX_WGPU_LIB"); p != "" {
		return p
	}
	for _, p := range plat.LibPaths() {
		if abs, err := filepath.Abs(p); err == nil {
			if _, err := os.Stat(abs); err == nil {
				return abs
			}
		}
	}
	return ""
}

var emitterLine = regexp.MustCompile(`(?m)^emitter sparks \(fx/sparks\.emitter\.json\): rate (\S+), bounds \[(\S+) (\S+) (\S+)\] to \[(\S+) (\S+) (\S+)\], seed (\d+); tick (\d+), spawned (\d+), replaced (\d+), dropped (\d+); state: (\d+) live of (\d+) slots inside \[(\S+) (\S+) (\S+)\] to \[(\S+) (\S+) (\S+)\], slots ([0-9a-f]{16})\r?$`)

// TestEmitterEditedSavedCookedPackagedReplayed (roadmap G3-30): the whole
// chain, in a temporary directory. The slice's content is copied and
// cooked. The editor opens the copy's emitter source; the designer selects
// the emitter, types a new rate and new bounds into the inspector and
// presses Ctrl+S. The saved source holds the values; the next cook cooks
// that emitter alone; the game is packaged (script/cmd/package) and the
// package copied to a clean directory, from where the slice runs its
// fixed route with nothing but the package to read. What it prints of its
// emitter is the saved rate and the saved bounds, and the state its
// buffer held at the route's end is the CPU rule's for the saved
// description and its seed: the same count spawned, the same live
// particles, the same spawn in every slot. A package whose cooked
// emitter is exchanged for the one cooked before the edit does not start.
func TestEmitterEditedSavedCookedPackagedReplayed(t *testing.T) {
	long(t) // builds and packages a program, and runs its route twice
	needGPU(t)
	tmp := t.TempDir()
	src, cooked := filepath.Join(tmp, "content"), filepath.Join(tmp, "cooked")
	if err := os.CopyFS(src, os.DirFS(filepath.Join("..", "slice", "content"))); err != nil {
		t.Fatal(err)
	}
	const rel = "fx/sparks.emitter.json"
	cook := func() (*content.Manifest, content.Report) {
		m, rep, err := content.CookReport(src, cooked, content.Options{NoMetaWrite: true,
			Cookers: append([]content.Cooker{render.EmitterCooker{}}, content.DefaultCookers()...)})
		if err != nil {
			t.Fatal(err)
		}
		return m, rep
	}
	m, rep := cook()
	if len(rep.Reused) != 0 || m.Find(content.PathID(rel)) == nil {
		t.Fatalf("the first cook: cooked %v, reused %v", rep.Cooked, rep.Reused)
	}
	out0 := m.Find(content.PathID(rel)).Outputs[0]
	cooked0, err := os.ReadFile(filepath.Join(cooked, filepath.FromSlash(out0.Path)))
	if err != nil {
		t.Fatal(err)
	}

	// The designer, in the editor, on the content's own file.
	emPath := filepath.Join(src, filepath.FromSlash(rel))
	before := readEmitter(t, emPath)
	h := newHarnessEmitter(t, emPath)
	h.u.SetKeymap(h.e.Keymap())
	h.selectInOutliner("sparks")
	h.typeInto("emitter-rate", "450")
	h.typeInto("emitter-lo-x", "-2.5")
	h.typeInto("emitter-hi-y", "2.25")
	h.ctrl('s', false)
	want := before
	want.Rate, want.BoundsLo[0], want.BoundsHi[1] = 450, -2.5, 2.25
	saved := readEmitter(t, emPath)
	if saved != want || saved == before {
		t.Fatalf("the saved source holds %+v, want %+v", saved, want)
	}

	// The cook notices that source, and no other.
	m, rep = cook()
	if strings.Join(rep.Cooked, ",") != rel || len(rep.Reused) != len(m.Entries)-1 {
		t.Fatalf("after the save the cook cooked %v (reused %d of %d)", rep.Cooked, len(rep.Reused), len(m.Entries))
	}
	entry := m.Find(content.PathID(rel))
	if entry == nil || entry.Kind != render.EmitterKind || entry.Outputs[0].Path != out0.Path || entry.Outputs[0].Hash == out0.Hash {
		t.Fatalf("the cooked emitter's entry after the save: %+v (was %+v)", entry, out0)
	}

	// Package, and install in a clean directory.
	examples, _ := filepath.Abs("..")
	pkg := filepath.Join(tmp, "pkg")
	cmd := exec.Command("go", "run", "github.com/sushvibez/gfx/script/cmd/package",
		"-name", "slice", "-pkg", "./slice", "-module", examples, "-cooked", cooked, "-o", pkg)
	cmd.Dir = examples
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("package: %v\n%s", err, out)
	}
	info, err := content.VerifyPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, f := range info.Files {
		listed = listed || f.Path == "data/"+entry.Outputs[0].Path && f.Hash == entry.Outputs[0].Hash
	}
	if !listed {
		t.Fatalf("the package's files lack the cooked emitter data/%s", entry.Outputs[0].Path)
	}
	clean := filepath.Join(t.TempDir(), "installed")
	if err := os.CopyFS(clean, os.DirFS(pkg)); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(clean, "bin", "slice")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	replay := func() (string, error) {
		run := exec.Command(exe, "-check")
		run.Dir = t.TempDir()
		run.Env = []string{"GFX_WGPU_LIB=" + wgpuLib()}
		var out bytes.Buffer
		run.Stdout, run.Stderr = &out, &out
		err := run.Run()
		return out.String(), err
	}
	got, err := replay()
	if err != nil {
		t.Fatalf("the installed slice: %v\n%s", err, got)
	}
	for _, part := range []string{"route ok: 5 checkpoints, 1240 ticks", "from the package in " + clean} {
		if !strings.Contains(got, part) {
			t.Fatalf("the installed run lacks %q:\n%s", part, got)
		}
	}
	f := emitterLine.FindStringSubmatch(got)
	if f == nil {
		t.Fatalf("the installed run prints no emitter line:\n%s", got)
	}
	var ran particles.EmitterParams
	var tick, spawned, replaced, dropped uint64
	var live, slots int
	var lo, hi [3]float32
	var hash uint64
	if _, err := fmt.Sscan(strings.Join(f[1:21], " "), &ran.Rate,
		&ran.BoundsLo[0], &ran.BoundsLo[1], &ran.BoundsLo[2], &ran.BoundsHi[0], &ran.BoundsHi[1], &ran.BoundsHi[2], &ran.Seed,
		&tick, &spawned, &replaced, &dropped, &live, &slots, &lo[0], &lo[1], &lo[2], &hi[0], &hi[1], &hi[2]); err != nil {
		t.Fatalf("the emitter line %q: %v", f[0], err)
	}
	if _, err := fmt.Sscanf(f[21], "%x", &hash); err != nil {
		t.Fatal(err)
	}
	t.Log(strings.TrimSpace(f[0]))

	// The parameters it ran are the saved ones.
	if ran.Rate != saved.Rate || ran.BoundsLo != saved.BoundsLo || ran.BoundsHi != saved.BoundsHi || ran.Seed != saved.Seed || slots != saved.Slots() {
		t.Fatalf("the replay ran rate %v, bounds %v to %v, seed %d, %d slots; saved: rate %v, bounds %v to %v, seed %d, %d slots",
			ran.Rate, ran.BoundsLo, ran.BoundsHi, ran.Seed, slots, saved.Rate, saved.BoundsLo, saved.BoundsHi, saved.Seed, saved.Slots())
	}
	// Its state is the CPU rule's for the saved description: over the
	// whole route, a tick a route tick.
	oracle := particles.NewEmitter(saved)
	for i := 0; i < sliceRouteTicks; i++ {
		oracle.Step()
	}
	wantHash, wantLive, wantLo, wantHi := slotsHash(oracle.Parts)
	if tick != sliceRouteTicks || dropped != 0 || spawned != oracle.Spawned || spawned != 9300 || replaced != oracle.Replaced {
		t.Fatalf("the replay's emitter: tick %d, spawned %d, replaced %d, dropped %d; the CPU rule: tick %d, spawned %d, replaced %d",
			tick, spawned, replaced, dropped, oracle.Tick, oracle.Spawned, oracle.Replaced)
	}
	if hash != wantHash || live != wantLive {
		t.Fatalf("the replay's buffer: %d live, slots %016x; the CPU rule for the saved description: %d live, slots %016x", live, hash, wantLive, wantHash)
	}
	for a := 0; a < 3; a++ {
		// Printed to a centimetre; the GPU and the CPU agree to a
		// millimetre, a particle on the ground aside.
		if math.Abs(float64(lo[a]-wantLo[a])) > 0.03 || math.Abs(float64(hi[a]-wantHi[a])) > 0.03 {
			t.Fatalf("the replay's particles are inside %v to %v, the CPU rule's inside %v to %v", lo, hi, wantLo, wantHi)
		}
		if lo[a] < saved.BoundsLo[a] || hi[a] > saved.BoundsHi[a] {
			t.Fatalf("the replay's particles (%v to %v) leave the saved bounds %v to %v", lo, hi, saved.BoundsLo, saved.BoundsHi)
		}
	}
	// The hash can tell: the description from before the edit gives
	// another.
	old := particles.NewEmitter(before)
	for i := 0; i < sliceRouteTicks; i++ {
		old.Step()
	}
	if oldHash, oldLive, _, _ := slotsHash(old.Parts); oldHash == wantHash || oldLive == wantLive {
		t.Fatalf("the unedited emitter gives the same state (%d live, %016x): the comparison proves nothing", oldLive, oldHash)
	}

	// Only the package: with the emitter cooked before the edit put in
	// its place, the installed game does not start, and says which file.
	if err := os.WriteFile(filepath.Join(clean, "data", filepath.FromSlash(entry.Outputs[0].Path)), cooked0, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := replay(); err == nil || !strings.Contains(got, render.EmitterOutput) || strings.Contains(got, "route ok") {
		t.Fatalf("a package with the old emitter in it ran: %v\n%s", err, got)
	}
}
