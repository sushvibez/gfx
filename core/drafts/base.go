package drafts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// A copy can go with a base: many bytes that do not change while the text
// does, such as the file that a list of edits belongs to. It is written once
// for all the copies of a session that name it, and goes with the last.

// ErrFull says that the copies take more room than they may.
var ErrFull = errors.New("the recovery copies that are there take all the room they may")

// SumOf is the name of a base.
func SumOf(base []byte) string {
	sum := sha256.Sum256(base)
	return hex.EncodeToString(sum[:])
}

// aSum keeps anything else that a copy may say from becoming a path.
func aSum(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size && strings.ToLower(s) == s
}

// PutOn is Put for a copy that goes with a base: c.Base has to be SumOf(base).
// If room is not 0 and all the copies, of every owner, would take more bytes
// than that with a base that is not there yet, nothing is written: ErrFull.
func (s *Session) PutOn(key string, turn uint64, c Copy, base []byte, room int64) error {
	return s.put(key, turn, c, func() error {
		if s.bases[c.Base] {
			return nil
		}
		if !aSum(c.Base) || SumOf(base) != c.Base {
			return ErrDamaged
		}
		if room != 0 {
			if used, err := sizeOf(filepath.Dir(s.root)); err != nil {
				return err
			} else if used+int64(len(base)) > room {
				return ErrFull
			}
		}
		if err := s.replace(c.Base, baseEnding, base); err != nil {
			return err
		}
		s.bases[c.Base] = true
		return nil
	})
}

// tidyBases deletes the bases that no copy of the session needs.
func (s *Session) tidyBases() {
	for sum := range s.bases {
		needed := false
		for _, of := range s.held {
			needed = needed || of == sum
		}
		if !needed && remove(filepath.Join(s.dir, sum+baseEnding)) == nil {
			delete(s.bases, sum)
		}
	}
}

func sizeOf(dir string) (n int64, err error) {
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) { // another window tidies up
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		if i, err := d.Info(); err == nil {
			n += i.Size()
		}
		return nil
	})
	return n, err
}

// checkBase sees whether a copy's base is there as it was written.
func (f *Found) checkBase() error {
	if f.Copy.Base == "" {
		return nil
	}
	if !aSum(f.Copy.Base) {
		return ErrDamaged
	}
	r, err := os.Open(f.basePath())
	if errors.Is(err, fs.ErrNotExist) {
		return ErrDamaged
	} else if err != nil {
		return err
	}
	defer r.Close()
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return err
	}
	if f.BaseSize = n; hex.EncodeToString(h.Sum(nil)) != f.Copy.Base {
		return ErrDamaged
	}
	return nil
}

func (f *Found) basePath() string { return filepath.Join(f.from.dir, f.Copy.Base+baseEnding) }

// ReadBase reads what the copy goes with, nil if it stands alone.
func (f *Found) ReadBase() ([]byte, error) {
	if f.Copy.Base == "" {
		return nil, nil
	}
	if !aSum(f.Copy.Base) {
		return nil, ErrDamaged
	}
	b, err := os.ReadFile(f.basePath())
	if err != nil {
		return nil, err
	}
	if SumOf(b) != f.Copy.Base {
		return nil, ErrDamaged
	}
	return b, nil
}
