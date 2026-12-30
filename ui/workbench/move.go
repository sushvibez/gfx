package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/ui/dock"
)

// Moved is where a path is after a folder has moved from one place to
// another: the same path unless it is that folder or in it.
func Moved(path, from, to string) (string, bool) {
	clean, from := filepath.Clean(path), filepath.Clean(from)
	if SamePath(clean, from) {
		return filepath.Clean(to), true
	}
	if n := len(from); len(clean) > n && SamePath(clean[:n], from) && (os.IsPathSeparator(clean[n]) || os.IsPathSeparator(from[n-1])) {
		return filepath.Join(to, clean[n:]), true
	}
	return path, false
}

// MoveProject has a settings folder follow a project that was renamed or
// moved, and those inside it: the lists of recent and of open projects, the
// layouts, the notes and what was answered about the programs of its Git
// settings. It can be called again after it broke off. Layouts and notes that
// are there already for the new path are set aside with the ending .old. The project must not be open; a Window that is has to be
// told (Window.ProjectMoved).
func MoveProject(configDir, from, to string) error {
	if configDir == "" {
		return nil
	}
	c := config{dir: configDir}
	var recent []string
	var open openState
	errs := []error{c.read("projects.json", &recent), c.read(openFile, &open)}
	readable := []bool{errs[0] == nil, errs[1] == nil}

	projects := append(slices.Clone(recent), open.Projects...)
	projects = append(projects, from)
	list, err := os.ReadDir(filepath.Join(configDir, "layouts"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, d := range list {
		var x struct{ Project string }
		if filepath.Ext(d.Name()) == ".json" && c.read(filepath.Join("layouts", d.Name()), &x) == nil && x.Project != "" {
			projects = append(projects, x.Project)
		}
	}
	done := map[string]bool{}
	for _, p := range projects {
		now, ok := Moved(p, from, to)
		if !ok || done[c.layouts().Path(p)] {
			continue
		}
		done[c.layouts().Path(p)] = true
		errs = append(errs, c.moveLayout(p, now, from, to))
		a, b := c.notes(p), c.notes(now)
		errs = append(errs, moveFile(a.pad, b.pad), moveFile(a.sent, b.sent), moveFile(a.links, b.links))
	}

	follow := func(l []string) (out []string, news bool) {
		for _, p := range l {
			now, ok := Moved(p, from, to)
			news = news || ok && now != p
			if !slices.ContainsFunc(out, func(q string) bool { return SamePath(q, now) }) {
				out = append(out, now)
			}
		}
		return out, news
	}
	if l, news := follow(recent); news && readable[0] {
		errs = append(errs, c.write("projects.json", l))
	}
	l, news := follow(open.Projects)
	current, ok := Moved(open.Current, from, to)
	used := map[string]int64{}
	for p, at := range open.Used {
		now, _ := Moved(p, from, to)
		used[now] = max(used[now], at)
	}
	if (news || ok && current != open.Current) && readable[1] {
		errs = append(errs, c.write(openFile, openState{Projects: l, Current: current, Used: used}))
	}
	return errors.Join(append(errs, c.moveGitAnswers(from, to), c.moveRunNotes(from, to), c.moveGitPlaces(from, to))...)
}

// moveLayout keeps a project's layout under its new path. Tabs of files
// outside the project have whole paths, which may have moved too.
func (c config) moveLayout(p, now, from, to string) error {
	a, b := c.layouts().Path(p), c.layouts().Path(now)
	raw, err := os.ReadFile(a)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var all map[string]any
	if err := json.Unmarshal(raw, &all); err != nil {
		return moveFile(a, b) // Load says what is wrong with it
	}
	all["layout"] = movedIDs(all["layout"], from, to)
	all["project"] = now
	raw, err = json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if a != b {
		if err := setAside(b); err != nil {
			return err
		}
	}
	if err := dock.WriteFile(b, raw); err != nil || a == b {
		return err
	}
	return os.Remove(a) // it is there under its new name
}

// movedIDs changes the paths in pane ids such as "file:C:/work/a.txt".
func movedIDs(v any, from, to string) any {
	switch v := v.(type) {
	case string:
		if tool, path, ok := strings.Cut(v, ":"); ok && filepath.IsAbs(path) {
			if now, ok := Moved(filepath.FromSlash(path), from, to); ok {
				if strings.Contains(path, "/") {
					now = filepath.ToSlash(now)
				}
				return tool + ":" + now
			}
		}
	case []any:
		for i := range v {
			v[i] = movedIDs(v[i], from, to)
		}
	case map[string]any:
		for k := range v {
			v[k] = movedIDs(v[k], from, to)
		}
	}
	return v
}

func moveFile(a, b string) error {
	if a == b {
		return nil
	}
	if _, err := os.Lstat(a); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := setAside(b); err != nil {
		return err
	}
	return os.Rename(a, b)
}

// setAside gives a file that is in the way another name.
func setAside(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for i := 1; i < 1000; i++ {
		name := fmt.Sprintf("%s.old%d", path, i)
		if _, err := os.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return os.Rename(path, name)
		}
	}
	return fmt.Errorf("too many old files beside %s", path)
}

// ProjectMoved is MoveProject for the settings of a window that is open. The
// project itself is not: see CloseProjectThen.
func (w *Window) ProjectMoved(from, to string) error {
	err := MoveProject(w.o.ConfigDir, from, to)
	for i, p := range w.shared.recent {
		w.shared.recent[i], _ = Moved(p, from, to)
	}
	for _, p := range w.list {
		if p.wb == nil {
			p.path, _ = Moved(p.path, from, to) // one that was not shown yet
		}
	}
	if w.back.path != "" {
		w.back.path, _ = Moved(w.back.path, from, to)
	}
	w.changed()
	return err
}

// CloseProjectThen is CloseProject by a program that has its own reason, and
// has settled already what WindowConfig.Leave would ask. what names it on the
// button of a question about work that would stop or be lost. then runs once
// the project is closed; not at all when the user cancels.
func (w *Window) CloseProjectThen(path, what string, then func()) {
	if p := w.find(path); p != nil && path != "" {
		w.settle([]*openProject{p}, what, func() {
			at := slices.Index(w.list, p)
			if w.remove([]*openProject{p}) {
				w.back.path, w.back.at = p.path, at // when it is opened again, under a new name too
				then()
			}
		})
	}
}

// NameProblem says what is wrong with a name for a new file or folder, "" for
// nothing.
func NameProblem(name string) string { return badName(name) }

// CloudSynced reports whether a folder looks like a cloud service keeps it in
// step, by its path alone.
func CloudSynced(path string) bool { return cloudSynced(path, cloudRoots()) }
