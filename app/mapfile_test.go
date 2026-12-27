//go:build !js

package app

import (
	"bytes"
	"os"
	"testing"
)

func TestMapFile(t *testing.T) {
	want, err := os.ReadFile("mapfile.go")
	if err != nil {
		t.Fatal(err)
	}
	got, err := MapFile("mapfile.go")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%d bytes, %v; want %d", len(got), err, len(want))
	}
	empty := t.TempDir() + "/empty"
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := MapFile(empty); err != nil || len(got) != 0 {
		t.Errorf("an empty file: %d bytes, %v", len(got), err)
	}
	if _, err := MapFile(empty + "s"); !os.IsNotExist(err) {
		t.Errorf("a missing file: %v", err)
	}
}
