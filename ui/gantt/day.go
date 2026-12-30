package gantt

import (
	"math"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/core/dates"
)

type (
	day     = dates.Day
	reading = dates.Reading
)

var (
	dayOf             = dates.Of
	firstDay, lastDay = dates.First, dates.Last // a slip of the pen would make a chart of thousands of years
)

// span is a duration. Months are kept apart, as they are not equally long.
type span struct{ days, months int }

// last is the last day of what lasts that long, from its first day on.
func (x span) last(from day) day {
	return dayOf(from.Time().AddDate(0, x.months, x.days)) - 1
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
