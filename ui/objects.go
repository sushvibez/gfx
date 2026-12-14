package ui

import "strings"

// Object names are an author's stable identity for an element, QML's
// objectName: tests and replays find "the summary line" or "each row" by
// name instead of by position or text. A name changes neither layout,
// paint nor the accessibility tree.

// ObjectName names the box (QML objectName).
func (d *DivEl) ObjectName(name string) *DivEl { d.objName = name; return d }

// ObjectName names the text (QML objectName).
func (t *TextEl) ObjectName(name string) *TextEl { t.objName = name; return t }

// SetObjectName names e if it is a box or a text and reports whether it
// could.
func SetObjectName(e Element, name string) bool {
	switch v := e.(type) {
	case *DivEl:
		v.objName = name
	case *TextEl:
		v.objName = name
	case *Paragraph:
		v.objName = name
	default:
		return false
	}
	return true
}

func objectNameOf(e Element) string {
	switch v := e.(type) {
	case *DivEl:
		return v.objName
	case *TextEl:
		return v.objName
	case *Paragraph:
		return v.objName
	}
	return ""
}

// objectText is what a named element shows: a text's own string, a
// paragraph's, a box made only of text lines (a multi-line Text) its
// lines one to a line, else the text under it joined by spaces.
func objectText(e Element) string {
	switch v := e.(type) {
	case *TextEl:
		return strings.TrimSpace(v.s)
	case *Paragraph:
		return strings.TrimSpace(v.text)
	case *DivEl:
		if !v.row && len(v.children) > 1 {
			var lines []string
			for _, c := range v.children {
				t, ok := c.(*TextEl)
				if !ok {
					return textUnder(e)
				}
				lines = append(lines, strings.TrimSpace(t.s))
			}
			return strings.Join(lines, "\n")
		}
	}
	return textUnder(e)
}

// Object is a named element as the last laid-out frame left it.
type Object struct {
	Name    string
	Text    string // the text it shows (joined, for a box)
	Value   string // its accessible value (a slider's, a field's), if any
	Bounds  Rect
	Visible bool // some of it is inside the window and every clipping box around it
	Focused bool // it or an element inside it holds keyboard focus
	// HasFocus: the element itself holds keyboard focus.
	HasFocus bool
	// Access is its accessibility description, with the name resolved the
	// way the access tree resolves it (a button named by its text).
	Access *Access
}

// Objects lists the named elements of the last laid-out frame in tree
// order. Several elements can share a name (a delegate's rows): each is
// listed.
func (u *UI) Objects() []Object {
	if u.root == nil {
		return nil
	}
	focused := focusOwner(u.focusedEl())
	var out []Object
	var walk func(e Element, clip Rect)
	walk = func(e Element, clip Rect) {
		if e == nil {
			return
		}
		b := e.bounds()
		if name := objectNameOf(e); name != "" {
			o := Object{Name: name, Bounds: b, Visible: overlaps(b, clip), Focused: contains(e, focused), HasFocus: e == focused}
			o.Text = objectText(e)
			if a, ok := accessOf(e); ok {
				if a.Name == "" && nameFromContent(a.Role) {
					a.Name = textUnder(e)
				}
				o.Value = a.Value
				o.Access = &a
			}
			out = append(out, o)
		}
		switch v := e.(type) {
		case *DivEl:
			if v.clip {
				clip = intersectRect(clip, b)
			}
		case *ScrollEl, *ListEl:
			// A scroll view or list shows its viewport only (a list builds
			// an overscan row past it, clipped away when painted).
			clip = intersectRect(clip, b)
		}
		for _, c := range Children(e) {
			walk(c, clip)
		}
	}
	walk(u.root, Rect{0, 0, u.lastW, u.lastH})
	return out
}

// contains reports whether target is e or inside it.
func contains(e, target Element) bool {
	if target == nil {
		return false
	}
	if e == target {
		return true
	}
	for _, c := range Children(e) {
		if contains(c, target) {
			return true
		}
	}
	return false
}

// overlaps reports whether element rect a shows inside clip b. An
// element with no area (text measured without a font) shows when its
// origin does.
func overlaps(a, b Rect) bool {
	if b.W <= 0 || b.H <= 0 {
		return false
	}
	if a.W <= 0 || a.H <= 0 {
		return a.X >= b.X && a.X < b.X+b.W && a.Y >= b.Y && a.Y < b.Y+b.H
	}
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}
