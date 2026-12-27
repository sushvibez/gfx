package files

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func only(t *testing.T, dir, name, want string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
		t.Errorf("%s holds %q (%v), want %q", name, b, err, want)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}
}

// TestRewriteHeld: another program has the file open and lets nobody
// replace it, with and without the right to read it.
func TestRewriteHeld(t *testing.T) {
	for _, share := range []uint32{0, syscall.FILE_SHARE_READ, syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE} {
		dir := t.TempDir()
		path := filepath.Join(dir, "a.txt")
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		name, _ := syscall.UTF16PtrFromString(path)
		h, err := syscall.CreateFile(name, syscall.GENERIC_READ, share, nil, syscall.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := Rewrite(path, []byte("new")); err == nil {
			t.Errorf("share %d: no error", share)
		}
		syscall.CloseHandle(h)
		only(t, dir, "a.txt", "old")
		if err := Rewrite(path, []byte("new")); err != nil {
			t.Error(err)
		}
		only(t, dir, "a.txt", "new")
	}
}

func TestRewriteNames(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"ü 日本 😀.txt", "%TEMP%", "a.b..c", "-x", "[a]{b}", "$(x)`'", ".hidden", "a.tmp.txt", strings.Repeat("n", 200)} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Rewrite(path, []byte("new")); err != nil {
			t.Error(err)
		}
		only(t, dir, name, "new")
	}
	if list, _ := os.ReadDir(dir); len(list) != 9 {
		t.Errorf("%d files", len(list))
	}
	// Another spelling of a name does not rename the file.
	if err := os.WriteFile(filepath.Join(dir, "Read Me.TXT"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rewrite(filepath.Join(dir, "read me.txt"), []byte("new")); err != nil {
		t.Fatal(err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "Read*")); len(m) != 1 || filepath.Base(m[0]) != "Read Me.TXT" {
		t.Errorf("it is called %q now", m)
	}
}
