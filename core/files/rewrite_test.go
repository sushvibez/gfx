//go:build !js

package files

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRewrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	holds := func(want string) {
		t.Helper()
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("it holds %q, %v; want %q", b, err, want)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) > 0 {
			t.Errorf("left behind: %v", left)
		}
	}
	if err := Rewrite(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	holds("one")
	if runtime.GOOS != "windows" {
		for _, mode := range []fs.FileMode{0o755, 0o600, 0o664} {
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			if err := Rewrite(path, []byte("two")); err != nil {
				t.Fatal(err)
			}
			if st, err := os.Stat(path); err != nil || st.Mode() != mode {
				t.Errorf("mode %v, %v; want %v", st.Mode(), err, mode)
			}
		}
		holds("two")
	}
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := Rewrite(path, []byte("no")); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("a read-only file: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) == "no" {
		t.Error("a read-only file was written")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Rewrite(dir, nil); err == nil {
		t.Error("a folder was written")
	}
	if err := Rewrite(filepath.Join(dir, "none", "a"), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("in no folder: %v", err)
	}
}

func TestRewriteLink(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "a.txt"), filepath.Join(dir, "link")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", link); err != nil {
		t.Skip("no links here: ", err)
	}
	if err := Rewrite(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		t.Error("the link is gone")
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("what it points to holds %q", b)
	}
}

// TestRewriteAccess: an access list of the file's own, and that it is
// hidden, stay on Windows.
func TestRewriteAccess(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Skipf("%s: %v %s", name, err, out)
		}
		return string(out)
	}
	run("icacls", path, "/inheritance:d")
	run("icacls", path, "/grant", "*S-1-5-32-546:(R)") // guests, whom no folder has
	run("attrib", "+h", path)
	list, attr := run("icacls", path), run("attrib", path)
	if err := Rewrite(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if now := run("icacls", path); now != list {
		t.Errorf("the access list was\n%s\nand is\n%s", list, now)
	}
	if now := run("attrib", path); !strings.Contains(now, "H") || !strings.Contains(attr, "H") {
		t.Errorf("attributes were %s and are %s", attr, now)
	}
	if b, _ := os.ReadFile(path); string(b) != "new" {
		t.Errorf("it holds %q", b)
	}
}
