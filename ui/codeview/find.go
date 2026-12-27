package codeview

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
)

// FindOptions is how to look for a text. Without any it is found in any
// case and also within words.
type FindOptions struct {
	Case   bool // as written, capitals and all
	Words  bool // whole words only
	Regexp bool // a regular expression, as Go's regexp has them
	Within bool // only in what was selected
}

// hit is a place found. In a Source of lines its ends are bytes of the text,
// in others see place.
type hit struct{ from, to int }

// finding is the part of a View that searches.
type finding struct {
	box               int // 0, or which bar is open
	in                int // what has the keys
	findF, repF, numF *ui.InputState
	replacing         bool // the second field is shown
	pressed           int  // the letter of a field a drag began at
	how               FindOptions
	scope             [2]Pos // what Within means
	bad               error  // the expression is none
	note              string // what was done, until the next key

	found   []hit // in order
	at      int   // which of found, -1 for none
	looking int   // the search under way
	stop    chan struct{}
	rects   map[*ui.InputState]*fieldBox
}

const (
	boxFind = 1 + iota
	boxLine
)

const (
	inText = iota
	inFind
	inReplace
	inLine
)

// maxFound is how many places are kept. Replacing all has no such end.
const maxFound = 100_000

func newFinding() finding {
	return finding{findF: ui.NewInput(""), repF: ui.NewInput(""), numF: ui.NewInput(""), at: -1, rects: map[*ui.InputState]*fieldBox{}}
}

func (f *finding) query() string { return f.findF.Text.Get() }

// place is a position as one number, in the order of the text: its byte in
// a Source of lines, else its row and byte.
func (v *View) place(p Pos) int {
	if r, ok := v.src.(interface{ offset(Pos) int }); ok {
		return r.offset(p)
	}
	return p.Row<<rowShift | p.Byte
}

const rowShift = strconv.IntSize / 2

func (v *View) posOf(n int) Pos {
	if r, ok := v.src.(interface{ pos(int) Pos }); ok {
		return r.pos(n)
	}
	return Pos{n >> rowShift, n & (1<<rowShift - 1)}
}

// ---- what a caller does -----------------------------------------------------

// OpenFind shows the search field, with the selected word in it.
func (v *View) OpenFind() { v.openFind(inFind) }

// OpenReplace shows it with the field for what to put there instead, if the
// text can be edited.
func (v *View) OpenReplace() {
	if v.doc == nil || v.ReadOnly {
		v.openFind(inFind)
		return
	}
	v.replacing = true
	v.openFind(inFind)
}

func (v *View) openFind(in int) {
	from, to := v.selection()
	switch s := v.Selected(); {
	case s != "" && len(s) < 200 && !strings.Contains(s, "\n"):
		if v.how.Regexp {
			s = regexp.QuoteMeta(s)
		}
		v.findF.SetText(s)
	case s != "":
		v.scope = [2]Pos{from, to}
	}
	v.findF.SelectAll()
	v.box, v.in, v.note = boxFind, in, ""
	v.search(true)
	v.o.Redraw()
}

// OpenGoTo asks for a line's number.
func (v *View) OpenGoTo() {
	v.numF.SetText("")
	v.box, v.in = boxLine, inLine
	v.o.Redraw()
}

// Find looks for text, whatever the case of its letters, from the selection
// on.
func (v *View) Find(text string) { v.FindWith(text, FindOptions{}) }

// FindWith looks for text from the selection on. An error is about a regular
// expression.
func (v *View) FindWith(text string, how FindOptions) error {
	if from, to := v.selection(); how.Within && from != to {
		v.scope = [2]Pos{from, to}
	}
	v.findF.SetText(text)
	v.how, v.box, v.in = how, boxFind, inFind
	v.search(true)
	v.o.Redraw()
	return v.bad
}

// Found is which of how many places the search is at, from 1; 0 for none.
func (v *View) Found() (at, of int) { return v.at + 1, len(v.found) }

func (v *View) closeBox() {
	v.box, v.in, v.replacing, v.bad, v.note = 0, inText, false, nil, ""
	v.findF.SetText("")
	v.how.Within, v.scope = false, [2]Pos{}
	v.search(false)
	v.o.Redraw()
}

// setHow changes one of the options and searches again.
func (v *View) setHow(change func(*FindOptions)) {
	was := v.how.Within
	change(&v.how)
	if from, to := v.selection(); v.how.Within && !was && from.Row != to.Row {
		v.scope = [2]Pos{from, to}
	}
	v.note = ""
	from, _ := v.selection()
	v.anchor, v.caret = from, from
	v.search(true)
	v.o.Redraw()
}

// Next goes to the next place found, or with -1 the one before.
func (v *View) Next(step int) {
	n := len(v.found)
	if n == 0 {
		return
	}
	if v.at < 0 { // the cursor was moved: from there
		from, to := v.selection()
		i, _ := slices.BinarySearchFunc(v.found, v.place(to), func(h hit, at int) int { return h.from - at })
		if step < 0 {
			i, _ = slices.BinarySearchFunc(v.found, v.place(from), func(h hit, at int) int { return h.from - at })
			i--
		}
		v.goFound((i%n + n) % n)
		return
	}
	v.goFound(((v.at+step)%n + n) % n)
}

func (v *View) goFound(i int) {
	v.at = i
	h := v.found[i]
	v.anchor, v.caret = v.posOf(h.from), v.posOf(h.to)
	if v.doc != nil {
		v.moved()
	}
	p := v.anchor
	v.ShowRow(p.Row)
	s := v.src.Row(p.Row).Text
	end := len(s)
	if v.caret.Row == p.Row {
		end = v.caret.Byte
	}
	if a, b, w := float64(v.xOf(s, p.Byte)), float64(v.xOf(s, end)), float64(v.textW()); w > 0 && (a < v.x || b > v.x+w) {
		v.x = max(a-w/3, 0)
	}
}

// ---- searching ----------------------------------------------------------------

// matcher finds a text in a line.
type matcher struct {
	re    *regexp.Regexp // or
	query []rune
	how   FindOptions
}

func newMatcher(query string, how FindOptions) (*matcher, error) {
	m := &matcher{query: []rune(query), how: how}
	if !how.Regexp {
		return m, nil
	}
	if !how.Case {
		query = "(?i)" + query
	}
	var err error
	if m.re, err = regexp.Compile(query); err != nil {
		return nil, errors.New(strings.TrimPrefix(err.Error(), "error parsing regexp: "))
	}
	return m, nil
}

// each calls f for each place in a line, in order, with the places of an
// expression's groups after the first two, until it returns false.
func (m *matcher) each(s string, f func(at []int) bool) bool {
	if m.re != nil {
		if !m.re.MatchString(s) {
			return true
		}
		for _, at := range m.re.FindAllStringSubmatchIndex(s, -1) {
			if (!m.how.Words || whole(s, at[0], at[1])) && !f(at) {
				return false
			}
		}
		return true
	}
	q := string(m.query[0])
	lo, up := q, q
	if !m.how.Case {
		lo, up = string(unicode.ToLower(m.query[0])), string(unicode.ToUpper(m.query[0]))
	}
	nextLo, nextUp := -2, -2 // where each is next, -1 for nowhere
	for at := 0; at < len(s); {
		look := func(next *int, what string) {
			if *next != -1 && *next < at {
				if *next = strings.Index(s[at:], what); *next >= 0 {
					*next += at
				}
			}
		}
		look(&nextLo, lo)
		n := nextLo
		if up != lo {
			if look(&nextUp, up); n < 0 || nextUp >= 0 && nextUp < n {
				n = nextUp
			}
		}
		if n < 0 {
			break
		}
		at = n
		if k := m.matchAt(s[at:]); k > 0 && (!m.how.Words || whole(s, at, at+k)) {
			if !f([]int{at, at + k}) {
				return false
			}
			at += k
		} else {
			_, k := utf8.DecodeRuneInString(s[at:])
			at += k
		}
	}
	return true
}

// matchAt is how long a match at the start of s is, 0 for none.
func (m *matcher) matchAt(s string) int {
	at := 0
	for _, q := range m.query {
		r, n := utf8.DecodeRuneInString(s[at:])
		if n == 0 || r != q && (m.how.Case || unicode.ToLower(r) != unicode.ToLower(q)) {
			return 0
		}
		at += n
	}
	return at
}

// whole reports whether no word goes on at either end of a part of s.
func whole(s string, from, to int) bool {
	joined := func(at int) bool {
		a, n := utf8.DecodeLastRuneInString(s[:at])
		b, k := utf8.DecodeRuneInString(s[at:])
		return n > 0 && k > 0 && class(a) == 1 && class(b) == 1
	}
	return !joined(from) && !joined(to)
}

// scan calls f for every place in the lines of src, or its rows where it has
// none, that lies between two places (0 and 0: anywhere). s is the line, at
// where in it, and start where the line begins.
func scan(src Source, m *matcher, from, to int, stop <-chan struct{}, f func(s string, at []int, start int) bool) {
	stopped := func(i int) bool {
		if i%1024 != 0 {
			return false
		}
		select {
		case <-stop:
			return true
		default:
			return false
		}
	}
	one := func(s string, start int) bool {
		return m.each(s, func(at []int) bool {
			if to > 0 && (start+at[0] < from || start+at[1] > to) {
				return true
			}
			return f(s, at, start)
		})
	}
	r, ok := src.(interface{ all() rows })
	if !ok {
		for i := range src.Rows() {
			if stopped(i) || !one(src.Row(i).Text, i<<rowShift) {
				return
			}
		}
		return
	}
	t := r.all().text
	first, last := 0, t.Lines()-1
	if to > 0 {
		first, last = t.LineOf(from), t.LineOf(to)
	}
	// A piece of whole lines at a time: finding each line by itself would
	// take longer than searching it.
	for line := first; line <= last; {
		n := min(line+1024, last+1)
		at := t.LineStart(line)
		end := t.Len()
		if n < t.Lines() {
			end = t.LineStart(n)
		}
		if stopped(0) {
			return
		}
		for s := t.Slice(at, end); line < n; line++ {
			k := strings.IndexByte(s, '\n')
			row, next := s, len(s)
			if k >= 0 {
				row, next = strings.TrimSuffix(s[:k], "\r"), k+1
			}
			if !one(row, at) {
				return
			}
			s, at = s[next:], at+next
		}
	}
}

func (r rows) all() rows { return r }

// within is where to search, as places; 0 and 0 is everywhere.
func (v *View) within() (from, to int) {
	if !v.how.Within || v.scope[0] == v.scope[1] {
		return 0, 0
	}
	return v.place(v.scope[0]), v.place(v.scope[1])
}

// still is the source as it is now, for another goroutine.
func (v *View) still() Source {
	if v.doc != nil {
		return v.doc.Snapshot()
	}
	return v.src
}

// search finds every place, and with move goes to the next one.
func (v *View) search(move bool) {
	if v.stop != nil {
		close(v.stop)
		v.stop = nil
	}
	v.looking++
	v.at, v.bad = -1, nil
	if v.box != boxFind || v.query() == "" {
		v.found = nil
		return
	}
	m, err := newMatcher(v.query(), v.how)
	if err != nil {
		v.found, v.bad = nil, err
		return
	}
	if move { // the old places are of another search
		v.found = nil
	}
	src, id, stop := v.still(), v.looking, make(chan struct{})
	lo, hi := v.within()
	from, _ := v.selection()
	if move && from == (Pos{}) && v.doc == nil {
		from = Pos{Row: v.Top()}
	}
	find := func() []hit {
		var out []hit
		scan(src, m, lo, hi, stop, func(_ string, at []int, start int) bool {
			out = append(out, hit{start + at[0], start + at[1]})
			return len(out) < maxFound
		})
		return out
	}
	done := func(found []hit) {
		if v.looking != id {
			return
		}
		v.found, v.stop = found, nil
		if len(found) > 0 && move {
			i, _ := slices.BinarySearchFunc(found, v.place(from), func(h hit, at int) int { return h.from - at })
			v.goFound(i % len(found))
		}
		v.o.Redraw()
	}
	if v.o.Post == nil {
		done(find())
		return
	}
	v.stop = stop
	go func() {
		found := find()
		v.o.Post(func() { done(found) })
	}()
}

// refind searches again after an edit. Until that is done the places found
// before stay marked where they are now.
func (v *View) refind(place func(Pos) Pos, edits []textbuf.Edit) {
	if v.scope[0] != v.scope[1] {
		end := v.scope[1]
		v.scope[0], v.scope[1] = place(v.scope[0]), place(end)
	}
	if len(v.found) > 0 {
		if len(edits) > 1 || v.o.Post == nil {
			v.found = nil
		} else {
			e := edits[0]
			shift := len(e.Text) - (e.To - e.From)
			out := make([]hit, 0, len(v.found))
			for _, h := range v.found {
				if h.from >= e.To {
					out = append(out, hit{h.from + shift, h.to + shift})
				} else if h.to <= e.From {
					out = append(out, h)
				}
			}
			v.found = out
		}
	}
	if v.box == boxFind {
		v.search(false)
	}
}

// ---- replacing ------------------------------------------------------------------

// with is what to put in place of a match. In an expression $1 or ${name} is
// a group, \n a new line and \t a tab.
func (m *matcher) with(repl, br, s string, at []int) string {
	if m.re == nil {
		return repl
	}
	return string(m.re.ExpandString(nil, unescape(repl, br), s, at))
}

func unescape(s, br string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return strings.NewReplacer(`\\`, `\`, `\n`, br, `\t`, "\t").Replace(s)
}

// ReplaceOne puts repl in place of the match that is selected and goes to the
// next one, or only does that if none is. It reports whether it replaced.
func (v *View) ReplaceOne(repl string) bool {
	if v.doc == nil || v.ReadOnly || v.at < 0 || v.at >= len(v.found) {
		v.Next(1)
		return false
	}
	h := v.found[v.at]
	if from, to := v.offsets(); from != h.from || to != h.to {
		v.at = -1
		v.Next(1)
		return false
	}
	m, err := newMatcher(v.query(), v.how)
	if err != nil {
		return false
	}
	t := v.doc.text
	line := t.LineOf(h.from)
	s, start := t.Line(line), t.LineStart(line)
	done := false
	m.each(s, func(at []int) bool {
		if start+at[0] != h.from {
			return true
		}
		text := m.with(repl, t.Break(h.from), s, at)
		end := h.from + len(text)
		if h.from == h.to { // or the same nothing is found again
			end = v.beside(h.to, 1) + len(text)
		}
		v.apply(textbuf.Other, end, end, textbuf.Edit{From: h.from, To: h.to, Text: text})
		done = true
		return false
	})
	if done {
		v.search(true)
	}
	return done
}

// ReplaceAll puts repl in place of every match, as one step, and calls done
// with how many there were. With Options.Post it looks for them in the
// background; if the text is edited meanwhile nothing is replaced and it is
// -1.
func (v *View) ReplaceAll(repl string, done func(n int)) {
	if done == nil {
		done = func(int) {}
	}
	if v.doc == nil || v.ReadOnly || v.query() == "" {
		done(0)
		return
	}
	m, err := newMatcher(v.query(), v.how)
	if err != nil {
		done(0)
		return
	}
	d, t, state := v.doc, v.doc.text, v.doc.buf.State()
	src := v.still()
	lo, hi := v.within()
	look := func() (edits []textbuf.Edit) {
		br := "\n"
		if lf, crlf := t.Breaks(); crlf > lf {
			br = "\r\n"
		}
		scan(src, m, lo, hi, nil, func(s string, at []int, start int) bool {
			edits = append(edits, textbuf.Edit{From: start + at[0], To: start + at[1], Text: m.with(repl, br, s, at)})
			return true
		})
		return edits
	}
	put := func(edits []textbuf.Edit) {
		if v.doc != d || d.buf.State() != state {
			done(-1)
			return
		}
		if len(edits) > 0 {
			r := v.ranges()[0]
			v.apply(textbuf.Other, textbuf.Map(r.Anchor, edits, false), textbuf.Map(r.Caret, edits, false), edits...)
		}
		done(len(edits))
	}
	if v.o.Post == nil {
		put(look())
		return
	}
	go func() {
		edits := look()
		v.o.Post(func() { put(edits) })
	}()
}

func (v *View) replaceAll() {
	v.ReplaceAll(v.repF.Text.Get(), func(n int) {
		switch n {
		case -1:
			v.note = "The text has changed. Try again"
		case 1:
			v.note = "Replaced 1"
		default:
			v.note = fmt.Sprintf("Replaced %d", n)
		}
		v.o.Redraw()
	})
}

// ---- keys -------------------------------------------------------------------------

// findKey is the keys that work wherever the cursor is.
func (v *View) findKey(ev app.KeyEvent) bool {
	q := unicode.ToLower(ev.Rune)
	switch {
	case ev.Ctrl && !ev.Shift && !ev.Alt && q == 'f':
		v.OpenFind()
	case ev.Ctrl && !ev.Shift && !ev.Alt && q == 'g':
		v.OpenGoTo()
	case ev.Ctrl && !ev.Shift && !ev.Alt && q == 'h' && v.doc != nil && !v.ReadOnly:
		v.OpenReplace()
	case ev.Key == app.KeyF3 && !ev.Ctrl && !ev.Alt:
		v.note = ""
		if ev.Shift {
			v.Next(-1)
		} else {
			v.Next(1)
		}
		v.o.Redraw()
	case v.box == boxFind && ev.Alt && !ev.Ctrl && !ev.Shift && strings.ContainsRune("cwrl", q) && q != 0:
		for _, o := range v.switches() {
			if unicode.ToLower(rune(o.key)) == q {
				v.setHow(o.turn)
			}
		}
	default:
		return false
	}
	return true
}

type findSwitch struct {
	label, name string
	key         byte // with Alt
	on          bool
	turn        func(*FindOptions)
}

func (v *View) switches() []findSwitch {
	return []findSwitch{
		{"Aa", "Match case", 'C', v.how.Case, func(o *FindOptions) { o.Case = !o.Case }},
		{"W", "Whole words", 'W', v.how.Words, func(o *FindOptions) { o.Words = !o.Words }},
		{".*", "Regular expression", 'R', v.how.Regexp, func(o *FindOptions) { o.Regexp = !o.Regexp }},
		{"[ ]", "In the selection", 'L', v.how.Within, func(o *FindOptions) { o.Within = !o.Within }},
	}
}

func (v *View) field() *ui.InputState {
	switch v.in {
	case inReplace:
		return v.repF
	case inLine:
		return v.numF
	}
	return v.findF
}

// boxKey is the keys of the field that has them.
func (v *View) boxKey(ev app.KeyEvent) bool {
	f := v.field()
	ctrl := ev.Ctrl && !ev.Alt
	switch q := unicode.ToLower(ev.Rune); {
	case ev.Alt && !ev.Ctrl:
		return false
	case ev.Key == app.KeyEscape:
		v.closeBox()
		return true
	case ev.Key == app.KeyEnter:
		v.enter(ev)
		return true
	case ev.Key == app.KeyTab && v.replacing && !ev.Ctrl:
		v.in = inFind + inReplace - v.in
		v.field().SelectAll()
		return true
	case ctrl && (q == 'c' || q == 'x'):
		if s := f.SelectedText(); s != "" {
			v.o.Copy(s)
			if q == 'c' {
				return true
			}
			f.ReplaceSelection("")
		} else {
			return q == 'x' || v.CopySelection()
		}
	case ctrl && q == 'v':
		f.ReplaceSelection(strings.Map(func(q rune) rune {
			if q < ' ' && q != '\t' || v.in == inLine && (q < '0' || q > '9') {
				return -1
			}
			return q
		}, v.o.Paste()))
	case ctrl && strings.ContainsRune("azy", q) && q != 0,
		ev.Key == app.KeyLeft, ev.Key == app.KeyRight, ev.Key == app.KeyHome, ev.Key == app.KeyEnd,
		ev.Key == app.KeyBackspace, ev.Key == app.KeyDelete:
		was := f.Text.Get()
		if f.Key(ev); f.Text.Get() == was {
			return true
		}
	case ctrl || ev.Key != app.KeyNone || ev.Rune < ' ' || ev.Rune == 0x7f:
		return false
	case v.in == inLine && (ev.Rune < '0' || ev.Rune > '9' || len(f.Text.Get()) > 8):
		return true
	default:
		f.Key(ev)
	}
	v.note = ""
	if v.in == inFind {
		from, _ := v.selection() // it goes on from where the match began
		v.anchor, v.caret = from, from
		v.search(true)
	}
	return true
}

func (v *View) enter(ev app.KeyEvent) {
	v.note = ""
	switch {
	case v.in == inLine:
		n, err := strconv.Atoi(v.numF.Text.Get())
		v.closeBox()
		if err == nil {
			v.GoTo(n)
		}
	case v.in == inReplace && ev.Ctrl:
		v.replaceAll()
	case v.in == inReplace && !ev.Shift:
		v.ReplaceOne(v.repF.Text.Get())
	case ev.Shift:
		v.Next(-1)
	default:
		v.Next(1)
	}
}

// ---- the bar ------------------------------------------------------------------------

// bar is the field to search in, or the one for a line's number.
func (v *View) bar() ui.Element {
	st := &v.o.Style
	row := func() *ui.DivEl { return ui.Div().Row().CrossFill().H(32).PadXY(8, 0).Gap(6).ItemsCenter() }
	button := func(label, name string, run func()) *ui.DivEl {
		return ui.Div().Row().H(24).PadXY(7, 0).ItemsCenter().Rounded(4).HoverBg(st.Select).Cursor(app.CursorDefault).
			Access(ui.Access{Role: ui.RoleButton, Name: name, Checked: -1, Expanded: -1}).OnClick(func() { run(); v.o.Redraw() }).
			Children(ui.Text(label, st.Text).SizePx(13))
	}
	bar := ui.Div().Col().CrossFill().Bg(st.Field).BorderBottom(1, st.FieldLine)
	if v.box == boxLine {
		note := ""
		if t, ok := v.src.(lined); ok {
			note = fmt.Sprintf("of %d", t.Lines())
		}
		return bar.Children(row().Children(ui.Text("Go to line", st.Muted).SizePx(13), v.input(v.numF, inLine, "Go to line"),
			ui.Text(note, st.Muted).SizePx(13), button("×", "Close", v.closeBox)))
	}
	line := row().Children(v.input(v.findF, inFind, "Find"))
	for _, o := range v.switches() {
		b := button(o.label, o.name, func() { v.setHow(o.turn) })
		a := ui.Access{Role: ui.RoleSwitch, Name: o.name, Description: "Alt+" + string(rune(o.key)), Checked: 0, Expanded: -1}
		if o.on {
			a.Checked = 1
			b.Bg(st.Select)
		}
		line.Children(b.Access(a))
	}
	line.Children(ui.Text(v.says(), st.Muted).SizePx(13), button("↑", "Previous", func() { v.Next(-1) }), button("↓", "Next", func() { v.Next(1) }), button("×", "Close", v.closeBox))
	bar.Children(line)
	if v.replacing && v.doc != nil && !v.ReadOnly {
		bar.Children(row().Children(v.input(v.repF, inReplace, "Replace with"),
			button("Replace", "Replace", func() { v.note = ""; v.ReplaceOne(v.repF.Text.Get()) }), button("Replace all", "Replace all", v.replaceAll)))
	}
	return bar
}

// says is how the search went.
func (v *View) says() string {
	n := len(v.found)
	switch {
	case v.note != "":
		return v.note
	case v.bad != nil:
		return v.bad.Error()
	case v.query() == "":
		return ""
	case v.stop != nil && n == 0:
		return "Searching..."
	case n == 0:
		return "Not found"
	case n >= maxFound:
		return fmt.Sprintf("%d of %d or more", v.at+1, n)
	case v.at < 0:
		return fmt.Sprintf("%d found", n)
	}
	return fmt.Sprintf("%d of %d", v.at+1, n)
}

// fieldBox is where a field was drawn, for clicks in it.
type fieldBox struct {
	font   *render.Font
	x      float32 // of the text, scrolled
	scroll float32
}

// input draws a field and takes its clicks. Its keys come by HandleKey, as
// the text's do, so that it works in any host.
func (v *View) input(f *ui.InputState, in int, name string) ui.Element {
	st := &v.o.Style
	b := v.rects[f]
	if b == nil {
		b = &fieldBox{}
		v.rects[f] = b
	}
	draw := func(r *render.Renderer2D, font *render.Font, rect ui.Rect) {
		if font == nil {
			return
		}
		font = font.AtSize(13)
		text := []rune(f.Text.Get())
		wide := func(n int) float32 { return font.TextWidth(string(text[:min(n, len(text))])) }
		caret, room := wide(f.Caret()), rect.W-12
		b.scroll = min(b.scroll, max(wide(len(text))-room, 0), caret)
		b.scroll = max(b.scroll, caret-room, 0)
		b.font, b.x = font, rect.X+6-b.scroll
		h := font.FaceHeight()
		y := rect.Y + (rect.H-h)/2
		if from, to := f.Selection(); from != to && v.in == in {
			r.FillRect(b.x+wide(from), y, wide(to)-wide(from), h, st.Select)
		}
		if len(text) == 0 {
			r.DrawText(font, b.x, y, name, st.Muted)
		} else {
			r.DrawText(font, b.x, y, string(text), st.Text)
		}
		if v.in == in && !v.away {
			r.FillRect(b.x+caret, y, 1.5, h, st.Text)
		}
	}
	line := st.FieldLine
	if v.in == in {
		line = st.Muted
	}
	return ui.Div().Row().Grow().Shrink().MinW(60).H(24).Rounded(4).Bg(st.Back).Border(1, line).Cursor(app.CursorText).Key(f).
		Access(ui.Access{Role: ui.RoleTextField, Name: name, Value: f.Text.Get(), Checked: -1, Expanded: -1}).
		OnPointer(func(x, _ float32, phase ui.DragPhase) {
			if b.font == nil || phase == ui.DragEnd {
				return
			}
			v.in = in
			s, at := f.Text.Get(), 0
			for _, i := range ui.Graphemes(s) {
				if i > 0 && x < b.x+(b.font.TextWidth(s[:at])+b.font.TextWidth(s[:i]))/2 {
					break
				}
				at = i
			}
			n := utf8.RuneCountInString(s[:at])
			if phase == ui.DragStart {
				f.SetCursor(n)
				v.pressed = n
			} else {
				f.Select(v.pressed, n)
			}
			v.o.Redraw()
		}).
		Children(ui.NewCanvasFont(0, 0, draw).Grow().CrossFill())
}
