//go:build !js

package files

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestOpen: a file that is read can be renamed and deleted.
func TestOpen(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := os.WriteFile(from, []byte("text"), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := os.Rename(from, to); err != nil {
		t.Error("renamed: ", err)
	}
	if err := os.Remove(to); err != nil {
		t.Error("deleted: ", err)
	}
	if b, err := io.ReadAll(r); err != nil || string(b) != "text" {
		t.Errorf("the reader has %q, %v", b, err)
	}
	if _, err := Open(to); !errors.Is(err, fs.ErrNotExist) {
		t.Error("nothing there: ", err)
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "new"), filepath.Join(dir, "old")
	for name, text := range map[string]string{from: "new", to: "old"} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := os.Open(to)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(30*time.Millisecond, func() { reader.Close() })
	if err := Replace(from, to); err != nil {
		t.Fatal("someone read it for a moment:", err)
	}
	if b, _ := os.ReadFile(to); string(b) != "new" {
		t.Errorf("it holds %q", b)
	}

	begin := time.Now()
	if err := Replace(from, to); !errors.Is(err, fs.ErrNotExist) {
		t.Error("nothing to rename:", err)
	}
	if d := time.Since(begin); d > 100*time.Millisecond {
		t.Error("it waited for a file that isn't there:", d)
	}
}
