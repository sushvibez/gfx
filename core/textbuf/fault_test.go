//go:build !js

package textbuf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Tests that show faults.

// TestChangeWhileSaving: another program writes the file after Write has
// looked at it and before the new one is moved over it, which takes as long
// as the disk needs for the text. Write has to say ErrChanged.
func TestChangeWhileSaving(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	mine := strings.Repeat("a line of mine\n", 2<<20) // 30 MB
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _, err := Read(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	wrote := make(chan bool, 1)
	go func() {
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if tmp, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(tmp) > 0 {
				wrote <- os.WriteFile(path, []byte("theirs"), 0o600) == nil
				return
			}
		}
		wrote <- false
	}()
	err = f.Write(Of(mine))
	if !<-wrote {
		t.Skip("the other program was too late")
	}
	b, _ := os.ReadFile(path)
	if err == nil && len(b) == len(mine) {
		t.Error("what another program wrote while the file was being saved is gone, and nobody was told")
	}
	t.Logf("Write says %v, the file has %d bytes", err, len(b))
}

// TestSameSizeAndTime: a change that leaves both as they were is one that
// Write refuses for. Again has to find it then, or nobody can decide.
func TestSameSizeAndTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _, err := Read(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if err := os.WriteFile(path, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := f.Write(Of("mine")); err != ErrChanged {
		t.Fatalf("Write says %v", err)
	}
	if s, changed, err := f.Again(0); !changed || s != "new" {
		t.Errorf("Write has refused, and Again says %q, %v, %v", s, changed, err)
	}
}
