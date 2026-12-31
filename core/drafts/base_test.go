//go:build linux || windows

package drafts

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func putOn(t *testing.T, s *Session, key string, turn uint64, text, base string) {
	t.Helper()
	c := Copy{Path: key + ".bin", Time: time.Now(), Tool: "maker", Base: SumOf([]byte(base)), Text: text}
	if err := s.PutOn(key, turn, c, []byte(base), 0); err != nil {
		t.Fatal(err)
	}
}

// bases are the bases on disk.
func bases(t *testing.T, dir string) (out []string) {
	t.Helper()
	for _, p := range all(t, dir) {
		if strings.HasSuffix(p, baseEnding) {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, string(b))
		}
	}
	return out
}

func wantBases(t *testing.T, dir, when string, n int) {
	t.Helper()
	if got := bases(t, dir); len(got) != n {
		t.Fatalf("%s there are the bases %q, want %d", when, got, n)
	}
}

// TestBase: written once, there as long as a copy needs it, and read back.
func TestBase(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "p")
	putOn(t, s, "1", 1, "one", "the file")
	path := filepath.Join(s.dir, SumOf([]byte("the file"))+baseEnding)
	was, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	putOn(t, s, "1", 2, "two", "the file")
	if st, err := os.Stat(path); err != nil || !st.ModTime().Equal(was.ModTime()) {
		t.Errorf("it is written again: %v", err)
	}
	putOn(t, s, "2", 3, "other", "the file")
	if err := s.Drop("2", 4); err != nil {
		t.Fatal(err)
	}
	wantBases(t, dir, "with one copy left", 1)
	putOn(t, s, "1", 5, "three", "another file")
	wantBases(t, dir, "after a new one", 1)
	put(t, s, "1", 6, "alone")
	wantBases(t, dir, "with a copy that stands alone", 0)
	putOn(t, s, "1", 7, "four", "the file")
	s.Close()

	l := find(t, dir, "p", "four")
	if b, err := l[0].ReadBase(); err != nil || string(b) != "the file" || l[0].Tool != "maker" || l[0].BaseSize != 8 {
		t.Errorf("found %+v with %q, %v", l[0], b, err)
	}
	l[0].Release()
	l = find(t, dir, "p", "four")
	if err := l[0].Drop(); err != nil {
		t.Fatal(err)
	}
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}

	s = Open(dir, "p")
	putOn(t, s, "1", 1, "one", "the file")
	if err := s.Drop("1", 2); err != nil {
		t.Fatal(err)
	}
	wantBases(t, dir, "after the last copy went", 0)
	s.Close()
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}
}

// TestBaseDamaged: changed, gone, and one that names a path.
func TestBaseDamaged(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "p")
	for i, base := range []string{"whole", "changed", "gone"} {
		putOn(t, s, string(rune('1'+i)), 1, base, base)
	}
	out := Copy{Path: "4.bin", Base: "../../secret", Text: "leads elsewhere"}
	if err := s.PutOn("4", 1, out, nil, 0); !errors.Is(err, ErrDamaged) {
		t.Errorf("a name that is no sum: %v", err)
	}
	b, err := out.encode()
	if err != nil {
		t.Fatal(err)
	}
	at := func(base string) string { return filepath.Join(s.dir, SumOf([]byte(base))+baseEnding) }
	for p, data := range map[string][]byte{filepath.Join(s.dir, "4"+ending): b, at("changed"): []byte("chbnged")} {
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(at("gone")); err != nil {
		t.Fatal(err)
	}
	s.Close()
	l := find(t, dir, "p", "whole", "changed", "gone", "leads elsewhere")
	for i, f := range l {
		if damaged := errors.Is(f.Err, ErrDamaged); damaged != (i > 0) {
			t.Errorf("%s: %v", f.Path, f.Err)
		}
		if _, err := f.ReadBase(); (err != nil) != (i > 0) {
			t.Errorf("%s: read %v", f.Path, err)
		}
		if err := f.Drop(); err != nil {
			t.Error(err)
		}
	}
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}
}

// TestSaving: the note is found with its copy, and a later copy is without it.
func TestSaving(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "p")
	sum := SumOf([]byte("the file"))
	if err := s.Saving("1", sum); err != nil || len(all(t, dir)) != 0 {
		t.Errorf("a note without a copy: %v", err)
	}
	put(t, s, "1", 1, "one")
	put(t, s, "2", 1, "two")
	for _, key := range []string{"1", "2"} {
		if err := s.Saving(key, sum); err != nil {
			t.Fatal(err)
		}
	}
	put(t, s, "2", 2, "two, and more")
	s.Close()
	l := find(t, dir, "p", "one", "two, and more")
	if l[0].Saving != sum || l[1].Saving != "" {
		t.Errorf("found %q and %q", l[0].Saving, l[1].Saving)
	}
	for _, f := range l {
		f.Drop()
	}
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}
}

// TestRoom:what crashes have left behind counts, of every owner.
func TestRoom(t *testing.T) {
	dir := t.TempDir()
	old := Open(dir, "other")
	putOn(t, old, "1", 1, "", strings.Repeat("x", 5000))
	old.Close()
	s := Open(dir, "p")
	defer s.Close()
	base := bytes.Repeat([]byte("y"), 5000)
	c := Copy{Base: SumOf(base)}
	if err := s.PutOn("1", 1, c, base, 9000); !errors.Is(err, ErrFull) {
		t.Fatalf("it is written: %v", err)
	}
	find(t, dir, "other", "")[0].Drop()
	if err := s.PutOn("1", 2, c, base, 9000); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOn("1", 3, c, base, 100); err != nil { // it is there
		t.Fatal(err)
	}
}

// TestNoFolder: where the folder should be is a file. It can be tried again.
func TestNoFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kept")
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir, "p")
	c := Copy{Base: SumOf([]byte("b"))}
	if err := s.PutOn("1", 1, c, []byte("b"), 0); err == nil {
		t.Fatal("it is written")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOn("1", 1, c, []byte("b"), 0); err != nil {
		t.Fatal(err)
	}
	// The room ends in the middle: the older copy stays.
	if err := os.Mkdir(filepath.Join(s.dir, "1"+half), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.PutOn("1", 2, Copy{Base: SumOf([]byte("c")), Text: "new"}, []byte("c"), 0); err == nil {
		t.Fatal("it is written")
	}
	wantBases(t, dir, "after a failure", 1)
	s.Close()
	l := find(t, dir, "p", "")
	if l[0].Err != nil {
		t.Errorf("the older copy: %v", l[0].Err)
	}
	l[0].Release()
}
