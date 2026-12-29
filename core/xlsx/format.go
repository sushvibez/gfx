package xlsx

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// builtin are the formats that files only have the numbers of. 14 to 22 and
// 45 to 47 are the system's own ones; dates among them are written so that day
// and month can't be mixed up.
var builtin = map[int]string{
	1: "0", 2: "0.00", 3: "#,##0", 4: "#,##0.00", 9: "0%", 10: "0.00%", 11: "0.00E+00",
	14: "yyyy-mm-dd", 15: "d-mmm-yy", 16: "d-mmm", 17: "mmm-yy", 18: "h:mm AM/PM", 19: "h:mm:ss AM/PM",
	20: "h:mm", 21: "h:mm:ss", 22: "yyyy-mm-dd h:mm",
	37: "#,##0;-#,##0", 38: "#,##0;-#,##0", 39: "#,##0.00;-#,##0.00", 40: "#,##0.00;-#,##0.00",
	41: "#,##0;-#,##0;-", 42: "#,##0;-#,##0;-", 43: "#,##0.00;-#,##0.00;-", 44: "#,##0.00;-#,##0.00;-",
	45: "mm:ss", 46: "[h]:mm:ss", 47: "mm:ss.0", 48: "##0.0E+0", 49: "@",
}

// maxCode is how long a format may be; spreadsheets allow less.
const maxCode = 1000

// format is how a number or text is written.
type format struct {
	numbers []section // by their conditions
	texts   *section  // nil: as it is
}

type tokenKind uint8

const (
	literal  tokenKind = iota
	digit              // 0, # or ?
	point              // .
	percent            // %
	exponent           // E+ or E-
	asIs               // General
	letters            // @
	datePart           // yyyy
	elapsed            // [h]
	halfDay            // AM/PM
	fraction           // .00 of a second
)

type token struct {
	kind tokenKind
	text string
}

type section struct {
	tokens []token
	op     string // "", "<", "<=", ">", ">=", "=", "<>"
	than   float64

	date  bool
	odd   bool // something that is not written here, such as fractions
	comma bool // between thousands

	thousands, percents int // to divide and multiply by
	ints, fracs         int // digits before and after the point
}

var general = &format{numbers: []section{{tokens: []token{{kind: asIs}}}}}

func parseFormat(code string) *format {
	if code == "" || len(code) > maxCode || strings.EqualFold(code, "general") {
		return general
	}
	f := &format{}
	for i, s := range sections(code) {
		x := parseSection(s)
		text := false
		for _, t := range x.tokens {
			text = text || t.kind == letters
		}
		if text || i == 3 {
			if f.texts == nil {
				f.texts = &x
			}
			continue
		}
		if len(f.numbers) < 3 {
			f.numbers = append(f.numbers, x)
		}
	}
	if len(f.numbers) == 0 {
		f.numbers = general.numbers
	}
	return f
}

// sections parts a format at the semicolons that aren't in a text.
func sections(code string) (out []string) {
	from := 0
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '\\', '_', '*':
			i++
		case '"':
			if n := strings.IndexByte(code[i+1:], '"'); n >= 0 {
				i += n + 1
			}
		case '[':
			if n := strings.IndexByte(code[i:], ']'); n >= 0 {
				i += n
			}
		case ';':
			out = append(out, code[from:i])
			from = i + 1
		}
	}
	return append(out, code[from:])
}

func parseSection(code string) (s section) {
	add := func(k tokenKind, t string) {
		if n := len(s.tokens); k == literal && n > 0 && s.tokens[n-1].kind == literal {
			s.tokens[n-1].text += t
			return
		}
		s.tokens = append(s.tokens, token{k, t})
	}
	pointAt, commas := false, 0 // commas since the last digit
	for i := 0; i < len(code); {
		c := code[i]
		_, size := utf8.DecodeRuneInString(code[i:])
		rest := code[i:]
		low := c | 0x20
		switch {
		case c == '"':
			n := strings.IndexByte(rest[1:], '"')
			if n < 0 {
				n = len(rest) - 1
			}
			add(literal, rest[1:1+n])
			size = min(n+2, len(rest))
		case c == '\\' || c == '_' || c == '*':
			if len(rest) > 1 {
				_, n := utf8.DecodeRuneInString(rest[1:])
				switch c {
				case '\\':
					add(literal, rest[1:1+n])
				case '_':
					add(literal, " ")
				}
				size = 1 + n
			}
		case c == '[':
			n := strings.IndexByte(rest, ']')
			if n < 0 {
				add(literal, rest)
				size = len(rest)
				break
			}
			s.bracket(rest[1:n], add)
			size = n + 1
		case hasFold(rest, "general"):
			add(asIs, "")
			size = len("general")
		case hasFold(rest, "am/pm"), hasFold(rest, "a/p"):
			s.date = true
			if size = 3; hasFold(rest, "am/pm") {
				size = 5
			}
			add(halfDay, rest[:size])
		case low == 'e' && len(rest) > 1 && (rest[1] == '+' || rest[1] == '-'):
			add(exponent, rest[1:2])
			size = 2
		case low == 'y' || low == 'm' || low == 'd' || low == 'h' || low == 's':
			for size < len(rest) && rest[size]|0x20 == low {
				size++
			}
			s.date = true
			add(datePart, strings.ToLower(rest[:size]))
		case c == '0' || c == '#' || c == '?':
			if commas > 0 && !pointAt {
				s.comma = true
			}
			commas = 0
			if pointAt {
				s.fracs++
			} else {
				s.ints++
			}
			add(digit, rest[:1])
		case c == '.':
			// After seconds it is their fraction.
			if n := len(s.tokens); n > 0 && (s.tokens[n-1].kind == datePart || s.tokens[n-1].kind == elapsed) && strings.HasPrefix(s.tokens[n-1].text, "s") {
				for size < len(rest) && rest[size] == '0' {
					size++
				}
				add(fraction, rest[:size])
				break
			}
			if pointAt {
				add(literal, ".")
				break
			}
			pointAt = true
			s.thousands += commas
			commas = 0
			add(point, "")
		case c == ',':
			if s.ints+s.fracs > 0 {
				commas++
			} else {
				add(literal, ",")
			}
		case c == '%':
			s.percents++
			add(percent, "")
		case c == '@':
			add(letters, "")
		case c == '/' && s.ints > 0 && !s.date:
			s.odd = true
		default:
			add(literal, rest[:size])
		}
		i += size
	}
	s.thousands += commas
	if s.date {
		s.minutes()
	}
	return s
}

func hasFold(s, start string) bool {
	return len(s) >= len(start) && strings.EqualFold(s[:len(start)], start)
}

// bracket is what stands in [ ]: a condition, a currency, hours that go on
// beyond a day, or a colour.
func (s *section) bracket(in string, add func(tokenKind, string)) {
	switch {
	case in == "":
	case in[0] == '$':
		sign, _, _ := strings.Cut(in[1:], "-")
		if sign != "" {
			add(literal, sign)
		}
	case strings.ContainsRune("<>=", rune(in[0])):
		n := 1
		for n < len(in) && strings.ContainsRune("<>=", rune(in[n])) {
			n++
		}
		if v, err := strconv.ParseFloat(strings.TrimSpace(in[n:]), 64); err == nil {
			s.op, s.than = in[:n], v
		}
	case strings.ContainsRune("hms", rune(in[0]|0x20)) && strings.Trim(strings.ToLower(in), string(rune(in[0]|0x20))) == "":
		s.date = true
		add(elapsed, strings.ToLower(in))
	}
}

// minutes tells them from months: they follow hours, or seconds follow them.
func (s *section) minutes() {
	last := ""
	for i := range s.tokens {
		t := &s.tokens[i]
		if t.kind != datePart && t.kind != elapsed {
			continue
		}
		if t.text[0] == 'm' && t.kind == datePart && len(t.text) < 3 && strings.HasPrefix(last, "h") {
			t.text = strings.Repeat("n", len(t.text))
		}
		if t.text[0] == 's' && strings.HasPrefix(last, "m") {
			for j := i - 1; j >= 0; j-- {
				if p := &s.tokens[j]; p.kind == datePart {
					if len(p.text) < 3 {
						p.text = strings.Repeat("n", len(p.text))
					}
					break
				}
			}
		}
		last = t.text
	}
}

func (f *format) text(s string) string {
	if f.texts == nil || s == "" {
		return s
	}
	var out strings.Builder
	for _, t := range f.texts.tokens {
		switch t.kind {
		case letters:
			out.WriteString(s)
		case literal:
			out.WriteString(t.text)
		}
	}
	return strings.TrimSpace(out.String())
}

// pick is the section for a number, and whether that says itself that the
// number is below zero.
func (f *format) pick(v float64) (s *section, signed bool) {
	l := f.numbers
	some := false
	for i := range l {
		some = some || l[i].op != ""
	}
	if !some {
		switch {
		case v < 0 && len(l) > 1:
			return &l[1], true
		case v == 0 && len(l) > 2:
			return &l[2], false
		}
		return &l[0], false
	}
	for i := range l {
		x := &l[i]
		ok := false
		switch x.op {
		case "<":
			ok = v < x.than
		case "<=":
			ok = v <= x.than
		case ">":
			ok = v > x.than
		case ">=":
			ok = v >= x.than
		case "=":
			ok = v == x.than
		case "<>":
			ok = v != x.than
		default:
			ok = true
		}
		if ok {
			return x, strings.HasPrefix(x.op, "<") && x.op != "<>" && x.than <= 0
		}
	}
	return &general.numbers[0], false
}

// date is whether a number is shown as a day or a time.
func (f *format) date(v float64) bool {
	s, _ := f.pick(v)
	return s.date
}

// lastDay is the end of the year 9999.
const lastDay = 2958466

func (f *format) number(v float64, from1904 bool) string {
	s, signed := f.pick(v)
	switch {
	case s.odd:
		return plain(v)
	case s.date:
		if v < 0 || v >= lastDay {
			return plain(v)
		}
		return strings.TrimSpace(s.day(v, from1904))
	}
	return strings.TrimSpace(s.write(v, signed))
}

// plain is a number without a format: whole ones with all their digits, others
// with ten.
func plain(v float64) string {
	if v == 0 {
		return "0"
	}
	a := math.Abs(v)
	if a < 1e15 && a == math.Trunc(a) {
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	if a >= 1e15 || a < 1e-9 {
		return strconv.FormatFloat(v, 'G', 6, 64)
	}
	s := strconv.FormatFloat(v, 'g', 10, 64)
	if strings.Contains(s, "e") {
		n, _ := strconv.ParseFloat(s, 64)
		s = strconv.FormatFloat(n, 'f', -1, 64)
	}
	return s
}

// round has the digits of a number that is not below zero, before and after
// the point, with so many of the latter. Half goes up, by the 15 digits that
// spreadsheets have. move is by how many places the point moves to the right.
func round(v float64, move, places int) (whole, rest string) {
	if v == 0 {
		return "", strings.Repeat("0", places)
	}
	e := strconv.FormatFloat(v, 'e', 14, 64)
	mantissa, exp, _ := strings.Cut(e, "e")
	x, _ := strconv.Atoi(exp)
	digits := []byte(strings.Replace(mantissa, ".", "", 1))
	at := x + 1 + move // digits before the point
	for ; at < 0; at++ {
		digits = append([]byte{'0'}, digits...)
	}
	keep := at + places
	for len(digits) <= keep {
		digits = append(digits, '0')
	}
	up := digits[keep] >= '5'
	digits = digits[:keep]
	for i := keep - 1; up && i >= 0; i-- {
		if digits[i]++; digits[i] <= '9' {
			up = false
		} else {
			digits[i] = '0'
		}
	}
	if up {
		digits = append([]byte{'1'}, digits...)
		at++
	}
	return strings.TrimLeft(string(digits[:at]), "0"), string(digits[at:])
}

func (s *section) write(v float64, signed bool) string {
	abs := math.Abs(v)
	exp, power := false, 0
	for _, t := range s.tokens {
		exp = exp || t.kind == exponent
	}
	var whole, rest string
	places := min(s.fracs, 30)
	if exp {
		// The digits after the E are counted with those before it.
		after := 0
		seen := false
		for _, t := range s.tokens {
			seen = seen || t.kind == exponent
			if seen && t.kind == digit {
				after++
			}
		}
		ints := s.ints
		if s.fracs > 0 {
			places -= min(after, places)
		} else {
			ints -= after
		}
		ints = max(ints, 1)
		if abs != 0 {
			power = int(math.Floor(math.Log10(abs))) - ints + 1
			if ints > 1 { // ##0.0E+0: the power is one of three
				power = int(math.Floor(math.Floor(math.Log10(abs))/float64(ints))) * ints
			}
		}
		whole, rest = round(abs, -power, places)
		if len(whole) > ints { // 9.99 became 10
			step := 1
			if ints > 1 {
				step = ints
			}
			power += step
			whole, rest = round(abs, -power, places)
		}
	} else {
		whole, rest = round(abs, 2*s.percents-3*s.thousands, places)
	}
	zero := whole == "" && strings.Trim(rest, "0") == ""

	var out strings.Builder
	if v < 0 && !signed && !zero {
		out.WriteByte('-')
	}
	ints := s.ints
	if exp && s.fracs == 0 {
		for i, seen := 0, false; i < len(s.tokens); i++ {
			seen = seen || s.tokens[i].kind == exponent
			if seen && s.tokens[i].kind == digit {
				ints--
			}
		}
	}
	number := func(place int, d byte) { // place is counted from the point, from 0
		out.WriteByte(d)
		if s.comma && place > 0 && place%3 == 0 {
			out.WriteByte(',')
		}
	}
	at, after, afterE, pow := 0, 0, false, ""
	for i, t := range s.tokens {
		switch t.kind {
		case literal:
			out.WriteString(t.text)
		case percent:
			out.WriteByte('%')
		case asIs:
			out.WriteString(plain(abs))
		case point:
			// Without digits after it, it stays only if the format has them all.
			if places > 0 && (strings.TrimRight(rest, "0") != "" || s.sure(i)) {
				out.WriteByte('.')
			}
		case exponent:
			afterE = true
			switch {
			case power < 0:
				out.WriteString("E-")
			case t.text == "+":
				out.WriteString("E+")
			default:
				out.WriteString("E")
			}
			n := 0
			for _, x := range s.tokens[i:] {
				if x.kind == digit {
					n++
				}
			}
			pow = strconv.Itoa(max(power, -power))
			for len(pow) < n {
				pow = "0" + pow
			}
			out.WriteString(pow)
		case digit:
			switch {
			case afterE:
			case at < ints: // before the point
				place := ints - 1 - at
				if at == 0 { // the first has all that are more
					for p := len(whole) - 1; p > place; p-- {
						number(p, whole[len(whole)-1-p])
					}
				}
				if place < len(whole) {
					number(place, whole[len(whole)-1-place])
				} else if t.text == "0" {
					number(place, '0')
				}
				at++
			default:
				if after < len(rest) && (t.text == "0" || strings.TrimRight(rest[after:], "0") != "") {
					out.WriteByte(rest[after])
				}
				after++
			}
		}
	}
	return out.String()
}

// sure is whether a 0 follows, which is always written.
func (s *section) sure(i int) bool {
	for _, t := range s.tokens[i:] {
		if t.kind == exponent {
			return false
		}
		if t.kind == digit && t.text == "0" {
			return true
		}
	}
	return false
}

func dayOf(days int64, from1904 bool) time.Time {
	day := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	switch {
	case from1904:
		day = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)
	case days < 60: // they count a 29th of February that 1900 didn't have
		day = time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
	}
	return day.AddDate(0, 0, int(days))
}

// Day is the day that a Cell of the kind Date stands for, without its time.
// from1904 is what the sheet says; ok is false where no calendar has it.
func Day(v float64, from1904 bool) (day time.Time, ok bool) {
	if !(v >= 0 && v < lastDay) {
		return day, false
	}
	return dayOf(int64(math.Floor(v)), from1904), true
}

func (s *section) day(v float64, from1904 bool) string {
	// To the smallest part of a second that shows.
	places := 0
	for _, t := range s.tokens {
		if t.kind == fraction {
			places = min(max(places, len(t.text)-1), 6)
		}
	}
	unit := int64(math.Pow10(places)) // parts of a second
	days := int64(math.Floor(v))
	parts := int64(math.Round((v - float64(days)) * 86400 * float64(unit)))
	if parts >= 86400*unit {
		days, parts = days+1, 0
	}
	secs := parts / unit
	day := dayOf(days, from1904)
	hour, minute, second := int(secs/3600), int(secs/60%60), int(secs%60)
	half := false
	for _, t := range s.tokens {
		half = half || t.kind == halfDay
	}
	two := func(n, digits int) string {
		if x := strconv.Itoa(n); digits < 2 || len(x) > 1 {
			return x
		}
		return "0" + strconv.Itoa(n)
	}
	var out strings.Builder
	for _, t := range s.tokens {
		n := len(t.text)
		switch t.kind {
		case literal:
			out.WriteString(t.text)
		case point:
			out.WriteByte('.')
		case percent:
			out.WriteByte('%')
		case digit:
			out.WriteString(t.text)
		case fraction:
			f := strconv.FormatInt(parts%unit+unit, 10)[1:]
			out.WriteString("." + f)
		case halfDay:
			am, pm := "AM", "PM"
			if n == 3 {
				am, pm = "A", "P"
			}
			if hour >= 12 {
				am = pm
			}
			out.WriteString(am)
		case elapsed:
			all := days*86400 + secs
			switch t.text[0] {
			case 'h':
				all /= 3600
			case 'm':
				all /= 60
			}
			x := strconv.FormatInt(all, 10)
			for len(x) < min(n, 10) {
				x = "0" + x
			}
			out.WriteString(x)
		case datePart:
			switch t.text[0] {
			case 'y':
				if n <= 2 {
					out.WriteString(day.Format("06"))
				} else {
					out.WriteString(day.Format("2006"))
				}
			case 'm':
				switch n {
				case 1, 2:
					out.WriteString(two(int(day.Month()), n))
				case 3:
					out.WriteString(day.Format("Jan"))
				case 5:
					out.WriteString(day.Format("Jan")[:1])
				default:
					out.WriteString(day.Format("January"))
				}
			case 'd':
				switch n {
				case 1, 2:
					out.WriteString(two(day.Day(), n))
				case 3:
					out.WriteString(day.Format("Mon"))
				default:
					out.WriteString(day.Format("Monday"))
				}
			case 'h':
				h := hour
				if half {
					if h %= 12; h == 0 {
						h = 12
					}
				}
				out.WriteString(two(h, n))
			case 'n':
				out.WriteString(two(minute, n))
			case 's':
				out.WriteString(two(second, n))
			}
		}
	}
	return out.String()
}
