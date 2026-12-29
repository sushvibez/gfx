package workbench

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// goneRest is how long a file has to be away before its tab closes. Many
// programs save by deleting and renaming, and Git takes files away and puts
// them back.
var goneRest = 2 * time.Second

// goneFiles is what the workbench knows of tabs whose files are away.
type goneFiles struct {
	since    map[string]time.Time // by pane
	kept     map[string]bool      // the user has been told that it stays
	checking bool
	again    bool // asked for while checking
	timer    *time.Timer
	turn     int // of the project
}

func (g *goneFiles) stop() {
	if g.timer != nil {
		g.timer.Stop()
	}
	*g = goneFiles{turn: g.turn + 1}
}

// filePath is the file that a pane of FileID with this argument shows.
func filePath(project, arg string) string {
	p := filepath.FromSlash(arg)
	if !filepath.IsAbs(p) {
		p = filepath.Join(project, p)
	}
	return p
}

// fileOf is the file that a pane shows, "" for none. A tab that has not been
// looked at has no pane yet, and is known by its id.
func (s *Workbench) fileOf(id string) string {
	if h := s.panes[id]; h != nil && h.pane != nil {
		if f, ok := h.pane.(Filer); ok {
			return f.File()
		}
		return ""
	}
	if kind, arg := kindOf(id); kind == FileID && arg != "" {
		return filePath(s.project, arg)
	}
	return ""
}

// openFiles are the files that tabs and docked panes show, by pane.
func (s *Workbench) openFiles() map[string]string {
	out := map[string]string{}
	for _, id := range slices.Concat(s.TabIDs(), slices.Collect(maps.Keys(s.panes))) {
		if p := s.fileOf(id); p != "" {
			out[id] = p
		}
	}
	return out
}

// within reports whether path is dir or below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

// isGone reports whether a file has been taken away. Where the project's
// folder is away as well, or the folder of a file elsewhere, it is rather
// that a drive or a network is not there.
func isGone(project, path string) bool {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	place := filepath.Dir(path)
	if project != "" && within(project, path) {
		place = project
	}
	st, err := os.Stat(place)
	return err == nil && st.IsDir()
}

// checkGone looks whether the files in tabs are still there. The tab of one
// that stays away closes.
func (s *Workbench) checkGone() {
	g := &s.gone
	if s.hidden || s.project == "" { // enter looks again
		g.stop()
		return
	}
	if g.checking {
		g.again = true
		return
	}
	open := s.openFiles()
	if len(open) == 0 {
		return
	}
	g.checking = true
	project, turn := s.project, g.turn
	s.background(func() func() {
		away := map[string]bool{}
		for id, p := range open {
			if isGone(project, p) {
				away[id] = true
			}
		}
		return func() {
			if g.turn == turn {
				s.foundGone(open, away)
			}
		}
	})
}

func (s *Workbench) foundGone(open map[string]string, away map[string]bool) {
	g := &s.gone
	g.checking = false
	now := time.Now()
	if g.since == nil {
		g.since, g.kept = map[string]time.Time{}, map[string]bool{}
	}
	for id := range g.since {
		if !away[id] {
			delete(g.since, id)
			delete(g.kept, id)
			if h := s.panes[id]; h != nil && open[id] == s.fileOf(id) { // it is back
				if f, ok := h.pane.(*filePane); ok && (f.err != "" || f.gone) {
					f.load()
				}
			}
		}
	}
	var over []string
	wait := false
	for id := range away {
		switch t, ok := g.since[id]; {
		case s.fileOf(id) != open[id]: // it shows another by now
		case !ok:
			g.since[id], wait = now, true
		case now.Sub(t) >= goneRest:
			over = append(over, id)
		default:
			wait = true
		}
	}
	if text := goneText(s.closeGone(over)); text != "" {
		s.Say(text)
	}
	switch {
	case g.again:
		g.again = false
		s.checkGone()
	case wait:
		if g.timer != nil {
			g.timer.Stop()
		}
		g.timer = time.AfterFunc(goneRest, func() { s.Post(s.checkGone) })
	}
}

// closeGone closes panes whose files are gone, without a question, and names
// the files. One with unsaved or running work stays, and is named once.
func (s *Workbench) closeGone(ids []string) (closed, stay []string) {
	slices.Sort(ids)
	for _, id := range ids {
		if s.fixed(id) {
			continue
		}
		name := filepath.Base(s.fileOf(id))
		if keep, _ := s.keepers(id); len(keep) > 0 || s.busy(id) != "" {
			if s.gone.kept[id] {
				continue
			}
			if s.gone.kept == nil {
				s.gone.since, s.gone.kept = map[string]time.Time{}, map[string]bool{}
			}
			s.gone.kept[id] = true
			if _, ok := s.gone.since[id]; !ok {
				s.gone.since[id] = time.Now()
			}
			stay = append(stay, name)
			continue
		}
		if h := s.panes[id]; h != nil && h.pane != nil {
			if f, ok := h.pane.(Filer); ok {
				f.FileGone()
			}
		}
		s.layout.CloseTab(id)
		s.layout.Hide(id)
		if err := s.closePane(id); err != nil {
			s.Say(err.Error())
		}
		delete(s.gone.since, id)
		closed = append(closed, name)
	}
	if len(closed) > 0 {
		s.layoutChanged()
		s.focusShown()
	}
	return closed, stay
}

func goneText(closed, stay []string) string {
	var out []string
	switch len(closed) {
	case 0:
	case 1:
		out = append(out, closed[0]+" is gone, so its tab was closed.")
	default:
		out = append(out, count(len(closed), "file")+" are gone, so their tabs were closed.")
	}
	for _, name := range stay {
		out = append(out, name+" is gone, but its tab has work that is not saved and stays open.")
	}
	return strings.Join(out, " ")
}

// dropGone takes the tabs of the project's files that are gone out of a
// layout from an earlier run.
func (s *Workbench) dropGone() {
	for _, id := range s.TabIDs() {
		if p := s.fileOf(id); p != "" && within(s.project, p) && isGone(s.project, p) {
			s.layout.CloseTab(id)
		}
	}
}
