package files

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests that show faults.

// TestRewriteStreams: what else belongs to a file on NTFS stays with it.
func TestRewriteStreams(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+":note", []byte("kept with it"), 0o600); err != nil {
		t.Skip("no streams here: ", err)
	}
	if err := Rewrite(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path + ":note"); string(b) != "kept with it" {
		t.Errorf("the file's second stream is gone: %q, %v", b, err)
	}
}

// TestRewriteLongName: a file that can be there can be saved.
func TestRewriteLongName(t *testing.T) {
	path := filepath.Join(t.TempDir(), strings.Repeat("n", 251)+".txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Skip("no such names here: ", err)
	}
	if err := Rewrite(path, []byte("new")); err != nil {
		t.Errorf("it cannot be saved: %v", err)
	}
}
