package runs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/build/constraint"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/folder"
)

// Found is what a project's files offer to run. None of it has a name.
type Found struct {
	Go, NPM, Make []Config
	Limited       bool // there is more
}

const (
	mostFound   = 100     // of a kind
	mostWalked  = 100_000 // files
	packageFile = "package.json"
)

// Suggest looks through the project's files, without those that Git is told to
// ignore. It reads their names, the beginning of Go files, package.json and the
// Makefile at the top.
func Suggest(ctx context.Context, project string) (Found, error) {
	var out Found
	mods := map[string]bool{}       // folders with a go.mod
	source := map[string][]string{} // Go files by folder
	var goDirs, packages []string   // in their order
	r, err := folder.Walk(ctx, project, folder.Options{Max: mostWalked}, func(p string) bool {
		dir, name := path.Split(p)
		dir = strings.TrimSuffix(dir, "/")
		switch {
		case name == packageFile:
			packages = append(packages, dir)
		case name == "go.mod":
			mods[dir] = true
		case strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && !skipped(dir) && name[0] != '_' && name[0] != '.':
			if source[dir] == nil {
				goDirs = append(goDirs, dir)
			}
			source[dir] = append(source[dir], name)
		}
		return true
	})
	if err != nil {
		return out, err
	}
	out.Limited = r.Limited
	add := func(list *[]Config, c Config) {
		if len(*list) >= mostFound {
			out.Limited = true
		} else if c.Check() == "" && !strings.Contains(c.Folder, ":") {
			*list = append(*list, c)
		}
	}
	for _, dir := range goDirs {
		mod, ok := module(mods, dir)
		if !ok || ctx.Err() != nil {
			continue
		}
		if slices.ContainsFunc(source[dir], func(name string) bool { return isMain(filepath.Join(project, filepath.FromSlash(dir), name)) }) {
			what := "."
			if rel := strings.TrimPrefix(strings.TrimPrefix(dir, mod), "/"); rel != "" {
				what = "./" + rel
			}
			add(&out.Go, Config{Kind: Go, Folder: mod, What: what})
		}
	}
	for _, dir := range packages {
		p, err := readPackage(filepath.Join(project, filepath.FromSlash(dir), packageFile))
		if err != nil {
			continue
		}
		for _, s := range p.scripts {
			// npm runs these by itself, around another.
			if n, ok := strings.CutPrefix(s[0], "pre"); ok && p.has(n) {
				continue
			}
			if n, ok := strings.CutPrefix(s[0], "post"); ok && p.has(n) {
				continue
			}
			add(&out.NPM, Config{Kind: NPM, Folder: dir, What: s[0]})
		}
	}
	for _, name := range []string{"GNUmakefile", "makefile", "Makefile"} {
		if b, err := small(filepath.Join(project, name)); err == nil {
			for _, t := range targets(string(b)) {
				add(&out.Make, Config{Kind: Make, What: t})
			}
			break // it is the one that make takes
		}
	}
	return out, ctx.Err()
}

// skipped: go does not look into a folder of that kind.
func skipped(dir string) bool {
	for _, p := range strings.Split(dir, "/") {
		if p == "testdata" || p == "vendor" || strings.HasPrefix(p, "_") || strings.HasPrefix(p, ".") && p != "." {
			return true
		}
	}
	return false
}

// module is the folder of the nearest go.mod.
func module(mods map[string]bool, dir string) (string, bool) {
	for {
		if mods[dir] {
			return dir, true
		}
		if dir == "" {
			return "", false
		}
		i := strings.LastIndexByte(dir, '/')
		dir = dir[:max(i, 0)]
	}
}

// isMain reports whether a Go file belongs to a program and is built here.
func isMain(name string) bool {
	base := strings.TrimSuffix(filepath.Base(name), ".go")
	for _, os := range []string{"windows", "linux", "darwin", "js", "wasip1", "android", "ios", "freebsd", "openbsd", "netbsd", "plan9", "solaris"} {
		if os != runtime.GOOS && (strings.HasSuffix(base, "_"+os) || strings.Contains(base, "_"+os+"_")) {
			return false
		}
	}
	fi, err := os.Lstat(name)
	if err != nil || !files.Plain(fi) || files.Online(fi) {
		return false
	}
	f, err := files.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 32<<10) // comments can come first
	n, _ := f.Read(b)
	return mainClause(string(b[:n]))
}

// mainClause looks for "package main" after the comments, of which one can say
// that the file is for something else.
func mainClause(s string) bool {
	s = strings.TrimPrefix(s, "\ufeff")
	for {
		s = strings.TrimLeft(s, " \t\r\n;")
		if strings.HasPrefix(s, "//") {
			line, rest, _ := strings.Cut(s, "\n")
			if constraint.IsGoBuild(strings.TrimSpace(line)) {
				if x, err := constraint.Parse(strings.TrimSpace(line)); err == nil && !x.Eval(tag) {
					return false
				}
			}
			s = rest
			continue
		}
		if strings.HasPrefix(s, "/*") {
			_, rest, ok := strings.Cut(s[2:], "*/")
			if !ok {
				return false
			}
			s = rest
			continue
		}
		f := strings.FieldsFunc(s[:min(len(s), 80)], func(r rune) bool { return strings.ContainsRune(" \t\r\n;/", r) })
		return len(f) >= 2 && f[0] == "package" && f[1] == "main"
	}
}

func tag(t string) bool {
	switch t {
	case runtime.GOOS, runtime.GOARCH, "gc", "cgo":
		return true
	case "unix":
		return runtime.GOOS != "windows" && runtime.GOOS != "js"
	}
	return strings.HasPrefix(t, "go1.")
}

// packageJSON is what counts here of a package.json.
type packageJSON struct {
	scripts [][2]string // name and text, in their order
	manager string
}

func readPackage(name string) (p packageJSON, err error) {
	b, err := small(name)
	if err != nil {
		return p, err
	}
	var top struct {
		Scripts        json.RawMessage `json:"scripts"`
		PackageManager any             `json:"packageManager"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &top); err != nil {
		return p, fmt.Errorf("%s can't be read: %w", name, err)
	}
	if m, ok := top.PackageManager.(string); ok {
		p.manager, _, _ = strings.Cut(m, "@")
	}
	d := json.NewDecoder(bytes.NewReader(top.Scripts))
	if t, _ := d.Token(); t != json.Delim('{') {
		return p, nil
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			break
		}
		var v any
		if d.Decode(&v) != nil {
			break
		}
		if text, ok := v.(string); ok {
			p.scripts = append(p.scripts, [2]string{k.(string), text})
		}
	}
	return p, nil
}

// script is the text of a script. Of two with one name the last counts.
func (p packageJSON) script(name string) (text string, ok bool) {
	for _, s := range p.scripts {
		if s[0] == name {
			text, ok = s[1], true
		}
	}
	return text, ok
}

func (p packageJSON) has(name string) bool { _, ok := p.script(name); return ok }

// manager is the program that runs the scripts of a folder: the one whose lock
// file is nearest, up to the project's folder.
func manager(project, dir string) string {
	for {
		for _, l := range [][2]string{{"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"package-lock.json", "npm"}} {
			if _, err := os.Lstat(filepath.Join(dir, l[0])); err == nil {
				return l[1]
			}
		}
		if p, err := readPackage(filepath.Join(dir, packageFile)); err == nil && slices.Contains([]string{"npm", "pnpm", "yarn", "bun"}, p.manager) {
			return p.manager
		}
		up := filepath.Dir(dir)
		if rel, err := filepath.Rel(project, up); err != nil || !filepath.IsLocal(rel) || up == dir {
			return "npm"
		}
		dir = up
	}
}

// targets are those of a Makefile that somebody would ask for: the phony ones
// if it names any, else all that are no patterns.
func targets(s string) []string {
	var all []string
	phony := map[string]bool{}
	define := false
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\\\n", " ")
	for _, line := range strings.Split(s, "\n") {
		switch first, _, _ := strings.Cut(strings.TrimSpace(line), " "); {
		case first == "define":
			define = true
		case first == "endef":
			define = false
			continue
		}
		if define || line == "" || line[0] == '\t' || line[0] == '#' {
			continue
		}
		line, _, _ = strings.Cut(line, "#")
		left, right, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(strings.TrimLeft(right, ":"), "=") || strings.ContainsAny(left, "=$%\"'()") {
			continue
		}
		names := strings.Fields(left)
		if len(names) == 1 && names[0] == ".PHONY" {
			for _, n := range strings.Fields(right) {
				phony[n] = true
			}
			continue
		}
		if value := strings.TrimSpace(right); strings.Contains(value, "=") && !strings.Contains(value, ";") {
			continue // a variable of the target's own
		}
		for _, n := range names {
			if n[0] != '.' && !slices.Contains(all, n) {
				all = append(all, n)
			}
		}
	}
	if len(phony) > 0 {
		all = slices.DeleteFunc(all, func(n string) bool { return !phony[n] })
	}
	return all
}
