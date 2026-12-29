package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMove(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(at(name)), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at(name), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		b, _ := os.ReadFile(at(name))
		return string(b)
	}
	names := func(name string) (out []string) {
		des, err := os.ReadDir(at(name))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range des {
			out = append(out, d.Name())
		}
		return out
	}
	write("a.txt", "a")
	write("b.txt", "b")
	write("one/deep/c.txt", "c")
	write("two/d.txt", "d")

	// Nothing is replaced, neither a file nor a folder, empty or not.
	if err := os.Mkdir(at("empty"), 0o777); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"a.txt", "b.txt"}, {"one", "two"}, {"one", "empty"}, {"a.txt", "two"}, {"one", "b.txt"}} {
		if err := Move(at(x[0]), at(x[1])); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%s over %s: %v", x[0], x[1], err)
		}
	}
	if read("a.txt") != "a" || read("b.txt") != "b" || read("one/deep/c.txt") != "c" || read("two/d.txt") != "d" {
		t.Fatal("something was replaced")
	}

	// Into a folder, a folder too, and what isn't there.
	for _, x := range [][2]string{{"a.txt", "two/a.txt"}, {"one", "two/one"}} {
		if err := Move(at(x[0]), at(x[1])); err != nil {
			t.Fatal(err)
		}
	}
	if read("two/a.txt") != "a" || read("two/one/deep/c.txt") != "c" || slices.Contains(names("."), "one") || slices.Contains(names("."), "a.txt") {
		t.Error("it is not there")
	}
	if err := Move(at("none"), at("some")); !errors.Is(err, fs.ErrNotExist) || Busy(err) || OtherDrive(err) {
		t.Error(err)
	}

	// Only the capitals.
	for _, x := range [][2]string{{"b.txt", "B.txt"}, {"two", "Two"}} {
		if err := Move(at(x[0]), at(x[1])); err != nil {
			t.Fatal(err)
		}
		if l := names("."); !slices.Contains(l, x[1]) || slices.Contains(l, x[0]) {
			t.Errorf("%s: %v", x[1], l)
		}
	}
	if read("B.txt") != "b" || read("Two/a.txt") != "a" || len(names(".")) != 3 {
		t.Error("changed by its new name", names("."))
	}
}

// TestMoveOwnNames: two names of one file are not taken for one.
func TestMoveOwnNames(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	if err := os.WriteFile(a, []byte("a"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skip(err)
	}
	if err := Move(a, b); !errors.Is(err, fs.ErrExist) {
		t.Error(err)
	}
	if des, _ := os.ReadDir(dir); len(des) != 2 {
		t.Errorf("%d names", len(des))
	}
}
