package git

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui/codeview"
)

func TestDiffTexts(t *testing.T) {
	var a []string
	for i := range 40 {
		a = append(a, fmt.Sprint("line ", i+1))
	}
	b := append([]string{"new first"}, a...)
	b[5] = "line 5, changed"
	b = append(b[:30], b[31:]...) // without line 30
	d := DiffTexts("a.txt", strings.Join(a, "\n")+"\n", strings.Join(b, "\n"))
	if d.Added != 2 || d.Removed != 2 {
		t.Errorf("+%d -%d", d.Added, d.Removed)
	}
	var got []string
	for i := range d.Rows() {
		r := d.Row(i)
		mark := map[codeview.Mark]string{codeview.Added: "+", codeview.Removed: "-", codeview.Hunk: "@"}[r.Mark]
		got = append(got, fmt.Sprintf("%s%d,%d %s", mark, r.Num[0], r.Num[1], r.Text))
	}
	want := `@0,0 Line 1
+0,1 new first
1,2 line 1
2,3 line 2
3,4 line 3
4,5 line 4
-5,0 line 5
+0,6 line 5, changed
6,7 line 6
7,8 line 7
8,9 line 8
@0,0 Line 28
27,28 line 27
28,29 line 28
29,30 line 29
-30,0 line 30
31,31 line 31
32,32 line 32
33,33 line 33`
	if s := strings.Join(got, "\n"); s != want {
		t.Errorf("it shows\n%s", s)
	}
	if d := DiffTexts("a", "one\n", "one"); d.Rows() != 0 || d.Note == "" {
		t.Errorf("%d rows, %q", d.Rows(), d.Note)
	}
	if d := DiffTexts("a", "", "one\n"); d.Added != 1 || d.Removed != 0 {
		t.Errorf("from nothing: +%d -%d", d.Added, d.Removed)
	}
}
