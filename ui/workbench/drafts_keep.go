package workbench

import (
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/sushvibez/gfx/core/drafts"
)

// When a copy is written and deleted, the same for the text in a tab and for
// the work of a tool (Drafter).

const draftLate = 5 * time.Second // the changes have not stopped, but this is long enough

// Tests change them.
var (
	draftRest  = time.Second // the changes have stopped
	draftLimit = 8 << 20     // how long a text may be to get a copy, and a tool's data

	draftBase = int64(256 << 20) // and what that goes with
	draftRoom = int64(1 << 30)   // what all copies may take before no large one is added
)

// drafted has unsaved work, and the copy of it.
type drafted interface {
	Title() string
	draftNow() draftNow
}

// draftNow is the work at a moment.
type draftNow struct {
	wait    bool   // it can't be told: the older copy stays
	unsaved bool   // there is something to copy
	none    string // why there can't be a copy, though
	what    string // "text"
	// put writes the copy, on another goroutine.
	put func(own *drafts.Session, key string, turn uint64) error
}

// workDraft is the copy of one piece of work.
type workDraft struct {
	s  *Workbench
	of drafted

	key     string
	since   time.Time // the first change that is not in it; zero for none
	timer   *time.Timer
	writing bool
	again   bool
	kept    bool   // there may be one on disk
	none    string // why there is none, to be shown
	then    func() // to be called once the work is in it
}

// changed follows each change of the work.
func (d *workDraft) changed() {
	if d.s.drafts.own == nil {
		return
	}
	switch {
	case d.since.IsZero():
		d.since = time.Now()
	case time.Since(d.since) > draftLate:
		d.keep(nil)
		return
	}
	if d.timer == nil {
		d.timer = time.AfterFunc(draftRest, func() { d.s.Post(func() { d.keep(nil) }) })
	} else {
		d.timer.Reset(draftRest)
	}
}

// keep makes the copy what the work is now: another one, or none if there is
// nothing unsaved. then is called once it is in the copy.
func (d *workDraft) keep(then func()) {
	s := d.s
	if s.drafts.own == nil {
		return
	}
	now := d.of.draftNow()
	if then != nil {
		d.then = then
	}
	if now.wait {
		return
	}
	if !now.unsaved {
		d.drop()
		if waits := d.then; waits != nil { // its file has it
			d.then = nil
			waits()
		}
		return
	}
	if now.none != "" {
		said := d.none
		d.drop()
		d.none = said
		d.say(now.none)
		return
	}
	if d.writing && d.then == nil {
		d.again = true
		return
	}
	d.rest()
	if d.key == "" {
		s.drafts.keys++
		d.key = strconv.Itoa(s.drafts.keys)
	}
	s.drafts.turn++
	own, key, turn, waits := s.drafts.own, d.key, s.drafts.turn, d.then
	d.writing, d.kept, d.then = true, true, nil
	s.drafts.atWork.Add(1)
	s.background(func() func() {
		defer s.drafts.atWork.Done()
		err := now.put(own, key, turn)
		return func() {
			d.writing = false
			if err != nil {
				d.say("There is no recovery copy of this " + now.what + " as it is now: " + draftReason(err))
				if d.then == nil {
					d.then = waits
				}
			} else {
				d.say("")
				if waits != nil {
					waits()
				}
			}
			if d.again {
				d.again = false
				d.keep(nil)
			}
		}
	})
}

// say notes why there is no copy, "" when there is one. Only a tab with
// text has a place for it. Else there the status bar has it, once.
func (d *workDraft) say(none string) {
	if none == d.none {
		return
	}
	if d.none = none; none == "" {
		return
	}
	if _, ok := d.of.(*filePane); !ok {
		d.s.Say(none)
	}
	d.s.Redraw()
}

func (d *workDraft) rest() {
	if d.timer != nil {
		d.timer.Stop()
	}
	d.since = time.Time{}
}

// drop deletes the copy, on another goroutine.
func (d *workDraft) drop() {
	s := d.s
	d.rest()
	d.again, d.none = false, ""
	if s.drafts.own == nil || !d.kept {
		return
	}
	d.kept = false
	s.drafts.turn++
	own, key, turn := s.drafts.own, d.key, s.drafts.turn
	s.drafts.atWork.Add(1)
	s.background(func() func() {
		defer s.drafts.atWork.Done()
		err := own.Drop(key, turn)
		return func() {
			if err != nil {
				d.kept = true // tried again with the next change
				s.Say("The recovery copy of " + d.of.Title() + " could not be deleted: " + draftReason(err))
			}
		}
	})
}

// end is for when the project closes, and nobody may have been asked: what is
// not saved goes into the copy, and that stays.
func (d *workDraft) end() {
	if !d.since.IsZero() {
		if now := d.of.draftNow(); now.unsaved && !now.wait {
			d.writing = false // the turns keep them in order
			d.keep(nil)
		}
	}
	d.rest()
}

func draftReason(err error) string {
	switch {
	case errors.Is(err, drafts.ErrFull):
		return "the copies from before take " + sizeText(draftRoom) + " already. Restore or discard them."
	case errors.Is(err, os.ErrPermission):
		return "the folder for them can't be written."
	}
	return reason(err)
}

// ---- the work of tools --------------------------------------------------------

// toolDraft is the copy of a tool's unsaved work.
type toolDraft struct {
	workDraft
	id string
	k  Drafter
}

// DraftChanged is called by a tool whose Keeper is a Drafter after each change
// of what is unsaved: the copy follows in a while, or goes at once when all is
// saved or given up. Without Options.Drafts it does nothing.
func (s *Workbench) DraftChanged(tool string) {
	if s.drafts.own == nil {
		return
	}
	t := s.toolDraft(tool)
	if t == nil {
		return
	}
	if !t.k.HasUnsaved() {
		t.keep(nil) // which deletes it, and the one that the work came from
		return
	}
	t.changed()
}

// DraftSaving is for a tool that is about to save: it calls what this returns, on any
// goroutine, with the drafts.SumOf the bytes that it will write, before it writes them.
// If the program ends then before it has called DraftChanged, and the file has those
// bytes, the work is not offered again.
func (s *Workbench) DraftSaving(tool string) func(sum string) {
	t, own := s.drafts.tools[tool], s.drafts.own
	if t == nil || own == nil || !t.kept {
		return func(string) {}
	}
	key := t.key
	return func(sum string) { _ = own.Saving(key, sum) } // without it the work is offered
}

// savedAs reports whether a tool's work got into its file just before the program
// ended. As onDiskNow it doesn't read what is synced to a cloud drive.
func savedAs(x *drafts.Found) bool {
	if x.Tool == "" || x.Saving == "" || cloudSynced(x.Path, cloudRoots()) {
		return false
	}
	st, err := os.Stat(x.Path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4*draftBase {
		return false
	}
	b, err := os.ReadFile(x.Path)
	return err == nil && drafts.SumOf(b) == x.Saving
}

// toolDraft is nil for a tool that can't have one.
func (s *Workbench) toolDraft(id string) *toolDraft {
	if t := s.drafts.tools[id]; t != nil {
		return t
	}
	tool := s.tools[id]
	if tool == nil {
		return nil
	}
	k, ok := tool.Keeper.(Drafter)
	if !ok {
		return nil
	}
	t := &toolDraft{id: id, k: k}
	t.s, t.of = s, t
	if s.drafts.tools == nil {
		s.drafts.tools = map[string]*toolDraft{}
	}
	s.drafts.tools[id] = t
	return t
}

func (t *toolDraft) Title() string { return "the unsaved work in " + t.s.tools[t.id].Title }

func (t *toolDraft) draftNow() draftNow {
	if !t.k.HasUnsaved() {
		return draftNow{}
	}
	d, ok := t.k.Draft()
	if !ok {
		return draftNow{wait: true}
	}
	now := draftNow{unsaved: true, what: "work"}
	switch {
	case d.Err != nil:
		now.none = "There is no recovery copy of this work: " + d.Err.Error()
	case len(d.Data) > draftLimit:
		now.none = tooLarge("This work", int64(draftLimit))
	case int64(len(d.Base)) > draftBase:
		now.none = tooLarge("This work", draftBase)
	}
	c := drafts.Copy{Tool: t.id, Path: d.Path, Time: time.Now(), Was: d.Was, Size: d.Size, Mod: d.Mod, Text: d.Data, Base: d.Sum}
	now.put = func(own *drafts.Session, key string, turn uint64) error {
		if d.Base == nil {
			return own.Put(key, turn, c)
		}
		return own.PutOn(key, turn, c, d.Base, draftRoom)
	}
	return now
}

func tooLarge(what string, limit int64) string {
	return what + " is too large for a recovery copy (over " + sizeText(limit) + "). If the program crashes, what is not saved is lost."
}

// restoreWork gives a tool the work that it had.
func (s *Workbench) restoreWork(x *foundText) {
	t := s.toolDraft(x.Tool)
	if t == nil {
		s.tell("Not restored", "Nothing here can show it. The copy is kept.")
		return
	}
	no := func(err error) {
		s.Open(DraftsID)
		s.tell("Not restored", draftReason(err)+" The copy is kept.")
	}
	s.background(func() func() {
		base, err := x.ReadBase()
		return func() {
			if err != nil {
				no(err)
				return
			}
			t.k.Restore(Draft{Path: x.Path, Was: x.Was, Size: x.Size, Mod: x.Mod, Data: x.Text, Base: base, Sum: x.Base}, func(err error) {
				if err != nil {
					no(err)
					return
				}
				t.keep(func() { s.forget(x) }) // not before the work has its new copy
			})
		}
	})
}
