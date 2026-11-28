//go:build linux || windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewG03FPSRejectsUnrepresentableTickRate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fast.json")
	const replay = `{"version":1,"fixture":"examples/fps/level.gml","seed":0,"tickHz":2000000001,"length":1,"records":[]}`
	if err := os.WriteFile(path, []byte(replay), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runReplay(path, 0, ""); err == nil || !strings.Contains(err.Error(), "tick rate") {
		t.Fatalf("want a tick-rate validation error, got %v", err)
	}
}
