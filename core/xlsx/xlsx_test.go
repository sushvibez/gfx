package xlsx

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const relType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"

// parts are the files of a workbook with these sheets, whose names are "One",
// "Two" and so on.
func parts(sheets ...string) map[string]string {
	names := []string{"One", "Two & more", "It's 3", "Four"}
	list, rels := "", ""
	out := map[string]string{}
	for i, s := range sheets {
		list += fmt.Sprintf(`<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, strings.ReplaceAll(names[i], "&", "&amp;"), i+1, i+1)
		rels += fmt.Sprintf(`<Relationship Id="rId%d" Type="%sworksheet" Target="worksheets/sheet%d.xml"/>`, i+1, relType, i+1)
		out[fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1)] = `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="x" xmlns:r="y">` + s + `</worksheet>`
	}
	out["_rels/.rels"] = `<Relationships><Relationship Id="a" Type="` + relType + `officeDocument" Target="xl/workbook.xml"/></Relationships>`
	out["xl/workbook.xml"] = `<workbook xmlns:r="y"><sheets>` + list + `</sheets></workbook>`
	out["xl/_rels/workbook.xml.rels"] = `<Relationships>` + rels +
		`<Relationship Id="s" Type="` + relType + `sharedStrings" Target="/xl/sharedStrings.xml"/><Relationship Id="t" Type="` + relType + `styles" Target="styles.xml"/></Relationships>`
	out["xl/sharedStrings.xml"] = `<sst><si><t>plain</t></si><si><r><t>two </t></r><r><rPr><b/></rPr><t xml:space="preserve">runs</t></r><rPh sb="0" eb="1"><t>said</t></rPh></si><si><t>a_x000A_b_x00e4__xQ</t></si><si/></sst>`
	out["xl/styles.xml"] = `<styleSheet><numFmts><numFmt numFmtId="170" formatCode="dd\-mmm\-yy"/><numFmt numFmtId="171" formatCode="[$₹-4009] #,##0.00"/></numFmts>` +
		`<cellStyleXfs><xf numFmtId="9"/></cellStyleXfs><cellXfs><xf numFmtId="0"/><xf numFmtId="170"/><xf numFmtId="171"/><xf numFmtId="9"/></cellXfs></styleSheet>`
	return out
}

func pack(t testing.TB, files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(s))
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var bg = context.Background()

func readSheet(t testing.TB, files map[string]string, i int) (*Book, *Sheet) {
	t.Helper()
	b, err := Open(bg, pack(t, files))
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Read(bg, i)
	if err != nil {
		t.Fatal(err)
	}
	return b, s
}

func (s *Sheet) String() string {
	var out []string
	for _, r := range s.Rows {
		for _, c := range r.Cells {
			out = append(out, fmt.Sprintf("%s=%s", Place{r.Number - 1, int(c.Col)}.Name(), c.Text))
		}
	}
	return strings.Join(out, "|")
}

func TestCells(t *testing.T) {
	files := parts(`<sheetViews><sheetView><pane xSplit="2" ySplit="3" state="frozen"/></sheetView></sheetViews>
<cols><col min="2" max="3" hidden="1"/><col min="5" max="16384" hidden="0"/></cols><sheetData>
<row r="1"><c r="A1" t="s"><v>0</v></c><c r="C1" t="s"><v>1</v></c><c r="D1" t="s"><v>2</v></c><c r="E1" t="s"><v>3</v></c><c r="F1" t="s"><v>77</v></c></row>
<row r="4" hidden="1"><c r="A4" s="1"><v>46477</v></c><c r="B4" s="2"><f>1+1</f><v>1234.5</v></c><c r="C4" s="3"><v>0.25</v></c><c r="D4" t="b"><v>1</v></c><c r="E4" t="e"><v>#REF!</v></c></row>
<row><c t="inlineStr"><is><t>in </t><r><t>line</t></r></is></c><c t="str"><f>A1</f><v>result</v></c><c t="str"><f>""</f><v></v></c><c t="str"><f>""</f></c><c><f>B1+1</f></c><c><f>B1+2</f><v/></c><c/></row>
<row r="9"><c r="B9"><f>HYPERLINK("https://example.org/a","there")</f><v>5</v></c><c r="A9"><v>4</v></c><c r="C9"><v>word</v></c></row>
</sheetData><autoFilter ref="A3:F9"/><mergeCells><mergeCell ref="B2:$A$1"/><mergeCell ref="?"/></mergeCells>
<hyperlinks><hyperlink ref="A1" r:id="l1"/><hyperlink ref="C1" location="'It''s 3'!B7"/><hyperlink ref="D1" r:id="none"/></hyperlinks>
<extLst><ext><hyperlink ref="A9" location="x"/></ext></extLst>`)
	files["xl/worksheets/_rels/sheet1.xml.rels"] = `<Relationships><Relationship Id="l1" Type="` + relType + `hyperlink" Target="https://example.org/?a=1&amp;b=2" TargetMode="External"/></Relationships>`
	_, s := readSheet(t, files, 0)
	want := "A1=plain|C1=two runs|D1=a\nbä_xQ|A4=31-Mar-27|B4=₹ 1,234.50|C4=25%|D4=TRUE|E4=#REF!|A5=in line|B5=result|A9=4|B9=5|C9=word"
	if s.String() != want {
		t.Errorf("got  %q\nwant %q", s, want)
	}
	if c := s.Rows[1].Cells; c[0].Kind != Date || c[1].Kind != Number || c[1].Value != 1234.5 || c[2].Value != .25 || c[4].Kind != Error {
		t.Errorf("kinds: %+v", c)
	}
	if s.NoResult != 2 || s.First.Name() != "E5" {
		t.Errorf("%d without a result, first %s", s.NoResult, s.First.Name())
	}
	if s.Frozen != 3 || s.Filter != 3 || s.HiddenRows != 1 || s.HiddenCols != 2 || s.Cut {
		t.Errorf("%+v", s)
	}
	if len(s.Merged) != 1 || s.Merged[0] != (Area{Place{0, 0}, Place{1, 1}}) {
		t.Errorf("merged %v", s.Merged)
	}
	if len(s.Links) != 3 || s.Links[Place{0, 0}].URL != "https://example.org/?a=1&b=2" || s.Links[Place{0, 2}].Inside != "'It''s 3'!B7" || s.Links[Place{8, 1}].URL != "https://example.org/a" {
		t.Errorf("links %v", s.Links)
	}
}

func TestSheets(t *testing.T) {
	files := parts(`<sheetData/>`, `<sheetData/>`, `<sheetData/>`)
	files["xl/workbook.xml"] = strings.Replace(files["xl/workbook.xml"], `sheetId="2"`, `sheetId="2" state="veryHidden"`, 1)
	b, s := readSheet(t, files, 2)
	if len(s.Rows) != 0 || len(b.Sheets) != 3 || b.Sheets[1].Name != "Two & more" || !b.Sheets[1].Hidden || b.Sheets[2].Hidden {
		t.Errorf("%+v", b.Sheets)
	}
	if i, at, ok := b.Target("'It''s 3'!$B$7:C9"); !ok || i != 2 || at.Name() != "B7" {
		t.Errorf("%d %v %v", i, at, ok)
	}
	for _, x := range []string{"", "name", "Gone!A1", "One!", "!A1"} {
		if _, _, ok := b.Target(x); ok {
			t.Errorf("%q leads somewhere", x)
		}
	}
}

func TestFormats(t *testing.T) {
	for _, c := range []struct {
		v    float64
		code string
		want string
	}{
		{1234.5, "", "1234.5"}, {0.1 + 0.2, "General", "0.3"}, {123456789012, "", "123456789012"}, {1e20, "", "1E+20"}, {1.0 / 3, "", "0.3333333333"}, {0.000012, "", "0.000012"},
		{-7, "", "-7"}, {5, `General" pcs"`, "5 pcs"},
		{1234.5, "0", "1235"}, {2.5, "0", "3"}, {1.005, "0.00", "1.01"}, {0.5, "#", "1"}, {0, "#", ""}, {0.4, "0", "0"}, {-0.4, "0", "0"}, {-3, "0.0", "-3.0"},
		{1234567, "#,##0", "1,234,567"}, {12, "#,##0", "12"}, {1234567.891, "#,##0.00", "1,234,567.89"}, {999.999, "#,##0.00", "1,000.00"},
		{7, "000", "007"}, {1234, "0,000,000", "0,001,234"}, {1.5, "0.0#", "1.5"}, {1, "0.##", "1"}, {1.25, "0.##", "1.25"},
		{12, `#,##0;\(#,##0\);\-`, "12"}, {-1234, `#,##0;\(#,##0\);\-`, "(1,234)"}, {0, `#,##0;\(#,##0\);\-`, "-"}, {0, `0;-0;"free"`, "free"},
		{0.256, "0%", "26%"}, {0.256, "0.0%", "25.6%"}, {-0.5, "0%", "-50%"},
		{1234567, "0.0,,", "1.2"}, {1500, "0,", "2"}, {1234567, `#,##0,"k"`, "1,235k"},
		{12345678, `[>=10000000]##\,##\,##\,##0;[>=100000]##\,##\,##0;##,##0`, "1,23,45,678"},
		{123456, `[>=10000000]##\,##\,##\,##0;[>=100000]##\,##\,##0;##,##0`, "1,23,456"},
		{-1234, `[>=10000000]##\,##\,##\,##0;[>=100000]##\,##\,##0;##,##0`, "-1,234"},
		{-5, `[<0]"minus "0;0`, "minus 5"}, {5, `[Red][<0]-0;0`, "5"},
		{1234.5, `[$€-407] #,##0.00`, "€ 1,234.50"}, {1234.5, `_-* #,##0.00\ [$₹-4009]_-`, "1,234.50 ₹"}, {3, `$#,##0_);[Red]($#,##0)`, "$3"}, {-3, `$#,##0_);[Red]($#,##0)`, "($3)"},
		{12345, "0.00E+00", "1.23E+04"}, {0.00012, "0.0E-0", "1.2E-4"}, {99999, "0.0E+0", "1.0E+5"}, {12345, "##0.0E+0", "12.3E+3"}, {0, "0.00E+00", "0.00E+00"},
		{0.5, "# ?/?", "0.5"}, {5, "@", "5"},
		{46477, "yyyy-mm-dd", "2027-03-31"}, {46477, "d/m/yy", "31/3/27"}, {46477, "dddd, d mmmm yyyy", "Wednesday, 31 March 2027"}, {46477, "[$-409]mmm d", "Mar 31"}, {46477, "dd.mm.yyyy", "31.03.2027"},
		{46477.75, "yyyy-mm-dd hh:mm", "2027-03-31 18:00"}, {0.75, "h:mm AM/PM", "6:00 PM"}, {0.0625, "hh:mm:ss", "01:30:00"}, {1.5, "[h]:mm", "36:00"}, {0.5, "[mm]:ss", "720:00"},
		{0.0000115741, "mm:ss.0", "00:01.0"}, {0.99999999, "h:mm:ss", "0:00:00"}, {1, "d mmm yyyy", "1 Jan 1900"}, {61, "d mmm yyyy", "1 Mar 1900"}, {-1, "yyyy", "-1"}, {1e9, "yyyy", "1000000000"},
		{5, `"m"0`, "m5"}, {5, `0" days"`, "5 days"}, {5, `0 "h`, "5 h"}, {5, `0\`, "5"}, {5, ";;;", ""}, {5, "[", "["},
	} {
		if got := parseFormat(c.code).number(c.v, false); got != c.want {
			t.Errorf("%v as %q: %q, want %q", c.v, c.code, got, c.want)
		}
	}
	if got := parseFormat("yyyy-mm-dd").number(45015, true); got != "2027-03-31" {
		t.Errorf("counted from 1904: %s", got)
	}
	if got := parseFormat(`0;0;0;"No. "@`).text("7"); got != "No. 7" {
		t.Error(got)
	}
	for id, code := range builtin {
		f := parseFormat(code)
		if f.numbers[0].date != (id >= 14 && id <= 22 || id >= 45 && id <= 47) {
			t.Errorf("format %d, %s: date %v", id, code, f.numbers[0].date)
		}
	}
}

func TestBroken(t *testing.T) {
	good := parts(`<sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData>`)
	change := func(name string, f func(string) string) []byte {
		m := map[string]string{}
		for k, v := range good {
			m[k] = v
		}
		if m[name] = f(m[name]); m[name] == "" {
			delete(m, name)
		}
		return pack(t, m)
	}
	all := pack(t, good)
	is := func(what string, data []byte, want error) {
		t.Helper()
		b, err := Open(bg, data)
		if err == nil {
			_, err = b.Read(bg, 0)
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", what, err, want)
		}
	}
	none := func(string) string { return "" }
	is("no zip", []byte("hello"), ErrDamaged)
	is("cut", all[:len(all)-30], ErrDamaged)
	is("old", append([]byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"), all...), ErrProtected)
	is("no workbook", change("xl/workbook.xml", none), ErrDamaged)
	is("no sheet", change("xl/worksheets/sheet1.xml", none), ErrDamaged)
	is("no relations", change("xl/_rels/workbook.xml.rels", none), ErrDamaged)
	is("without styles", change("xl/styles.xml", none), nil)
	is("a sheet that ends early", change("xl/worksheets/sheet1.xml", func(s string) string { return s[:len(s)-20] }), ErrDamaged)
	is("an entity", change("xl/worksheets/sheet1.xml", func(s string) string {
		return `<!DOCTYPE x [<!ENTITY e SYSTEM "file:///c:/secret">]>` + strings.Replace(s, "<v>1", "<v>&e;", 1)
	}), ErrDamaged)
	is("a long text", change("xl/sharedStrings.xml", func(string) string { return "<sst><si><t>" + strings.Repeat("x", maxRun+5000) + "</t></si></sst>" }), ErrLarge)
	is("deep", change("xl/styles.xml", func(string) string { return strings.Repeat("<a>", 200) + strings.Repeat("</a>", 200) }), errDepth)

	ctx, stop := context.WithCancel(bg)
	stop()
	if _, err := Open(ctx, all); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

func TestLimits(t *testing.T) {
	defer func(a, b, c int) { maxPart, maxRows, maxCells = a, b, c }(maxPart, maxRows, maxCells)
	var rows strings.Builder
	for i := range 100 {
		fmt.Fprintf(&rows, `<row r="%d"><c><v>1</v></c><c><v>2</v></c></row>`, i+1)
	}
	files := parts(`<sheetData>` + rows.String() + `</sheetData><mergeCells><mergeCell ref="A1:B1"/></mergeCells>`)
	maxRows = 10
	if _, s := readSheet(t, files, 0); len(s.Rows) != 10 || !s.Cut || len(s.Merged) != 1 {
		t.Errorf("%d rows, cut %v, %d merged", len(s.Rows), s.Cut, len(s.Merged))
	}
	maxRows, maxCells = 1000, 21
	if _, s := readSheet(t, files, 0); len(s.Rows) != 11 || !s.Cut {
		t.Errorf("%d rows, cut %v", len(s.Rows), s.Cut)
	}
	maxCells, maxPart = 1000, 3000
	if _, s := readSheet(t, files, 0); len(s.Rows) < 10 || !s.Cut {
		t.Errorf("%d rows, cut %v", len(s.Rows), s.Cut)
	}
	maxPart = 256 << 20
	if _, s := readSheet(t, parts(`<sheetData><row r="1"><c r="XFD1"><v>1</v></c><c r="A1"><v>2</v></c></row></sheetData>`), 0); s.String() != "A1=2" || !s.Cut {
		t.Errorf("%v, cut %v", s, s.Cut)
	}
}

func FuzzSheet(f *testing.F) {
	f.Add(`<sheetData><row r="2"><c r="B2" t="s" s="1"><f>HYPERLINK("a")</f><v>1</v></c></row></sheetData><mergeCells><mergeCell ref="A1:B2"/></mergeCells>`)
	f.Add(`<sheetData><row><c t="inlineStr"><is><t>_x0041_</t></is></c></row>`)
	f.Add(`<c><v>0</v></c></sheetData>`)
	f.Add(`<sheetView topLeftCell="C4"><pane xSplit="2" state="frozen"/></sheetView><cols><col min="2" max="9" style="1"/></cols><sheetData><row s="1" customFormat="1"><c r="C1" s="1"/><c r="B1"><v>1</v></c></row></sheetData>`)
	f.Fuzz(func(t *testing.T, s string) {
		b, err := Open(bg, pack(t, parts(s)))
		if err != nil {
			t.Fatal(err) // only the sheet is odd
		}
		sh, err := b.Read(bg, 0)
		if err != nil {
			return
		}
		last := 0
		for _, r := range sh.Rows {
			if r.Number <= last {
				t.Fatalf("row %d after %d", r.Number, last)
			}
			last = r.Number
			col := int32(-1)
			for _, c := range r.Cells {
				if c.Col <= col || c.Col >= MaxCols {
					t.Fatalf("column %d after %d", c.Col, col)
				}
				col = c.Col
			}
			col = -1
			for _, s := range r.Paint.Spans {
				if s.From <= col || s.To < s.From {
					t.Fatalf("colours %v", r.Paint.Spans)
				}
				col = s.To
			}
		}
	})
}

func FuzzFormat(f *testing.F) {
	for _, c := range builtin {
		f.Add(c, 1234.5)
	}
	f.Add(`[>=10000000]##\,##\,##\,##0;[>=100000]##\,##\,##0;##,##0`, 1e9)
	f.Fuzz(func(t *testing.T, code string, v float64) {
		if v != v || v > 1e300 || v < -1e300 {
			return
		}
		x := parseFormat(code)
		if s := x.number(v, false); len(s) > 400+20*len(code) {
			t.Errorf("%d bytes", len(s))
		}
		x.text(code)
		x.date(v)
	})
}

func FuzzStyles(f *testing.F) {
	f.Add(`<styleSheet><fonts><font><color theme="1"/></font></fonts><fills><fill><patternFill patternType="solid"><fgColor indexed="2" tint="0.4"/></patternFill></fill></fills><cellXfs><xf fillId="0" fontId="0"/></cellXfs></styleSheet>`,
		`<x><clrScheme><dk1><srgbClr val="44546A"/></dk1></clrScheme></x>`)
	f.Fuzz(func(t *testing.T, style, theme string) {
		files := parts(`<sheetData><row><c s="0"><v>1</v></c><c s="1"><v>1</v></c></row></sheetData>`)
		files["xl/styles.xml"], files["xl/theme.xml"] = style, theme
		files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], "</Relationships>", `<Relationship Id="th" Type="`+relType+`theme" Target="theme.xml"/></Relationships>`, 1)
		b, err := Open(bg, pack(t, files))
		if err != nil {
			return
		}
		b.Read(bg, 0)
		for _, l := range b.looks {
			if l.Fill != 0 && l.Fill>>24 != 0xFF || l.Ink != 0 && l.Ink>>24 != 0xFF {
				t.Fatalf("%08X", l)
			}
		}
	})
}

func FuzzFile(f *testing.F) {
	f.Add(pack(f, parts(`<sheetData><row r="1"><c r="A1"><v>1</v></c></row></sheetData>`)))
	f.Fuzz(func(t *testing.T, data []byte) {
		if b, err := Open(bg, data); err == nil {
			for i := range b.Sheets {
				b.Read(bg, i)
			}
		}
	})
}
