package files

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCopy(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	data := bytes.Repeat([]byte("0123456789abcdef"), 200_000)
	if err := os.WriteFile(at("a"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	if err := os.Chtimes(at("a"), when, when); err != nil {
		t.Fatal(err)
	}
	last := int64(-1)
	if err := Copy(at("a"), at("b"), func(n int64) bool { last = n; return true }); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(at("b"))
	st, _ := os.Stat(at("b"))
	if err != nil || !bytes.Equal(got, data) || last != int64(len(data)) || !st.ModTime().Equal(when) {
		t.Errorf("%v, %d bytes, %d said, %v", err, len(got), last, st.ModTime())
	}

	// Nothing is written over, and a stopped copy leaves nothing.
	if err := Copy(at("a"), at("b"), func(int64) bool { return true }); !errors.Is(err, fs.ErrExist) {
		t.Errorf("over another: %v", err)
	}
	if err := Copy(at("a"), at("c"), func(int64) bool { return false }); !errors.Is(err, ErrStopped) {
		t.Errorf("stopped: %v", err)
	}
	if _, err := os.Lstat(at("c")); err == nil {
		t.Error("a stopped copy leaves a part")
	}
	if err := Copy(at("none"), at("c"), func(int64) bool { return true }); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("of nothing: %v", err)
	}

	// A path longer than Windows takes in its short form.
	deep := dir
	for len(deep) < 300 {
		deep = filepath.Join(deep, strings.Repeat("d", 40))
	}
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Copy(at("b"), filepath.Join(deep, "x"), func(int64) bool { return true }); err != nil {
		t.Errorf("a long path: %v", err)
	}
	if err := Place(filepath.Join(deep, "x"), filepath.Join(deep, "y")); err != nil {
		t.Errorf("a long path: %v", err)
	}
}

func TestPlace(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	for _, d := range []string{"one", "two"} {
		if err := os.Mkdir(at(d), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(at(d), d), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Place(at("one"), at("two")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("over a folder: %v", err)
	}
	if err := Place(at("one"), at("three")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(at("three"), "one")); err != nil {
		t.Error(err)
	}
}

// TestCopyStreams: Windows asks before it starts a program with this mark,
// so a copy must not lose it.
func TestCopyStreams(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows has them")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.exe"), filepath.Join(dir, "b.exe")
	const mark = "[ZoneTransfer]\r\nZoneId=3\r\n"
	for _, x := range [][2]string{{a, "x"}, {a + ":Zone.Identifier", mark}} {
		if err := os.WriteFile(x[0], []byte(x[1]), 0o600); err != nil {
			t.Skip("no streams on this drive: ", err)
		}
	}
	if err := Copy(a, b, func(int64) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(b + ":Zone.Identifier"); err != nil || string(got) != mark {
		t.Errorf("the mark: %q, %v", got, err)
	}
}
