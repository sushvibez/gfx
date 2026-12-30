package changes

import "testing"

func TestNext(t *testing.T) {
	var l List
	if l.Chosen = None; l.Next(1) != None || l.Next(-1) != None {
		t.Error("an empty list has nothing to choose")
	}
	l.SetRows([]Row{{Note: "a note"}, {Head: "Steps"}})
	if l.Next(1) != None {
		t.Error("headings and notes are not chosen")
	}
	l.SetRows([]Row{{Note: "a note"}, {Head: "Steps", ID: 7}, {Lines: []string{"a"}, ID: 7}, {Head: "Rest"}, {Lines: []string{"b"}, ID: 3, Quiet: true}})
	for _, x := range []struct{ at, d, want int }{{None, 1, 7}, {None, -1, 3}, {7, 1, 3}, {3, 1, 7}, {7, -1, 3}, {99, 1, 7}} {
		if l.Chosen = x.at; l.Next(x.d) != x.want {
			t.Errorf("from %d by %d: %d, not %d", x.at, x.d, l.Next(x.d), x.want)
		}
	}
}
