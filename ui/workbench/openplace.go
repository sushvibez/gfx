package workbench

import (
	"fmt"
	"path/filepath"

	"github.com/sushvibez/gfx/core/place"
)

// OpenPlace shows a place that a program has written. Its file is looked for
// in the folders, then in the project's, then among the project's files: if
// several have the name, the user chooses.
func (s *Workbench) OpenPlace(p place.Place, dirs ...string) {
	project := s.project
	if cloudSynced(p.Path, cloudRoots()) && s.relative(p.Path) == "" {
		s.OpenAt(p.Path, p.Line, p.Column) // the user's own click; it is not looked for before
		return
	}
	s.background(func() func() {
		at, err := p.In(append(dirs, project)...)
		return func() {
			if s.project != project {
				return
			}
			if err == nil {
				s.OpenAt(at, p.Line, p.Column)
				return
			}
			s.openAmong(p)
		}
	})
}

func (s *Workbench) openAmong(p place.Place) {
	none := func() { s.Say("There is no file " + oneLine(p.Path, 80) + " here.") }
	if s.project == "" || filepath.IsAbs(filepath.FromSlash(p.Path)) {
		none()
		return
	}
	s.needNames()
	names, _, err := s.names.list.Files()
	if err != nil || names == nil {
		if err == nil { // the list is still being made: the user can look on
			s.askFile(p)
			return
		}
		none()
		return
	}
	switch list := p.Among(names.Paths()); len(list) {
	case 0:
		none()
	case 1:
		s.OpenAt(filepath.Join(s.project, filepath.FromSlash(list[0])), p.Line, p.Column)
	default:
		s.askFile(p)
	}
}

// askFile is "Go to file" with the place typed.
func (s *Workbench) askFile(p place.Place) {
	s.openGoToFile()
	text := fmt.Sprintf("%s:%d", filepath.ToSlash(p.Path), p.Line)
	if p.Column > 0 {
		text += fmt.Sprintf(":%d", p.Column)
	}
	s.palette.input.SetText(text)
	s.filterPalette()
}
