package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sushvibez/gfx/ui/dock"
)

// noteFile keeps a project's notes in three files: the pad, plain text that is
// replaced as a whole, what was sent, a line of JSON for each that is only
// ever added, and the links to what was made. Without a path it keeps nothing.
type noteFile struct {
	pad, sent, links string
	base             string // the pad as last read or written here
}

// sentNote is a text that has left the pad.
type sentNote struct {
	Time time.Time `json:"time"`
	To   string    `json:"to"`
	Text string    `json:"text"`

	id   int
	open bool // shown whole
}

func (c config) notes(project string) *noteFile {
	if c.dir == "" {
		return &noteFile{}
	}
	p := strings.TrimSuffix(dock.Store{Dir: filepath.Join(c.dir, "notes")}.Path(project), ".json")
	return &noteFile{pad: p + ".txt", sent: p + ".sent.jsonl", links: p + ".links.json"}
}

// read is the pad as it is on disk now.
func (f *noteFile) read() (string, error) {
	if f.pad == "" {
		return f.base, nil
	}
	b, err := os.ReadFile(f.pad)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.ToValidUTF8(string(b), "\uFFFD"), err
}

// save writes the pad. If another window has written it since, what that one
// wrote is put under what was sent first, and theirs says so.
func (f *noteFile) save(text string) (theirs bool, err error) {
	disk, err := f.read()
	if err != nil {
		return false, err
	}
	if disk != f.base && disk != text && strings.TrimSpace(disk) != "" {
		if err := f.add(sentNote{Time: time.Now(), To: "from another window", Text: disk}); err != nil {
			return false, err
		}
		theirs = true
	}
	if f.pad != "" {
		if err := dock.WriteFile(f.pad, []byte(text)); err != nil {
			return theirs, err
		}
	}
	f.base = text
	return theirs, nil
}

// add puts a text under what was sent.
func (f *noteFile) add(n sentNote) error {
	if f.sent == "" {
		return nil
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.sent), 0o755); err != nil {
		return err
	}
	w, err := os.OpenFile(f.sent, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	// It begins with a line break too: a line that a crash cut short does
	// not take this one with it.
	_, err = w.Write(append(append([]byte{'\n'}, b...), '\n'))
	return errors.Join(err, w.Close())
}

const (
	sentShown = 100     // how many of what was sent are listed
	sentTail  = 4 << 20 // how much of the file is read for them
)

// history is what was sent last, oldest first.
func (f *noteFile) history() ([]sentNote, error) {
	if f.sent == "" {
		return nil, nil
	}
	r, err := os.Open(f.sent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if st, err := r.Stat(); err == nil && st.Size() > sentTail {
		if _, err := r.Seek(-sentTail, io.SeekEnd); err != nil {
			return nil, err
		}
	}
	b, err := io.ReadAll(r)
	var out []sentNote
	for line := range bytes.Lines(b) {
		var n sentNote
		if json.Unmarshal(line, &n) == nil && n.Text != "" { // not the cut first line, nor an empty one
			out = append(out, n)
		}
	}
	return out[max(len(out)-sentShown, 0):], err
}
