//go:build linux || windows

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/gpu/plat"
	"github.com/sushvibez/gfx/render/frametrace"
)

// copyTree copies a directory.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.Walk(from, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if fi.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, fi.Mode())
	})
	if err != nil {
		t.Fatal(err)
	}
}

func needGPU(t *testing.T) {
	t.Helper()
	for _, p := range plat.LibPaths() {
		if _, err := os.Stat(p); err == nil {
			return
		}
	}
	if os.Getenv("GFX_WGPU_LIB") == "" {
		t.Skip("no wgpu-native (scripts/fetch-wgpu.sh)")
	}
}

// crateMean is the mean colour of the crate's pixels in the tick-30
// frame (the crate fills this box of the 640×400 picture).
func crateMean(pix []byte) [3]float64 {
	var sum [3]float64
	n := 0
	for y := 240; y < 300; y++ {
		for x := 50; x < 160; x++ {
			i := (y*shotW + x) * 4
			for k := 0; k < 3; k++ {
				sum[k] += float64(pix[i+k])
			}
			n++
		}
	}
	for k := range sum {
		sum[k] /= float64(n)
	}
	return sum
}

// TestSliceRoute: the fixed route passes from a cook of the content, with
// the pipelines warmed and none built on the render path.
func TestSliceRoute(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	o, s, err := startWith(c, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, cp := range s.route.Checkpoints {
		for s.tick < cp.Tick {
			s.step()
			if err := o.frame(s); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.checkpoint(cp); err != nil {
			t.Error(err)
		}
	}
	if warm, onPath := o.r3.PipelineCounts(); warm == 0 || onPath != 0 {
		t.Errorf("pipelines: %d warmed, %d built on the render path", warm, onPath)
	}
	if s.steps == 0 {
		t.Error("the walker never stepped (no clip events)")
	}
}

func cookTo(t *testing.T, src string) (*cooked, error) {
	t.Helper()
	out := t.TempDir()
	if _, err := content.Cook(src, out, content.Options{NoMetaWrite: true}); err != nil {
		return nil, err
	}
	return openCooked(out)
}

// TestSliceDesignerWorkflow (roadmap G3-07): a designer recolours the
// crate; the reimport (an incremental cook) rebuilds that prop alone; the
// preview shows the new colour; the packaged game, launched from a clean
// directory, runs the fixed route, reports the new colour, and records
// cold and warm frame times.
func TestSliceDesignerWorkflow(t *testing.T) {
	if testing.Short() {
		t.Skip("cooks, previews, builds and packages")
	}
	needGPU(t)
	tmp := t.TempDir()
	src, cookedDir := filepath.Join(tmp, "content"), filepath.Join(tmp, "cooked")
	copyTree(t, "content", src)
	if _, _, err := content.CookReport(src, cookedDir, content.Options{NoMetaWrite: true}); err != nil {
		t.Fatal(err)
	}
	preview := func() [3]float64 {
		c, err := openCooked(cookedDir)
		if err != nil {
			t.Fatal(err)
		}
		o, s, err := startWith(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		pix, err := frameAt(o, s, 30)
		if err != nil {
			t.Fatal(err)
		}
		return crateMean(pix)
	}
	before := preview()

	// The edit: the crate turns green.
	green := [4]float32{0.2, 0.7, 0.25, 1}
	js, _ := propFiles("crate", green)
	if err := os.WriteFile(filepath.Join(src, "props", "crate.gltf"), js, 0o644); err != nil {
		t.Fatal(err)
	}
	_, rep, err := content.CookReport(src, cookedDir, content.Options{NoMetaWrite: true})
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(rep.Cooked) != "[props/crate.gltf]" {
		t.Fatalf("the reimport cooked %v, want the crate alone (reused %v)", rep.Cooked, rep.Reused)
	}
	after := preview()
	if !(after[1] > before[1]+10 && after[0] < before[0]) {
		t.Fatalf("the preview's crate went from %v to %v; want it greener", before, after)
	}

	// Package and launch from a clean directory.
	examples, _ := filepath.Abs("..")
	pkg := filepath.Join(tmp, "pkg")
	cmd := exec.Command("go", "run", "github.com/sushvibez/gfx/script/cmd/package",
		"-name", "slice", "-pkg", "./slice", "-module", examples, "-cooked", cookedDir, "-o", pkg)
	cmd.Dir = examples
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("package: %v\n%s", err, out)
	}
	clean := filepath.Join(t.TempDir(), "installed")
	copyTree(t, pkg, clean)
	exe := filepath.Join(clean, "bin", "slice")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	tracePath := filepath.Join(tmp, "route.jsonl")
	run := exec.Command(exe, "-check", "-trace", tracePath)
	run.Dir = t.TempDir()
	run.Env = []string{"GFX_WGPU_LIB=" + wgpuLib()}
	var out bytes.Buffer
	run.Stdout, run.Stderr = &out, &out
	if err := run.Run(); err != nil {
		t.Fatalf("the installed slice: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"crate colour 0.20 0.70 0.25", "checkpoint back-in-room", "route ok: 5 checkpoints", "from the package in", "frames: cold (first 30)", "0 on the render path"} {
		if !strings.Contains(got, want) {
			t.Errorf("the installed run lacks %q:\n%s", want, got)
		}
	}
	f, err := os.Open(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h, frames, err := frametrace.ReadJSONL(f)
	if err != nil {
		t.Fatal(err)
	}
	if h.Frames != 1240 || len(frames) != 1240 || frames[coldFrames].CPUNs <= 0 {
		t.Errorf("trace: %d frames (header %d)", len(frames), h.Frames)
	}
}

// wgpuLib is the library path the packaged run is given (a clean
// directory has no build/ above it to find one in).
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

// TestSliceCullRoute (roadmap G3-08): the route rendered with frustum
// culling and without gives the same picture at every checkpoint, and
// culling leaves draws out of the main pass.
func TestSliceCullRoute(t *testing.T) {
	needGPU(t)
	c, err := cookTo(t, "content")
	if err != nil {
		t.Fatal(err)
	}
	run := func(cull bool) ([][]byte, *offscreen) {
		cullDraws = cull
		defer func() { cullDraws = false }()
		o, s, err := startWith(c, 0)
		if err != nil {
			t.Fatal(err)
		}
		var shots [][]byte
		for _, cp := range s.route.Checkpoints {
			pix, err := frameAt(o, s, cp.Tick)
			if err != nil {
				t.Fatal(err)
			}
			shots = append(shots, pix)
		}
		return shots, o
	}
	plain, po := run(false)
	culled, co := run(true)
	for i := range plain {
		if !bytes.Equal(plain[i], culled[i]) {
			n := 0
			for k := range plain[i] {
				if plain[i][k] != culled[i][k] {
					n++
				}
			}
			t.Errorf("checkpoint %d: the culled frame differs in %d bytes", i, n)
		}
	}
	if po.culled != 0 || co.culled == 0 || co.queued != po.queued {
		t.Errorf("draws: %d queued without culling (%d culled), %d with (%d culled)", po.queued, po.culled, co.queued, co.culled)
	}
	t.Logf("culling left %d of %d draws out of the main pass (%.0f%%) over %d checkpoint frames",
		co.culled, co.queued, 100*float64(co.culled)/float64(co.queued), len(plain))
}
