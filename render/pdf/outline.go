package pdf

// The list of chapters that a file brings along, called its outline.

import (
	"context"
	"strings"
	"unicode"
)

// Chapter is an entry of the outline, and the place that it names.
type Chapter struct {
	Title string // in one line
	Level int    // 0 for the outermost
	Page  int
	Y     float32 // the height there, from the top of that page
}

const (
	maxChapters  = 5000
	maxLevels    = 32
	maxChapterLn = 300 // letters of a title
)

// Outline lists the chapters in the order of the file. Entries without a place in
// the file are left out, but for those with chapters below them, which have the
// place of the first. A file without an outline has none, and of a damaged one there
// is what can be read.
func (d *Document) Outline(ctx context.Context) (out []Chapter, err error) {
	defer caught(&err)
	d.begin(ctx)
	root, _ := d.Resolve(d.trailer["Root"]).(Dict)
	top, _ := d.Resolve(root["Outlines"]).(Dict)
	seen := map[int]bool{}
	// Each entry names the next one and its first below it.
	var walk func(o Object, level int)
	walk = func(o Object, level int) {
		for o != nil && len(out) < maxChapters && d.spend(200) {
			if ref, ok := o.(Ref); ok {
				if seen[ref.Num] { // it goes round
					return
				}
				seen[ref.Num] = true
			}
			n, _ := d.Resolve(o).(Dict)
			if n == nil {
				return
			}
			c := Chapter{Level: level, Page: -1}
			title, _ := d.Resolve(n["Title"]).(String)
			c.Title = inLine(decodeTextString(title), maxChapterLn)
			if n["Dest"] != nil {
				c.Page, c.Y = d.dest(n["Dest"])
			} else if act, _ := d.Resolve(n["A"]).(Dict); act != nil {
				if kind, _ := d.Resolve(act["S"]).(Name); kind == "GoTo" {
					c.Page, c.Y = d.dest(act["D"])
				}
			}
			at := len(out)
			if c.Title != "" {
				out = append(out, c)
			}
			if level < maxLevels {
				below := level
				if c.Title != "" {
					below++
				}
				walk(n["First"], below)
			}
			if c.Title != "" && c.Page < 0 {
				if len(out) == at+1 { // nowhere to go
					out = out[:at]
				} else {
					out[at].Page, out[at].Y = out[at+1].Page, out[at+1].Y
				}
			}
			o = n["Next"]
		}
	}
	walk(top["First"], 0)
	if d.stopped() {
		return nil, ctx.Err()
	}
	return out, nil
}

// inLine is a text without breaks and signs that do not show, and not longer
// than most letters.
func inLine(s string, most int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) { // turns the direction, for one
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}
