//go:build linux || windows

package shell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewUI05SemanticArtifactIdentifiesFixtureAndCheckpoint(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GFX_ARTIFACTS", root)
	want := &Semantic{Checkpoints: []Checkpoint{{Name: "outliner-row", Step: 18, Focus: "listitem Camera"}}}
	got := &Semantic{Checkpoints: []Checkpoint{{Name: "outliner-row", Step: 18, Focus: "listitem World"}}}
	p := WriteArtifact("parity/go_settings", "diff.txt", []byte("go_settings: "+got.Diff(want)))
	if p != filepath.Join(root, "parity", "go_settings", "diff.txt") {
		t.Fatalf("artifact path = %q", p)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"go_settings", "outliner-row", "World", "Camera"} {
		if !strings.Contains(string(raw), text) {
			t.Errorf("artifact does not identify %q: %s", text, raw)
		}
	}
}
