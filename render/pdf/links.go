package pdf

// The links of a page: where they are, and where they lead.

import (
	"bytes"
	"context"
	"strings"
)

// Link is an area of a page that leads to another place in the file, or to an
// address. Its corners are in points from the top left corner of the page as
// it is seen, y down.
type Link struct {
	X0, Y0, X1, Y1 float32
	URL            string  // as the file has it: not checked in any way
	Page           int     // that it leads to, if there is no URL
	Y              float32 // the height there, from the top of that page
}

const (
	maxLinks   = 5000 // of one page
	maxNameLen = 40   // name trees in each other
)

// Links are those of a page that lead to a place in the file or to an address.
// Others, to files and programs, are left out.
func (d *Document) Links(ctx context.Context, page int) (out []Link, err error) {
	defer caught(&err)
	pg := d.Page(page)
	if pg == nil {
		return nil, ErrDamaged
	}
	d.begin(ctx)
	notes, _ := d.Resolve(pg.dict["Annots"]).(Array)
	for _, o := range notes[:min(len(notes), maxLinks)] {
		if !d.spend(200) {
			break
		}
		n, _ := d.Resolve(o).(Dict)
		if kind, _ := d.Resolve(n["Subtype"]).(Name); kind != "Link" || intOr(d, n["F"], 0)&(2|32) != 0 { // hidden
			continue
		}
		box, _ := d.Resolve(n["Rect"]).(Array)
		if len(box) != 4 {
			continue
		}
		at := func(i int) float64 { return float64(floatOr(d, box[i], 0)) }
		a, b := pg.base(1).at(at(0), at(1)), pg.base(1).at(at(2), at(3))
		l := Link{X0: float32(min(a.x, b.x)), Y0: float32(min(a.y, b.y)), X1: float32(max(a.x, b.x)), Y1: float32(max(a.y, b.y)), Page: -1}
		if n["Dest"] != nil {
			l.Page, l.Y = d.dest(n["Dest"])
		} else if act, _ := d.Resolve(n["A"]).(Dict); act != nil {
			switch kind, _ := d.Resolve(act["S"]).(Name); kind {
			case "GoTo":
				l.Page, l.Y = d.dest(act["D"])
			case "URI":
				s, _ := d.Resolve(act["URI"]).(String)
				l.URL = strings.ToValidUTF8(string(s), Unknown)
			}
		}
		if l.Page >= 0 || l.URL != "" {
			out = append(out, l)
		}
	}
	if d.stopped() {
		return nil, ctx.Err()
	}
	return out, nil
}

// dest is the page that a destination names, -1 if there is none, and the
// height on it.
func (d *Document) dest(o Object) (page int, y float32) {
	o = d.Resolve(o)
	root, _ := d.Resolve(d.trailer["Root"]).(Dict)
	switch name := o.(type) {
	case Name:
		dests, _ := d.Resolve(root["Dests"]).(Dict)
		o = d.Resolve(dests[name])
	case String:
		names, _ := d.Resolve(root["Names"]).(Dict)
		o = d.Resolve(d.named(names["Dests"], name, 0))
	}
	if more, ok := o.(Dict); ok {
		o = d.Resolve(more["D"])
	}
	to, _ := o.(Array)
	if len(to) == 0 {
		return -1, 0
	}
	page = -1
	if ref, ok := to[0].(Ref); ok {
		if d.numbers == nil {
			d.numbers = map[int]int{}
			for i, p := range d.pages {
				if p.num > 0 {
					d.numbers[p.num] = i
				}
			}
		}
		if i, ok := d.numbers[ref.Num]; ok {
			page = i
		}
	} else if v, ok := numOf(to[0]); ok && v >= 0 && v < float64(len(d.pages)) {
		page = int(v)
	}
	pg := d.Page(page)
	if pg == nil || len(to) < 2 {
		return page, 0
	}
	// Left and top, where the kind has them, in the page's own units.
	x, top := pg.originX, pg.originY+pg.Height
	number := func(i int, was float32) float32 {
		if i < len(to) {
			return floatOr(d, to[i], was)
		}
		return was
	}
	switch kind, _ := d.Resolve(to[1]).(Name); kind {
	case "XYZ":
		x, top = number(2, x), number(3, top)
	case "FitH", "FitBH":
		top = number(2, top)
	case "FitR":
		x, top = number(2, x), number(5, top)
	default:
		return page, 0
	}
	_, h := pg.Size()
	return page, min(max(float32(pg.base(1).at(float64(x), float64(top)).y), 0), h)
}

// named looks a name up in a tree of names.
func (d *Document) named(o Object, name String, depth int) Object {
	node, _ := d.Resolve(o).(Dict)
	if node == nil || depth > maxNameLen || !d.spend(100) {
		return nil
	}
	if l, _ := d.Resolve(node["Limits"]).(Array); len(l) == 2 {
		low, _ := d.Resolve(l[0]).(String)
		high, _ := d.Resolve(l[1]).(String)
		if bytes.Compare(name, low) < 0 || bytes.Compare(name, high) > 0 {
			return nil
		}
	}
	names, _ := d.Resolve(node["Names"]).(Array)
	for i := 0; i+1 < len(names) && d.spend(20); i += 2 {
		if s, _ := d.Resolve(names[i]).(String); bytes.Equal(s, name) {
			return names[i+1]
		}
	}
	kids, _ := d.Resolve(node["Kids"]).(Array)
	for _, k := range kids {
		if hit := d.named(k, name, depth+1); hit != nil {
			return hit
		}
	}
	return nil
}
