//go:build !js

package textbuf

import (
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// someBytes is a file as there are some: with every kind of line end, letters
// of several encodings, broken ones, and now and then a zero byte or a line
// without an end.
func someBytes(r *rand.Rand) []byte {
	pieces := []string{"a", "word ", "\t", "\n", "\r\n", "\r", "\n\r", "\r\r\n", "ü", "日本", "😀", "\xff", "\xc3", "\xed\xa0\x80", "\x80\x9f", "\u2028", "\ufeff", "\x1a", "\x0c"}
	if r.IntN(8) == 0 {
		pieces = append(pieces, "\x00")
	}
	if r.IntN(8) == 0 {
		pieces = append(pieces, strings.Repeat("long ", 5000))
	}
	var b []byte
	b = append(b, []string{"", "", "", "\xef\xbb\xbf", "\xff\xfe", "\xfe\xff"}[r.IntN(6)]...)
	wide := len(b) == 2
	for range r.IntN(60) {
		if wide && r.IntN(2) == 0 {
			b = append(b, byte(r.IntN(256)), byte(r.IntN(256)))
			continue
		}
		b = append(b, pieces[r.IntN(len(pieces))]...)
	}
	return b
}

// TestBytesStay edits files at random beside a plain string, with undo, redo
// and saves in between. A save writes what the string says; when everything
// is taken back the file has its first bytes again.
func TestBytesStay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	rounds := 80 // 400 have passed as well
	for seed := range uint64(rounds) {
		r := rand.New(rand.NewPCG(seed, 7))
		was := someBytes(r)
		if err := os.WriteFile(path, was, 0o600); err != nil {
			t.Fatal(err)
		}
		f, text, err := Read(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		b := New(text)
		if data, err := f.Format.Encode(b.Text()); err != nil || !bytes.Equal(data, was) {
			t.Fatalf("seed %d: unchanged it would be written as %q (%v), and is %q", seed, data, err, was)
		}
		model := text
		var past, future []string // one for each step, for all are Other
		for range 40 {
			switch k := r.IntN(10); {
			case k < 5:
				var edits []Edit
				at := 0
				next := ""
				for range 1 + r.IntN(3) {
					from := at + r.IntN(len(model)-at+1)
					to := from + r.IntN(min(len(model)-from, 12)+1)
					put := []string{"", "x", "\r\n", "\n", "\r", "two words", "é"}[r.IntN(7)]
					edits = append(edits, Edit{from, to, put})
					next += model[at:from] + put
					at = to
				}
				next += model[at:]
				if b.Edit(Other, nil, nil, edits...) {
					past, future = append(past, model), nil
					model = next
				} else if next != model {
					t.Fatalf("seed %d: an edit was left out", seed)
				}
			case k < 7 && len(past) > 0:
				b.Undo()
				future = append(future, model)
				model, past = past[len(past)-1], past[:len(past)-1]
			case k < 8 && len(future) > 0:
				b.Redo()
				past = append(past, model)
				model, future = future[len(future)-1], future[:len(future)-1]
			case k == 9:
				before, _ := os.ReadFile(path)
				want, wrong := f.Format.Encode(Of(model))
				err := f.Write(b.Text())
				if (err == nil) != (wrong == nil) {
					t.Fatalf("seed %d: saved with %v, want %v", seed, err, wrong)
				}
				if wrong != nil {
					want = before
				} else {
					b.SetSaved(b.Text())
				}
				if now, _ := os.ReadFile(path); !bytes.Equal(now, want) {
					t.Fatalf("seed %d: saved %q, want %q", seed, now, want)
				}
			}
			if b.Text().String() != model {
				t.Fatalf("seed %d: %q, want %q", seed, b.Text().String(), model)
			}
		}
		for b.CanUndo() {
			b.Undo()
		}
		if err := f.Write(b.Text()); err != nil {
			t.Fatal(err)
		}
		if now, _ := os.ReadFile(path); !bytes.Equal(now, was) {
			t.Fatalf("seed %d: everything taken back, the file has %q, and had %q", seed, now, was)
		}
	}
}

// TestLargeFile: one just below the 64 MB that are read is edited, taken back
// and saved.
func TestLargeFile(t *testing.T) {
	if testing.Short() {
		t.Skip("63 MB")
	}
	path := filepath.Join(t.TempDir(), "f")
	line := []byte("a line with \xff in it, ü, ö and an end\r\n") // more good letters than broken ones: UTF-8
	was := bytes.Repeat(line, (64<<20-10)/len(line))
	was = append(was, "no end"...)
	if err := os.WriteFile(path, was, 0o600); err != nil {
		t.Fatal(err)
	}
	f, text, err := Read(path, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	b := New(text)
	mid := len(text) / 2 / len(line) * len(line)
	b.Edit(Other, nil, nil, Edit{0, 1, "x"}, Edit{mid, mid + len(line), ""}, Edit{len(text), len(text), "\n"})
	want := slices.Concat([]byte("x"), was[1:mid], was[mid+len(line):], []byte("\n"))
	if err := f.Write(b.Text()); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, want) {
		t.Error("the saved file is not the edited one")
	}
	b.Undo()
	if err := f.Write(b.Text()); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(path); !bytes.Equal(now, was) {
		t.Error("the file has not its first bytes again")
	}
}
