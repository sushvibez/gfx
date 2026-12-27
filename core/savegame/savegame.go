// Package savegame is versioned, migrated, crash-safe save files (roadmap
// G-16).
//
// The rules:
//
//   - A save is an envelope: the format's name, its version, a SHA-256 of
//     the data (in compact JSON form), and the data. A document without the envelope but
//     with a top-level "version" is read as that version's data: saves
//     written before a game adopted this package still load.
//   - A Format at version N migrates a save of version k < N through its
//     Migrations k → k+1 → … → N before decoding it. A save newer than
//     the Format, of another format, or failing its checksum is refused
//     with an error saying which.
//   - Write never leaves a moment with no valid save: the new save is
//     written to a temporary file in the same directory and synced, the
//     current save is kept as path.prev, and the temporary file is renamed
//     into place. A write interrupted at any step leaves either the old
//     save at path, or no file (or a torn one) there and the old save at
//     path.prev.
//   - Read loads path, or — when it is missing, torn or otherwise
//     unreadable — path.prev, and says which it used.
package savegame

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sushvibez/gfx/core/files"
)

// Format describes one kind of save.
type Format struct {
	Name    string
	Version int
	// Migrations[k] turns version k's data into version k+1's.
	Migrations map[int]func(data json.RawMessage) (json.RawMessage, error)

	crash func(step string) bool // tests: stop Write after this step
}

type envelope struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Sum     string          `json:"sha256"`
	Data    json.RawMessage `json:"data"`
}

// Errors.
var (
	ErrFormat  = errors.New("savegame: not this format")
	ErrNewer   = errors.New("savegame: save is newer than this build")
	ErrCorrupt = errors.New("savegame: save is damaged")
	ErrMigrate = errors.New("savegame: no migration")
	ErrNoSave  = errors.New("savegame: no save")
	errCrashed = errors.New("savegame: write stopped (test)")
)

// sum is the SHA-256 of the data in compact form, so indentation (the
// envelope is written indented, which re-indents the data) is not part of
// it.
func sum(b []byte) string {
	var c bytes.Buffer
	if json.Compact(&c, b) == nil {
		b = c.Bytes()
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Encode writes v as a save of this format's current version.
func (f *Format) Encode(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(envelope{Format: f.Name, Version: f.Version, Sum: sum(data), Data: data}, "", " ")
}

// Decode reads a save into v, migrating it to the current version; it
// returns the version the save was written at.
func (f *Format) Decode(b []byte, v any) (int, error) {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(b, &head); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	var ver int
	var data json.RawMessage
	if _, ok := head["format"]; ok {
		var e envelope
		if err := json.Unmarshal(b, &e); err != nil {
			return 0, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		if e.Format != f.Name {
			return 0, fmt.Errorf("%w: a %q save, not %q", ErrFormat, e.Format, f.Name)
		}
		if sum(e.Data) != e.Sum {
			return 0, fmt.Errorf("%w: checksum mismatch", ErrCorrupt)
		}
		ver, data = e.Version, e.Data
	} else {
		raw, ok := head["version"]
		if !ok || json.Unmarshal(raw, &ver) != nil {
			return 0, fmt.Errorf("%w: neither an envelope nor a versioned document", ErrFormat)
		}
		data = b
	}
	if ver > f.Version {
		return ver, fmt.Errorf("%w: version %d, this build reads up to %d", ErrNewer, ver, f.Version)
	}
	if ver < 1 {
		return ver, fmt.Errorf("%w: version %d", ErrFormat, ver)
	}
	for k := ver; k < f.Version; k++ {
		m := f.Migrations[k]
		if m == nil {
			return ver, fmt.Errorf("%w: from version %d to %d", ErrMigrate, k, k+1)
		}
		var err error
		if data, err = m(data); err != nil {
			return ver, fmt.Errorf("savegame: migrating version %d to %d: %w", k, k+1, err)
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return ver, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return ver, nil
}

func (f *Format) step(name string) error {
	if f.crash != nil && f.crash(name) {
		return errCrashed
	}
	return nil
}

// Write saves v at path, crash-safely (see the package rules).
func (f *Format) Write(path string, v any) error {
	b, err := f.Encode(v)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tname := tmp.Name()
	defer os.Remove(tname) // gone after the rename; cleans up a failed write
	half := len(b) / 2
	if _, err := tmp.Write(b[:half]); err != nil {
		tmp.Close()
		return err
	}
	if err := f.step("partial"); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b[half:]); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := f.step("written"); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		if err := files.Replace(path, path+".prev"); err != nil {
			return err
		}
	}
	if err := f.step("kept"); err != nil {
		return err
	}
	if err := files.Replace(tname, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil { // the renames themselves, durably
		d.Sync()
		d.Close()
	}
	return nil
}

// Read loads the save at path into v, falling back to path.prev when path
// is missing or unreadable. It returns the file it used and the version it
// was written at.
func (f *Format) Read(path string, v any) (used string, version int, err error) {
	var first error
	for _, p := range []string{path, path + ".prev"} {
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			if first == nil && !errors.Is(rerr, os.ErrNotExist) {
				first = rerr
			}
			continue
		}
		ver, derr := f.Decode(b, v)
		if derr == nil {
			return p, ver, nil
		}
		if errors.Is(derr, ErrNewer) || errors.Is(derr, ErrFormat) || errors.Is(derr, ErrMigrate) {
			return p, ver, derr // a real save this build cannot read: no fallback hides it
		}
		if first == nil {
			first = fmt.Errorf("%s: %w", p, derr)
		}
	}
	if first == nil {
		first = fmt.Errorf("%w at %s", ErrNoSave, path)
	}
	return "", 0, first
}
