//go:build !js

package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// link makes a junction, which needs no rights on Windows, or a link.
func link(t *testing.T, to, at string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, to).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
}

// TestMoveToTrash holds the folder that the desktops of Linux read.
func TestMoveToTrash(t *testing.T) {
	dir := t.TempDir()
	bin, outside := filepath.Join(dir, "Trash"), filepath.Join(dir, "outside")
	put(t, filepath.Join(outside, "keep.txt"), "keep")
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.Local)
	for i, want := range []string{"a b%.txt", "a b%.2.txt"} {
		path := filepath.Join(dir, "a b%.txt")
		put(t, path, "x")
		if err := moveToTrash(bin, path, "/home/me/a b%.txt", at); err != nil {
			t.Fatal(i, err)
		}
		if _, err := os.Lstat(path); err == nil {
			t.Error("the file is still there")
		}
		if b, _ := os.ReadFile(filepath.Join(bin, "files", want)); string(b) != "x" {
			t.Errorf("%s is not in the trash", want)
		}
		b, _ := os.ReadFile(filepath.Join(bin, "info", want+".trashinfo"))
		if string(b) != "[Trash Info]\nPath=/home/me/a%20b%25.txt\nDeletionDate=2026-03-04T05:06:07\n" {
			t.Errorf("the record: %q", b)
		}
	}
	// A folder goes with the link in it, and what that points to stays.
	put(t, filepath.Join(dir, "d", "in.txt"), "in")
	link(t, outside, filepath.Join(dir, "d", "link"))
	if err := moveToTrash(bin, filepath.Join(dir, "d"), "d", at); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "keep.txt")); string(b) != "keep" {
		t.Error("the link was followed")
	}
	// What can't be moved leaves no record.
	if moveToTrash(bin, filepath.Join(dir, "none"), "none", at) == nil {
		t.Error("moved nothing")
	}
	if _, err := os.Lstat(filepath.Join(bin, "info", "none.trashinfo")); err == nil {
		t.Error("a record of nothing")
	}
}

func TestTrashRefuses(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "to", "keep.txt"), "keep")
	at := filepath.Join(dir, "link")
	link(t, filepath.Join(dir, "to"), at)
	if st, err := os.Lstat(at); err != nil || !IsLink(at, st) {
		t.Fatal("not a link", err)
	}
	for _, p := range []string{filepath.Join(dir, "to"), filepath.Join(dir, "to", "keep.txt")} {
		if st, err := os.Lstat(p); err != nil || IsLink(p, st) {
			t.Error(p, "is said to be a link")
		}
	}
	if err := Trash(at); err == nil || !strings.Contains(err.Error(), "link") {
		t.Error("a link:", err)
	}
	if err := Trash(filepath.Join(dir, "none")); !errors.Is(err, os.ErrNotExist) {
		t.Error("nothing:", err)
	}
}

func TestInUse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("open files can be moved here")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "sub", "open.txt")
	put(t, file, "x")
	put(t, filepath.Join(dir, "other.txt"), "x")
	if got := InUse(dir); got != "" {
		t.Error("nothing is open, but", got)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := InUse(dir); got != file {
		t.Errorf("open: %q", got)
	}
	f.Close()
	if got := InUse(dir); got != "" {
		t.Error("closed, but", got)
	}
}

// TestTrashReally puts one small file into the user's bin, so only on
// request: TRASH_FILE is its path, which must not be there yet.
func TestTrashReally(t *testing.T) {
	path := os.Getenv("TRASH_FILE")
	if path == "" {
		t.Skip("TRASH_FILE is not set")
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("it is there already")
	}
	put(t, path, "a test of app.Trash; it can be deleted\n")
	if err := Trash(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("it is still there")
	}
}
