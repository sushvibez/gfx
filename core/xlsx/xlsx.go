// Package xlsx reads the cells of workbooks (.xlsx, .xlsm): texts, numbers as
// they are formatted, stored results of formulas, links, merged cells, and the
// notes at cells.
//
// It only reads. Nothing is calculated, no other file or address is opened,
// and macros are not looked at. Files may come from anywhere, so the size of
// everything in them is limited.
package xlsx

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Limits. They are variables only for tests.
var (
	maxParts   = 10_000    // files in the zip
	maxPart    = 256 << 20 // bytes of one of them, unpacked
	maxRun     = 1 << 20   // bytes without a tag, or of one tag
	maxDepth   = 100       // tags within each other
	maxSheets  = 1_000
	maxStrings = 4_000_000
	maxStyles  = 100_000
	maxRows    = 500_000
	maxCells   = 2_000_000
	maxMarks   = 200_000 // merged areas, and links
)

// MaxCols is how many columns of a sheet are read.
const MaxCols = 1_000

// Book is a workbook. Any goroutine may use it.
type Book struct {
	Sheets []Info

	zip      *zip.Reader
	strings  []string
	formats  []*format // of each style
	looks    []Look    // the same
	persons  map[string]string
	date1904 bool
}

// Info is a sheet before it is read.
type Info struct {
	Name   string
	Hidden bool
	Chart  bool // it has no cells
	part   string
}

// Kind is what a cell has.
type Kind uint8

const (
	Text Kind = iota
	Number
	Date // Value is in days
	Bool
	Error // "#REF!"
)

// Cell is a cell that is not empty.
type Cell struct {
	Col   int32 // from 0
	Kind  Kind
	Text  string  // as it is shown
	Value float64 // of a Number, a Date and a Bool
}

// Row has the cells that aren't empty, in their order.
type Row struct {
	Number int // from 1
	Cells  []Cell
	Paint  Paint
}

// Place is a cell; both are from 0.
type Place struct{ Row, Col int }

// Name is "B7".
func (p Place) Name() string { return Letters(p.Col) + strconv.Itoa(p.Row+1) }

// Letters is what a column is called, from 0.
func Letters(c int) string {
	s := ""
	for c++; c > 0; c = (c - 1) / 26 {
		s = string(rune('A'+(c-1)%26)) + s
	}
	return s
}

// Area are the cells from one to another, with both.
type Area struct{ From, To Place }

// Link leads from a cell. URL is as the file has it: check it before you open
// it. Inside is a place in the workbook: "'Sheet 2'!A1".
type Link struct{ URL, Inside string }

// Sheet is a sheet's contents.
type Sheet struct {
	Rows   []Row // those with cells, in their order
	Links  map[Place]Link
	Merged []Area

	// Notes are what people have written at cells, which may be empty and in
	// rows that Rows does not have. NotesLost says that some could not be read.
	Notes     map[Place]*Note
	NotesLost bool

	Frozen     int // rows that stay in view at the top
	FrozenCols int // columns that do at the left
	Filter     int // the row with the filter's buttons, from 1; 0 for none

	// Cols are the colours of whole columns, for rows and cells that have none
	// of their own.
	Cols []Span
	// Rules says that the file also colours cells by rules, which are not
	// worked out here.
	Rules bool

	From1904 bool // what its dates are counted from: see Day

	HiddenRows, HiddenCols int
	// NoResult counts formulas without a stored result; the first is First.
	NoResult int
	First    Place
	// Cut says that there is more than the limits allow.
	Cut bool
}

// Errors that say what a file is instead.
var (
	ErrProtected = errors.New("it is protected with a password, or an old .xls workbook under another name")
	ErrDamaged   = errors.New("it is damaged, or no workbook")
	ErrLarge     = errors.New("it is too large when unpacked")
	errDepth     = errors.New("its parts are nested too deeply")
)

// Open reads what is common to all sheets.
func Open(ctx context.Context, data []byte) (*Book, error) {
	if bytes.HasPrefix(data, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")) {
		return nil, ErrProtected
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, ErrDamaged
	}
	if len(z.File) > maxParts {
		return nil, ErrLarge
	}
	b := &Book{zip: z}
	home := "xl/workbook.xml"
	top, err := b.relations(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, r := range top {
		if strings.HasSuffix(r.kind, "/officeDocument") && !r.outside {
			home = r.target
		}
	}
	rels, err := b.relations(ctx, home)
	if err != nil {
		return nil, err
	}
	if err := b.workbook(ctx, home, rels); err != nil {
		return nil, err
	}
	parts := map[string]string{}
	for _, r := range rels {
		if !r.outside {
			parts[r.kind[strings.LastIndexByte(r.kind, '/')+1:]] = r.target
		}
	}
	if p := parts["sharedStrings"]; p != "" {
		if err := b.readStrings(ctx, p); err != nil {
			return nil, err
		}
	}
	var theme []Color
	if p := parts["theme"]; p != "" {
		if theme, err = b.readTheme(ctx, p); err != nil && ctx.Err() != nil {
			return nil, err // otherwise only colours are missing
		}
	}
	if p := parts["styles"]; p != "" {
		if err := b.readStyles(ctx, p, theme); err != nil {
			return nil, err
		}
	}
	if err := b.readPersons(ctx, rels); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Book) file(name string) *zip.File {
	for _, f := range b.zip.File {
		if strings.EqualFold(strings.TrimPrefix(strings.ReplaceAll(f.Name, `\`, "/"), "/"), name) {
			return f
		}
	}
	return nil
}

type relation struct {
	kind, target string
	outside      bool
}

// relations are what a part refers to; "" is the whole file. A part need not
// have any.
func (b *Book) relations(ctx context.Context, part string) (map[string]relation, error) {
	dir, name := path.Split(part)
	f := b.file(dir + "_rels/" + name + ".rels")
	if f == nil {
		return nil, nil
	}
	out := map[string]relation{}
	err := walk(ctx, f, func(tag string, a attrs) error {
		if tag != "Relationship" || len(out) >= maxMarks {
			return nil
		}
		r := relation{kind: a.get("Type"), target: a.get("Target"), outside: strings.EqualFold(a.get("TargetMode"), "External")}
		if !r.outside {
			if strings.HasPrefix(r.target, "/") {
				r.target = path.Clean(r.target)[1:]
			} else {
				r.target = path.Join(dir, r.target)
			}
		}
		out[a.get("Id")] = r
		return nil
	}, nil, nil)
	return out, err
}

func (b *Book) workbook(ctx context.Context, home string, rels map[string]relation) error {
	f := b.file(home)
	if f == nil {
		return ErrDamaged
	}
	err := walk(ctx, f, func(tag string, a attrs) error {
		switch tag {
		case "workbookPr":
			b.date1904 = yes(a.get("date1904"))
		case "sheet":
			r, ok := rels[a.related()]
			if !ok || r.outside || len(b.Sheets) >= maxSheets {
				return nil
			}
			b.Sheets = append(b.Sheets, Info{Name: a.get("name"), Hidden: a.get("state") != "" && a.get("state") != "visible",
				Chart: !strings.HasSuffix(r.kind, "/worksheet"), part: r.target})
		}
		return nil
	}, nil, nil)
	if err == nil && len(b.Sheets) == 0 {
		return ErrDamaged
	}
	return err
}

func (b *Book) readStrings(ctx context.Context, part string) error {
	f := b.file(part)
	if f == nil {
		return nil
	}
	var t texts
	return walk(ctx, f, func(tag string, a attrs) error {
		if tag == "si" {
			t.reset()
		}
		t.open(tag)
		return nil
	}, func(tag string) error {
		t.close(tag)
		if tag == "si" {
			if len(b.strings) >= maxStrings {
				return ErrLarge
			}
			b.strings = append(b.strings, t.String())
		}
		return nil
	}, t.add)
}

// texts gathers the text of <t> tags, without those that say how to pronounce
// it.
type texts struct {
	b     []byte
	in    bool
	aloud int
}

func (t *texts) reset() { *t = texts{b: t.b[:0]} }

func (t *texts) open(tag string) {
	switch tag {
	case "rPh":
		t.aloud++
	case "t":
		t.in = t.aloud == 0
	}
}

func (t *texts) close(tag string) {
	switch tag {
	case "rPh":
		t.aloud--
	case "t":
		t.in = false
	}
}

func (t *texts) add(s []byte) {
	if t.in {
		t.b = append(t.b, s...)
	}
}

func (t *texts) String() string { return unescape(string(t.b)) }

// unescape reads "_x000D_", which stands for a character that XML has none
// for.
func unescape(s string) string {
	if !strings.Contains(s, "_x") {
		return s
	}
	var out strings.Builder
	for {
		i := strings.Index(s, "_x")
		if i < 0 {
			break
		}
		out.WriteString(s[:i])
		s = s[i:]
		n, size := escaped(s)
		if size == 0 {
			out.WriteString("_x")
			s = s[2:]
			continue
		}
		s = s[size:]
		if utf16.IsSurrogate(n) {
			if m, more := escaped(s); more > 0 {
				n, s = utf16.DecodeRune(n, m), s[more:]
			}
		}
		if n != 0 {
			out.WriteRune(n)
		}
	}
	out.WriteString(s)
	return out.String()
}

func escaped(s string) (r rune, size int) {
	if len(s) < 7 || s[:2] != "_x" || s[6] != '_' {
		return 0, 0
	}
	n, err := strconv.ParseUint(s[2:6], 16, 16)
	if err != nil {
		return 0, 0
	}
	return rune(n), 7
}

func (b *Book) readStyles(ctx context.Context, part string, theme []Color) error {
	f := b.file(part)
	if f == nil {
		return nil
	}
	codes, cells := map[int]string{}, false
	made := map[int]*format{}
	// A file's own colours by number stand at the end, after what uses them.
	first := styles{}
	if err := walk(ctx, f, func(tag string, a attrs) error { first.open(tag, a); return nil }, func(tag string) error { first.close(tag); return nil }, nil); err != nil {
		return err
	}
	x := styles{palette: palette{theme: theme, indexed: first.indexed}}
	return walk(ctx, f, func(tag string, a attrs) error {
		x.open(tag, a)
		switch tag {
		case "numFmt":
			if id, err := strconv.Atoi(a.get("numFmtId")); err == nil && len(codes) < maxStyles {
				codes[id] = a.get("formatCode")
			}
		case "cellXfs":
			cells = true
		case "xf":
			if !cells || len(b.formats) >= maxStyles {
				return nil
			}
			id, _ := strconv.Atoi(a.get("numFmtId"))
			if made[id] == nil {
				code, ok := codes[id]
				if !ok {
					code = builtin[id]
				}
				made[id] = parseFormat(code)
			}
			b.formats = append(b.formats, made[id])
			b.looks = append(b.looks, x.look(a))
		}
		return nil
	}, func(tag string) error {
		x.close(tag)
		if tag == "cellXfs" {
			cells = false
		}
		return nil
	}, nil)
}

// Read reads a sheet, a number in Sheets.
func (b *Book) Read(ctx context.Context, sheet int) (*Sheet, error) {
	info := b.Sheets[sheet]
	f := b.file(info.part)
	if f == nil || info.Chart {
		return nil, ErrDamaged
	}
	rels, err := b.relations(ctx, info.part)
	if err != nil {
		return nil, err
	}
	r := reader{b: b, s: &Sheet{Links: map[Place]Link{}, From1904: b.date1904}, rels: rels}
	if err := walk(ctx, f, r.open, r.close, r.text); err != nil {
		if err != ErrLarge || len(r.s.Rows) == 0 {
			return nil, err
		}
		r.s.Cut = true
	}
	s := r.s
	byNumber := func(a, b Row) int { return a.Number - b.Number }
	if !slices.IsSortedFunc(s.Rows, byNumber) {
		slices.SortStableFunc(s.Rows, byNumber)
	}
	// A row that is there twice, which only a broken file has.
	s.Rows = slices.CompactFunc(s.Rows, func(a, b Row) bool { return a.Number == b.Number })
	return s, (&notes{b: b, s: s}).read(ctx, rels)
}

// reader reads one sheet.
type reader struct {
	b    *Book
	s    *Sheet
	rels map[string]relation

	row    Row
	corner Place // the first cell in view
	cells  int
	full   bool

	at      Place // of the cell
	in      bool  // in a cell
	kind    string
	style   int
	formula bool
	valued  bool // it has a <v>
	value   []byte
	source  []byte
	inside  string // the tag whose text is read
	inline  texts
}

func (r *reader) open(tag string, a attrs) error {
	switch tag {
	case "row":
		n, err := strconv.Atoi(a.get("r"))
		if err != nil || n < 1 || n > 1<<30 {
			n = r.row.Number + 1
		}
		r.row = Row{Number: n}
		r.at = Place{n - 1, -1}
		if yes(a.get("customFormat")) {
			n, _ := strconv.Atoi(a.get("s"))
			r.row.Paint.Rest, r.row.Paint.All = r.b.look(n), true
		}
		if yes(a.get("hidden")) {
			r.s.HiddenRows++
		}
	case "col":
		from, _ := strconv.Atoi(a.get("min"))
		to, _ := strconv.Atoi(a.get("max"))
		if from, to = max(from, 1), min(to, MaxCols); to < from {
			break
		}
		if yes(a.get("hidden")) {
			r.s.HiddenCols += to - from + 1
		}
		n, _ := strconv.Atoi(a.get("style"))
		if l, last := r.b.look(n), len(r.s.Cols)-1; l != (Look{}) && (last < 0 || int(r.s.Cols[last].To) < from-1) {
			r.s.Cols = append(r.s.Cols, Span{int32(from - 1), int32(to - 1), l})
		}
	case "sheetView":
		if p, ok := place(a.get("topLeftCell")); ok {
			r.corner = p
		}
	case "conditionalFormatting":
		r.s.Rules = true
	case "c":
		r.in, r.formula, r.valued, r.kind = true, false, false, a.get("t")
		r.value, r.source, r.inside = r.value[:0], r.source[:0], ""
		r.inline.reset()
		r.style, _ = strconv.Atoi(a.get("s"))
		r.at.Col++
		if p, ok := place(a.get("r")); ok {
			r.at.Col = p.Col
		}
	case "f":
		r.formula = r.in
		r.inside = tag
	case "v":
		r.valued = true
		r.inside = tag
	case "pane":
		if st := a.get("state"); st == "frozen" || st == "frozenSplit" {
			// They are counted from the first cell in view.
			if n, err := strconv.ParseFloat(a.get("ySplit"), 64); err == nil && n > 0 && n < 1000 {
				r.s.Frozen = r.corner.Row + int(n)
			}
			if n, err := strconv.ParseFloat(a.get("xSplit"), 64); err == nil && n > 0 && n < 1000 {
				r.s.FrozenCols = min(r.corner.Col+int(n), MaxCols)
			}
		}
	case "autoFilter":
		if at, ok := area(a.get("ref")); ok {
			r.s.Filter = at.From.Row + 1
		}
	case "mergeCell":
		if at, ok := area(a.get("ref")); ok {
			if len(r.s.Merged) < maxMarks {
				r.s.Merged = append(r.s.Merged, at)
			} else {
				r.s.Cut = true
			}
		}
	case "hyperlink":
		at, ok := area(a.get("ref"))
		if !ok {
			return nil
		}
		l := Link{Inside: a.get("location")}
		if t, ok := r.rels[a.related()]; ok && t.outside {
			l.URL = t.target
			if l.Inside != "" {
				l.URL, l.Inside = l.URL+"#"+l.Inside, ""
			}
		}
		if l == (Link{}) {
			return nil
		}
		if len(r.s.Links) >= maxMarks {
			r.s.Cut = true
			return nil
		}
		r.s.Links[at.From] = l
	}
	if r.in {
		r.inline.open(tag)
	}
	return nil
}

func (r *reader) text(s []byte) {
	switch {
	case !r.in:
	case r.inside == "v":
		r.value = append(r.value, s...)
	case r.inside == "f":
		r.source = append(r.source, s...)
	default:
		r.inline.add(s)
	}
}

func (r *reader) close(tag string) error {
	if r.in {
		r.inline.close(tag)
	}
	switch tag {
	case "f", "v":
		r.inside = ""
	case "c":
		if r.in = false; r.full {
			r.s.Cut = true
		} else {
			r.keep()
		}
	case "row":
		r.endRow()
	case "sheetData":
		if len(r.row.Cells) > 0 {
			r.endRow()
		}
	}
	return nil
}

func (r *reader) endRow() {
	if l := r.row.Cells; len(l) > 0 {
		by := func(a, b Cell) int { return int(a.Col - b.Col) }
		if !slices.IsSortedFunc(l, by) {
			slices.SortStableFunc(l, by)
		}
		l = slices.CompactFunc(l, func(a, b Cell) bool { return a.Col == b.Col })
		r.row.Cells, r.row.Paint.Spans = slices.Clip(l), slices.Clip(r.row.Paint.Spans)
		r.s.Rows = append(r.s.Rows, r.row)
	}
	r.row.Cells, r.row.Paint = nil, Paint{}
	if len(r.s.Rows) >= maxRows || r.cells >= maxCells {
		r.full = true // what follows the cells is still of use
	}
}

func (r *reader) keep() {
	if r.row.Number == 0 { // a cell without a row
		return
	}
	if r.at.Col >= MaxCols {
		r.s.Cut = true
		return
	}
	if r.cells++; r.cells > maxCells {
		r.s.Cut, r.full = true, true
		return
	}
	// A cell without a look of its own counts where its row or column has one.
	if l := r.b.look(r.style); l != (Look{}) || r.row.Paint.All || len(r.s.Cols) > 0 {
		r.row.Paint.add(int32(r.at.Col), l)
	}
	c, ok := r.cell()
	if !ok {
		return
	}
	c.Col = int32(r.at.Col)
	r.row.Cells = append(r.row.Cells, c)
	if r.formula && len(r.s.Links) < maxMarks {
		if u := linkOf(string(r.source)); u != "" {
			r.s.Links[r.at] = Link{URL: u}
		}
	}
}

// cell is false for one with nothing in it.
func (r *reader) cell() (c Cell, ok bool) {
	v := string(r.value)
	switch r.kind {
	case "s":
		i, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || i < 0 || i >= len(r.b.strings) {
			return c, false
		}
		c.Text = r.format().text(r.b.strings[i])
	case "str":
		// An empty text is a result too.
		c.Text = r.format().text(unescape(v))
	case "inlineStr":
		c.Text = r.format().text(r.inline.String())
	case "e":
		c.Kind, c.Text = Error, v
	case "b":
		c.Kind, c.Text = Bool, "FALSE"
		if yes(strings.TrimSpace(v)) {
			c.Text, c.Value = "TRUE", 1
		}
		if !r.valued {
			c.Text = ""
		}
	case "d": // a date in words: "2027-03-31T00:00:00"
		c.Text = strings.TrimSuffix(v, "T00:00:00")
	default:
		if v = strings.TrimSpace(v); v == "" {
			if r.formula {
				if r.s.NoResult == 0 {
					r.s.First = r.at
				}
				r.s.NoResult++
			}
			return c, false
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			c.Text = v
			break
		}
		f := r.format()
		c.Kind, c.Value = Number, n
		if f.date(n) {
			c.Kind = Date
		}
		c.Text = f.number(n, r.b.date1904)
		return c, true // a format may hide it, which is worth knowing
	}
	return c, c.Text != ""
}

func (r *reader) format() *format {
	if r.style >= 0 && r.style < len(r.b.formats) {
		return r.b.formats[r.style]
	}
	return general
}

// linkOf is the address in =HYPERLINK("https://...", ...), "" where it is
// not simply written there.
func linkOf(formula string) string {
	const name = "HYPERLINK("
	s := strings.TrimSpace(formula)
	if len(s) < len(name) || !strings.EqualFold(s[:len(name)], name) {
		return ""
	}
	s = strings.TrimSpace(s[len(name):])
	if s == "" || s[0] != '"' {
		return ""
	}
	u, rest, ok := strings.Cut(s[1:], `"`)
	if rest = strings.TrimSpace(rest); !ok || rest == "" || rest[0] != ',' && rest[0] != ')' {
		return ""
	}
	return u
}

func yes(s string) bool { return s == "1" || s == "true" }

// place reads "B7", also "$B$7".
func place(s string) (p Place, ok bool) {
	s = strings.ReplaceAll(s, "$", "")
	i := 0
	for i < len(s) && i < 4 && (s[i]|0x20) >= 'a' && (s[i]|0x20) <= 'z' {
		p.Col = p.Col*26 + int(s[i]|0x20-'a') + 1
		i++
	}
	n, err := strconv.ParseUint(s[i:], 10, 31)
	if i == 0 || err != nil || n == 0 {
		return Place{}, false
	}
	return Place{int(n) - 1, p.Col - 1}, true
}

func area(s string) (Area, bool) {
	from, to, two := strings.Cut(s, ":")
	a, ok := place(from)
	if !ok {
		return Area{}, false
	}
	b := a
	if two {
		if b, ok = place(to); !ok {
			return Area{}, false
		}
	}
	return Area{Place{min(a.Row, b.Row), min(a.Col, b.Col)}, Place{max(a.Row, b.Row), max(a.Col, b.Col)}}, true
}

// Target reads a Link's Inside: which sheet, -1 if it names none that is
// there, and the cell.
func (b *Book) Target(inside string) (sheet int, at Place, ok bool) {
	i := strings.LastIndexByte(inside, '!')
	if i < 0 {
		return -1, Place{}, false
	}
	name := inside[:i]
	if len(name) > 1 && name[0] == '\'' && name[len(name)-1] == '\'' {
		name = strings.ReplaceAll(name[1:len(name)-1], "''", "'")
	}
	a, ok := area(inside[i+1:])
	sheet = slices.IndexFunc(b.Sheets, func(s Info) bool { return strings.EqualFold(s.Name, name) })
	return sheet, a.From, ok && sheet >= 0
}

// ---- XML -------------------------------------------------------------------------

type attrs []xml.Attr

func (a attrs) get(name string) string {
	for _, x := range a {
		if x.Name.Local == name && x.Name.Space == "" {
			return x.Value
		}
	}
	return ""
}

// related is r:id, whatever the file calls "r".
func (a attrs) related() string {
	for _, x := range a {
		if x.Name.Local == "id" && x.Name.Space != "" {
			return x.Value
		}
	}
	return ""
}

// walk reads a part's tags, without the names of their spaces and without
// those in <extLst>, which are for newer programs.
func walk(ctx context.Context, f *zip.File, open func(string, attrs) error, close func(string) error, text func([]byte)) error {
	h, err := f.Open()
	if err != nil {
		return ErrDamaged
	}
	defer h.Close()
	in := &limited{r: h, ctx: ctx, left: maxPart}
	d := xml.NewDecoder(in)
	d.CharsetReader = func(name string, r io.Reader) (io.Reader, error) {
		if strings.EqualFold(name, "us-ascii") {
			return r, nil
		}
		return nil, fmt.Errorf("it is written in %q, which is not read", name)
	}
	depth, skip := 0, 0
	for {
		t, err := d.RawToken()
		if err != nil {
			switch {
			case in.err != nil:
				return in.err
			case err == io.EOF && depth == 0:
				return nil
			}
			return ErrDamaged
		}
		switch t := t.(type) {
		case xml.StartElement:
			if depth++; depth > maxDepth {
				return errDepth
			}
			if skip == 0 && t.Name.Local == "extLst" {
				skip = depth
			}
			if skip == 0 {
				if err := open(t.Name.Local, t.Attr); err != nil {
					return err
				}
			}
		case xml.EndElement:
			if skip == 0 && close != nil {
				if err := close(t.Name.Local); err != nil {
					return err
				}
			}
			if depth == skip {
				skip = 0
			}
			if depth--; depth < 0 {
				return ErrDamaged
			}
		case xml.CharData:
			if skip == 0 && text != nil {
				text(t)
			}
		}
	}
}

// limited ends what is too much: all of it, or a stretch without a tag, which
// the decoder would gather in memory.
type limited struct {
	r    io.Reader
	ctx  context.Context
	left int
	run  int
	err  error
}

func (l *limited) Read(p []byte) (int, error) {
	if l.err = l.ctx.Err(); l.err != nil {
		return 0, l.err
	}
	if l.left == 0 {
		l.err = ErrLarge
		return 0, l.err
	}
	n, err := l.r.Read(p[:min(len(p), l.left)])
	l.left -= n
	if i := bytes.LastIndexByte(p[:n], '<'); i >= 0 {
		l.run = n - i
	} else {
		l.run += n
	}
	if l.run > maxRun {
		l.err = ErrLarge
		return 0, l.err
	}
	return n, err
}
