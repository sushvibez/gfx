package pdf

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

const twoPages = "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"

func outlineOf(t *testing.T, objs ...string) []Chapter {
	t.Helper()
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] >>"
	all := append([]string{"<< /Type /Catalog /Pages 2 0 R /Outlines 5 0 R /Dests << /Two [4 0 R /XYZ 0 60 0] >> >>", twoPages, page, page}, objs...)
	d, err := Load(file(all...))
	if err != nil {
		t.Fatal(err)
	}
	out, err := d.Outline(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOutline(t *testing.T) {
	got := outlineOf(t,
		"<< /First 6 0 R /Last 9 0 R >>",
		"<< /Title (Part \\205 one) /Next 9 0 R /First 7 0 R >>", // no place of its own; an en dash
		"<< /Title <FEFF00DC0062006500720073006900630068007400200020003203A9> /Dest /Two /Next 8 0 R >>",
		"<< /Title (Nowhere) /Next 10 0 R >>",
		"<< /Title (Two\\nlines) /A << /S /GoTo /D [3 0 R /Fit] >> /Next 11 0 R >>",
		"<< /Title (A page) /A << /S /URI /URI (https://example.org) >> >>",
		"<< /Title (\\357\\273\\277\\303\\251t\\303\\251) /Dest [4 0 R /Fit] /First 6 0 R /Next 5 0 R >>")
	want := []Chapter{{"Part – one", 0, 1, 40}, {"Übersicht 2Ω", 1, 1, 40}, {"Two lines", 0, 0, 0}, {"été", 0, 1, 0}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%+v\nnot\n%+v", got, want)
	}
}

// Files from anywhere: outlines that go round, go deep, are endless or are none.
func TestOutlineDamaged(t *testing.T) {
	for name, objs := range map[string][]string{
		"itself below": {"<< /First 6 0 R >>", "<< /Title (a) /Dest [3 0 R] /First 6 0 R /Next 6 0 R >>"},
		"a number":     {"7"},
		"a wrong kind": {"<< /First 6 0 R >>", "<< /Title 5 /Dest 9 /First [1] /Next (x) >>"},
		"missing":      {"<< /First 99 0 R >>"},
	} {
		if got := outlineOf(t, objs...); len(got) > 1 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	deep := []string{"<< /First 6 0 R >>"}
	for i := range 400 {
		deep = append(deep, fmt.Sprintf("<< /Title (%d) /Dest [3 0 R] /First %d 0 R >>", i, 7+i))
	}
	if got := outlineOf(t, deep...); len(got) != maxLevels+1 || got[maxLevels].Level != maxLevels {
		t.Errorf("deep: %d", len(got))
	}
	long := []string{"<< /First 6 0 R >>"}
	for i := range maxChapters + 100 {
		long = append(long, fmt.Sprintf("<< /Title (%s) /Dest [3 0 R] /Next %d 0 R >>", strings.Repeat("x", 400), 7+i))
	}
	got := outlineOf(t, long...)
	if len(got) != maxChapters || len([]rune(got[0].Title)) != maxChapterLn {
		t.Errorf("long: %d chapters", len(got))
	}
	d, err := Load(file(append([]string{"<< /Type /Catalog /Pages 2 0 R /Outlines 5 0 R >>", twoPages, "<< /Type /Page >>", "<< /Type /Page >>"}, long...)...))
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if got, err := d.Outline(ctx); err == nil && len(got) == maxChapters {
		t.Error("it does not stop")
	}
}
