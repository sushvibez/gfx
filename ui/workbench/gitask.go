package workbench

import (
	"slices"
	"strings"
	"unicode"

	"github.com/sushvibez/gfx/ui/git"
)

// A folder whose own Git settings start programs is asked about once, before
// Git has any say there (git.ProgramsError has the reasons). The answer is for
// these programs in this folder: with others it is asked again.

// gitAnswer is an answer in git-programs.json.
type gitAnswer struct {
	Folder   string        `json:"folder"`
	Programs []git.Program `json:"programs"`
	Allowed  bool          `json:"allowed"`
}

const gitAnswers = "git-programs.json"

func (c config) gitAnswer(dir string) (gitAnswer, bool) {
	var list []gitAnswer
	if c.read(gitAnswers, &list) != nil {
		return gitAnswer{}, false
	}
	for _, a := range list {
		if SamePath(a.Folder, dir) {
			return a, true
		}
	}
	return gitAnswer{}, false
}

func (c config) keepGitAnswer(a gitAnswer) error {
	var list []gitAnswer
	if err := c.read(gitAnswers, &list); err != nil {
		return err
	}
	list = slices.DeleteFunc(list, func(x gitAnswer) bool { return SamePath(x.Folder, a.Folder) })
	return c.write(gitAnswers, append(list, a))
}

// moveGitAnswers has the answers follow a folder that has moved. An answer that
// is there for the new path was for another folder, which is gone.
func (c config) moveGitAnswers(from, to string) error {
	var list, moved, rest []gitAnswer
	if err := c.read(gitAnswers, &list); err != nil {
		return err
	}
	for _, a := range list {
		now, ok := Moved(a.Folder, from, to)
		if !ok {
			rest = append(rest, a)
			continue
		}
		a.Folder = now
		moved = append(moved, a)
		if a.Allowed {
			git.Allow(now, a.Programs)
		}
	}
	if len(moved) == 0 {
		return nil
	}
	rest = slices.DeleteFunc(rest, func(a gitAnswer) bool {
		return slices.ContainsFunc(moved, func(b gitAnswer) bool { return SamePath(a.Folder, b.Folder) })
	})
	return c.write(gitAnswers, append(rest, moved...))
}

// allowGit tells the git package what the user has allowed in a folder. Any
// goroutine may call it.
func (s *Workbench) allowGit(dir string) {
	if a, ok := s.cfg.gitAnswer(dir); ok && a.Allowed {
		git.Allow(dir, a.Programs)
	}
}

// gitQuestion is one about the programs of the repository in a folder.
type gitQuestion struct {
	dir      string
	programs []git.Program
}

// askGit has the user asked about the programs, when nothing else is being
// asked. Without again it is asked once only.
func (s *Workbench) askGit(dir string, programs []git.Program, again bool) {
	if !again {
		if slices.Equal(programs, s.gitAsked[pathKey(dir)]) {
			return
		}
		if a, ok := s.cfg.gitAnswer(dir); ok && slices.Equal(a.Programs, programs) {
			return // "Don't use Git here"
		}
	}
	s.gitAsk = &gitQuestion{dir, programs}
	s.Redraw()
}

// askGitNow puts the question that waits.
func (s *Workbench) askGitNow() {
	if s.gitAsk == nil || s.popup() || s.hidden {
		return
	}
	project, dir, programs := s.project, s.gitAsk.dir, s.gitAsk.programs
	s.gitAsk = nil
	if s.gitAsked == nil {
		s.gitAsked = map[string][]git.Program{}
	}
	s.gitAsked[pathKey(dir)] = programs
	answer := func(yes bool) func() {
		return func() {
			if err := s.cfg.keepGitAnswer(gitAnswer{dir, programs, yes}); err != nil {
				s.Say("The answer could not be saved: " + err.Error())
			}
			if yes {
				git.Allow(dir, programs)
			} else {
				git.Allow(dir, nil)
			}
			if s.project == project {
				s.refreshRepo(dir)
			}
		}
	}
	text := "The Git settings in " + s.thisFolder(dir) + " name programs of their own. Git would start them to see what has changed:\n" + programList(programs)
	text += "Git LFS is set up like this in some folders. If the folder was copied or downloaded and you don't know these programs, don't let them run. " +
		"Without them there are no Git marks and no Git window for it."
	s.Choose("May Git start programs of "+s.thisFolder(dir)+"?", text, Choice{Label: "Don't use Git here", Run: answer(false)}, Choice{Label: "Let them run", Run: answer(true)})
}

// oneLine is a text of somebody else's as it can be shown in a line.
func oneLine(s string, most int) string {
	s = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, "?"), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}), " ")
	if r := []rune(s); len(r) > most {
		s = string(r[:most]) + "..."
	}
	return s
}
