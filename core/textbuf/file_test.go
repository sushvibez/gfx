//go:build !js

package textbuf

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	put := func(s string, when time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	holds := func(want string) {
		t.Helper()
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("it holds %q, %v; want %q", b, err, want)
		}
	}
	then := time.Now().Add(-time.Hour).Truncate(time.Second)
	const odd = "\xef\xbb\xbfone\r\ntwo\n\tthr\xffee 日本 é\r\n\nlast"
	put(odd, then)
	f, s, err := Read(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	b := New(s)
	b.Edit(Typing, nil, nil, Edit{5, 5, "2"})
	if err := f.Write(b.Text()); err != nil {
		t.Fatal(err)
	}
	b.SetSaved(b.Text())
	holds("\xef\xbb\xbfone\r\n2two\n\tthr\xffee 日本 é\r\n\nlast")
	b.Undo()
	if err := f.Write(b.Text()); err != nil {
		t.Fatal(err)
	}
	holds(odd)
	if _, changed, err := f.Again(0); changed || err != nil {
		t.Errorf("its own writing is a change: %v", err)
	}

	// Another program writes as much at the same time: only the contents
	// differ.
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	other := "\xef\xbb\xbfONE" + odd[6:]
	put(other, st.ModTime())
	if err := f.Write(b.Text()); err != ErrChanged {
		t.Errorf("it writes over another's work: %v", err)
	}
	holds(other)
	put(other, then)
	s, changed, err := f.Again(0)
	if err != nil || !changed || s != other[3:] {
		t.Errorf("read again: %q, %v, %v", s, changed, err)
	}
	put(other, then.Add(time.Minute)) // touched, not changed
	if _, changed, err := f.Again(0); changed || err != nil {
		t.Errorf("a new time is a change: %v", err)
	}
	put("theirs", then)
	if err := f.Overwrite(Of("mine")); err != nil {
		t.Fatal(err)
	}
	holds("\xef\xbb\xbfmine")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Again(0); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("gone: %v", err)
	}
	if err := f.Write(Of("back")); err != nil {
		t.Fatal(err)
	}
	holds("\xef\xbb\xbfback")
	if err := NewFile(path).Write(Of("new")); err != ErrChanged {
		t.Errorf("a new file over one that is there: %v", err)
	}
	if _, _, err := Read(path, 3); err != ErrTooLarge {
		t.Errorf("a large one: %v", err)
	}
	if _, _, err := Read(filepath.Dir(path), 0); err == nil {
		t.Error("a folder is read")
	}
}
