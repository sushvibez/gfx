//go:build linux || windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/render/frametrace"
)

func TestReviewG04OffscreenFramesHaveNoPresentInterval(t *testing.T) {
	const input = `{"version":1,"fixture":"examples/fps/level.gml","seed":0,"tickHz":60,"length":2,"records":[]}`
	dir := t.TempDir()
	replayPath, tracePath := filepath.Join(dir, "replay.json"), filepath.Join(dir, "trace.jsonl")
	if err := os.WriteFile(replayPath, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := traceReplay(replayPath, tracePath, "review", ""); err != nil {
		if strings.Contains(err.Error(), "wgpu") || strings.Contains(err.Error(), "adapter") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	f, err := os.Open(tracePath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_, frames, err := frametrace.ReadJSONL(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2", len(frames))
	}
	for i, frame := range frames {
		if frame.Submits == 0 {
			t.Errorf("frame %d did not submit work", i)
		}
		if frame.PresentIntervalNs != nil {
			t.Errorf("offscreen frame %d reports a present interval of %d ns without a swapchain present", i, *frame.PresentIntervalNs)
		}
	}
}
