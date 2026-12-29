package table

import (
	"encoding/csv"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func read(t testing.TB, s string) *Data {
	t.Helper()
	d, err := Read([]byte(s), 0, false)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func all(d *Data) (out [][]string) {
	for r := range d.Rows() {
		row := []string{}
		for c := range d.Width(r) {
			row = append(row, d.Cell(r, c))
		}
		out = append(out, row)
	}
	return out
}

func TestRead(t *testing.T) {
	for _, c := range []struct {
		name, file string
		sep        byte
		want       string // cells with |, rows with /
	}{
		{"commas", "a,b\n1,2\n", ',', "a|b/1|2"},
		{"no line end", "a,b\n1,2", ',', "a|b/1|2"},
		{"Windows' line ends", "a,b\r\n1,2\r\n", ',', "a|b/1|2"},
		{"old line ends", "a,b\r1,2\r", ',', "a|b/1|2"},
		{"empty cells", "a,,c\n,,\n", ',', "a||c/||"},
		{"empty lines", "\n\na,b\n\n1,2\n\n", ',', "a|b/1|2"},
		{"quotes", "\"a,1\",\"say \"\"x\"\"\"\n\"\",2\n", ',', `a,1|say "x"/|2`},
		{"a line in a cell", "a,\"b\nc\"\n1,2\n", ',', "a|b\nc/1|2"},
		{"after a quote", "\"a\"b,c\n1,2\n", ',', "ab|c/1|2"},
		{"a quote inside", "3\" pipe,4\n1,2\n", ',', `3" pipe|4/1|2`},
		{"semicolons", "Teil;Preis\nA;1,50\nB;2,25\n", ';', "Teil|Preis/A|1,50/B|2,25"},
		{"tabs", "a\tb, c\n1\t2\n", '\t', "a|b, c/1|2"},
		{"bars", "a|b\n1|2\n", '|', "a|b/1|2"},
		{"it says so", "sep=;\na,b;c\n", ';', "a,b|c"},
		{"references", "Refs,Value\n\"R1,R2\",10k\n\"C1,C2,C3\",100n\n", ',', "Refs|Value/R1,R2|10k/C1,C2,C3|100n"},
		{"rows of all lengths", "a,b,c\n1\n1,2,3,4\n1,2,3\n", ',', "a|b|c/1/1|2|3|4/1|2|3"},
		{"one column", "a\nb\n", ',', "a/b"},
		{"nothing", "", ',', ""},
		{"a mark at the beginning", "\ufeffa,b\n1,2\n", ',', "a|b/1|2"},
		{"no rounding", "a,b\n0402,1E3\n007,1.10\n", ',', "a|b/0402|1E3/007|1.10"},
	} {
		d := read(t, c.file)
		var rows []string
		for _, r := range all(d) {
			rows = append(rows, strings.Join(r, "|"))
		}
		if got := strings.Join(rows, "/"); got != c.want || d.Sep != c.sep {
			t.Errorf("%s: %q with %q, want %q with %q", c.name, got, d.Sep, c.want, c.sep)
		}
	}
	for _, c := range []struct {
		file      string
		enc, cell string
	}{
		{"10 \xb5F,\x80\n", "Windows-1252", "10 µF"},
		{"\xff\xfeX\x00,\x00Y\x00", "UTF-16", "X"},
		{"\xfe\xff\x00X\x00,\x00Y", "UTF-16", "X"},
		{"10 µF,x\n", "UTF-8", "10 µF"},
	} {
		if d := read(t, c.file); d.Encoding != c.enc || d.Cell(0, 0) != c.cell {
			t.Errorf("%q: %s, %q", c.file, d.Encoding, d.Cell(0, 0))
		}
	}
	if _, err := Read([]byte("PK\x03\x04\x00\x00"), 0, false); err == nil {
		t.Error("a file that is not text is read")
	}
}

func TestLinesAndNotes(t *testing.T) {
	d := read(t, "a,b\n\"x\ny\",2\n\n1\n3,4\n")
	var lines []int
	for r := range d.Rows() {
		lines = append(lines, d.Line(r))
	}
	if !slices.Equal(lines, []int{1, 2, 5, 6}) {
		t.Errorf("lines %v", lines)
	}
	if d.Usual != 2 || d.Odd != 1 || len(d.notes()) != 1 {
		t.Errorf("%d cells, %d odd: %q", d.Usual, d.Odd, d.notes())
	}
	d = read(t, "a,b\n1,\"2\n3,4\n")
	if d.Open != 2 || d.Rows() != 2 || d.Cell(1, 1) != "2\n3,4\n" || !strings.Contains(d.notes()[0], "line 2") {
		t.Errorf("open in line %d, %q, %q", d.Open, all(d), d.notes())
	}
}

func TestTitled(t *testing.T) {
	for file, want := range map[string]bool{
		"Part,Quantity\nA,1\n": true, "Part,Material,\nA,Steel,\n": true, "A,1\nB,2\n": false, "a,a\nb,c\n": false,
		"a,\nb,c\n": true, ",a\nb,c\n": false, "Part,Quantity\n": false, "List\nPart,Quantity\nA,1\nB,2\n": false,
	} {
		if got := read(t, file).Titled(); got != want {
			t.Errorf("%q: %v", file, got)
		}
	}
}

func TestOrder(t *testing.T) {
	d := read(t, "Ref,Size,Note\nR10,10,b\nR2,9.5,\nr3,1e2,a\nR1,,B\n")
	for _, c := range []struct {
		by   int
		down bool
		find string
		want []int32
	}{
		{-1, false, "", []int32{1, 2, 3, 4}},
		{0, false, "", []int32{4, 2, 3, 1}},
		{0, true, "", []int32{1, 3, 2, 4}},
		{1, false, "", []int32{2, 1, 3, 4}}, // by their worth, and the empty one last
		{1, true, "", []int32{3, 1, 2, 4}},
		{0, false, " r1", []int32{4, 1}},
		{-1, false, "b", []int32{1, 4}},
		{-1, false, "nowhere", nil},
	} {
		if got := d.Order(1, c.by, c.down, c.find); !slices.Equal(got, c.want) {
			t.Errorf("%d %v %q: %v, want %v", c.by, c.down, c.find, got, c.want)
		}
	}
	// A comma is a decimal point only where it can't be anything else.
	for _, c := range []struct {
		sep  byte
		s    string
		want float64
		ok   bool
	}{{';', "1,5", 1.5, true}, {';', "1,500", 0, false}, {',', "1,5", 0, false}, {';', "-2.5e3", -2500, true}, {',', "0x10", 0, false}, {',', "inf", 0, false}, {',', "10k", 0, false}} {
		if v, ok := (&Data{Sep: c.sep}).number(c.s); ok != c.ok || ok && v != c.want {
			t.Errorf("%q: %v, %v", c.s, v, ok)
		}
	}
}

func TestLimits(t *testing.T) {
	// The beginning of a larger file ends in the middle of a letter.
	d, err := readPart([]byte("a,b\n1,µ\n2,µ\n"), 12, 0, false)
	if err != nil || !d.Cut || d.Encoding != "UTF-8" || d.Rows() != 2 || len(d.notes()) != 1 {
		t.Errorf("%v, %+v", err, d)
	}
	if d = parse(d.text, d.Encoding, d.part, ';', false); !d.Cut {
		t.Error("with another separator it is not said")
	}
	d = read(t, strings.Repeat("x", 10)+strings.Repeat(",y", 3*maxCols)+"\n1,2\n")
	if !d.Cut || d.Cols != maxCols || d.Rows() != 2 || d.Cell(0, maxCols-1) != "y" || d.Cell(1, 1) != "2" {
		t.Errorf("cut %v, %d columns, %d rows, %q", d.Cut, d.Cols, d.Rows(), d.Cell(1, 1))
	}
	d = read(t, strings.Repeat("1,2\n", maxRows+5))
	if !d.Cut || d.Rows() != maxRows {
		t.Errorf("cut %v, %d rows", d.Cut, d.Rows())
	}
}

// FuzzRead: no file brings it down, and one that is well made has the cells
// that Go's own reader finds.
func FuzzRead(f *testing.F) {
	for _, s := range []string{"a,b\n1,2\n", "\"a\"\"b\",c\r\n", "\"open\n1,2", ",,\n\n,", "sep=;\n1;2", "a\tb\r\r\n", "\"a\"b\"c\",d\n", "\""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := Read([]byte(s), 0, false)
		if err != nil {
			return
		}
		d.Titled()
		for c := range min(d.Cols, 4) {
			d.Order(0, c, c%2 == 0, "")
		}
		got := all(d)
		if d.Encoding != "UTF-8" || strings.ContainsAny(s, "\r\ufeff") || strings.HasPrefix(strings.ToLower(s), "sep=") {
			return
		}
		r := csv.NewReader(strings.NewReader(s))
		r.Comma, r.FieldsPerRecord = rune(d.Sep), -1
		want, err := r.ReadAll()
		if err != nil {
			return
		}
		if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
			t.Errorf("%q with %q: %q, want %q", s, d.Sep, got, want)
		}
	})
}
