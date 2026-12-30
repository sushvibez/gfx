package pdf

import (
	"context"
	"testing"
)

func TestLinks(t *testing.T) {
	link := func(where string) string {
		return "<< /Type /Annot /Subtype /Link /Rect [10 20 60 40] " + where + " >> "
	}
	b := file("<< /Type /Catalog /Pages 2 0 R /Dests << /Old [5 0 R /FitH 30] >> /Names << /Dests 6 0 R >> >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Annots ["+
			link("/Dest [5 0 R /XYZ null 70 null]")+
			link("/A << /S /GoTo /D [5 0 R /Fit] >>")+
			link("/A << /S /GoTo /D (two) >>")+
			link("/Dest /Old")+
			link("/A << /S /URI /URI (https://example.org/a) >>")+
			link("/Dest [1 /XYZ 0 1000 0]")+
			// What leads nowhere, is hidden or would start something:
			link("/Dest (none)")+link("/Dest [9 0 R /Fit]")+link("/Dest [77 /Fit]")+link("/F 2 /Dest [5 0 R /Fit]")+
			link("/A << /S /Launch /F (x.exe) >>")+link("/A << /S /JavaScript /JS (x) >>")+link("")+
			"<< /Subtype /Text /Rect [0 0 9 9] /Dest [5 0 R /Fit] >> null 7 << /Subtype /Link /Rect [1 2] /Dest [5 0 R /Fit] >>] >>",
		"<< /Type /Pages /Parent 2 0 R /Kids [5 0 R 9 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 4 0 R /MediaBox [0 0 200 100] >>",
		"<< /Kids [7 0 R 8 0 R 6 0 R] >>", // one that has itself in it
		"<< /Limits [(a) (b)] /Names [(two) [3 0 R /Fit]] >>",
		"<< /Limits [(s) (u)] /Names [(sun) 4 (two) << /D [5 0 R /XYZ 0 60 0] >>] >>",
		"<< /Type /Page /Parent 4 0 R /MediaBox [0 0 200 100] /Rotate 90 /Annots ["+link("/Dest [9 0 R /XYZ 50 0 0]")+"] >>")
	d, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.Links(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	box := Link{X0: 10, Y0: 60, X1: 60, Y1: 80}
	to := func(page int, y float32, url string) Link {
		l := box
		l.Page, l.Y, l.URL = page, y, url
		return l
	}
	// The link to page 9 0 R leads to the third.
	want := []Link{to(1, 30, ""), to(1, 0, ""), to(1, 40, ""), to(1, 70, ""), to(-1, 0, "https://example.org/a"), to(1, 0, ""), to(2, 0, "")}
	if len(got) != len(want) {
		t.Fatalf("%d links, not %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("link %d: %+v, not %+v", i, got[i], want[i])
		}
	}
	// On a page that is turned, the box turns with it.
	if got, err = d.Links(context.Background(), 2); err != nil || len(got) != 1 || got[0] != (Link{X0: 20, Y0: 10, X1: 40, Y1: 60, Page: 2, Y: 50}) {
		t.Errorf("turned: %+v, %v", got, err)
	}
	if _, err := d.Links(context.Background(), 3); err == nil {
		t.Error("links of a page that is not there")
	}
}
