package xlsx

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// More limits, variables only for tests.
var (
	maxRemarks  = 50_000   // of a sheet
	maxRemark   = 32 << 10 // bytes of one
	maxSaid     = 16 << 20 // bytes of all
	maxNoteFile = 8        // parts that a sheet has them in, and a workbook the persons
)

// Note is what people have written at a cell: an old note is one remark, a
// thread of comments the first and its replies, in their order.
type Note struct {
	Remarks []Remark
	Done    bool // the thread is marked as resolved
}

// Remark is what one person wrote. Author is as the file has it, "" where it
// names none; At is zero for old notes, which have no time.
type Remark struct {
	Author string
	At     time.Time
	Text   string
}

// readPersons reads who writes in threads. Without them only names are
// missing.
func (b *Book) readPersons(ctx context.Context, rels map[string]relation) error {
	b.persons = map[string]string{}
	for _, part := range targets(rels, "/person") {
		f := b.file(part)
		if f == nil {
			continue
		}
		if err := walk(ctx, f, func(tag string, a attrs) error {
			if tag == "person" && len(b.persons) < maxMarks {
				b.persons[strings.ToUpper(a.get("id"))] = a.get("displayName")
			}
			return nil
		}, nil, nil); err != nil && ctx.Err() != nil {
			return err
		}
	}
	return nil
}

// targets are the parts of a kind, in an order that is always the same.
func targets(rels map[string]relation, kind string) (out []string) {
	for _, r := range rels {
		if !r.outside && strings.HasSuffix(r.kind, kind) {
			out = append(out, r.target)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(len(out), maxNoteFile)]
}

// notes gathers what is said in a sheet.
type notes struct {
	b    *Book
	s    *Sheet
	n    int // remarks
	size int // of their texts
}

// read fills Sheet.Notes. Damaged parts cost only what is in them: the cells
// show all the same.
func (x *notes) read(ctx context.Context, rels map[string]relation) error {
	x.s.Notes = map[Place]*Note{}
	// For programs that know no threads, their text stands among the old notes
	// too. So the threads come first.
	for _, k := range []struct {
		kind string
		read func(context.Context, string) error
	}{{"/threadedComment", x.threads}, {"/comments", x.old}} {
		for _, part := range targets(rels, k.kind) {
			if err := k.read(ctx, part); err != nil {
				if ctx.Err() != nil {
					return err
				}
				x.s.NotesLost = true
			}
		}
	}
	return nil
}

// words are the text of a remark, which has a limit.
type words struct {
	b  []byte
	in bool
}

func (w *words) add(s []byte) {
	if w.in && len(w.b) <= maxRemark {
		w.b = append(w.b, s...)
	}
}

func (w *words) String() string {
	s := string(w.b)
	if len(s) > maxRemark {
		n := maxRemark
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	return strings.TrimSpace(strings.ReplaceAll(unescape(s), "\r\n", "\n"))
}

// take is whether there is room for one more.
func (x *notes) take(r Remark) bool {
	x.n++
	x.size += len(r.Text)
	return x.n <= maxRemarks && x.size <= maxSaid
}

func (x *notes) old(ctx context.Context, part string) error {
	f := x.b.file(part)
	if f == nil {
		return ErrDamaged
	}
	var (
		authors []string
		w       words
		name    words
		at      Place
		ok, one bool
		by      string
		aloud   int
	)
	return walk(ctx, f, func(tag string, a attrs) error {
		switch tag {
		case "author":
			name = words{in: true}
		case "comment":
			var to Area
			to, ok = area(a.get("ref"))
			at, by, w, one = to.From, "", words{b: w.b[:0]}, true
			if i, valid := index(a.get("authorId")); valid && i < len(authors) {
				by = authors[i]
			}
		case "rPh":
			aloud++
		case "t":
			w.in = one && aloud == 0
		}
		return nil
	}, func(tag string) error {
		switch tag {
		case "author":
			if len(authors) >= maxRemarks {
				return ErrLarge
			}
			authors = append(authors, name.String())
			name.in = false
		case "rPh":
			aloud--
		case "t":
			w.in = false
		case "comment":
			one = false
			if !ok || at.Col >= MaxCols {
				x.s.NotesLost = true
				return nil
			}
			if x.s.Notes[at] != nil {
				return nil
			}
			r := Remark{Author: by, Text: w.String()}
			if strings.HasPrefix(by, "tc=") { // a thread that could not be read
				r.Author = ""
			} else if s, ok := strings.CutPrefix(r.Text, by+":"); ok && by != "" {
				r.Text = strings.TrimSpace(s) // spreadsheet programs write the name into the text
			}
			if r.Text == "" {
				return nil
			}
			if !x.take(r) {
				return ErrLarge
			}
			x.s.Notes[at] = &Note{Remarks: []Remark{r}}
		}
		return nil
	}, func(s []byte) { w.add(s); name.add(s) })
}

// index reads a number that counts from 0.
func index(s string) (n int, ok bool) {
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func (x *notes) threads(ctx context.Context, part string) error {
	f := x.b.file(part)
	if f == nil {
		return ErrDamaged
	}
	type said struct {
		Remark
		at    Place
		first bool
	}
	var (
		all   []said
		where = map[string]Place{} // of each remark, for replies that don't say it
		done  = map[Place]bool{}
		one   said
		in    bool
		ok    bool
		w     words
	)
	err := walk(ctx, f, func(tag string, a attrs) error {
		switch tag {
		case "threadedComment":
			parent := strings.ToUpper(a.get("parentId"))
			one = said{Remark: Remark{Author: x.b.persons[strings.ToUpper(a.get("personId"))], At: when(a.get("dT"))}, first: parent == ""}
			var to Area
			if to, ok = area(a.get("ref")); ok {
				one.at = to.From
			} else {
				one.at, ok = where[parent]
			}
			w, in = words{b: w.b[:0]}, true
			if ok = ok && one.at.Col < MaxCols; ok {
				if id := strings.ToUpper(a.get("id")); id != "" {
					where[id] = one.at
				}
				if one.first && yes(a.get("done")) {
					done[one.at] = true
				}
			}
		case "text":
			w.in = in
		}
		return nil
	}, func(tag string) error {
		switch tag {
		case "text":
			w.in = false
		case "threadedComment":
			in = false
			if !ok {
				x.s.NotesLost = true
				return nil
			}
			if one.Text = w.String(); one.Text == "" {
				return nil
			}
			if !x.take(one.Remark) {
				return ErrLarge
			}
			all = append(all, one)
		}
		return nil
	}, w.add)

	// What was read before the damage counts.
	groups := map[Place][]said{}
	for _, r := range all {
		groups[r.at] = append(groups[r.at], r)
	}
	for at, g := range groups {
		timed := !slices.ContainsFunc(g, func(r said) bool { return r.At.IsZero() })
		slices.SortStableFunc(g, func(a, b said) int {
			switch {
			case a.first != b.first && a.first:
				return -1
			case a.first != b.first:
				return 1
			case timed:
				return cmp.Compare(a.At.UnixNano(), b.At.UnixNano())
			}
			return 0
		})
		n := &Note{Done: done[at]}
		for _, r := range g {
			n.Remarks = append(n.Remarks, r.Remark)
		}
		x.s.Notes[at] = n
	}
	return err
}

// when reads "2027-01-02T10:30:00.00", which is in UTC.
func when(s string) time.Time {
	for _, l := range []string{"2006-01-02T15:04:05", time.RFC3339} {
		if t, err := time.Parse(l, s); err == nil && t.Year() > 1900 && t.Year() < 2200 {
			return t
		}
	}
	return time.Time{}
}
