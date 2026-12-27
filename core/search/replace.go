package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/folder"
	"github.com/sushvibez/gfx/core/textbuf"
)

// Outcome is what became of each file that Apply was given and that had
// something chosen in it.
type Outcome struct {
	Written []Written
	Open    []Change  // for the caller to do, nothing was written
	Failed  []Failure // nothing was written
}

// Written is a file that has its new text.
type Written struct {
	Path   string
	Places int
}

// Change is what to do in a document with unsaved changes.
type Change struct {
	Path  string
	Edits []textbuf.Edit

	sum [sha256.Size]byte
}

// Fits reports whether a text is the one that the edits are for. If not it
// has to be searched again.
func (c Change) Fits(text string) bool { return sha256.Sum256([]byte(text)) == c.sum }

// Failure is a file that was left as it is.
type Failure struct {
	Path string
	Err  error
}

// ErrStale says that a file's text is not the one that was searched.
var ErrStale = errors.New("it has changed since it was searched")

// Apply puts r.Replace in place of the matches in files that are not to be
// skipped. list is what Run found with the same request. A file is written
// only if it still has the text that was searched, as a whole or not at all,
// with all other bytes as they were. When ctx ends, the files that are left
// fail with its error; those before stay written.
func Apply(ctx context.Context, r Request, list []File) Outcome {
	r = r.filled()
	var out Outcome
	for _, f := range list {
		chosen := map[int]bool{}
		for _, m := range f.Matches {
			if !m.Skip {
				chosen[m.From] = true
			}
		}
		if len(chosen) == 0 {
			continue
		}
		edits, open, err := r.apply(ctx, f, chosen)
		switch {
		case err != nil:
			out.Failed = append(out.Failed, Failure{f.Path, err})
		case open:
			out.Open = append(out.Open, Change{f.Path, edits, f.sum})
		default:
			out.Written = append(out.Written, Written{f.Path, len(edits)})
		}
	}
	return out
}

func (r Request) apply(ctx context.Context, f File, chosen map[int]bool) (edits []textbuf.Edit, open bool, err error) {
	if r.Replace == nil {
		return nil, false, errors.New("nothing to put there")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	path := r.path(f.Path)
	var text string
	var file *textbuf.File
	if r.Current != nil {
		text, open = r.Current(path)
	}
	if !open {
		if err := r.inside(f.Path); err != nil {
			return nil, false, err
		}
		file, text, err = textbuf.Read(path, r.MaxSize)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, textbuf.ErrTooLarge) {
			err = ErrStale
		}
		if err != nil {
			return nil, false, err
		}
	}
	if sha256.Sum256([]byte(text)) != f.sum {
		return nil, open, ErrStale
	}
	br := breakOf(text)
	r.Pattern.lines(text, func() bool { return false }, func(s string, at []int, start int) bool {
		if chosen[start+at[0]] {
			edits = append(edits, textbuf.Edit{From: start + at[0], To: start + at[1], Text: r.Pattern.With(*r.Replace, br, s, at)})
		}
		return len(edits) < len(chosen)
	})
	if len(edits) != len(chosen) {
		return nil, open, ErrStale // of another search
	}
	if open {
		return edits, true, nil
	}
	var b strings.Builder
	last := 0
	for _, e := range edits {
		b.WriteString(text[last:e.From])
		b.WriteString(e.Text)
		last = e.To
	}
	b.WriteString(text[last:])
	err = file.Write(textbuf.Of(b.String()))
	if errors.Is(err, textbuf.ErrChanged) {
		err = ErrStale
	}
	return edits, false, err
}

// inside makes sure that a file is where it was found: that no folder on the
// way has become a link, and that nothing has to be fetched.
func (r Request) inside(rel string) error {
	parts := strings.Split(rel, "/")
	path := r.Root
	for i, p := range parts {
		path = filepath.Join(path, p)
		fi, err := os.Lstat(path)
		last := i == len(parts)-1
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return ErrStale
		case err != nil:
			return err
		case files.Online(fi):
			return folder.ErrOnline
		case last && !files.Plain(fi) || !last && !fi.IsDir():
			return fmt.Errorf("%w: %s is a link or no file", ErrStale, path)
		}
	}
	return nil
}
