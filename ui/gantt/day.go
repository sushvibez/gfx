package gantt

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// day counts days since 1 January 1970.
type day int

func dayOf(t time.Time) day {
	return day(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func (d day) time() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }

func (d day) String() string { return d.time().Format("2 Jan 2006") }

// Days outside of these are slips of the pen, and would make a chart of
// thousands of years.
var firstDay, lastDay = dayOf(time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)), dayOf(time.Date(2199, 12, 31, 0, 0, 0, 0, time.UTC))

// reading is what a text says as a date. 03/04/2027 can be two days; for all
// others both are the same one.
type reading struct {
	dayFirst, monthFirst day
	okDay, okMonth       bool
}

func (r reading) both() bool { return r.okDay && r.okMonth && r.dayFirst != r.monthFirst }

func civil(y, m, d int) (day, bool) {
	if y < 1900 || y > 2199 || m < 1 || m > 12 || d < 1 || d > 31 {
		return 0, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	return dayOf(t), t.Day() == d
}

// readDate reads 2027-04-03, 2027/04/03, 3.4.2027, 3 Apr 2027, 3-Apr-27,
// April 3, 2027 and 3/4/2027 or 3-4-2027, all also with a time after them.
// One without a year is none.
func readDate(s string) (r reading, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) < 6 || len(s) > 60 {
		return r, false
	}
	parts, signs := split(s)
	// The name of a weekday before it says nothing more.
	if len(parts) > 3 && weekday(parts[0]) {
		parts, signs = parts[1:], signs[1:]
	}
	if len(parts) < 3 || len(parts) > 3 && !clock(parts[3:]) {
		return r, false
	}
	one := func(y, m, d int) (reading, bool) {
		x, ok := civil(y, m, d)
		return reading{x, x, ok, ok}, ok
	}
	n := [3]int{number(parts[0]), number(parts[1]), number(parts[2])}
	year := func(i int) int { // two digits only where it is plain that they are the year
		if len(parts[i]) == 2 && n[i] >= 0 {
			return 2000 + n[i]
		}
		if len(parts[i]) != 4 {
			return -1
		}
		return n[i]
	}
	if m := month(parts[1]); m > 0 {
		return one(year(2), m, n[0])
	}
	if m := month(parts[0]); m > 0 {
		return one(year(2), m, n[1])
	}
	if signs[0] != signs[1] || min(n[0], n[1], n[2]) < 0 {
		return r, false
	}
	switch {
	case len(parts[0]) == 4:
		return one(n[0], n[1], n[2])
	case signs[0] == ".":
		return one(year(2), n[1], n[0])
	case signs[0] == "/" || signs[0] == "-" && len(parts[2]) == 4:
		r.dayFirst, r.okDay = civil(year(2), n[1], n[0])
		r.monthFirst, r.okMonth = civil(year(2), n[0], n[1])
		return r, r.okDay || r.okMonth
	}
	return r, false
}

// split takes a text apart into words and numbers, and what stands between
// them. The T between a date and its time is no word.
func split(s string) (parts, signs []string) {
	kind := func(r rune) int {
		switch {
		case unicode.IsDigit(r):
			return 1
		case unicode.IsLetter(r):
			return 2
		}
		return 0
	}
	from, was := 0, -1
	for i, r := range s + "\x00" {
		k := kind(r)
		if k == was && r != 0 {
			continue
		}
		if w := s[from:i]; was > 0 {
			parts = append(parts, w)
			signs = append(signs, "")
		} else if was == 0 && len(signs) > 0 {
			signs[len(signs)-1] = strings.TrimSpace(w)
		}
		from, was = i, k
	}
	if len(parts) > 3 && len(parts[0]) == 4 && parts[3] == "T" {
		parts = append(parts[:3:3], parts[4:]...)
	}
	return parts, signs
}

func number(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// clock is whether the rest is a time of the day.
func clock(parts []string) bool {
	if len(parts) < 2 {
		return false
	}
	for i, p := range parts {
		switch strings.ToLower(p) {
		case "am", "pm", "z", "utc":
			if i == 0 {
				return false
			}
		default:
			if n := number(p); n < 0 || i < 2 && n > 59 {
				return false
			}
		}
	}
	return true
}

func month(s string) int {
	if s = strings.ToLower(s); s == "sept" {
		return 9
	}
	for m := time.January; m <= time.December; m++ {
		if full := strings.ToLower(m.String()); s == full || s == full[:3] {
			return int(m)
		}
	}
	return 0
}

func weekday(s string) bool {
	s = strings.ToLower(s)
	for d := time.Sunday; d <= time.Saturday; d++ {
		if full := strings.ToLower(d.String()); s == full || s == full[:3] {
			return true
		}
	}
	return false
}

// span is a duration. Months are kept apart, as they are not equally long.
type span struct{ days, months int }

// last is the last day of what lasts that long, from its first day on.
func (x span) last(from day) day {
	return dayOf(from.time().AddDate(0, x.months, x.days)) - 1
}

// units are what a duration can be counted in.
var units = map[string]span{
	"d": {days: 1}, "day": {days: 1}, "days": {days: 1},
	"w": {days: 7}, "wk": {days: 7}, "wks": {days: 7}, "week": {days: 7}, "weeks": {days: 7},
	"mo": {months: 1}, "month": {months: 1}, "months": {months: 1},
}

// readSpan reads "5", "5 d" or "1.5 weeks". unit is for a number alone.
func readSpan(s string, unit span) (x span, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return x, false
	}
	if word := strings.TrimSpace(s[i:]); word != "" {
		if unit, ok = units[strings.TrimSuffix(word, ".")]; !ok {
			return x, false
		}
	}
	return spanOf(n, unit)
}

func spanOf(n float64, unit span) (x span, ok bool) {
	if !(n >= 0 && n < 100_000) {
		return x, false
	}
	if unit.months > 0 {
		return span{months: int(n)}, n == math.Trunc(n)
	}
	return span{days: int(math.Ceil(n * float64(unit.days)))}, true
}
