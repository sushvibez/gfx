package pdf

// Content-stream scanning: a content stream is postfix — operands then an
// operator — so the scanner collects operands until it reads a keyword.

import "strconv"

// op is one operator with the operands that preceded it.
type op struct {
	name string
	args []Object
	// inline is an inline image's dictionary and data (the BI…ID…EI
	// sequence, which is not an ordinary operator).
	inline *Stream
}

// maxOps is how many operators scanContent returns.
const maxOps = 1 << 19

// scanContent splits a content stream into operators.
func scanContent(b []byte, doc *Document) []op {
	s := newScanner(b, doc)
	var ops []op
	for len(ops) < maxOps {
		o, ok := s.next()
		if !ok {
			break
		}
		ops = append(ops, o)
	}
	return ops
}

// scanner reads a content stream one operator at a time.
type scanner struct {
	l   *lexer
	doc *Document
}

func newScanner(b []byte, doc *Document) *scanner {
	return &scanner{l: &lexer{b: b, doc: doc}, doc: doc}
}

// next is the next operator, false at the end of the stream or of what may
// be spent on it.
func (s *scanner) next() (op, bool) {
	l, b, doc := s.l, s.l.b, s.doc
	var args []Object
	for {
		l.skipSpace()
		if l.pos >= len(b) || !doc.spend(8) {
			return op{}, false
		}
		c := b[l.pos]
		// An operand: anything that starts a PDF object.
		if c == '/' || c == '(' || c == '[' || c == '<' || c == '+' || c == '-' || c == '.' ||
			(c >= '0' && c <= '9') {
			o, err := l.object()
			if err != nil {
				l.pos++ // skip the offending byte rather than stopping the page
				doc.harm()
				continue
			}
			args = append(args, o)
			continue
		}
		if c == ']' || c == ')' || c == '>' || c == '}' || c == '{' {
			l.pos++ // stray delimiter
			doc.harm()
			continue
		}
		t := l.token()
		switch t {
		case "":
			return op{}, false
		case "true":
			args = append(args, true)
			continue
		case "false":
			args = append(args, false)
			continue
		case "null":
			args = append(args, nil)
			continue
		case "BI":
			if s := scanInlineImage(l, doc); s != nil {
				return op{name: "INLINE_IMAGE", inline: s}, true
			}
			doc.harm()
			args = args[:0]
			continue
		}
		return op{name: t, args: args}, true
	}
}

// scanInlineImage reads BI <dict entries> ID <data> EI.
func scanInlineImage(l *lexer, doc *Document) *Stream {
	d := Dict{}
	for {
		l.skipSpace()
		if l.pos >= len(l.b) {
			return nil
		}
		if l.b[l.pos] == '/' {
			l.pos++
			key := l.name()
			val, err := l.object()
			if err != nil {
				return nil
			}
			d[expandInlineKey(key)] = val
			continue
		}
		if l.peekToken() == "ID" {
			l.token()
			break
		}
		if l.token() == "" {
			return nil
		}
	}
	// Exactly one whitespace byte separates ID from the data.
	if l.pos < len(l.b) && isWhite(l.b[l.pos]) {
		l.pos++
	}
	start := l.pos
	// The data ends at "EI" delimited by whitespace — the only reliable
	// marker, since an inline image carries no length.
	// That can be in the samples too, but where they end is known if they are
	// not packed.
	for i := start + rawInline(d, doc); i+1 < len(l.b); i++ {
		if l.b[i] == 'E' && l.b[i+1] == 'I' &&
			(i == 0 || isWhite(l.b[i-1])) &&
			(i+2 >= len(l.b) || isWhite(l.b[i+2]) || isDelim(l.b[i+2])) {
			data := l.b[start:i]
			if i > start && isWhite(l.b[i-1]) {
				data = l.b[start : i-1]
			}
			l.pos = i + 2
			return &Stream{Dict: d, Raw: data, doc: doc}
		}
	}
	l.pos = len(l.b)
	return nil
}

// rawInline is how many bytes of samples an inline image has at least.
func rawInline(d Dict, doc *Document) int {
	w, h, bits := intOr(doc, d["Width"], 0), intOr(doc, d["Height"], 0), intOr(doc, d["BitsPerComponent"], 8)
	if d["Filter"] != nil || w <= 0 || h <= 0 || w > maxSide || h > maxSide || bits < 1 || bits > 16 {
		return 0
	}
	n := 1
	if mask, _ := d["ImageMask"].(bool); mask {
		bits = 1
	} else {
		switch cs, _ := d["ColorSpace"].(Name); cs {
		case "RGB", "DeviceRGB":
			n = 3
		case "CMYK", "DeviceCMYK":
			n = 4
		}
	}
	return (w*n*bits + 7) / 8 * h
}

// expandInlineKey maps an inline image's abbreviated keys to the names the
// image code reads.
func expandInlineKey(k Name) Name {
	switch k {
	case "W":
		return "Width"
	case "H":
		return "Height"
	case "BPC":
		return "BitsPerComponent"
	case "CS":
		return "ColorSpace"
	case "F":
		return "Filter"
	case "D":
		return "Decode"
	case "DP":
		return "DecodeParms"
	case "IM":
		return "ImageMask"
	case "I":
		return "Interpolate"
	}
	return k
}

// numArgs reads an operator's operands as floats, padding with zeros so a
// malformed stream cannot index out of range.
func numArgs(o op, n int) []float32 {
	out := make([]float32, n)
	// Take the LAST n operands: a stream with a stray extra operand still
	// means what it says.
	base := len(o.args) - n
	for i := 0; i < n; i++ {
		j := base + i
		if j < 0 || j >= len(o.args) {
			continue
		}
		if v, ok := numOf(o.args[j]); ok {
			out[i] = float32(v)
		}
	}
	return out
}

// nameArg reads the operand at i as a name.
func nameArg(o op, i int) Name {
	if i < 0 || i >= len(o.args) {
		return ""
	}
	n, _ := o.args[i].(Name)
	return n
}

// itoa is strconv.Itoa, for keys built while drawing.
func itoa(v int) string { return strconv.Itoa(v) }
