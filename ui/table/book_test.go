//go:build linux || windows

package table

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/xlsx"
	"github.com/sushvibez/gfx/ui/workbench"
)

// makeBook writes a workbook. A sheet is its name and its XML; the styles are
// 0 as it is, 1 whole with thousands, 2 a date, 3 percent, and coloured 4
// yellow, 5 green, 6 red, 7 dark blue with white text, 8 pale blue.
func makeBook(t testing.TB, sheets ...[2]string) string {
	t.Helper()
	return makeBookWith(t, nil, sheets...)
}

// makeBookWith is makeBook with other files in it.
func makeBookWith(t testing.TB, more map[string]string, sheets ...[2]string) string {
	t.Helper()
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	put := func(name, s string) {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(s))
	}
	for name, s := range more {
		put(name, s)
	}
	list, rels := "", `<Relationship Id="st" Type="`+rel+`styles" Target="styles.xml"/><Relationship Id="who" Type="/person" Target="who.xml"/>`
	for i, s := range sheets {
		kind, state := "worksheet", ""
		if s[1] == "chart" {
			kind = "chartsheet"
		}
		name := s[0]
		if n, ok := strings.CutPrefix(name, "-"); ok {
			name, state = n, ` state="hidden"`
		}
		list += fmt.Sprintf(`<sheet name="%s" r:id="r%d"%s/>`, name, i, state)
		rels += fmt.Sprintf(`<Relationship Id="r%d" Type="%s%s" Target="s%d.xml"/>`, i, rel, kind, i)
		put(fmt.Sprintf("xl/s%d.xml", i), `<worksheet>`+s[1]+`</worksheet>`)
	}
	put("xl/workbook.xml", `<workbook><sheets>`+list+`</sheets></workbook>`)
	put("xl/_rels/workbook.xml.rels", `<Relationships>`+rels+`</Relationships>`)
	fills, looks := `<fill/>`, ""
	for i, c := range []string{"FFF2CC", "E2EFDA", "FFC7CE", "1F3864", "DDEBF7"} { // yellow, green, red, dark blue, pale blue
		fills += `<fill><patternFill patternType="solid"><fgColor rgb="FF` + c + `"/></patternFill></fill>`
		looks += fmt.Sprintf(`<xf fillId="%d" fontId="%d"/>`, i+1, map[int]int{2: 1, 3: 2}[i])
	}
	put("xl/styles.xml", `<styleSheet><fonts><font/><font><color rgb="FF9C0006"/></font><font><color rgb="FFFFFFFF"/></font></fonts><fills>`+fills+
		`</fills><cellXfs><xf numFmtId="0"/><xf numFmtId="3"/><xf numFmtId="15"/><xf numFmtId="9"/>`+looks+`</cellXfs></styleSheet>`)
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// rows are cells of a sheet: a line for each row, with | between them. An
// empty line is an empty row; n: is a number in style n, f: a formula without
// a result.
func rows(text string) string {
	var out strings.Builder
	out.WriteString("<sheetData>")
	for i, l := range strings.Split(text, "\n") {
		if l == "" {
			continue
		}
		fmt.Fprintf(&out, `<row r="%d">`, i+1)
		for c, s := range strings.Split(l, "|") {
			at := xlsx.Place{Row: i, Col: c}.Name()
			switch {
			case s == "":
			case s == "f:":
				fmt.Fprintf(&out, `<c r="%s"><f>1</f></c>`, at)
			case len(s) > 2 && s[1] == ':' && s[0] >= '0' && s[0] <= '3':
				fmt.Fprintf(&out, `<c r="%s" s="%c"><v>%s</v></c>`, at, s[0], s[2:])
			default:
				fmt.Fprintf(&out, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, at, s)
			}
		}
		out.WriteString("</row>")
	}
	return out.String() + "</sheetData>"
}

const stock = `Things to buy
All for|0:2|units

No.|Group|Item|Part number|Qty|Price|Total|Link|Due
0:1|Drive|Motor, 24 V|MX-10|1:2|1:1500|1:3000|https://example.org/mx-10|2:46477
0:2||Belt|B-7|1:4|1:20|1:80||2:46371
0:3|Frame|Profile 40 x 40, cut to length and with a hole at each end for the angles|0402|1:12|quoted|f:|the shop
0:4||Angle|0:90|1:24|1:3|1:72|the plan`

func stockSheet() string {
	return rows(stock) + `<autoFilter ref="A4:I8"/><mergeCells><mergeCell ref="B5:B6"/><mergeCell ref="B7:B8"/></mergeCells>` +
		`<hyperlinks><hyperlink ref="H7" location="Notes!B3"/><hyperlink ref="H8" location="Gone!A1"/></hyperlinks>`
}

func sheetOf(t testing.TB, xml string) *Data {
	t.Helper()
	b, err := xlsx.Open(context.Background(), []byte(makeBook(t, [2]string{"One", xml})))
	if err != nil {
		t.Fatal(err)
	}
	s, err := b.Read(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return fromSheet(s)
}

func TestSheet(t *testing.T) {
	d := sheetOf(t, stockSheet())
	if d.Rows() != 7 || d.Cols != 9 || d.Line(2) != 4 || d.Head() != 2 {
		t.Fatalf("%d rows, %d columns, titles in %d", d.Rows(), d.Cols, d.Head())
	}
	for _, c := range []struct {
		r, c  int
		text  string
		value float64
	}{{3, 4, "2", 2}, {3, 5, "1,500", 1500}, {3, 8, "31-Mar-27", 46477}, {5, 3, "0402", 0}, {6, 3, "90", 90}, {5, 5, "quoted", 0}, {4, 1, "Drive", 0}, {9, 9, "", 0}} {
		v, ok := d.Number(c.r, c.c)
		if d.Cell(c.r, c.c) != c.text || ok != (c.value != 0) || ok && v != c.value {
			t.Errorf("%d, %d: %q, %v", c.r, c.c, d.Cell(c.r, c.c), v)
		}
	}
	if !d.Again(4, 1) || d.Again(3, 1) || !d.Again(6, 1) {
		t.Error("which texts stand again")
	}
	if len(d.notes()) != 1 || !strings.Contains(d.notes()[0], "1 formula has no stored result, such as the one in G7") {
		t.Errorf("%q", d.notes())
	}
	if l, ok := d.Link(3, 7); !ok || l.URL != "https://example.org/mx-10" {
		t.Errorf("an address in a cell is no link: %v", l)
	}
	if l, ok := d.Link(5, 7); !ok || l.Inside != "Notes!B3" {
		t.Errorf("%v", l)
	}
	// Numbers go by their worth, before texts.
	order := func(by int, down bool) (out string) {
		for _, r := range d.Order(3, by, down, "") {
			out += d.Cell(int(r), 0)
		}
		return out
	}
	if a, b, c := order(5, false), order(5, true), order(8, false); a != "4213" || b != "3124" || c != "2134" {
		t.Errorf("by price %s, %s, by day %s", a, b, c)
	}
}

func TestTitlesOfSheets(t *testing.T) {
	for what, c := range map[string]struct {
		xml  string
		want int
	}{
		"first":                   {rows("a|b|c\n0:1|0:2|0:3"), 0},
		"below a heading":         {rows("All of it\n\nas of|2:46477\nName|Start|End\nx|0:1|0:2\ny|0:1|0:2"), 2},
		"frozen, with numbers":    {`<sheetViews><sheetView><pane ySplit="2" state="frozen"/></sheetView></sheetViews>` + rows("Plan\nTask|Owner|0:1|0:2|0:3\nx|y|0:4\nz|y|0:4||0:1"), 1},
		"numbers, not frozen":     {rows("Task|Owner|0:1|0:2\n0:1|0:4|0:5|0:6"), -1},
		"twice":                   {rows("a|a|b\n0:1|0:2|0:3"), -1},
		"only numbers":            {rows("0:1|0:2\n0:3|0:4"), -1},
		"names of a few of many":  {`<sheetViews><sheetView><pane ySplit="1" state="frozen"/></sheetView></sheetViews>` + rows("a|b\n0:1|0:2|0:3|0:4|0:5|0:6|0:7"), -1},
		"nothing below":           {rows("a|b"), -1},
		"nothing at all":          {"<sheetData/>", -1},
		"the filter knows better": {rows("Kept by|the office\nx|y\nName|Number\nz|0:3") + `<autoFilter ref="A3:B4"/>`, 2},
	} {
		if got := sheetOf(t, c.xml).Head(); got != c.want {
			t.Errorf("%s: %d, want %d", what, got, c.want)
		}
	}
}

func TestMerged(t *testing.T) {
	d := sheetOf(t, rows("A long name\nx|y|z\n0:7||z\n||z")+
		`<mergeCells><mergeCell ref="A1:Z1"/><mergeCell ref="A2:B4"/><mergeCell ref="A3:A4"/><mergeCell ref="C900:C1000"/></mergeCells>`)
	if m, ok := d.span(0, 2); !ok || m != (merge{0, 2}) {
		t.Errorf("%v %v", m, ok)
	}
	// 7 stays itself, and does not stand again.
	if d.Cell(2, 0) != "7" || d.Cell(3, 0) != "x" || !d.Again(3, 0) {
		t.Errorf("%q %q", d.Cell(2, 0), d.Cell(3, 0))
	}
	if n, ok := d.Number(3, 0); ok {
		t.Errorf("a repeated number: %v", n)
	}
}

func TestAddress(t *testing.T) {
	for s, want := range map[string]string{
		"https://example.org/a b":      "",
		" https://example.org/a?b=c#d": "https://example.org/a?b=c#d",
		"HTTP://example.org":           "http://example.org",
		"mailto:a@example.org":         "mailto:a@example.org",
		"https://a:b@example.org":      "",
		"https:///x":                   "",
		"file:///C:/x.exe":             "",
		`\\server\share`:               "",
		"C:\\x.exe":                    "",
		"javascript:alert(1)":          "",
		"notes/a.pdf":                  "",
		"ms-settings:x":                "",
		"https://example.org/\"x":      "",
		"https://example.org/" + strings.Repeat("x", 3000): "",
	} {
		if got := workbench.WebAddress(s); got != want {
			t.Errorf("%.60q: %q", s, got)
		}
	}
}

// openBook shows a workbook; v follows the sheet that shows.
func openBook(t *testing.T, theme, name, data string, sync bool, kinds func() Kinds) (*window, *book) {
	t.Helper()
	dir := t.TempDir()
	w := &window{t: t, file: filepath.Join(dir, name)}
	w.put(data)
	var b *book
	viewer := Books(kinds)
	make := viewer.New
	viewer.New = func(d workbench.Document) (workbench.DocumentView, error) {
		x, err := make(d)
		b = x.(*book)
		return x, err
	}
	w.s = workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: theme, Sync: sync, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(viewer)}})
	c, err := workbench.NewCapture(w.s, 1200, 700, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	w.c = c
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	w.s.OpenFile(w.file)
	w.draw()
	w.v = b.view()
	return w, b
}

func stockBook(t testing.TB) string {
	return makeBook(t, [2]string{"-Old", rows("a|b\nc|d")}, [2]string{"Parts", stockSheet()},
		[2]string{"Notes", rows("Said by|What\nx|one\ny|two\nz|three")}, [2]string{"Costs", "chart"},
		[2]string{"Layout", rows("The layout, which is drawn with cells and has a long name\n|Left||||Right\n|0:1|0:2||0:3|x") + `<mergeCells><mergeCell ref="B2:D2"/></mergeCells>`})
}

func TestBook(t *testing.T) {
	var opened []string
	openURL = func(u string) error { opened = append(opened, u); return nil }
	defer func() { openURL = app.OpenURL }()
	for _, theme := range []string{"light", "dark"} {
		w, b := openBook(t, theme, "stock.xlsx", stockBook(t), true, nil)
		opened = nil
		w.shows("Table, 4 rows, 9 columns")
		w.shows("Old (hidden)")
		if b.at != 1 {
			t.Fatalf("sheet %d shows first", b.at)
		}
		w.is("the group", w.column(1), "Drive Drive Frame Frame")
		if got := strings.Join(w.v.above(), "; "); got != "Things to buy; All for   2   units" {
			t.Errorf("above the titles: %q", got)
		}
		w.save("book-" + theme)

		// Links.
		w.v.x = 1e6
		w.v.clamp()
		w.draw()
		x, y := w.at(0, 7)
		w.click(x, y)
		w.shows("Open the link")
		if opened != nil {
			t.Error("a click alone opens a link")
		}
		w.press("Open the link")
		w.is("opened", strings.Join(opened, " "), "https://example.org/mx-10")
		w.save("book-link-" + theme)
		ctrl := func(row, col int) {
			x, y := w.at(row, col)
			w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
			w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x, Y: y, Ctrl: true}})
			w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x, Y: y, Ctrl: true}})
			w.draw()
		}
		ctrl(3, 7) // to a sheet that isn't there
		if b.at != 1 || len(opened) != 1 {
			t.Error("a link to nowhere leads somewhere")
		}
		ctrl(2, 7)
		if b.at != 2 {
			t.Fatal("a link does not lead to the other sheet")
		}
		w.v = b.view()
		w.is("the place", w.v.current(), "two")
		w.is("for a note", w.v.Selection(), "Sheet Notes, row 3\ntwo")

		// The first sheet keeps its filter and its order.
		w.press("Parts")
		w.v = b.view()
		w.v.sortBy(5, true)
		w.v.q.SetText("a")
		w.v.find = "a"
		w.v.sort()
		w.draw()
		w.is("filtered", w.column(0), "3 1 4")
		w.key(app.KeyEvent{Key: app.KeyPageDown, Ctrl: true})
		w.press("Costs")
		if b.view() != nil {
			t.Error("a chart has cells")
		}
		w.key(app.KeyEvent{Key: app.KeyPageDown, Ctrl: true})
		if b.at != 4 {
			t.Errorf("sheet %d", b.at)
		}
		w.v = b.view()
		w.save("book-layout-" + theme)
		w.key(app.KeyEvent{Key: app.KeyPageDown, Ctrl: true}) // the last one
		w.press("All sheets")
		w.save("book-menu-" + theme)
		b.show(1)
		w.draw()
		w.v = b.view()
		w.is("still", w.column(0), "3 1 4")

		// Titles.
		w.v.chooseTitles()
		w.draw()
		w.press("None")
		if w.v.first() != 0 || w.v.above() != nil {
			t.Error("the sheet has titles still")
		}
		w.v.setTitles(3)
		w.v.chooseTitles()
		w.draw()
		w.press("As the sheet looks: row 4")
		if w.v.head != 2 || w.v.said != 0 {
			t.Errorf("titles in %d", w.v.head)
		}
	}
}

// TestBookChanges: a file that is written again shows what it has now, with
// the sheet and the order as they were; a broken one leaves what there was.
func TestBookChanges(t *testing.T) {
	w, b := openBook(t, "light", "a.xlsx", makeBook(t, [2]string{"One", rows("n\n0:1")}, [2]string{"Two", rows("Name|Qty\na|0:1\nb|0:2")}, [2]string{"Three", rows("x")}), true, nil)
	b.show(2)
	b.show(1)
	w.draw()
	w.v = b.view()
	w.v.sortBy(1, true)
	again := func(data string) {
		t.Helper()
		if err := os.Remove(w.file); err != nil {
			t.Fatal(err)
		}
		w.put(data)
		w.s.Refresh()
		w.draw()
	}
	again(makeBook(t, [2]string{"New", rows("m\n0:1")}, [2]string{"One", rows("n\n0:1")}, [2]string{"Two", rows("Name|Qty\na|0:1\nb|0:2\nc|0:30")}))
	if b.view() != w.v || b.at != 2 || len(b.views) != 3 {
		t.Fatalf("sheet %d shows", b.at)
	}
	w.is("the new rows", w.column(0), "c b a")
	again("broken")
	w.is("still", w.column(0), "c b a")
	w.shows("Not read again. It can't be read: it is damaged, or no workbook.")
	again(makeBook(t, [2]string{"Other", rows("Name|Qty\nz|0:1")}))
	if b.err != "" || b.at != 0 || b.view().data.Cell(1, 0) != "z" {
		t.Errorf("%q, sheet %d", b.err, b.at)
	}
	if w.v.data != nil {
		t.Error("a sheet that is gone keeps its rows")
	}
}

func TestBrokenBook(t *testing.T) {
	w, b := openBook(t, "light", "a.xlsx", "PK\x03\x04 nothing", true, nil)
	w.save("book-broken")
	w.is("a broken file", b.err, "It can't be read: it is damaged, or no workbook.")
	w, b = openBook(t, "light", "a.xlsm", "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1", true, nil)
	w.is("one with a password", b.err, "It can't be read: it is protected with a password, or an old .xls workbook under another name.")
}

// TestBookKinds: what a sheet is counts for it alone, and the file's name for
// its first one.
func TestBookKinds(t *testing.T) {
	choice := map[string]string{}
	var made []string
	kinds := func() Kinds {
		return Kinds{List: []Kind{{ID: "prices", Name: "Prices", Ends: []string{".prices.xlsx"}, Lacks: lacks("Price"), New: func(x *Table) List {
			made = append(made, x.Sheet())
			return &prices{t: x}
		}}},
			Choice: func(_, sheet string) string { return choice[sheet] }, SetChoice: func(_, sheet, id string) { choice[sheet] = id }}
	}
	w, b := openBook(t, "light", "a.prices.xlsx", makeBook(t, [2]string{"One", rows("Name|Qty\na|0:1")}, [2]string{"Two", rows("Shop\nName|Price\na|0:1")}, [2]string{"Three", rows("Name|Qty\na|0:1")}), true, kinds)
	w.shows("Shown as a table: there is no column Price")
	b.show(2)
	w.draw()
	if w.node("Shown as a table: there is no column Price") != nil {
		t.Error("the name of the file counts for the third sheet")
	}
	b.show(1)
	w.draw()
	w.is("lists", strings.Join(made, " "), "Two")
	w.press("Prices")
	if b.view().list != nil || choice["Two"] != Plain || len(choice) != 1 {
		t.Errorf("%v", choice)
	}
}

func FuzzFromSheet(f *testing.F) {
	f.Add(stock, "B5:B6", "A1:Z9")
	f.Add("a|b\n0:1|x", "A1:XFD1048576", "A1:A1")
	f.Fuzz(func(t *testing.T, text, m1, m2 string) {
		if strings.ContainsAny(m1+m2, `"<&`) {
			return
		}
		b, err := xlsx.Open(context.Background(), []byte(makeBook(t, [2]string{"One", rows(text) + `<mergeCells><mergeCell ref="` + m1 + `"/><mergeCell ref="` + m2 + `"/></mergeCells>`})))
		if err != nil {
			t.Fatal(err)
		}
		s, err := b.Read(context.Background(), 0)
		if err != nil {
			return
		}
		d := fromSheet(s)
		head := d.Head()
		d.Order(head+1, 0, false, "")
		for r := range d.Rows() {
			for c := range d.Cols + 1 {
				d.Cell(r, c)
				d.Number(r, c)
				d.Link(r, c)
				d.look(r, c)
				if m, ok := d.span(r, c); ok && int(m.to) >= d.Cols {
					t.Fatal("a merged cell goes beyond the columns")
				}
			}
		}
	})
}
