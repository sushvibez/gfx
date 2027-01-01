package changes

import (
	"testing"

	"github.com/sushvibez/gfx/ui"
)

func TestLetters(t *testing.T) {
	for n, want := range map[int]string{0: "A", 1: "B", 25: "Z", 26: "AA", 27: "AB", 51: "AZ", 52: "BA", 701: "ZZ", 702: "AAA"} {
		if got := Letters(n); got != want {
			t.Errorf("%d is %s, not %s", n, got, want)
		}
	}
}

// TestRemarkRows: rows that are the same again keep the list where it is.
func TestRemarkRows(t *testing.T) {
	var l Remarks
	rows := []Remark{{ID: "1", Name: "A", Title: "Face", Text: "thinner", State: "Not sent"}}
	l.SetRows(rows)
	was := &l.rows[0]
	l.SetRows([]Remark{rows[0]})
	if &l.rows[0] != was {
		t.Error("they were set again")
	}
	more := rows[0]
	for _, s := range []string{"one", "two", "three", "four"} {
		more.More = append(more.More, Said{"Somebody", s})
	}
	l.SetRows([]Remark{more})
	if len(l.rows[0].More) != 4 || l.rows[0].high() <= rows[0].high() {
		t.Error("what was said since is not in the row")
	}
	if last := more.last(); len(last) != 3 || last[2].Text != "four" {
		t.Errorf("the list shows %v", last)
	}
	if l.Button() != (ui.Rect{}) {
		t.Error("a button that was never drawn has a place")
	}
}
