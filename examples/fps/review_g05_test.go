//go:build linux || windows

package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/render/frametrace"
)

func TestReviewG05CheckpointCapturesAreDecodable(t *testing.T) {
	long(t) // 4.1 to 6.6 s in eight runs; TestBenchRendered keeps the rendered bench in the regression bucket
	rp, cps, err := loadBenchRoute("replay")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	trace, shots := filepath.Join(root, "bench.jsonl"), filepath.Join(root, "shots")
	if err := runBench("replay", trace, shots, "review"); err != nil {
		if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	f, err := os.Open(trace)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_, frames, err := frametrace.ReadJSONL(f)
	if err != nil || uint64(len(frames)) != rp.Length {
		t.Fatalf("trace frames = %d, want %d, err=%v", len(frames), rp.Length, err)
	}
	images, err := filepath.Glob(filepath.Join(shots, "*.png"))
	if err != nil || len(images) != len(cps) {
		t.Fatalf("captured %d PNGs for %d checkpoints: %v", len(images), len(cps), err)
	}
	for i, cp := range cps {
		if !strings.HasSuffix(images[i], "-"+cp.Name+".png") || frames[cp.Tick-1].Draws == 0 {
			t.Errorf("checkpoint %s has mismatched image or no draw telemetry", cp.Name)
		}
		shot, err := os.Open(images[i])
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(shot)
		shot.Close()
		if err != nil {
			t.Fatalf("checkpoint %s PNG: %v", cp.Name, err)
		}
		if b := im.Bounds(); b.Dx() != 1024 || b.Dy() != 640 {
			t.Errorf("checkpoint %s image bounds = %v", cp.Name, b)
		}
	}
}
