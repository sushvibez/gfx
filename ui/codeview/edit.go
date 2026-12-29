package codeview

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/syntax"
)

// Editing. A View has one cursor so far, but each edit goes to the buffer as
// a list with a list of cursors, so that there can be more.

func (v *View) access() ui.Access {
	a := ui.Access{Role: ui.RoleGroup, Name: "Text", Checked: -1, Expanded: -1}
	if d := v.doc; d != nil {
		// A screen reader reads the line the cursor is in, not a whole file.
		line, _ := d.line(v.caret.Row)
		a.Role, a.Value, a.Disabled = ui.RoleTextField, d.row(v.caret.Row), v.ReadOnly
		a.Description = "Line " + strconv.Itoa(line+1) + " of " + strconv.Itoa(d.Lines())
	}
	return a
}

// Caret is the line and the column of the cursor, both from 1; a column is a
// character.
func (v *View) Caret() (line, column int) {
	d := v.doc
	if d == nil {
		return v.src.Row(v.caret.Row).Num[0], 1
	}
	at := d.offset(v.caret)
	line = d.text.LineOf(at)
	start := d.text.LineStart(line)
	if s := d.text.Slice(max(start, at-1<<16), at); ascii(s) {
		column = at - start
	} else {
		column = max(at-1<<16-start, 0) + len(ui.Graphemes(s)) - 1
	}
	return line + 1, column + 1
}

// offsets are the two ends of the selection in the text, in order.
func (v *View) offsets() (from, to int) {
	a, b := v.selection()
	return v.doc.offset(a), v.doc.offset(b)
}

func (v *View) ranges() []textbuf.Range {
	return []textbuf.Range{{Anchor: v.doc.offset(v.anchor), Caret: v.doc.offset(v.caret)}}
}

// moved is for a cursor that was moved: what is typed next is a new step.
func (v *View) moved() {
	v.goal = -1
	v.doc.buf.Seal()
}

// Select selects from one byte of a Doc's text to another, where the cursor
// is then, and brings that into view.
func (v *View) Select(anchor, caret int) {
	if v.doc == nil {
		return
	}
	v.anchor, v.caret = v.doc.pos(anchor), v.doc.pos(caret)
	v.moved()
	v.reveal()
	v.o.Redraw()
}

// moveTo puts the cursor at a byte, or selects to there.
func (v *View) moveTo(at int, extend bool) {
	v.caret = v.doc.pos(at)
	if !extend {
		v.anchor = v.caret
	}
	v.moved()
	v.reveal()
}

// reveal brings the cursor into view by the shortest way.
func (v *View) reveal() {
	if v.rect.H == 0 || v.rowH == 0 {
		v.want = v.caret.Row
		return
	}
	y, h := float64(v.caret.Row)*float64(v.rowH), float64(v.rect.H)
	low := y + float64(v.rowH)
	if _, across := v.bars(); across.W > 0 {
		low += barW
	}
	if y < v.y || h < 2*float64(v.rowH) {
		v.y = y
	} else if low > v.y+h {
		v.y = low - h
	}
	x, w := float64(v.xOf(v.src.Row(v.caret.Row).Text, v.caret.Byte)), float64(v.textW())
	if room := min(float64(4*v.cw), w/3); x < v.x+room {
		v.x = x - room
	} else if x > v.x+w-room {
		v.x = x - w + room
	}
	v.clamp()
}

// follow keeps the cursor and the first row in sight where they were in the
// text, whoever has edited it.
func (v *View) follow(old rows, edits []textbuf.Edit) {
	d := v.doc
	place := func(p Pos) Pos {
		at := old.offset(p)
		for _, e := range edits {
			if e.From < at && at < e.To { // what it was in is another text now
				return v.inside(p)
			}
		}
		return d.pos(textbuf.Map(at, edits, false))
	}
	top := Pos{Row: min(v.Top(), old.Rows()-1)}
	v.y += float64(place(top).Row-top.Row) * float64(v.rowH)
	v.anchor, v.caret = place(v.anchor), place(v.caret)
	v.from, v.to = place(v.from), place(v.to)
	v.goal = -1
	v.clamp()
	v.refind(place, edits)
	v.o.Redraw()
}

// apply does edits as one step, after which the selection is as given.
func (v *View) apply(kind textbuf.Kind, anchor, caret int, edits ...textbuf.Edit) {
	if v.ReadOnly {
		return
	}
	d := v.doc
	d.buf.Edit(kind, v.ranges(), []textbuf.Range{{Anchor: anchor, Caret: caret}}, edits...)
	v.anchor, v.caret = d.pos(anchor), d.pos(caret)
	v.goal = -1
	v.reveal()
	v.o.Redraw()
}

// Insert puts text in place of the selection, as a step of its own. Its line
// ends become those of the text around it.
func (v *View) Insert(s string) { v.put(textbuf.Other, s) }

func (v *View) put(kind textbuf.Kind, s string) {
	if v.doc == nil {
		return
	}
	from, to := v.offsets()
	s = textbuf.WithBreak(s, v.doc.text.Break(from))
	v.apply(kind, from+len(s), from+len(s), textbuf.Edit{From: from, To: to, Text: s})
}

// ReplaceLines puts lines, given without their ends, in place of the lines
// from..to, which count from 0, as a step of its own. The line ends are those
// of the text around. It reports whether something has changed.
func (v *View) ReplaceLines(from, to int, lines []string) bool {
	if v.doc == nil || v.ReadOnly {
		return false
	}
	t := v.doc.text
	n := t.Lines()
	if from < 0 || to < from || to > n || from == to && len(lines) == 0 {
		return false
	}
	at := func(line int) int {
		if line == n {
			return t.Len()
		}
		return t.LineStart(line)
	}
	a, b := at(from), at(to)
	br := t.Break(t.LineStart(min(from, n-1)))
	s := strings.Join(lines, br)
	caret := a
	switch {
	case to < n && len(lines) > 0:
		s += br
	case to < n:
	case from == n: // after the last line, which has no end
		s = br + s
		caret += len(br)
	case len(lines) == 0 && from > 0: // the line before is the last now
		a = t.LineEnd(from - 1)
		caret = a
	}
	was := v.doc.buf.State()
	v.apply(textbuf.Other, caret, caret, textbuf.Edit{From: a, To: b, Text: s})
	return v.doc.buf.State() != was
}

// Undo and Redo take a step back, or do it again.
func (v *View) Undo() bool { return v.history((*textbuf.Buffer).Undo) }
func (v *View) Redo() bool { return v.history((*textbuf.Buffer).Redo) }

func (v *View) history(step func(*textbuf.Buffer) ([]textbuf.Range, bool)) bool {
	if v.doc == nil || v.ReadOnly {
		return false
	}
	at, ok := step(v.doc.buf)
	if len(at) > 0 {
		v.anchor, v.caret = v.doc.pos(at[0].Anchor), v.doc.pos(at[0].Caret)
	}
	if ok {
		v.goal = -1
		v.reveal()
		v.o.Redraw()
	}
	return ok
}

// EditAction is what an action of an Edit menu does now, in the search box
// while the keyboard is there; nil while it can't be done.
func (v *View) EditAction(a ui.EditAction) func() {
	switch a {
	case ui.EditFind:
		return v.OpenFind
	case ui.EditGoToLine:
		if _, ok := v.src.(lined); ok {
			return v.OpenGoTo
		}
		return nil
	case ui.EditReplace:
		if v.doc != nil && !v.ReadOnly {
			return v.OpenReplace
		}
		return nil
	}
	if v.in != inText {
		if v.field().EditAction(a) == nil {
			return nil
		}
		return func() { v.HandleKey(a.Key()) }
	}
	edits := v.doc != nil && !v.ReadOnly
	on := false
	switch a {
	case ui.EditUndo:
		on = edits && v.doc.buf.CanUndo()
	case ui.EditRedo:
		on = edits && v.doc.buf.CanRedo()
	case ui.EditCut:
		on = edits && v.hasSelection()
	case ui.EditCopy:
		on = v.hasSelection()
	case ui.EditPaste:
		on = edits
	case ui.EditSelectAll:
		on = true
	}
	if !on {
		return nil
	}
	return func() { v.HandleKey(a.Key()) }
}

func (v *View) hasSelection() bool { from, to := v.selection(); return from != to }

// Cut copies the selection, or the whole line without one, and deletes it.
func (v *View) Cut() {
	if v.doc == nil || v.ReadOnly {
		return
	}
	from, to := v.offsets()
	if from == to {
		from, to = v.lines()
	}
	if from < to {
		v.o.Copy(v.doc.text.Slice(from, to))
		v.apply(textbuf.Other, from, from, textbuf.Edit{From: from, To: to})
	}
}

// Paste puts the clipboard's text in place of the selection.
func (v *View) Paste() {
	if s := v.o.Paste(); s != "" {
		v.Insert(strings.ToValidUTF8(s, "\uFFFD"))
	}
}

// lines is the selected lines, or the cursor's, with the end of the last.
func (v *View) lines() (from, to int) {
	a, b := v.lineRange()
	if b+1 < v.doc.Lines() {
		return v.doc.text.LineStart(a), v.doc.text.LineStart(b + 1)
	}
	return v.doc.text.LineStart(a), v.doc.text.Len()
}

// lineRange is the first and the last selected line. A selection that ends
// before a line's first letter does not include it.
func (v *View) lineRange() (first, last int) {
	t := v.doc.text
	from, to := v.offsets()
	first, last = t.LineOf(from), t.LineOf(to)
	if last > first && to == t.LineStart(last) {
		last--
	}
	return first, last
}

// ---- moving -----------------------------------------------------------------

// near is the part of the line around a place, and where it begins: enough
// for words and characters, however long the line is.
func (v *View) near(at int) (s string, from int) {
	t := v.doc.text
	line := t.LineOf(at)
	from = max(t.LineStart(line), at-2048)
	for k := 0; k < 3 && !utf8.RuneStart(t.At(from)); k++ {
		from++
	}
	return t.Slice(from, min(t.LineEnd(line), at+2048)), from
}

// beside is the place a character before or after another. The end of a line
// is one character.
func (v *View) beside(at, dir int) int {
	t := v.doc.text
	line := t.LineOf(at)
	if dir < 0 && at == t.LineStart(line) {
		return t.LineEnd(max(line-1, 0)) * min(line, 1)
	}
	if dir > 0 && at >= t.LineEnd(line) {
		return t.LineStart(line + 1)
	}
	s, from := v.near(at)
	bounds := ui.Graphemes(s)
	i, on := slices.BinarySearch(bounds, at-from)
	if dir > 0 && on {
		i++
	} else if dir < 0 {
		i--
	}
	return from + bounds[min(max(i, 0), len(bounds)-1)]
}

func class(q rune) int {
	switch {
	case unicode.IsSpace(q):
		return 0
	case q == '_' || unicode.IsLetter(q) || unicode.IsDigit(q) || unicode.Is(unicode.M, q):
		return 1
	}
	return 2
}

// word is the end of the next word, or the start of the one before.
func (v *View) word(at, dir int) int {
	s, from := v.near(at)
	i := min(at-from, len(s))
	if dir > 0 && i == len(s) || dir < 0 && i == 0 {
		return v.beside(at, dir)
	}
	was := 0
	for {
		q, n := utf8.DecodeRuneInString(s[i:])
		if dir < 0 {
			q, n = utf8.DecodeLastRuneInString(s[:i])
		}
		c := class(q)
		if n == 0 || was != 0 && c != was {
			break
		}
		was = c
		i += dir * n
	}
	return from + i
}

// lineEdge is the end of the cursor's row, or its start: first where the
// text begins and then the very start.
func (v *View) lineEdge(dir int) int {
	from, to := v.doc.span(v.caret.Row)
	if dir > 0 {
		if v.caret.Row+1 < v.doc.Rows() && v.doc.plain(v.caret.Row+1).Cont {
			return v.beside(to, -1) // its end is the start of the next row
		}
		return to
	}
	s := v.doc.text.Slice(from, to)
	text := from + len(s) - len(strings.TrimLeft(s, " \t"))
	if v.doc.offset(v.caret) == text || text == to {
		return from
	}
	return text
}

// byRows moves the cursor up or down and keeps its column.
func (v *View) byRows(n int, extend bool) {
	if v.goal < 0 {
		v.goal = v.xOf(v.doc.row(v.caret.Row), v.caret.Byte)
	}
	goal := v.goal
	switch row := v.caret.Row + n; {
	case row < 0:
		v.caret = Pos{}
	case row >= v.doc.Rows():
		v.caret = v.inside(Pos{v.doc.Rows() - 1, 1 << 30})
	default:
		v.caret = Pos{row, v.byteAt(v.doc.row(row), goal)}
	}
	if !extend {
		v.anchor = v.caret
	}
	v.moved()
	v.goal = goal
	v.reveal()
}

func (v *View) pageRows() int { return max(int(v.rect.H/v.rowH)-1, 1) }

// moveKey is the keys that move the cursor.
func (v *View) moveKey(ev app.KeyEvent) bool {
	dir := 1
	switch ev.Key {
	case app.KeyLeft, app.KeyUp, app.KeyHome, app.KeyPageUp:
		dir = -1
	}
	at := v.doc.offset(v.caret)
	from, to := v.offsets()
	words, edges := ev.Ctrl, false
	if v.o.Mac {
		words, edges = ev.Alt, ev.Ctrl
	} else if ev.Alt {
		return false
	}
	end := 0
	if dir > 0 {
		end = v.doc.text.Len()
	}
	switch ev.Key {
	case app.KeyLeft, app.KeyRight:
		switch {
		case edges:
			at = v.lineEdge(dir)
		case words:
			at = v.word(at, dir)
		case from != to && !ev.Shift && dir < 0:
			at = from
		case from != to && !ev.Shift:
			at = to
		default:
			at = v.beside(at, dir)
		}
		v.moveTo(at, ev.Shift)
	case app.KeyHome, app.KeyEnd:
		if at = end; !ev.Ctrl {
			at = v.lineEdge(dir)
		}
		v.moveTo(at, ev.Shift)
	case app.KeyUp, app.KeyDown:
		switch {
		case edges:
			v.moveTo(end, ev.Shift)
		case ev.Alt:
			return false
		case ev.Ctrl && ev.Shift:
			return false
		case ev.Ctrl:
			v.y += float64(dir) * float64(v.rowH)
			v.clamp()
		default:
			v.byRows(dir, ev.Shift)
		}
	case app.KeyPageUp, app.KeyPageDown:
		if ev.Ctrl {
			return false // tabs
		}
		n := dir * v.pageRows()
		v.y += float64(n) * float64(v.rowH)
		v.clamp()
		v.byRows(n, ev.Shift)
	default:
		return false
	}
	return true
}

// ---- keys -------------------------------------------------------------------

// editKey takes the keys of a Doc.
func (v *View) editKey(ev app.KeyEvent) bool {
	if v.moveKey(ev) {
		return true
	}
	// Ctrl and Alt together are AltGr, which types.
	if ev.Rune >= ' ' && ev.Rune != 0x7f && ev.Key == app.KeyNone && ev.Ctrl == ev.Alt {
		v.typed(ev.Rune)
		return true
	}
	shift, plain := ev.Shift, !ev.Ctrl && !ev.Alt
	if ev.Ctrl && !ev.Alt {
		switch q := unicode.ToLower(ev.Rune); {
		case q == 'z' && !shift:
			v.Undo()
		case q == 'z' || q == 'y' && !shift:
			v.Redo()
		case q == 'x' && !shift:
			v.Cut()
		case q == 'c' && !shift:
			v.copyOrLine()
		case q == 'v':
			v.Paste()
		case q == 'd' && !shift:
			v.Duplicate(1)
		case q == '/' && !shift:
			v.ToggleComment()
		case q == ']' && !shift:
			v.Indent(1)
		case q == '[' && !shift:
			v.Indent(-1)
		case q == '\\' && shift || q == '|':
			v.GoToBracket()
		default:
			return v.eraseKey(ev)
		}
		return true
	}
	switch {
	case v.eraseKey(ev):
	case ev.Alt && (ev.Key == app.KeyUp || ev.Key == app.KeyDown):
		dir := 1
		if ev.Key == app.KeyUp {
			dir = -1
		}
		if shift {
			v.Duplicate(dir)
		} else {
			v.MoveLines(dir)
		}
	case !plain:
		return false
	case ev.Key == app.KeyEnter:
		v.newLine()
	case ev.Key == app.KeyTab && shift:
		v.Indent(-1)
	case ev.Key == app.KeyTab:
		v.tab()
	case ev.Key == app.KeyInsert && shift:
		v.Paste()
	case ev.Key == app.KeyEscape && v.anchor != v.caret:
		v.anchor = v.caret
		v.moved()
	default:
		return false
	}
	return true
}

// eraseKey is Backspace, Del and Insert with their variants.
func (v *View) eraseKey(ev app.KeyEvent) bool {
	dir := -1
	switch ev.Key {
	case app.KeyInsert:
		if ev.Ctrl && !ev.Shift && !ev.Alt {
			v.copyOrLine()
			return true
		}
		return false
	case app.KeyDelete:
		if ev.Shift && !ev.Ctrl && !ev.Alt {
			v.Cut()
			return true
		}
		dir = 1
	case app.KeyBackspace:
	default:
		return false
	}
	from, to := v.offsets()
	if from != to {
		v.apply(textbuf.Other, from, from, textbuf.Edit{From: from, To: to})
		return true
	}
	words, edge := ev.Ctrl, false
	if v.o.Mac {
		words, edge = ev.Alt, ev.Ctrl
	} else if ev.Alt {
		return false
	}
	kind := textbuf.Deleting
	switch {
	case edge && dir < 0:
		kind, to = textbuf.Other, v.doc.text.LineStart(v.doc.text.LineOf(from))
	case edge:
		kind, to = textbuf.Other, v.doc.text.LineEnd(v.doc.text.LineOf(from))
	case words:
		kind, to = textbuf.Other, v.word(from, dir)
	case dir < 0:
		to = v.backTo(from)
	default:
		to = v.beside(from, dir)
	}
	if from, to = min(from, to), max(from, to); from < to {
		v.apply(kind, from, from, textbuf.Edit{From: from, To: to})
	}
	return true
}

// backTo is what Backspace deletes to: a character, or a step of the
// indentation where that is spaces.
func (v *View) backTo(at int) int {
	t, unit := v.doc.text, v.doc.indent
	start := t.LineStart(t.LineOf(at))
	if n := at - start; unit[0] == ' ' && n > 0 && n <= 256 && strings.Trim(t.Slice(start, at), " ") == "" {
		return start + (n-1)/len(unit)*len(unit)
	}
	return v.beside(at, -1)
}

func (v *View) copyOrLine() {
	if !v.CopySelection() {
		from, to := v.lines()
		v.o.Copy(v.doc.text.Slice(from, to))
	}
}

// ---- typing -----------------------------------------------------------------

// typed is a letter from the keyboard or an input method.
func (v *View) typed(q rune) {
	d := v.doc
	from, to := v.offsets()
	if from == to && (q == '}' || q == ')' || q == ']') {
		// A closing bracket that begins its line stands where the line of
		// the opening one begins.
		line := d.text.LineOf(from)
		start := d.text.LineStart(line)
		if in := d.text.Slice(start, min(from, start+256)); start+len(in) == from && in != "" && strings.Trim(in, " \t") == "" {
			if open := v.partner(from, q, -1, 1<<20); open >= 0 {
				s := v.indentOf(d.text.LineOf(open)) + string(q)
				v.apply(textbuf.Other, start+len(s), start+len(s), textbuf.Edit{From: start, To: from, Text: s})
				return
			}
		}
	}
	v.put(textbuf.Typing, string(q))
}

// indentOf is the white space a line begins with.
func (v *View) indentOf(line int) string {
	t := v.doc.text
	start := t.LineStart(line)
	s := t.Slice(start, min(t.LineEnd(line), start+4096))
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// newLine begins a line as far in as this one, and further after an opening
// bracket.
func (v *View) newLine() {
	d := v.doc
	from, to := v.offsets()
	line := d.text.LineOf(from)
	start := d.text.LineStart(line)
	in := v.indentOf(line)
	in = in[:min(len(in), from-start)]
	br := d.text.Break(from)
	before := strings.TrimRight(d.text.Slice(max(start, from-256), from), " \t")
	last := byte(0)
	if before != "" {
		last = before[len(before)-1]
	}
	s, after := br+in, ""
	name := ""
	if d.lang != nil {
		name = d.lang.Name
	}
	if strings.IndexByte("{[(", last) >= 0 && last != 0 || last == ':' && (name == "Python" || name == "YAML") {
		s += d.indent
		if next := d.text.At(to); next == '}' && last == '{' || next == ']' && last == '[' || next == ')' && last == '(' {
			after = br + in // the closing one on a line of its own
		}
	}
	at := from + len(s)
	v.apply(textbuf.Typing, at, at, textbuf.Edit{From: from, To: to, Text: s + after})
	if after != "" {
		d.buf.Seal() // what is typed now is not at the end of the step
	}
}

// tab goes to the next step of the indentation, or indents what is selected.
func (v *View) tab() {
	from, to := v.offsets()
	t, unit := v.doc.text, v.doc.indent
	if first, last := v.lineRange(); first != last || from != to && from == t.LineStart(first) && to >= t.LineEnd(last) {
		v.Indent(1)
		return
	}
	if unit[0] == ' ' {
		cols := int(math32.Round(v.xOf(v.doc.row(v.selStart().Row), v.selStart().Byte) / v.cw))
		unit = unit[cols%len(unit):]
	}
	v.put(textbuf.Typing, unit)
}

func (v *View) selStart() Pos { from, _ := v.selection(); return from }

// ---- whole lines --------------------------------------------------------------

// eachLine edits each selected line. edit is given a line's first 4 KB and
// where that is, and appends to the edits. The selection keeps to the text.
func (v *View) eachLine(edit func(s string, at int, out []textbuf.Edit) []textbuf.Edit) {
	if v.doc == nil || v.ReadOnly {
		return
	}
	t := v.doc.text
	first, last := v.lineRange()
	var edits []textbuf.Edit
	for line := first; line <= last; line++ {
		at := t.LineStart(line)
		edits = edit(t.Slice(at, min(t.LineEnd(line), at+4096)), at, edits)
	}
	if len(edits) == 0 {
		return
	}
	r := v.ranges()[0]
	from, to := r.Ends()
	// What is put in at the start of a selection becomes part of it.
	a, b := textbuf.Map(from, edits, from == to || from != t.LineStart(first)), textbuf.Map(to, edits, true)
	if to == t.LineStart(t.LineOf(to)) && to != from {
		b = textbuf.Map(to, edits, false)
	}
	if r.Anchor > r.Caret {
		a, b = b, a
	}
	v.apply(textbuf.Other, a, b, edits...)
}

// Indent moves the selected lines a step in, or out with -1.
func (v *View) Indent(dir int) {
	v.eachLine(func(s string, at int, out []textbuf.Edit) []textbuf.Edit {
		unit := v.doc.indent
		switch {
		case dir > 0 && strings.TrimLeft(s, " \t") != "":
			return append(out, textbuf.Edit{From: at, To: at, Text: unit})
		case dir < 0 && strings.HasPrefix(s, "\t"):
			return append(out, textbuf.Edit{From: at, To: at + 1})
		case dir < 0:
			step := len(unit)
			if unit == "\t" {
				step = tabCols
			}
			if n := min(len(s)-len(strings.TrimLeft(s, " ")), step); n > 0 {
				return append(out, textbuf.Edit{From: at, To: at + n})
			}
		}
		return out
	})
}

// ToggleComment makes comments of the selected lines, or lines of them if
// they all are. It does nothing in a language without comments.
func (v *View) ToggleComment() {
	if v.doc == nil {
		return
	}
	open, end := v.doc.lang.Comment()
	if open == "" {
		return
	}
	t := v.doc.text
	first, last := v.lineRange()
	all, any, in := true, false, 1<<30
	for line := first; line <= last; line++ {
		at := t.LineStart(line)
		s := t.Slice(at, min(t.LineEnd(line), at+4096))
		text := strings.TrimLeft(s, " \t")
		if text != "" {
			any = true
			in = min(in, len(s)-len(text))
			all = all && strings.HasPrefix(text, open)
		}
	}
	if !any && first != last {
		return
	}
	v.eachLine(func(s string, at int, out []textbuf.Edit) []textbuf.Edit {
		text := strings.TrimLeft(s, " \t")
		start := at + len(s) - len(text)
		tail := t.LineEnd(t.LineOf(at))
		switch {
		case text == "" && any:
			return out
		case !all || !any:
			out = append(out, textbuf.Edit{From: at + min(in, len(s)), To: at + min(in, len(s)), Text: open + " "})
			if end != "" {
				out = append(out, textbuf.Edit{From: tail, To: tail, Text: " " + end})
			}
			return out
		}
		n := len(open)
		if strings.HasPrefix(text[n:], " ") {
			n++
		}
		out = append(out, textbuf.Edit{From: start, To: start + n})
		if end != "" {
			if b := strings.TrimRight(t.Slice(max(tail-256, start+n), tail), " \t"); strings.HasSuffix(b, end) {
				cut := max(tail-256, start+n) + len(b) - len(end)
				stop := cut + len(end)
				if cut > start+n && t.At(cut-1) == ' ' {
					cut--
				}
				out = append(out, textbuf.Edit{From: cut, To: stop})
			}
		}
		return out
	})
}

// Duplicate puts a copy after the selection, or of the line below it. With
// -1 the cursor stays in the upper one.
func (v *View) Duplicate(dir int) {
	if v.doc == nil {
		return
	}
	t, r := v.doc.text, v.ranges()[0]
	from, to := r.Ends()
	whole := from == to || t.LineOf(from) != t.LineOf(to)
	s := t.Slice(from, to)
	if whole {
		from, to = v.lines()
		if s = t.Slice(from, to); !strings.HasSuffix(s, "\n") { // the last line
			s = t.Break(from) + s
		}
	}
	shift := len(s)
	if dir < 0 {
		shift = 0
	}
	v.apply(textbuf.Other, r.Anchor+shift, r.Caret+shift, textbuf.Edit{From: to, To: to, Text: s})
}

// MoveLines moves the selected lines down one, or up with -1.
func (v *View) MoveLines(dir int) {
	if v.doc == nil {
		return
	}
	t := v.doc.text
	first, last := v.lineRange()
	if dir < 0 && first == 0 || dir > 0 && last == t.Lines()-1 {
		return
	}
	// The line beside them goes to their other side. Line ends stay where
	// they are, so that a last line without one is no exception.
	r := v.ranges()[0]
	a, b := t.LineStart(first), t.LineEnd(last)
	if dir < 0 {
		x, y := t.LineStart(first-1), t.LineEnd(first-1)
		s, br := t.Slice(x, y), t.Slice(y, a)
		shift := a - x
		v.apply(textbuf.Other, min(r.Anchor, b)-shift, min(r.Caret, b)-shift, textbuf.Edit{From: x, To: b, Text: t.Slice(a, b) + br + s})
		return
	}
	x, y := t.LineStart(last+1), t.LineEnd(last+1)
	s, br := t.Slice(x, y), t.Slice(b, x)
	shift := len(s) + len(br)
	v.apply(textbuf.Other, min(r.Anchor, b)+shift, min(r.Caret, b)+shift, textbuf.Edit{From: a, To: y, Text: s + br + t.Slice(a, b)})
}

// ---- brackets -----------------------------------------------------------------

type pairKey struct {
	doc   *Doc
	state uint64
	at    int
}

const brackets = "()[]{}"

// pairAt is where the bracket at the cursor and its partner are.
func (v *View) pairAt() []Pos {
	d := v.doc
	key := pairKey{d, d.buf.State(), d.offset(v.caret)}
	if key != v.pairs {
		v.pairs = key
		v.pair = [2]int{-1, -1}
		if at, to := v.bracket(64 << 10); to >= 0 {
			v.pair = [2]int{at, to}
		}
	}
	if v.pair[0] < 0 || v.anchor != v.caret {
		return nil
	}
	return []Pos{d.pos(v.pair[0]), d.pos(v.pair[1])}
}

// bracket is the bracket after the cursor or before it, and its partner
// within so many bytes; -1 for none.
func (v *View) bracket(reach int) (at, partner int) {
	d := v.doc
	for _, at := range []int{d.offset(v.caret), d.offset(v.caret) - 1} {
		i := strings.IndexByte(brackets, d.text.At(at))
		if at < 0 || d.text.At(at) == 0 || i < 0 {
			continue
		}
		dir, from := 1, at+1
		if i%2 == 1 {
			dir, from = -1, at
		}
		return at, v.partner(from, rune(brackets[i]), dir, reach)
	}
	return -1, -1
}

// partner looks from a place on, or back with dir -1, for what closes or
// opens the bracket q, through so many bytes. Brackets in strings and
// comments don't count.
func (v *View) partner(at int, q rune, dir, reach int) int {
	d := v.doc
	i := strings.IndexRune(brackets, q)
	other := brackets[i^1]
	p := d.pos(at)
	depth := 0
	for row := p.Row; row >= 0 && row < d.Rows() && reach > 0; row += dir {
		r := d.Row(row)
		reach -= len(r.Text) + 32
		quoted := func(i int) bool {
			k, ok := slices.BinarySearchFunc(r.Spans, i, func(s syntax.Span, i int) int {
				if s.To <= i {
					return -1
				}
				return min(max(s.From-i, 0), 1)
			})
			return ok && (r.Spans[k].Kind == syntax.String || r.Spans[k].Kind == syntax.Comment)
		}
		i, end := 0, len(r.Text)
		if row == p.Row && dir > 0 {
			i = p.Byte
		} else if row == p.Row {
			end = p.Byte
		}
		if dir < 0 {
			i = end - 1
		}
		for ; i >= 0 && i < end; i += dir {
			c := r.Text[i]
			if c != byte(q) && c != other || quoted(i) {
				continue
			}
			if c == byte(q) {
				depth++
			} else if depth > 0 {
				depth--
			} else {
				from, _ := d.span(row)
				return from + i
			}
		}
	}
	return -1
}

// GoToBracket moves the cursor to the partner of the bracket it is at.
func (v *View) GoToBracket() {
	if v.doc == nil {
		return
	}
	if at, to := v.bracket(16 << 20); to >= 0 {
		if at < v.doc.offset(v.caret) {
			to++ // after it, as it was after the first
		}
		v.moveTo(to, false)
		v.o.Redraw()
	}
}
