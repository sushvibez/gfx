package gantt

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui/table"
)

func TestReadDate(t *testing.T) {
	for s, want := range map[string]string{
		"2027-04-03": "3 Apr 2027", "2027/4/3": "3 Apr 2027", "2027.04.03": "3 Apr 2027", "2027-04-03T10:30:00Z": "3 Apr 2027", "2027-04-03 10:30": "3 Apr 2027",
		"3.4.2027": "3 Apr 2027", "03.04.27": "3 Apr 2027", "3 Apr 2027": "3 Apr 2027", "3-Apr-27": "3 Apr 2027", "April 3, 2027": "3 Apr 2027", "Sat, 3 April 2027": "3 Apr 2027",
		"3 Sept 2027": "3 Sep 2027", "03/04/2027": "3 Apr 2027 or 4 Mar 2027", "3-4-2027": "3 Apr 2027 or 4 Mar 2027", "25/3/27": "25 Mar 2027", "3/25/2027 8:00 AM": "25 Mar 2027",
		"4/4/2027": "4 Apr 2027", "29 Feb 2028": "29 Feb 2028",
		"": "", "soon": "", "3 Apr": "", "26-Oct": "", "2027": "", "2027-13-03": "", "29 Feb 2027": "", "2027-04-03 to 2027-04-05": "", "27-04-03": "", "3/4": "", "32.1.2027": "", "3 Apr 9999": "", "1.2.3": "",
	} {
		r, ok := readDate(s)
		got := ""
		switch {
		case !ok:
		case r.both():
			got = fmt.Sprintf("%v or %v", r.dayFirst, r.monthFirst)
		case r.okDay:
			got = r.dayFirst.String()
		default:
			got = r.monthFirst.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}

func TestReadSpan(t *testing.T) {
	from, _ := civil(2027, 1, 31)
	for s, want := range map[string]string{"1": "31 Jan 2027", "5 days": "4 Feb 2027", "2 w": "13 Feb 2027", "1.5 weeks": "10 Feb 2027", "1 month": "2 Mar 2027", "0.5": "31 Jan 2027",
		"": "", "5 h": "", "1.5 months": "", "-2": "", "long": "", "5m": ""} {
		got := ""
		if x, ok := readSpan(s, units["day"]); ok {
			got = x.last(from).String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}

// read is a plan from a CSV text whose first line are the titles.
func read(t testing.TB, text string, said order) *plan {
	t.Helper()
	d, err := table.Read([]byte(text), table.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return planOf(d, 1, titlesOf(d), said)
}

func titlesOf(d *table.Data) (out []string) {
	if d.Rows() == 0 {
		return nil
	}
	for c := range d.Width(0) {
		out = append(out, d.Cell(0, c))
	}
	return out
}

// String is a line for each task.
func (p *plan) String() string {
	var out []string
	for _, t := range p.tasks {
		s := fmt.Sprintf("%s [%s]", t.label(), p.groups[t.group].name)
		if t.dated {
			s += fmt.Sprintf(" %v to %v", t.start, t.end)
		}
		for _, x := range []struct {
			on   bool
			name string
		}{{t.milestone, "milestone"}, {t.made, "worked out"}, {t.open, "open"}, {t.backwards, "backwards"}} {
			if x.on {
				s += ", " + x.name
			}
		}
		if t.progress >= 0 {
			s += fmt.Sprintf(", %.0f%%", 100*t.progress)
		}
		for _, l := range t.after {
			s += ", " + l.ends + " " + p.tasks[l.task].label()
		}
		if t.notes != nil {
			s += "; " + strings.Join(t.notes, "; ")
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func TestPlan(t *testing.T) {
	for what, c := range map[string]struct{ text, want string }{
		"a usual one": {"ID,Phase,Task,Start date,End date,Duration (weeks),Depends on,Status,% complete\n" +
			"1,Design,Draw it,2027-03-01,2027-03-12,9,,done,100%\n" +
			"2,Build,Weld,2027-03-15,,2,1,in progress,25%\n" +
			"3,Build,Paint,2027-03-29,2027-04-02,1,\"1, 2\",open,\n" +
			"4,Design,Approved,2027-03-12,2027-03-12,0,1,,0%\n",
			"1 [Design] 1 Mar 2027 to 12 Mar 2027, 100%\n" +
				"2 [Build] 15 Mar 2027 to 28 Mar 2027, worked out, 25%, FS 1\n" +
				"3 [Build] 29 Mar 2027 to 2 Apr 2027, FS 1, FS 2\n" +
				"4 [Design] 12 Mar 2027 to 12 Mar 2027, milestone, 0%, FS 1"},
		"headings, names instead of IDs": {"Task,Start,Days,After,Done\nThe frame\nCut,2027-03-01,3,,yes\nWeld,2027-03-04,2,cut,\nThe drive\nBuy,2027-03-02,x,Weld;Glue,no\n,,,,\n",
			"“Cut” [The frame] 1 Mar 2027 to 3 Mar 2027, worked out, 100%\n" +
				"“Weld” [The frame] 4 Mar 2027 to 5 Mar 2027, worked out, FS “Cut”\n" +
				"“Buy” [The drive] 2 Mar 2027 to 2 Mar 2027, open, 0%, FS “Weld”; The duration “x” can't be read; It has no end; It depends on “Glue”, which is not there; It starts on 2 Mar 2027, before “Weld” ends on 5 Mar 2027"},
		"what does not fit": {"No.,Task,Start,End,Predecessors,Progress\n" +
			"1,a,2027-03-10,2027-03-01,3,\n2,b,soon,2027-03-05,1FS+2d,40\n3,c,2027-03-01,2027-03-02,2 1,101\n4,d,,,4,\n4,e,2027-03-01,2027-03-02,-,some\n5,f,2027-03-01,2027-03-02,4,1\n",
			"1 [] 10 Mar 2027 to 1 Mar 2027, backwards, FS 3; It ends on 1 Mar 2027, before it starts on 10 Mar 2027; It depends on itself through others: “a” (1), “c” (3), “a” (1)\n" +
				"2 [] 5 Mar 2027 to 5 Mar 2027, milestone, 40%, FS 1; The start “soon” can't be read as a date\n" +
				"3 [] 1 Mar 2027 to 2 Mar 2027, 100%, FS 2, FS 1; The progress 101 is more than all of it\n" +
				"4 []; It has no date; The ID 4 stands more than once; It depends on 4, which stands more than once\n" +
				"4 [] 1 Mar 2027 to 2 Mar 2027; The progress “some” can't be read; The ID 4 stands more than once\n" +
				"5 [] 1 Mar 2027 to 2 Mar 2027, 1%; It depends on 4, which stands more than once"},
		"one date says how the others are meant": {"Task,Start,End\na,03/04/2027,05/04/2027\nb,06/04/2027,25/04/2027\n",
			"“a” [] 3 Apr 2027 to 5 Apr 2027\n“b” [] 6 Apr 2027 to 25 Apr 2027"},
		"other ends": {"ID,Task,Start,End,After\n1,a,2027-03-01,2027-03-10,\n2,b,2027-03-03,2027-03-04,1SS\n3,c,2027-03-03,2027-03-04,1FF-2d\n",
			"1 [] 1 Mar 2027 to 10 Mar 2027\n2 [] 3 Mar 2027 to 4 Mar 2027, SS 1\n3 [] 3 Mar 2027 to 4 Mar 2027, FF 1"},
	} {
		p := read(t, c.text, unsaid)
		if got := p.String(); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", what, got, c.want)
		}
		if p.ask != "" {
			t.Errorf("%s: asks about %q", what, p.ask)
		}
	}
}

func TestTwoWays(t *testing.T) {
	const text = "Task,Start,End\na,03/04/2027,05/04/2027\nb,2027-01-02,4/4/2027\n"
	p := read(t, text, unsaid)
	if p.ask != "03/04/2027" || p.tasks[0].dated || !p.tasks[1].dated || len(p.checks) != 2 {
		t.Errorf("asks about %q\n%v", p.ask, p)
	}
	if p := read(t, text, dayFirst); p.ask != "" || p.tasks[0].start.String() != "3 Apr 2027" {
		t.Errorf("day first:\n%v", p)
	}
	if p := read(t, text, monthFirst); p.ask != "" || p.tasks[0].end.String() != "4 May 2027" {
		t.Errorf("month first:\n%v", p)
	}
	// Both kinds in one file: nothing says how the first is meant.
	if p := read(t, "Task,Start,End\na,03/04/2027,05/04/2027\nb,25/03/2027,03/26/2027\n", unsaid); p.ask == "" || !p.tasks[1].dated {
		t.Errorf("mixed:\n%v", p)
	}
}

func TestColumns(t *testing.T) {
	for titles, want := range map[string]string{
		"Task,Start,End":          "sure",
		"Activity,Begin,Duration": "sure",
		"ID,Workstream,Task,Start wk,Dur wk,Start date,End date": "sure",
		"Task,Due":       "offered",
		"ID,Start,End":   "offered",
		"Item,Qty,Price": "Shown as a table: a Gantt chart needs a column for the start or the end.",
		"Start,End":      "Shown as a table: a Gantt chart needs a column for the task.",
		"":               "Shown as a table: a Gantt chart needs titles above its columns.",
	} {
		var l []string
		if titles != "" {
			l = strings.Split(titles, ",")
		}
		got := lacks(l)
		switch {
		case sure(l):
			got = "sure"
		case got == "":
			got = "offered"
		}
		if got != want {
			t.Errorf("%s: %s, want %s", titles, got, want)
		}
	}
	if c := columnsOf([]string{"ID", "Task", "Start wk", "Dur wk", "Start date"}); c.start != 4 || c.duration != 3 || c.unit != units["week"] {
		t.Errorf("%+v", c)
	}
}

// A long chain and a long circle, deeper than any stack should be.
func TestLongChain(t *testing.T) {
	var b strings.Builder
	b.WriteString("ID,Task,Start,End,After\n")
	const n = 19_999
	for i := range n {
		fmt.Fprintf(&b, "%d,t,2027-03-01,2027-03-01,%d\n", i+1, (i+1)%n+1)
	}
	p := read(t, b.String(), unsaid)
	circles := 0
	for _, c := range p.checks {
		if strings.HasPrefix(c.text, "It depends on itself through others: 1, 2, 3, 4, …, 19999, 1") || strings.Contains(c.text, "through others") {
			circles++
		}
	}
	if circles != 1 {
		t.Errorf("%d circles", circles)
	}
}

func FuzzPlan(f *testing.F) {
	f.Add("ID,Task,Start,End,Duration,Depends on,Progress\n1,a,2027-03-01,3/4/27,2 w,2,5%\n2,b,,1.1.2027,0,1;3FS+2,7")
	f.Add("Task,Start\na")
	f.Fuzz(func(t *testing.T, text string) {
		d, err := table.Read([]byte(text), table.Options{})
		if err != nil {
			return
		}
		for _, said := range []order{unsaid, dayFirst, monthFirst} {
			p := planOf(d, 1, titlesOf(d), said)
			for _, x := range p.tasks {
				if x.dated && (min(x.start, x.end) < p.from || max(x.start, x.end) > p.to || x.start < firstDay || x.end > lastDay) {
					t.Fatalf("%v to %v in %v to %v", x.start, x.end, p.from, p.to)
				}
				if x.progress != -1 && !(x.progress >= 0 && x.progress <= 1) {
					t.Fatal(x.progress)
				}
				for _, l := range x.after {
					if l.task < 0 || l.task >= len(p.tasks) {
						t.Fatal(l)
					}
				}
			}
		}
	})
}
