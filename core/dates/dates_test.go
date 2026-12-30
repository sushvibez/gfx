package dates

import (
	"fmt"
	"testing"
)

func TestRead(t *testing.T) {
	for s, want := range map[string]string{
		"2027-04-03": "3 Apr 2027", "2027/4/3": "3 Apr 2027", "2027.04.03": "3 Apr 2027", "2027-04-03T10:30:00Z": "3 Apr 2027", "2027-04-03 10:30": "3 Apr 2027",
		"3.4.2027": "3 Apr 2027", "03.04.27": "3 Apr 2027", "3 Apr 2027": "3 Apr 2027", "3-Apr-27": "3 Apr 2027", "April 3, 2027": "3 Apr 2027", "Sat, 3 April 2027": "3 Apr 2027",
		"3 Sept 2027": "3 Sep 2027", "03/04/2027": "3 Apr 2027 or 4 Mar 2027", "3-4-2027": "3 Apr 2027 or 4 Mar 2027", "25/3/27": "25 Mar 2027", "3/25/2027 8:00 AM": "25 Mar 2027",
		"4/4/2027": "4 Apr 2027", "29 Feb 2028": "29 Feb 2028",
		"": "", "soon": "", "3 Apr": "", "26-Oct": "", "2027": "", "2027-13-03": "", "29 Feb 2027": "", "2027-04-03 to 2027-04-05": "", "27-04-03": "", "3/4": "", "32.1.2027": "", "3 Apr 9999": "", "1.2.3": "",
	} {
		r, ok := Read(s)
		got := ""
		switch {
		case !ok:
		case r.Both():
			got = fmt.Sprintf("%v or %v", r.DayFirst, r.MonthFirst)
		case r.OkDay:
			got = r.DayFirst.String()
		default:
			got = r.MonthFirst.String()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}
