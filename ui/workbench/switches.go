package workbench

const switchesFile = "switches.json"

// Switch is how the user has left something that a pane or viewer turns on and
// off, such as "model.grid"; normal is how it is until then. It is the same for
// every project.
func (s *Workbench) Switch(name string, normal bool) bool {
	if on, ok := s.switches[name]; ok {
		return on
	}
	return normal
}

// SetSwitch turns it on or off, and saves that.
func (s *Workbench) SetSwitch(name string, on bool) {
	s.eachTheme(func(wb *Workbench) {
		if wb.switches == nil {
			wb.switches = map[string]bool{}
		}
		wb.switches[name] = on
	})
	if err := s.cfg.write(switchesFile, s.switches); err != nil {
		s.Say("Could not save the settings: " + err.Error())
	}
	s.Redraw()
}
