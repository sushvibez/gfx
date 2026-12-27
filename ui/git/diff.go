package git

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/syntax"
)

// Text is a difference of one file to show in a codeview: the lines without
// their signs, both numbers beside them, what changed within a line marked.
type Text struct {
	// Note says what there is besides lines, or in their place: "This is
	// not a text file."
	Note           string
	Added, Removed int

	rows   []codeview.Row
	hunks  []int
	wide   int
	number int
}

// ParseDiff reads git's unified form. name decides the colours.
func ParseDiff(name, diff string) *Text {
	t := &Text{}
	lang := syntax.For(name, nil)
	var before, after syntax.State // each side has its own
	old, now := 0, 0               // the next numbers
	leftOld, leftNow := 0, 0       // lines still to come in this part
	var notes []string
	removed := 0 // where the lines taken away begin, before those added
	add := func(r codeview.Row, st *syntax.State) {
		r.Text = strings.TrimSuffix(r.Text, "\r")
		if len(r.Text) < 20_000 {
			r.Spans, *st = lang.Line(r.Text, *st, nil)
		}
		t.rows = append(t.rows, r)
	}
	for len(diff) > 0 {
		line, rest, _ := strings.Cut(diff, "\n")
		diff = rest
		if leftOld > 0 || leftNow > 0 {
			sign, text := byte(' '), line
			if line != "" {
				sign, text = line[0], line[1:]
			}
			switch sign {
			case '-':
				if n := len(t.rows); n == 0 || t.rows[n-1].Mark != codeview.Removed {
					removed = n
				}
				add(codeview.Row{Text: text, Num: [2]int{old, 0}, Mark: codeview.Removed}, &before)
				old, leftOld, t.Removed = old+1, leftOld-1, t.Removed+1
			case '+':
				add(codeview.Row{Text: text, Num: [2]int{0, now}, Mark: codeview.Added}, &after)
				now, leftNow, t.Added = now+1, leftNow-1, t.Added+1
				if next := diff; leftNow == 0 || !strings.HasPrefix(next, "+") {
					t.pair(removed)
				}
			case '\\': // no newline at the end of the file
			default:
				st := before
				add(codeview.Row{Text: text, Num: [2]int{old, now}}, &st)
				before, after = st, st
				old, now, leftOld, leftNow = old+1, now+1, leftOld-1, leftNow-1
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "@@ "):
			ranges, head, _ := strings.Cut(line[3:], " @@")
			a, b, _ := strings.Cut(ranges, " ")
			old, leftOld = span(a)
			now, leftNow = span(b)
			t.hunks = append(t.hunks, len(t.rows))
			before, after, removed = 0, 0, len(t.rows)+1
			t.rows = append(t.rows, codeview.Row{Text: strings.TrimSpace("Line " + strconv.Itoa(max(now, 1)) + "   " + strings.TrimSpace(head)), Mark: codeview.Hunk})
		case strings.HasPrefix(line, "Binary files "), strings.HasPrefix(line, "GIT binary patch"):
			notes = append(notes, "This is not a text file.")
		case strings.HasPrefix(line, "new file mode 120000"):
			notes = append(notes, "This is a link.")
		case strings.HasPrefix(line, "rename from "):
			notes = append(notes, "Renamed from "+strings.TrimPrefix(line, "rename from ")+".")
		case strings.HasPrefix(line, "old mode "):
			notes = append(notes, "Its rights were "+strings.TrimPrefix(line, "old mode ")+".")
		case strings.HasPrefix(line, "new mode "):
			notes = append(notes, "Its rights are now "+strings.TrimPrefix(line, "new mode ")+".")
		}
	}
	t.Note = strings.Join(notes, " ")
	t.finish()
	return t
}

// span reads "-12,3" as 12 and 3.
func span(s string) (from, n int) {
	a, b, two := strings.Cut(strings.TrimLeft(s, "+-"), ",")
	from, _ = strconv.Atoi(a)
	n = 1
	if two {
		n, _ = strconv.Atoi(b)
	}
	return from, n
}

// pair marks what changed within lines: where as many were added as taken
// away, each is taken for the other's new form. from is the first taken away.
func (t *Text) pair(from int) {
	rows := t.rows[min(from, len(t.rows)):]
	n := 0
	for n < len(rows) && rows[n].Mark == codeview.Removed {
		n++
	}
	if n == 0 || len(rows) != 2*n || rows[n].Mark != codeview.Added {
		return
	}
	for i := range n {
		a, b := &rows[i], &rows[n+i]
		head, tail := common(a.Text, b.Text)
		if same := head + tail; same*3 < min(len(a.Text), len(b.Text)) {
			continue // another line altogether
		}
		if head < len(a.Text)-tail {
			a.Emph = [][2]int{{head, len(a.Text) - tail}}
		}
		if head < len(b.Text)-tail {
			b.Emph = [][2]int{{head, len(b.Text) - tail}}
		}
	}
}

// common is how many bytes two lines share at their starts and ends, in
// whole letters.
func common(a, b string) (head, tail int) {
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	for head > 0 && (head < len(a) && !utf8.RuneStart(a[head]) || head < len(b) && !utf8.RuneStart(b[head])) {
		head--
	}
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	for tail > 0 && !utf8.RuneStart(a[len(a)-tail]) {
		tail--
	}
	return head, tail
}

// finish cuts rows that are too long, and measures.
func (t *Text) finish() {
	if slices.ContainsFunc(t.rows, func(r codeview.Row) bool { return len(r.Text) > codeview.MaxRow }) {
		var out []codeview.Row
		moved := make([]int, len(t.rows))
		for i, r := range t.rows {
			moved[i] = len(out)
			for text := r.Text; ; {
				if len(text) <= codeview.MaxRow {
					out = append(out, codeview.Row{Text: text, Num: r.Num, Mark: r.Mark, Cont: r.Cont})
					if len(r.Text) <= codeview.MaxRow {
						out[len(out)-1] = r
					}
					break
				}
				n := codeview.MaxRow
				for !utf8.RuneStart(text[n]) && n > codeview.MaxRow-3 {
					n--
				}
				out = append(out, codeview.Row{Text: text[:n], Num: r.Num, Mark: r.Mark, Cont: r.Cont})
				text, r.Num, r.Cont = text[n:], [2]int{}, true
			}
		}
		for i, h := range t.hunks {
			t.hunks[i] = moved[h]
		}
		t.rows = out
	}
	for _, r := range t.rows {
		t.wide = max(t.wide, len(r.Text)+3*strings.Count(r.Text, "\t"))
		t.number = max(t.number, r.Num[0], r.Num[1])
	}
}

// Rows, Row, Width and Numbers make it a codeview.Source with two columns
// of numbers.
func (t *Text) Rows() int              { return len(t.rows) }
func (t *Text) Row(i int) codeview.Row { return t.rows[i] }
func (t *Text) Width() int             { return t.wide }
func (t *Text) Numbers() int           { return t.number }

// Changes are the rows where a block of changed lines begins.
func (t *Text) Changes() []int {
	var out []int
	for i, r := range t.rows {
		on := r.Mark == codeview.Added || r.Mark == codeview.Removed
		if on && (i == 0 || t.rows[i-1].Mark != codeview.Added && t.rows[i-1].Mark != codeview.Removed) {
			out = append(out, i)
		}
	}
	return out
}
