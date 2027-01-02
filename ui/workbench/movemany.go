package workbench

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
)

// Several files and folders that are moved with one question. Each is a move
// of its own, one after the other, so that one that can't be moved does not
// keep the others. Workbench.copying is held from the first look to the report.

// moves is several moves.
type moves struct {
	s     *Workbench
	c     *copying // of the look, and then of the one that is moved
	how   moveHow
	began time.Time
	list  []*moving
	at    int // the next one

	done    []lastMove
	files   int // of done
	dirs    int
	failed  []string // lines: what, and why
	notes   []string
	stopped bool
}

// moveInto moves files and folders into a folder of the project.
func (s *Workbench) moveInto(to string, paths []string) {
	there := 0
	var list [][2]string
	for _, p := range paths {
		if SamePath(filepath.Dir(p), to) {
			there++
			continue
		}
		list = append(list, [2]string{p, filepath.Join(to, filepath.Base(p))})
	}
	switch {
	case len(list) == 0 && there == 1:
		s.Say(filepath.Base(paths[0]) + " is in this folder already.")
	case len(list) == 0:
		s.Say("They are in this folder already.")
	case len(list) == 1:
		s.move(list[0][0], list[0][1], moveTo)
	default:
		s.moveAll(list, moveTo, nil)
	}
}

// moveAll gives files and folders other paths: from and to. failed are lines
// about others that are known to stay.
func (s *Workbench) moveAll(list [][2]string, how moveHow, failed []string) {
	if s.copying != nil {
		s.Say(s.copying.already() + " already. Wait for that, or stop it first.")
		return
	}
	c := &copying{s: s, moves: true, began: time.Now(), ended: make(chan struct{})}
	b := &moves{s: s, c: c, how: how, failed: failed}
	for _, x := range list {
		c.to = filepath.Dir(x[1])
		b.list = append(b.list, &moving{c: c, s: s, of: b, project: s.project, from: x[0], to: x[1], how: how, number: 1})
	}
	s.copying = c
	s.background(func() func() {
		why := make([]string, len(b.list))
		names := map[string]bool{}
		for i, m := range b.list {
			if why[i] = m.look(); c.stop.Load() {
				break
			}
			if key := pathKey(m.to); why[i] == "" {
				if names[key] {
					why[i] = "Another one of the same name goes there too."
				}
				names[key] = true
			}
		}
		return func() {
			if s.copying != c {
				return // the project is closed
			}
			if c.stop.Load() {
				b.stopped = true
				b.report()
				return
			}
			var go_ []*moving
			for i, m := range b.list {
				if why[i] == "" {
					why[i] = m.inTheWay()
				}
				if why[i] == "" && m.clash != nil && how == moveBack {
					why[i] = "There is another one in its old place now."
				}
				if why[i] != "" {
					b.miss(m, why[i])
					continue
				}
				go_ = append(go_, m)
			}
			if b.list = go_; len(go_) == 0 {
				b.report()
				return
			}
			b.ask()
		}
	})
}

func (b *moves) miss(m *moving, why string) {
	b.failed = append(b.failed, filepath.Base(m.from)+": "+why)
}

// what is the files and folders that are to be moved.
func (b *moves) what() string {
	dirs := 0
	for _, m := range b.list {
		if m.st.IsDir() {
			dirs++
		}
	}
	if len(b.list) == 1 {
		return filepath.Base(b.list[0].from)
	}
	return counted(len(b.list)-dirs, dirs)
}

func (b *moves) cancelled() {
	if b.s.copying == b.c {
		b.s.copying = nil
	}
	b.s.Say("Nothing was moved.")
}

// ask is the one question, if there is something to ask.
func (b *moves) ask() {
	s := b.s
	var warn, names []string
	for _, m := range b.list {
		names = append(names, filepath.Base(m.from))
		if m.warn != "" {
			warn = append(warn, filepath.Base(m.from)+": "+m.warn)
		}
	}
	asks := b.how == moveTo && !s.set.MoveUnasked
	if !asks && len(warn)+len(b.failed) == 0 {
		b.clashes()
		return
	}
	s.whenFree(func() {
		title, yes := "Move "+b.what()+" to "+s.shortPath(filepath.Dir(b.list[0].to))+"?", "Move"
		text := strings.TrimPrefix(listNames(names), "\n")
		if b.how == moveBack {
			title, yes, text = "Undo the last move?", "Undo", b.what()+" "+map[bool]string{true: "goes", false: "go"}[len(b.list) == 1]+" back:\n"+text
		}
		if len(b.failed) > 0 {
			text += "\nNot moved:" + listNames(b.failed)
		}
		if len(warn) > 0 {
			text += "\n" + strings.Join(warn[:min(len(warn), mostNamed)], "\n")
		}
		never := &core.Property[bool]{}
		s.Ask(title, text, yes, func() {
			if never.Get() {
				s.SetAskMoves(false)
			}
			b.clashes()
		})
		s.dialog.undo = b.cancelled
		if asks {
			s.dialog.more = func(w float32) ui.Element {
				return s.switchRow(never, "Don't ask again", "The settings have it under "+filesPage+". The last move can be undone with Ctrl+Z.", w, func(bool) {})
			}
		}
	})
}

// clashes asks about each name that is there already, and then begins.
func (b *moves) clashes() {
	s := b.s
	i := slices.IndexFunc(b.list, func(m *moving) bool { return m.clash != nil && !m.asked })
	if i < 0 {
		b.list = slices.DeleteFunc(b.list, func(m *moving) bool { return m.do == skipNew })
		b.began = time.Now()
		b.next()
		return
	}
	m, more := b.list[i], 0
	for _, o := range b.list {
		if o != m && o.clash != nil && !o.asked {
			more++
		}
	}
	all := &core.Property[bool]{}
	answer := func(how copyHow) func() {
		return func() {
			m.do, m.asked = how, true
			for _, o := range b.list {
				if !all.Get() || o.clash == nil || o.asked {
					continue
				}
				o.do, o.asked = how, true
				if how == replaceOld {
					if _, unsaved := s.openBelow(o.clash.path); o.clash.never != "" || unsaved != "" {
						o.do = keepBoth
					}
				}
			}
			b.clashes()
		}
	}
	s.whenFree(func() {
		lines := m.clashText()
		others := []Choice{{Label: "Replace", Run: answer(replaceOld)}, {Label: "Skip", Run: answer(skipNew)}}
		if m.clash.never != "" {
			others = others[1:]
		}
		s.Choose(filepath.Base(m.to)+" is there already", strings.Join(lines, "\n"), Choice{Label: "Keep both", Run: answer(keepBoth)}, others...)
		s.dialog.undo = b.cancelled
		if more > 0 {
			same := fmt.Sprintf("Do the same for the other %d that are there already", more)
			if more == 1 {
				same = "Do the same for the other one that is there already"
			}
			s.dialog.more = func(w float32) ui.Element {
				return s.switchRow(all, same, "One that can't be replaced is kept, and the moved one gets a number.", w, func(bool) {})
			}
		}
	})
}

// next begins the next move, or reports when there is none.
func (b *moves) next() {
	s := b.s
	if s.copying != b.c {
		return // the project is closed
	}
	if b.stopped = b.stopped || b.c.stop.Load(); b.stopped || b.at == len(b.list) {
		b.report()
		return
	}
	m := b.list[b.at]
	b.at++
	b.c = &copying{s: s, to: filepath.Dir(m.to), moves: true, began: b.began, ended: make(chan struct{})}
	m.c, s.copying = b.c, b.c
	m.begin()
}

// over is told how a move ended: st is nil if it is not to be undone, and to
// is "" if nothing was moved. The next one comes after a frame.
func (b *moves) over(m *moving, to, why string, undo *lastMove) {
	name := filepath.Base(m.from)
	switch {
	case to == "":
		if m.replaced {
			why += " The one that was there is in the " + binName() + "."
		}
		b.miss(m, strings.ReplaceAll(why, "\n", " "))
	default:
		if m.st.IsDir() {
			b.dirs++
		} else {
			b.files++
		}
		if m.number > 1 {
			b.notes = append(b.notes, name+" is "+filepath.Base(to)+" there.")
		}
		if m.note != "" {
			b.notes = append(b.notes, name+": "+m.note)
		}
		x := lastMove{from: m.from, to: to}
		if undo != nil {
			x = *undo
		}
		b.done = append(b.done, x)
	}
	b.s.background(func() func() { return b.next })
}

func (b *moves) report() {
	s := b.s
	s.copying, s.writing = nil, nil
	text := "Nothing was moved."
	if n := len(b.done); n > 0 {
		what, in := counted(b.files, b.dirs), s.shortPath(filepath.Dir(b.done[0].to))
		if n == 1 {
			what = filepath.Base(b.done[0].to)
		}
		switch {
		case b.how != moveBack:
			text = "Moved " + what + " to " + in + "."
		case n == 1:
			text = what + " is back in " + in + "."
		default:
			text = what + " are back in their old places."
		}
		if b.how != moveBack && len(b.list) > 0 && slices.ContainsFunc(b.list, func(m *moving) bool { return m.replaced }) {
			text += " What was replaced is in the " + binName() + "."
		}
		s.pasted, s.lastMove = nil, nil
		if can := slices.DeleteFunc(slices.Clone(b.done), func(x lastMove) bool { return x.st == nil }); b.how != moveBack && len(can) > 0 {
			l := can[0]
			l.also = can[1:]
			s.lastMove = &l
		}
		if h := s.panes[FilesID]; h != nil {
			if f, ok := h.pane.(*files); ok {
				f.choose(b.done)
			}
		}
	}
	if b.stopped {
		text = "Stopped. " + text
	}
	s.Refresh()
	if len(b.failed)+len(b.notes) == 0 {
		s.Say(text)
		return
	}
	title := "Not everything was moved"
	switch {
	case len(b.done) == 0:
		title, text = "Nothing was moved", ""
	case len(b.failed) == 0:
		title = "Moved, but not all as you wanted"
	}
	s.whenFree(func() {
		s.Ask(title, strings.TrimSpace(text+listNames(append(b.failed, b.notes...))), "Close", func() {})
		s.dialog.single = true
	})
}

// choose has what was moved chosen at its new place.
func (f *files) choose(l []lastMove) {
	picks := map[any]bool{}
	for _, x := range l {
		picks[x.to] = true
	}
	last := l[len(l)-1].to
	f.Rows.Selected, f.Rows.anchor, f.Rows.picks = last, last, picks
}
