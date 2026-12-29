package workbench

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/ui/dock"
)

// config is the user's settings folder: settings.json, projects.json,
// keymap.json and layouts/. dir "" keeps everything in memory.
type config struct{ dir string }

// ConfigDir is where a program of that name keeps settings: its folder in
// the system's settings folder, or "" (nothing is saved) where there is
// none, as on the web.
func ConfigDir(name string) string {
	d, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, name)
}

func (c config) read(name string, into any) error {
	if c.dir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(c.dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, into)
}

func (c config) write(name string, v any) error {
	if c.dir == "" {
		return nil
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return dock.WriteFile(filepath.Join(c.dir, name), b)
}

func (c config) layouts() dock.Store { return dock.Store{Dir: filepath.Join(c.dir, "layouts")} }

type settings struct {
	Theme string `json:"theme"` // an ID, or System
	// What System stands for, "" for our own.
	Dark  string `json:"dark,omitempty"`
	Light string `json:"light,omitempty"`
	// MoveUnasked: files are moved in the tree without a question.
	MoveUnasked bool `json:"moveUnasked,omitempty"`
}

// maxRecent is how many project folders are remembered.
const maxRecent = 20

// addRecent puts a folder at the head of the list.
func addRecent(list []string, path string) []string {
	list = removeRecent(list, path)
	list = slices.Insert(list, 0, path)
	return list[:min(len(list), maxRecent)]
}

func removeRecent(list []string, path string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(p string) bool { return SamePath(p, path) })
}

// SamePath reports whether two paths name one folder, as the system
// compares names. It looks at the names only.
func SamePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// cloudRoots are the folders the environment names as synced.
func cloudRoots() []string {
	var out []string
	for _, k := range []string{"OneDrive", "OneDriveCommercial", "OneDriveConsumer"} {
		if v := os.Getenv(k); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// cloudSynced reports whether a folder looks like it is kept in OneDrive
// or Google Drive, from its path alone. Reading a file there can make the
// sync client download it, so nothing reads one unasked.
func cloudSynced(path string, roots []string) bool {
	if path == "" {
		return false
	}
	clean := filepath.Clean(path)
	for _, r := range roots {
		rel, err := filepath.Rel(r, clean)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	for _, part := range strings.FieldsFunc(clean, func(r rune) bool { return r == '/' || r == '\\' }) {
		p := strings.ToLower(part)
		if strings.HasPrefix(p, "onedrive") || strings.HasPrefix(p, "google drive") || p == "googledrive" ||
			p == "my drive" || p == "shared drives" {
			return true
		}
	}
	return false
}
