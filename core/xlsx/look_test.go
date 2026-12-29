package xlsx

import (
	"fmt"
	"strings"
	"testing"
)

func (l Look) String() string {
	return fmt.Sprintf("%06X/%06X", uint32(l.Fill)&0xFFFFFF, uint32(l.Ink)&0xFFFFFF)
}

func TestLooks(t *testing.T) {
	files := parts(`<sheetViews><sheetView topLeftCell="B2"><pane xSplit="2" ySplit="3" state="frozen"/></sheetView></sheetViews>
<cols><col min="2" max="3" style="1"/><col min="7" max="99999" style="4"/></cols><sheetData>
<row r="1"><c r="A1" s="1"><v>1</v></c><c r="C1" s="2"/><c r="D1" s="2"/><c r="E1" s="0"/></row>
<row r="2" s="3" customFormat="1"><c r="A2" s="0"><v>1</v></c><c r="B2" s="4"><v>1</v></c></row>
<row r="3" s="3"><c r="B3" s="0"><v>1</v></c><c r="C3" s="77"><v>1</v></c><c r="E3" s="5"><v>1</v></c><c r="F3" s="6"><v>1</v></c><c r="G3" s="7"><v>1</v></c></row>
</sheetData><conditionalFormatting sqref="A1"><cfRule/></conditionalFormatting>`)
	files["xl/_rels/workbook.xml.rels"] = strings.Replace(files["xl/_rels/workbook.xml.rels"], "</Relationships>",
		`<Relationship Id="th" Type="`+relType+`theme" Target="theme/theme1.xml"/></Relationships>`, 1)
	files["xl/theme/theme1.xml"] = `<a:theme xmlns:a="z"><a:accent1><a:srgbClr val="123456"/></a:accent1><a:clrScheme name="x"><a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1><a:lt1><a:sysClr val="window" lastClr="FFFFFF"/></a:lt1>` +
		`<a:dk2><a:srgbClr val="44546A"/></a:dk2><a:lt2><a:srgbClr val="E7E6E6"/></a:lt2><a:accent1><a:srgbClr val="4472C4"/></a:accent1></a:clrScheme></a:theme>`
	files["xl/styles.xml"] = `<styleSheet><fonts><font><color theme="1"/></font><font><color rgb="FFFFFFFF"/></font><font><color indexed="10"/></font><font><color rgb="00101010"/></font><font/></fonts>
<fills><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>
<fill><patternFill patternType="solid"><fgColor rgb="00FFF2CC"/><bgColor indexed="64"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor theme="4" tint="0.8"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor theme="0"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor indexed="2"/></patternFill></fill>
<fill><patternFill patternType="solid"><fgColor theme="3" tint="-0.5"/></patternFill></fill>
<fill><gradientFill><stop><color rgb="FF00FF00"/></stop></gradientFill></fill></fills>
<cellStyleXfs><xf fillId="2"/></cellStyleXfs>
<cellXfs><xf fontId="0" fillId="0"/><xf fontId="0" fillId="2"/><xf fontId="4" fillId="3"/><xf fontId="1" fillId="6"/><xf fontId="2" fillId="4"/><xf fontId="3" fillId="5"/><xf fontId="9" fillId="7"/><xf fontId="-1" fillId="1"/></cellXfs>
<dxfs><dxf><font><color rgb="FFFF0000"/></font><fill><patternFill patternType="solid"><fgColor rgb="FF00FF00"/></patternFill></fill></dxf></dxfs>
<colors><indexedColors><rgbColor rgb="00000000"/><rgbColor rgb="00FFFFFF"/><rgbColor rgb="00ABCDEF"/></indexedColors></colors></styleSheet>`
	_, s := readSheet(t, files, 0)
	if s.Frozen != 4 || s.FrozenCols != 3 || !s.Rules || len(s.Cols) != 2 || s.Cols[1].To != MaxCols-1 {
		t.Errorf("%d and %d frozen, rules %v, columns %v", s.Frozen, s.FrozenCols, s.Rules, s.Cols)
	}
	var got []string
	for _, r := range s.Rows {
		line := ""
		for c := range 8 {
			if l, ok := r.Paint.At(c); ok {
				line += l.String() + " "
			} else {
				line += "- "
			}
		}
		got = append(got, line)
	}
	want := []string{
		"FFF2CC/000000 - DAE3F3/000000 DAE3F3/000000 000000/000000 - - - ",
		"000000/000000 000000/FF0000 222A35/FFFFFF 222A35/FFFFFF 222A35/FFFFFF 222A35/FFFFFF 222A35/FFFFFF 222A35/FFFFFF ",
		"- 000000/000000 000000/000000 - ABCDEF/101010 000000/000000 000000/000000 - ",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d: %s\n   want %s", i+1, got[i], want[i])
		}
	}
}

func TestTinted(t *testing.T) {
	for _, c := range []struct {
		from Color
		tint float64
		want Color
	}{{0xFF4472C4, 0.6, 0xFFB4C7E7}, {0xFF4472C4, -0.25, 0xFF2F5597}, {0xFFFFFFFF, -0.15, 0xFFD9D9D9}, {0xFF000000, 0.5, 0xFF808080}, {0xFF70AD47, 1, 0xFFFFFFFF}, {0xFF70AD47, -1, 0xFF000000}} {
		got := tinted(c.from, c.tint)
		for shift := 0; shift < 24; shift += 8 { // programs round differently
			if d := int(got>>shift&255) - int(c.want>>shift&255); d > 2 || d < -2 {
				t.Errorf("%06X by %v: %06X, want %06X", c.from, c.tint, got, c.want)
				break
			}
		}
	}
}
