package workbench

import (
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/core/folder"
	"github.com/sushvibez/gfx/core/watch"
	"github.com/sushvibez/gfx/ui"
)

// "Go to file": the palette with the project's files in it, found by a few
// letters of their names.

// fileNames are the names of the project's files, from when they are first
// asked for until the project is no longer in front.
type fileNames struct {
	list   *folder.List
	recent []string // the files last opened, from the project's folder
}

const mostRecent = 30

// opened puts a file first among the recent ones.
func (s *Workbench) opened(path string) {
	if rel := s.relative(path); rel != "" {
		r := slices.DeleteFunc(s.names.recent, func(p string) bool { return p == rel })
		s.names.recent = slices.Insert(r, 0, rel)[:min(len(r)+1, mostRecent)]
	}
}

// needNames begins to list the project's files, or brings the list up to date
// where no notices do that.
func (s *Workbench) needNames() {
	n := &s.names
	if n.list == nil {
		var list *folder.List
		list = folder.NewList(s.project, folder.Options{}, func() {
			s.Post(func() {
				if s.names.list == list {
					s.filesListed()
				}
			})
		})
		n.list = list
	} else if s.watch.w == nil || runtime.GOOS != "windows" { // elsewhere not every folder is watched
		n.list.Refresh()
	}
}

func (s *Workbench) dropNames() {
	if s.names.list != nil {
		s.names.list.Close()
		s.names.list = nil
	}
}

// namesChanged passes on what the watcher has told.
func (s *Workbench) namesChanged(c watch.Change) {
	if s.runs != nil {
		s.runs.stale = true
	}
	if s.names.list != nil {
		s.names.list.Update(c)
	}
}

func (s *Workbench) filesListed() {
	if p := s.palette; p != nil && p.files {
		sel := p.sel
		s.filterPalette()
		p.sel = min(sel, max(len(p.hits)-1, 0))
		p.list.ScrollToRow(p.sel)
	}
}

func (s *Workbench) openGoToFile() {
	s.openPalette()
	s.palette.files = true
	s.needNames()
	s.filterPalette()
}

// fileHits are the files that fit what was typed.
func (s *Workbench) fileHits(query string) []paletteItem {
	names, _, err := s.names.list.Files()
	s.palette.empty = "No such file"
	switch {
	case err != nil:
		s.palette.empty = "The folder can't be read: " + reason(err)
		return nil
	case names == nil:
		s.palette.empty = "Reading the folder..."
		return nil
	}
	text, line, column := folder.ParseQuery(query)
	best, _ := names.Find(text, s.names.recent, 100)
	var out []paletteItem
	for _, b := range best {
		at := filepath.Join(s.project, filepath.FromSlash(b.Path))
		dir, name := path.Split(b.Path)
		var marks [][2]int
		for _, m := range b.Marks {
			if m[1] > len(dir) {
				marks = append(marks, [2]int{max(m[0]-len(dir), 0), m[1] - len(dir)})
			}
		}
		out = append(out, paletteItem{title: name, detail: strings.TrimSuffix(dir, "/"), icon: s.fileIcon(name), marks: marks, run: func() {
			if line > 0 {
				s.OpenAt(at, line, column)
			} else {
				s.OpenFile(at)
			}
		}})
	}
	return out
}

// marked is a text with some of its letters standing out.
func (s *Workbench) marked(text string, marks [][2]int) ui.Element {
	c := s.colors
	row := ui.Div().Row()
	at := 0
	for _, m := range marks {
		if m[0] < at || m[1] > len(text) || !utf8.ValidString(text[m[0]:m[1]]) {
			break
		}
		if m[0] > at {
			row.Children(s.text(text[at:m[0]], c.Text))
		}
		row.Children(s.text(text[m[0]:m[1]], c.Blue))
		at = m[1]
	}
	return row.Children(s.text(text[at:], c.Text))
}
