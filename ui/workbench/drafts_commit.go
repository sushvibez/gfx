package workbench

import (
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/core/drafts"
	"github.com/sushvibez/gfx/ui"
)

// The message of a commit has a copy too while it is written. After a crash
// it is in its field again without a question, for there is no file that it
// could differ from. When the window closes, commitsFile takes it over.

// commitDraftTool is what such a copy says for its Tool, and its Path is the
// repository.
const commitDraftTool = "git.commit"

// commitDraft is the copy of the message for one repository.
type commitDraft struct {
	workDraft
	dir     string
	message *ui.InputState
}

func (d *commitDraft) Title() string { return "the message of a commit" }

func (d *commitDraft) draftNow() draftNow {
	text := d.message.Text.Get()
	if strings.TrimSpace(text) == "" {
		return draftNow{}
	}
	now := draftNow{unsaved: true, what: "message"}
	if len(text) > draftLimit {
		now.none = tooLarge("This message", int64(draftLimit))
		return now
	}
	c := drafts.Copy{Tool: commitDraftTool, Path: d.dir, Time: time.Now(), Text: text}
	now.put = func(own *drafts.Session, key string, turn uint64) error { return own.Put(key, turn, c) }
	return now
}

// edited follows the message. An empty one is gone at once, also for the next
// start.
func (d *commitDraft) edited() {
	if strings.TrimSpace(d.message.Text.Get()) != "" {
		d.changed()
		return
	}
	d.keep(nil)
	d.s.saveCommits()
}

// draftCommit has the message of a repository followed by a copy.
func (s *Workbench) draftCommit(dir string, message *ui.InputState) {
	d := &commitDraft{dir: dir, message: message}
	d.s, d.of = s, d
	if s.drafts.commits == nil {
		s.drafts.commits = map[string]*commitDraft{}
	}
	s.drafts.commits[pathKey(dir)] = d
	message.OnEdit(func(string) { d.edited() })
}

// endCommitDrafts is for when the project closes: the copies go if the
// messages are kept for the next start, else they stay.
func (s *Workbench) endCommitDrafts() {
	kept := s.saveCommits()
	for _, d := range s.drafts.commits {
		if kept {
			d.drop()
		} else {
			d.end()
		}
	}
	s.drafts.commits = nil
}

// restoreCommits puts the messages that were left over into their fields. Of
// several for one repository, from several windows, the newest is above.
func (s *Workbench) restoreCommits(list []*foundText) {
	slices.SortStableFunc(list, func(a, b *foundText) int { return b.Time.Compare(a.Time) })
	of := map[string][]*foundText{}
	for _, x := range list {
		of[pathKey(x.Path)] = append(of[pathKey(x.Path)], x)
	}
	for key, l := range of {
		message := s.messageOf(l[0].Path)
		d := s.drafts.commits[key]
		var texts []string
		if d.kept || !d.since.IsZero() { // the user writes already
			texts = append(texts, strings.TrimSpace(message.Text.Get()))
		}
		for _, x := range l {
			if t := strings.TrimSpace(x.Text); !slices.Contains(texts, t) {
				texts = append(texts, t)
			}
		}
		message.SetText(strings.Join(texts, "\n\n"))
		s.Say("The message of the commit that you were writing is still there.")
		d.keep(func() { // not before it has its new copy
			s.background(func() func() {
				for _, x := range l {
					if x.Drop() != nil {
						x.Release()
					}
				}
				return nil
			})
		})
	}
}
