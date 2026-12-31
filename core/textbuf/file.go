package textbuf

import (
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/sushvibez/gfx/core/files"
)

// ErrChanged says that a file on disk is not as it was when it was last read
// or written here. Nothing was written, and Again looks at the contents next.
var ErrChanged = files.ErrChanged

// ErrTooLarge says that a file is larger than the limit. It is not read in
// part, since saving a part would lose the rest.
var ErrTooLarge = errors.New("the file is too large")

// File is a file of text: where it is, how it is written and how it was on
// disk when last seen. Its methods take as long as the disk does. One
// goroutine at a time may use it.
type File struct {
	Path   string
	Format Format

	exists bool
	size   int64
	mod    time.Time
	hash   [sha256.Size]byte
}

// NewFile is a file that is still to be made. Write makes it, but not over
// one that is there.
func NewFile(path string) *File { return &File{Path: path} }

// Read reads a file of at most limit bytes, or any size with 0.
func Read(path string, limit int64) (*File, string, error) {
	f := &File{Path: path}
	data, err := f.look(limit)
	if err != nil {
		return nil, "", err
	}
	var s string
	s, f.Format = Decode(data)
	return f, s, nil
}

// Seen is the checksum of what was in the file when it was last seen; ok is
// false if there was none.
func (f *File) Seen() (sum files.Sum, ok bool) { return f.hash, f.exists }

// SeenAs is the same file as if that had been in it when it was last seen, or
// as if there had been none. If it has something else now, Write refuses and
// Again gives it.
func (f *File) SeenAs(sum files.Sum, ok bool) *File {
	return &File{Path: f.Path, Format: f.Format, exists: ok, hash: sum}
}

// look reads the file and notes how it is.
func (f *File) look(limit int64) ([]byte, error) {
	h, err := files.Open(f.Path)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	st, err := h.Stat()
	switch {
	case err != nil:
		return nil, err
	case !files.Plain(st):
		return nil, &fs.PathError{Op: "read", Path: f.Path, Err: errors.New("not a regular file")}
	case limit > 0 && st.Size() > limit:
		return nil, ErrTooLarge
	}
	data, err := io.ReadAll(h)
	if err != nil {
		return nil, err
	}
	f.exists, f.size, f.mod, f.hash = true, int64(len(data)), st.ModTime(), sha256.Sum256(data)
	return data, nil
}

// Again reads the file if its contents are others than when it was last
// seen, and then says so. A file that was only touched has not changed. One
// that is gone gives fs.ErrNotExist.
func (f *File) Again(limit int64) (s string, changed bool, err error) {
	st, err := os.Stat(f.Path)
	if err != nil {
		return "", false, err
	}
	if f.exists && st.Size() == f.size && st.ModTime().Equal(f.mod) {
		return "", false, nil
	}
	now := File{Path: f.Path}
	data, err := now.look(limit)
	if err != nil {
		return "", false, err
	}
	if f.exists && now.hash == f.hash {
		f.mod = now.mod
		return "", false, nil
	}
	s, now.Format = Decode(data)
	*f = now
	return s, true, nil
}

// Write writes the text: beside the file first and then over it, so that
// there is never half a file, with what belongs to the old one
// (files.Rewrite). If the file has changed since it was last seen, or does
// so while it is written, it gives ErrChanged. A file that was deleted
// meanwhile is made again.
func (f *File) Write(t Text) error { return f.write(t, false) }

// Overwrite writes the text whatever is there now.
func (f *File) Overwrite(t Text) error { return f.write(t, true) }

func (f *File) write(t Text, anyway bool) error {
	data, err := f.Format.Encode(t)
	if err != nil {
		return err
	}
	var mod time.Time // none: Again compares the contents
	if anyway {
		err = files.Rewrite(f.Path, data)
	} else {
		var was *files.Sum
		if f.exists {
			was = &f.hash
		}
		mod, err = files.RewriteIf(f.Path, data, was)
	}
	if err != nil {
		if errors.Is(err, ErrChanged) {
			f.mod = time.Time{} // size and time may be the same
		}
		return err
	}
	f.exists, f.size, f.mod, f.hash = true, int64(len(data)), mod, sha256.Sum256(data)
	return nil
}
