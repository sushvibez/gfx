package workbench

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSwitch: what the user turns off stays off at the next start, and a
// broken file only loses that.
func TestSwitch(t *testing.T) {
	dir := t.TempDir()
	start := func() *Workbench {
		s := New(Options{ConfigDir: dir, Sync: true})
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := start()
	if !s.Switch("a.grid", true) || s.Switch("a.grid", false) {
		t.Error("untouched, it is not what is normal")
	}
	s.SetSwitch("a.grid", false)
	s.SetSwitch("b.grid", true)
	if s.Switch("a.grid", true) || !s.Switch("b.grid", false) {
		t.Error("it does not change")
	}
	if s = start(); s.Switch("a.grid", true) || !s.Switch("b.grid", false) {
		t.Error("the choice is not kept")
	}
	if err := os.WriteFile(filepath.Join(dir, switchesFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s = start()
	if !s.Switch("a.grid", true) {
		t.Error("a broken file is taken for a choice")
	}
	s.SetSwitch("a.grid", false)
	if s.Switch("a.grid", true) {
		t.Error("nothing can be changed after a broken file")
	}
}
