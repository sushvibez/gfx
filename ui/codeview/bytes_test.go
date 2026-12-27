//go:build !js

package codeview

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/textbuf"
)

// TestKeysTakenBack presses keys at random in texts with every kind of line
// end and with broken letters. Undo leads back to the first bytes, Redo to
// the last.
func TestKeysTakenBack(t *testing.T) {
	pieces := []string{"a", "word ", "\t", "    ", "\n", "\r\n", "\r", "{\n", "}", "(", ")", "ü", "e\u0301", "😀", "\xff", "\xc3", "\xed\xa0\x80", "// ", "\x00"}
	keys := []string{"x", " ", "}", ")", "é", "Enter", "Enter", "Tab", "Shift+Tab", "Backspace", "Backspace", "Ctrl+Backspace", "Del", "Del", "Ctrl+Del", "Shift+Del",
		"Left", "Right", "Up", "Down", "Home", "End", "Ctrl+Home", "Ctrl+End", "Shift+Left", "Shift+Right", "Shift+Down", "Shift+Up", "Ctrl+Shift+Right", "Shift+End",
		"Ctrl+x", "Ctrl+c", "Ctrl+v", "Ctrl+d", "Ctrl+/", "Ctrl+]", "Ctrl+[", "Alt+Up", "Alt+Down", "Shift+Alt+Up", "Shift+Alt+Down", "Ctrl+z", "Ctrl+y"}
	changed := 0
	defer func() {
		if changed < 400 {
			t.Errorf("only %d of 500 texts were changed at all", changed)
		}
	}()
	for seed := range uint64(500) {
		r := rand.New(rand.NewPCG(seed, 3))
		was := ""
		for range r.IntN(40) {
			was += pieces[r.IntN(len(pieces))]
		}
		v := editor([]string{"a.go", "a.py", "a.txt"}[r.IntN(3)], "")
		v.SetSource(NewDoc("a.go", was))
		var done []string
		for range 60 {
			name := keys[r.IntN(len(keys))]
			ev := app.KeyEvent{Down: true}
			rest := name
			for _, mod := range []struct {
				name string
				on   *bool
			}{{"Shift+", &ev.Shift}, {"Ctrl+", &ev.Ctrl}, {"Alt+", &ev.Alt}, {"Shift+", &ev.Shift}} {
				if len(rest) > len(mod.name) && rest[:len(mod.name)] == mod.name {
					*mod.on, rest = true, rest[len(mod.name):]
				}
			}
			if ev.Key = keyNames[rest]; ev.Key == 0 {
				ev.Rune = []rune(rest)[0]
			}
			v.HandleKey(ev)
			done = append(done, name)
		}
		for v.Redo() {
		}
		last := v.doc.String()
		if last != was {
			changed++
		}
		for v.Undo() {
		}
		if got := v.doc.String(); got != was {
			t.Fatalf("seed %d: taken back it is %q, and was %q; %q", seed, got, was, done)
		}
		if v.doc.Dirty() {
			t.Fatalf("seed %d: it is as it was, and has something to save", seed)
		}
		for v.Redo() {
		}
		if got := v.doc.String(); got != last {
			t.Fatalf("seed %d: done again it is %q, and was %q; %q", seed, got, last, done)
		}
	}
}

// TestAgentAtEveryMoment: a user types, saves and answers while an agent
// writes the same file, in every order that the three parts of a save and of
// a look allow. No save writes over an agent's text that the user has not
// taken, or answered with "Keep mine", and no look takes an unsaved text.
func TestAgentAtEveryMoment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	for seed := range uint64(300) { // 1500 have passed as well
		r := rand.New(rand.NewPCG(seed, 11))
		if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
			t.Fatal(err)
		}
		d, err := OpenDoc(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		disk := func() string { b, _ := os.ReadFile(path); return string(b) }
		known := map[string]bool{"first": true} // what a save may write over
		var log []string
		say := func(s string) { log = append(log, s+" ["+disk()+"]") }
		var write func() func() error
		var saved func() error
		var look func() func() (Disk, error)
		var looked func() (Disk, error)
		for n := range 30 {
			switch r.IntN(9) {
			case 0, 1:
				d.Buffer().Edit(textbuf.Other, nil, nil, textbuf.Edit{Text: string(rune('A' + n))})
				say("typed")
			case 2: // the agent, sometimes with the same size and time
				st, err := os.Stat(path)
				text := []byte(string(rune('a'+n)) + " theirs")
				if len(text) < len(disk()) {
					text = append(text, make([]byte, len(disk())-len(text))...)
				}
				if e := os.WriteFile(path, text, 0o600); e != nil {
					t.Fatal(e)
				}
				if err == nil && r.IntN(3) == 0 {
					_ = os.Chtimes(path, st.ModTime(), st.ModTime())
				}
				say("agent")
			case 3:
				if r.IntN(3) == 0 {
					os.Remove(path)
					say("deleted")
				}
			case 4:
				if write == nil && saved == nil && !d.Changed() {
					write = d.StartSave()
					say("save begins")
				}
			case 5:
				if write != nil {
					before := disk()
					_, e := os.Stat(path)
					saved, write = write(), nil
					after := disk()
					if e == nil && after != before && !known[before] {
						t.Fatalf("seed %d: a save wrote %q over %q, which the user has not seen\n%q", seed, after, before, log)
					}
					known[after] = known[after] || after != before
					say("written")
				}
			case 6:
				if saved != nil {
					if err := saved(); err != nil && !errors.Is(err, textbuf.ErrChanged) {
						t.Fatal(err)
					}
					saved = nil
					say("save ends")
				}
			case 7:
				if look == nil && looked == nil {
					look = d.StartCheck()
				} else if look != nil {
					looked, look = look(), nil
					say("looked")
				} else {
					text, dirty := d.String(), d.Dirty()
					found, err := looked()
					looked = nil
					if err != nil {
						t.Fatal(err)
					}
					if dirty && d.String() != text {
						t.Fatalf("seed %d: unsaved text was taken: %q, now %q\n%q", seed, text, d.String(), log)
					}
					if found == DiskReloaded {
						known[d.String()] = true
						if !dirty && d.String() != text {
							d.Buffer().Undo()
							if d.String() != text {
								t.Fatalf("seed %d: undo gives %q, not %q", seed, d.String(), text)
							}
							d.Buffer().Redo()
						}
					}
					say("look ends")
				}
			case 8:
				if d.Changed() {
					known[d.theirs.text] = true
					if r.IntN(2) == 0 {
						d.Keep()
						say("keep")
					} else {
						mine := d.String()
						d.Reload()
						if d.String() != mine {
							d.Buffer().Undo()
							if d.String() != mine {
								t.Fatalf("seed %d: undo does not bring mine back", seed)
							}
						}
						say("take")
					}
				}
			}
		}
		os.Remove(path)
	}
}
