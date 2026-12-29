//go:build linux || windows

package gantt

import (
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

func TestOverdue(t *testing.T) {
	// Today is 14 April 2027.
	p := read(t, "ID,Task,Start,End,Progress,Status\n"+
		"1,yesterday,2027-04-01,2027-04-13,,\n2,today,2027-04-01,2027-04-14,,open\n3,finished,2027-04-01,2027-04-02,,Done\n4,all of it,2027-04-01,2027-04-02,100%,open\n"+
		"5,given up,2027-04-01,2027-04-02,,cancelled\n6,no end,2027-04-01,,,open\n7,backwards,2027-04-02,2027-04-01,,open\n8,nearly,2027-04-01,2027-04-04,90%,in progress\n9,no date,,,,open\n10,a word of their own,2027-04-01,2027-04-04,,parked\n", unsaid)
	var got []string
	for i := range p.tasks {
		if p.tasks[i].overdue(today()) > 0 {
			got = append(got, p.tasks[i].id)
		}
	}
	if s := strings.Join(got, " "); s != "1 8 10" || p.tasks[0].overdue(today()) != 1 {
		t.Errorf("overdue are %s", s)
	}
}

func TestShowOverdue(t *testing.T) {
	for _, theme := range []string{"light", "dark"} {
		w := open(t, theme, "shed.csv", strings.Replace(shed, "Timber arrives,Sawmill,2027-03-25,2027-04-21", "Timber arrives,Sawmill,2027-03-25,2027-04-12", 1))
		w.save("overdue-" + theme)
		w.press("2 overdue")
		if len(w.g.lines) != 3 || w.g.at[5] < 0 || w.g.at[6] < 0 {
			t.Errorf("%v shows", w.g.lines)
		}
		w.click(w.bar("6"))
		w.save("overdue-only-" + theme)
		w.press("1 to check") // this one is not overdue
		w.press("Walls and door: It starts on 12 May 2027, before “Frame and roof” (9) ends on 16 May 2027")
		if w.g.late || w.chosen() != "10" || len(w.g.lines) != 15 {
			t.Errorf("%q is chosen in %d lines", w.chosen(), len(w.g.lines))
		}
		w.press("2 overdue")
		w.press("2 overdue")
		if len(w.g.lines) != 15 {
			t.Errorf("%d lines", len(w.g.lines))
		}
		// Together with the filter.
		w.press("2 overdue")
		w.key(app.KeyEvent{Ctrl: true, Rune: 'f'})
		for _, r := range "saw" {
			w.send(nil, app.KeyEvent{Down: true, Rune: r})
		}
		w.draw()
		if len(w.g.lines) != 2 || w.g.at[5] < 0 {
			t.Errorf("%v shows with a filter", w.g.lines)
		}
	}
}
