package ui

import (
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/sushvibez/gfx/app"
)

// snapStep and snapHistory are the undo history in its plain form: the
// whole text before and after every step.
type snapStep struct {
	kind          string
	before, after textSnap
}

type snapHistory struct {
	undo, redo []snapStep
	sealed     bool
}

func (h *snapHistory) record(before, now textSnap, kind string) {
	if now.text == before.text {
		if now != before {
			h.sealed = true
		}
		return
	}
	h.redo = nil
	merges := kind == "type" || kind == "delete"
	if n := len(h.undo); n > 0 && !h.sealed && merges && h.undo[n-1].kind == kind && h.undo[n-1].after == before {
		h.undo[n-1].after = now
		return
	}
	h.undo = append(h.undo, snapStep{kind, before, now})
	if len(h.undo) > maxUndo {
		h.undo = h.undo[1:]
	}
	h.sealed = !merges
}

// TestUndoMatchesSnapshots edits a field at random, by keys, by the calls a
// program makes and by setting the text under it, with undo and redo in
// between, and holds it to the plain history.
func TestUndoMatchesSnapshots(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	words := []string{"a", "aa", "é", "日本", "", "ab", "\xff"}
	for round := 0; round < 40; round++ {
		s := NewInput(strings.Repeat("aab", rng.Intn(5))).Multiline()
		var h snapHistory
		for step := 0; step < 700; step++ {
			before := s.snap()
			op := rng.Intn(16)
			switch {
			case op < 6:
				s.Key(app.KeyEvent{Down: true, Rune: []rune("aab日")[rng.Intn(4)]})
				kind := "type"
				if before.caret != before.anchor {
					kind = "replace"
				}
				h.record(before, s.snap(), kind)
			case op < 9:
				key, kind := app.KeyBackspace, "delete"
				if rng.Intn(2) == 0 {
					key = app.KeyDelete
				}
				if before.caret != before.anchor {
					kind = "replace"
				}
				s.Key(app.KeyEvent{Down: true, Key: key})
				h.record(before, s.snap(), kind)
			case op == 9:
				key := []app.Key{app.KeyLeft, app.KeyRight, app.KeyHome, app.KeyEnd}[rng.Intn(4)]
				s.Key(app.KeyEvent{Down: true, Key: key, Shift: rng.Intn(3) == 0})
				h.record(before, s.snap(), "edit")
			case op == 10:
				s.CommitComposition(words[rng.Intn(len(words))])
				h.record(before, s.snap(), "compose")
			case op == 11 && rng.Intn(3) == 0:
				s.Text.Set(words[rng.Intn(len(words))] + before.text) // a program's
			case op < 14:
				did := s.Undo()
				if n := len(h.undo); did != (n > 0) {
					t.Fatalf("round %d step %d: Undo is %v with %d steps", round, step, did, n)
				} else if did {
					st := h.undo[n-1]
					h.undo, h.redo, h.sealed = h.undo[:n-1], append(h.redo, st), true
					if s.snap() != st.before {
						t.Fatalf("round %d step %d: undo gives %+v, want %+v", round, step, s.snap(), st.before)
					}
				}
			default:
				did := s.Redo()
				if n := len(h.redo); did != (n > 0) {
					t.Fatalf("round %d step %d: Redo is %v with %d steps", round, step, did, n)
				} else if did {
					st := h.redo[n-1]
					h.redo, h.undo, h.sealed = h.redo[:n-1], append(h.undo, st), true
					if s.snap() != st.after {
						t.Fatalf("round %d step %d: redo gives %+v, want %+v", round, step, s.snap(), st.after)
					}
				}
			}
			if len(s.hist.undo) != len(h.undo) || len(s.hist.redo) != len(h.redo) {
				t.Fatalf("round %d step %d: %d and %d steps, want %d and %d", round, step,
					len(s.hist.undo), len(s.hist.redo), len(h.undo), len(h.redo))
			}
		}
	}
}

// TestUndoMemory: a step of the history of a long text costs what it
// changed, not two copies of the text.
func TestUndoMemory(t *testing.T) {
	s := NewInput(strings.Repeat("hello world\n", 20000)).Multiline() // 240 KB
	size := len(s.Text.Get())
	heap := func() int {
		var m runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int(m.HeapAlloc)
	}
	was := heap()
	for i := 0; i < 50; i++ {
		s.Key(app.KeyEvent{Down: true, Rune: 'x'})
		s.Key(app.KeyEvent{Down: true, Key: app.KeyLeft}) // the next is a step of its own
	}
	if n := len(s.hist.undo); n != 50 {
		t.Fatalf("%d steps, want 50", n)
	}
	if grew := heap() - was; grew > 3*size {
		t.Errorf("50 edits of a %d KB text keep %d KB", size>>10, grew>>10)
	}
	runtime.KeepAlive(s)
}

// TestDivSize: a page is thousands of boxes, made again as it changes.
// What few of them have belongs behind a pointer.
func TestDivSize(t *testing.T) {
	if n := unsafe.Sizeof(DivEl{}); n > 448 && unsafe.Sizeof(uintptr(0)) == 8 {
		t.Errorf("a DivEl is %d bytes, over the 448 of its size class", n)
	}
}
