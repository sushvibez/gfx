package textbuf

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Encoding is how a file's bytes stand for letters.
type Encoding uint8

const (
	UTF8 Encoding = iota
	UTF16LE
	UTF16BE
	Windows1252
)

var encodingNames = [...]string{"UTF-8", "UTF-16", "UTF-16 BE", "Windows-1252"}

func (e Encoding) String() string { return encodingNames[e] }

// Format is what of a file is not in its text. With it a text gives the
// file's bytes again, all of them.
type Format struct {
	Encoding Encoding
	BOM      bool   // it begins with a byte order mark
	tail     string // half a letter at the end of UTF-16
}

const bom8 = "\xef\xbb\xbf"

// Binary reports whether the start of a file is not text: it has a zero byte
// in its first 8 KB and does not begin as UTF-16 does.
func Binary(head []byte) bool {
	if bytes.HasPrefix(head, []byte{0xff, 0xfe}) || bytes.HasPrefix(head, []byte{0xfe, 0xff}) {
		return false
	}
	return bytes.IndexByte(head[:min(len(head), 8192)], 0) >= 0
}

// Decode reads the bytes of a file. In UTF-8 the text is those bytes, also
// where they are no letters. A file without a byte order mark that is no
// UTF-8 is taken for Windows-1252, unless most of its letters beyond ASCII
// are UTF-8: then it is that, with some broken places.
func Decode(data []byte) (string, Format) {
	switch {
	case bytes.HasPrefix(data, []byte(bom8)):
		return string(data[3:]), Format{BOM: true}
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		return from16(data[2:], Format{Encoding: UTF16LE, BOM: true})
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		return from16(data[2:], Format{Encoding: UTF16BE, BOM: true})
	case utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || mostly8(data):
		return string(data), Format{}
	}
	var out strings.Builder
	out.Grow(len(data) + len(data)/8)
	for _, c := range data {
		if c >= 0x80 && c < 0xa0 {
			out.WriteRune(cp1252[c-0x80])
		} else {
			out.WriteRune(rune(c))
		}
	}
	return out.String(), Format{Encoding: Windows1252}
}

// mostly8 reports whether there are more letters of several bytes that are
// right than bytes that are wrong.
func mostly8(b []byte) bool {
	good, bad := 0, 0
	for len(b) > 0 {
		if b[0] < utf8.RuneSelf {
			b = b[1:]
			continue
		}
		q, n := utf8.DecodeRune(b)
		if q == utf8.RuneError && n == 1 {
			bad++
		} else {
			good++
		}
		b = b[n:]
	}
	return good > bad
}

var cp1252 = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

func from16(b []byte, f Format) (string, Format) {
	if len(b)%2 == 1 {
		f.tail = string(b[len(b)-1:])
		b = b[:len(b)-1]
	}
	unit := func(i int) uint16 {
		if f.Encoding == UTF16BE {
			return uint16(b[i])<<8 | uint16(b[i+1])
		}
		return uint16(b[i+1])<<8 | uint16(b[i])
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i += 2 {
		q := rune(unit(i))
		if utf16.IsSurrogate(q) {
			if i+3 < len(b) {
				if two := utf16.DecodeRune(q, rune(unit(i+2))); two != utf8.RuneError {
					out = utf8.AppendRune(out, two)
					i += 2
					continue
				}
			}
			// Half a pair: the three bytes that UTF-8 would have for it. Go
			// takes them for errors, and write16 for what they are.
			out = append(out, 0xe0|byte(q>>12), 0x80|byte(q>>6)&0x3f, 0x80|byte(q)&0x3f)
			continue
		}
		out = utf8.AppendRune(out, q)
	}
	return string(out), f
}

// LetterError is a letter that a file's encoding does not have.
type LetterError struct {
	Letter   rune
	At       int // its place in the text
	Encoding Encoding
}

func (e *LetterError) Error() string {
	return fmt.Sprintf("%s has no %q", e.Encoding, e.Letter)
}

// Encode is the bytes of a file with this text. The error is a *LetterError.
func (f Format) Encode(t Text) ([]byte, error) {
	size := t.Len() + 3
	if f.Encoding == UTF16LE || f.Encoding == UTF16BE {
		size *= 2
	}
	out := make([]byte, 0, size)
	if f.Encoding == UTF8 {
		if f.BOM {
			out = append(out, bom8...)
		}
		for s := range t.Chunks(0, t.Len()) {
			out = append(out, s...)
		}
		return out, nil
	}
	put := func(q uint16) {
		if f.Encoding == UTF16BE {
			out = append(out, byte(q>>8), byte(q))
		} else {
			out = append(out, byte(q), byte(q>>8))
		}
	}
	if f.BOM && f.Encoding != Windows1252 {
		put(0xfeff)
	}
	s := t.String()
	for i := 0; i < len(s); {
		q, n := rune(s[i]), 1
		if q >= utf8.RuneSelf {
			q, n = utf8.DecodeRuneInString(s[i:])
		}
		switch {
		case f.Encoding == Windows1252:
			c, ok := to1252(q)
			if !ok {
				return nil, &LetterError{q, i, f.Encoding}
			}
			out = append(out, c)
		case q == utf8.RuneError && n == 1 && i+2 < len(s) && s[i] == 0xed && s[i+1] >= 0xa0 && s[i+1] < 0xc0 && s[i+2]&0xc0 == 0x80:
			put(0xd000 | uint16(s[i+1]&0x3f)<<6 | uint16(s[i+2]&0x3f))
			n = 3
		case q >= 0x10000:
			a, b := utf16.EncodeRune(q)
			put(uint16(a))
			put(uint16(b))
		default:
			put(uint16(q))
		}
		i += n
	}
	return append(out, f.tail...), nil
}

func to1252(q rune) (byte, bool) {
	if q < 0x80 || q >= 0xa0 && q < 0x100 {
		return byte(q), true
	}
	for i, r := range cp1252 {
		if r == q {
			return byte(0x80 + i), true
		}
	}
	return 0, false
}

// Break is the line end to use for a new line at a place: that of the line
// it is in, or of the one before, or "\n" in a text of one line.
func (t Text) Break(at int) string {
	line := t.LineOf(at)
	if line == t.Lines()-1 {
		line--
	}
	if line >= 0 && t.At(t.LineStart(line+1)-2) == '\r' {
		return "\r\n"
	}
	return "\n"
}

// Breaks counts the two kinds of line ends. It reads the whole text.
func (t Text) Breaks() (lf, crlf int) {
	last := byte(0)
	for s := range t.Chunks(0, t.Len()) {
		if last == '\r' && s[0] == '\n' {
			crlf++
		}
		crlf += strings.Count(s, "\r\n")
		last = s[len(s)-1]
	}
	return t.Lines() - 1 - crlf, crlf
}

// WithBreak is s with br for every line end in it.
func WithBreak(s, br string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if br != "\n" {
		s = strings.ReplaceAll(s, "\n", br)
	}
	return s
}
