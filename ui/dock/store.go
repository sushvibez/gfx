package dock

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sushvibez/gfx/core/files"
)

// Store keeps one layout file per project folder, in Dir. The files are in
// the user's settings, not in the project: opening a folder writes nothing
// into it.
type Store struct{ Dir string }

// Path is the file a project's layout is kept in.
func (s Store) Path(project string) string {
	key := filepath.Clean(project)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	name := "none"
	if project != "" {
		name = hex.EncodeToString(sum[:8])
	}
	return filepath.Join(s.Dir, name+".json")
}

// file is what is written: the layout and the folder it is for, so that a
// person can tell the files apart.
type file struct {
	Project string  `json:"project"`
	Layout  *Layout `json:"layout"`
}

// Load reads a project's layout. A project without one gives nil and no
// error. A file that cannot be read is set aside with a .bad suffix, and
// the error says so.
func (s Store) Load(project string) (*Layout, error) {
	path := s.Path(project)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	err = json.Unmarshal(b, &f)
	if err == nil && f.Layout == nil {
		err = errors.New("no layout in it")
	}
	if err == nil && f.Layout.Version > Version {
		err = fmt.Errorf("written by a newer version (%d)", f.Layout.Version)
	}
	if err != nil {
		if e := os.Rename(path, path+".bad"); e != nil {
			return nil, fmt.Errorf("could not read the saved layout: %w", err)
		}
		return nil, fmt.Errorf("could not read the saved layout, kept as %s: %w", filepath.Base(path)+".bad", err)
	}
	f.Layout.Normalise()
	return f.Layout, nil
}

// Save writes a project's layout.
func (s Store) Save(project string, l *Layout) error {
	b, err := json.MarshalIndent(file{project, l}, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(s.Path(project), b)
}

// WriteFile replaces a file in one step, so that a crash leaves the old
// one or the new one.
func WriteFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = files.Replace(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
