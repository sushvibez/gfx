package workbench

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// Something can be made from the notes: a task, a mail, an entry in a list. The
// text stays, and a line below the pad links to what was made, for as long as
// the text is in the pad.

// NoteAction is a button that makes something from the notes.
type NoteAction struct {
	Label, Icon string
	Hint        string // its tip
	// Run takes the selection, or everything, and changes nothing in the pad.
	// It calls made on the UI goroutine once there is something, which may be
	// much later or never.
	Run func(text string, made func(NoteLink))
}

// NoteLink leads to what was made from a text of the notes.
type NoteLink struct {
	Name string    `json:"name"` // short: "#12"
	Ref  string    `json:"ref"`  // the program's own, for NotesOptions.OpenLink
	Time time.Time `json:"time"`
	Text string    `json:"text"` // what it was made from; the pad fills these two in
}

// first is the line that tells the text from others.
func (l NoteLink) first() string {
	line, _, _ := strings.Cut(strings.TrimSpace(l.Text), "\n")
	return line
}

const (
	linksKept  = 200
	linksShown = 4 // more are scrolled to
	linkH      = 26
)

// stands says whether a text is still in the pad: one of its lines is, perhaps
// with more around it.
func stands(text, pad string) bool {
	have := map[string]bool{}
	for line := range strings.Lines(pad) {
		have[strings.TrimSpace(line)] = true
	}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if !strings.ContainsFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			continue
		}
		// A short one ("yes") is found inside of anything.
		if have[line] || len([]rune(line)) >= 8 && strings.Contains(pad, line) {
			return true
		}
	}
	return false
}

// linksOf are the links of a text, the latest first.
func (n *pad) linksOf(text string) (out []NoteLink) {
	for _, l := range slices.Backward(n.links) {
		if stands(l.Text, text) {
			out = append(out, l)
		}
	}
	return out
}

// act runs an action with the selection, or with everything.
func (n *pad) act(a NoteAction) {
	s := n.s
	n.notice, n.refused = "", ""
	defer s.Redraw()
	text, _, _ := n.chosen()
	if strings.TrimSpace(text) == "" {
		n.notice = "There is nothing written yet."
		n.state.RequestFocus()
		return
	}
	n.save()
	text = strings.Trim(text, "\n")
	run := func() {
		a.Run(text, func(l NoteLink) {
			l.Text, l.Time = text, time.Now()
			n.changeLinks(func(list []NoteLink) []NoteLink { return append(list, l) })
		})
	}
	was := n.linksOf(text)
	if len(was) == 0 {
		run()
		return
	}
	s.Choose(a.Label+"?", "\""+oneLine(was[0].first(), 80)+"\" is "+was[0].Name+" already.",
		Choice{"Open it", func() { n.openLink(was[0]) }}, Choice{"Make another", run})
}

func (n *pad) openLink(l NoteLink) {
	if n.o.OpenLink != nil {
		n.o.OpenLink(n.s, l)
	}
}

// changeLinks changes the file and what shows. Another window may have added
// some, so it is read first.
func (n *pad) changeLinks(f func([]NoteLink) []NoteLink) {
	n.readLinks()
	n.links = f(n.links)
	n.links, n.standsIn = n.links[max(len(n.links)-linksKept, 0):], nil
	if err := n.file.writeLinks(n.links); err != nil {
		n.notice = "The link below will be gone after a restart: " + err.Error()
	}
	n.s.Redraw()
}

func (n *pad) readLinks() {
	if n.file.links == "" {
		return
	}
	if list, err := n.file.readLinks(); err != nil {
		n.notice = "The links of the notes could not be read: " + err.Error()
	} else {
		n.links, n.standsIn = list, nil
	}
}

func (f *noteFile) readLinks() (out []NoteLink, err error) {
	b, err := os.ReadFile(f.links)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(b, &out)
	return out, err
}

func (f *noteFile) writeLinks(list []NoteLink) error {
	if f.links == "" {
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return dock.WriteFile(f.links, b)
}

// linksView has a line for each thing that was made from what is in the pad;
// nil without any.
func (p *notesPane) linksView(w float32) (ui.Element, float32) {
	s, n, c := p.s, p.n, p.s.colors
	if text := n.state.Text.Get(); n.standsIn == nil || *n.standsIn != text {
		n.standing, n.standsIn = n.linksOf(text), &text
	}
	list := n.standing
	if len(list) == 0 {
		return nil, 0
	}
	col := ui.Div().Col().W(w)
	for _, l := range list {
		name := s.elide(l.Name, w/2)
		open := ui.Div().Row().H(22).PadXY(6, 0).Rounded(4).ItemsCenter().HoverBg(c.Hover).Role(ui.RoleLink, l.Name).
			OnClick(func() { n.openLink(l) }).Children(s.text(name, c.Blue))
		col.Children(ui.Div().Row().W(w).H(linkH).Padding(0, 12, 0, 6).Gap(4).ItemsCenter().Children(open,
			s.text(s.elide(oneLine(l.first(), 200), max(w-s.textWidth(name)-66, 20)), c.Muted), ui.Div().Grow(),
			s.button("close", "Take the link to "+l.Name+" away", 22, c.Icon, func() {
				n.changeLinks(func(all []NoteLink) []NoteLink {
					return slices.DeleteFunc(all, func(o NoteLink) bool { return o.Ref == l.Ref && o.Time.Equal(l.Time) })
				})
				n.state.RequestFocus()
			})))
	}
	h := float32(min(len(list), linksShown) * linkH)
	return ui.Scroll(&n.linkScroll).W(w).H(h).AutoHideBar().Children(col), h
}
