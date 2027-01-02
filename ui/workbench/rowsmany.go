package workbench

import "github.com/sushvibez/gfx/app"

// Several rows of a list at once, where RowList.several allows it. Selected is
// the one that was chosen last; picks has all of them, and it among them. As
// soon as Selected is another row, picks counts for nothing: so whoever sets
// it goes back to one.

// isMany reports that more than one row is chosen.
func (l *RowList) isMany() bool { return len(l.picks) > 1 && l.picks[l.Selected] }

func (l *RowList) chosen(r *Row) bool {
	return l.Selected != nil && r.Key == l.Selected || l.isMany() && l.picks[r.Key]
}

// one chooses a row by itself.
func (l *RowList) one(key any) { l.Selected, l.anchor, l.picks = key, key, nil }

// tidy forgets the rows that do not show any more, for nothing is done to what
// is not seen.
func (l *RowList) tidy() {
	if l.picks == nil {
		return
	}
	if !l.isMany() {
		l.picks = nil
		return
	}
	left := make(map[any]bool, len(l.picks))
	for i := range l.rows {
		if k := l.rows[i].Key; l.picks[k] {
			left[k] = true
		}
	}
	l.picks = left
}

// all are the rows that are chosen, as they stand.
func (l *RowList) all() (out []int) {
	for i := range l.rows {
		if !l.rows[i].Heading && l.chosen(&l.rows[i]) {
			out = append(out, i)
		}
	}
	return out
}

func (l *RowList) indexOf(key any) int {
	for i := range l.rows {
		if key != nil && l.rows[i].Key == key {
			return i
		}
	}
	return -1
}

// click chooses a row; with Ctrl it goes to those that are chosen or away from
// them, with Shift all from the last click to this one are.
func (l *RowList) click(r *Row, ctrl, shift bool) {
	switch {
	case l.several == nil || !ctrl && !shift || !l.several(r):
		l.one(r.Key)
	case shift:
		if !l.isMany() { // Selected may have been set since the last click
			l.anchor = l.Selected
		}
		l.reach(r.Key)
	default:
		l.toggle(r.Key)
	}
}

func (l *RowList) toggle(key any) {
	now := map[any]bool{}
	for _, i := range l.all() {
		if l.several(&l.rows[i]) {
			now[l.rows[i].Key] = true
		}
	}
	if !now[key] {
		now[key] = true
		l.Selected, l.anchor, l.picks = key, key, now
		return
	}
	if len(now) == 1 {
		return
	}
	delete(now, key)
	l.picks, l.anchor = now, key
	if l.Selected == key { // the nearest of the others
		at := l.indexOf(key)
		for d := 1; d < len(l.rows); d++ {
			for _, i := range [2]int{at - d, at + d} {
				if i >= 0 && i < len(l.rows) && now[l.rows[i].Key] {
					l.Selected = l.rows[i].Key
					return
				}
			}
		}
	}
}

// reach chooses all from where Shift began to a row.
func (l *RowList) reach(key any) {
	from, to := l.indexOf(l.anchor), l.indexOf(key)
	if from < 0 {
		if from = l.index(); from < 0 {
			from = to
		}
		l.anchor = l.rows[from].Key
	}
	l.picks = map[any]bool{}
	for i := min(from, to); i <= max(from, to); i++ {
		if l.several(&l.rows[i]) {
			l.picks[l.rows[i].Key] = true
		}
	}
	l.Selected = key
}

// shiftKey is an arrow key with Shift. False: it is another key.
func (l *RowList) shiftKey(ev app.KeyEvent) bool {
	i, from, by := l.index(), 0, 1
	switch ev.Key {
	case app.KeyDown:
		from = i + 1
	case app.KeyUp:
		if from, by = i-1, -1; i < 0 {
			from = len(l.rows) - 1
		}
	case app.KeyHome: // the first that can be among them
	case app.KeyEnd:
		from, by = len(l.rows)-1, -1
	default:
		return false
	}
	if i >= 0 && (!l.isMany() || l.indexOf(l.anchor) < 0) {
		l.anchor = l.rows[i].Key
	}
	for ; from >= 0 && from < len(l.rows); from += by {
		if l.several(&l.rows[from]) {
			l.reach(l.rows[from].Key)
			l.show(from)
			break
		}
	}
	return true
}
