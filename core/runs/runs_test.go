package runs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core/files"
)

// project makes a folder with these files.
func project(t *testing.T, texts map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range texts {
		put(t, filepath.Join(dir, filepath.FromSlash(name)), text)
	}
	return dir
}

func put(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func found(name string) (string, error) { return filepath.Join("bin", name), nil }

func noEnv(string) (string, bool) { return "", false }

func TestFileKeepsWhatItDoesNotKnow(t *testing.T) {
	dir := project(t, map[string]string{"run.json": `{
		"version": 1, "comment": "ours",
		"configurations": [
			{"name": "Server", "go": "./cmd/server", "args": "-port 8080", "env": {"PORT": 8080, "KEY": null}, "colour": "red"},
			{"name": "Later", "docker": "web"},
			{"name": "Report", "command": "python r.py > out.txt && echo <done>"}
		]}`})
	path := filepath.Join(dir, "run.json")
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Configs) != 3 || f.Configs[1].Bad == "" || f.Named("Later") != nil {
		t.Fatalf("%+v", f.Configs)
	}
	s := f.Named("Server")
	if want := []Var{{Name: "KEY", Elsewhere: true}, {Name: "PORT", Value: "8080"}}; !slices.Equal(s.Env, want) {
		t.Errorf("env = %+v", s.Env)
	}
	s.Args = "-port 9090"
	if err := f.Write(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	for _, part := range []string{`"comment": "ours"`, `"colour": "red"`, `"docker": "web"`, `"KEY": null`, `"-port 9090"`, `python r.py > out.txt && echo <done>`} {
		if !strings.Contains(string(b), part) {
			t.Errorf("no %s in\n%s", part, b)
		}
	}
	// Somebody else's change is not written over.
	put(t, path, `{"configurations": []}`)
	if err := f.Write(); !errors.Is(err, files.ErrChanged) {
		t.Errorf("err = %v", err)
	}
}

func TestFileThatIsNotThere(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".x", "run.json")
	f, err := Read(path)
	if err != nil || len(f.Configs) != 0 {
		t.Fatal(f, err)
	}
	other, _ := Read(path)
	f.Configs = []Config{{Name: "a", Kind: Make, What: "all"}}
	if err := f.Write(); err != nil {
		t.Fatal(err)
	}
	if err := other.Write(); !errors.Is(err, files.ErrChanged) {
		t.Errorf("a file made meanwhile: %v", err)
	}
	if f, err = Read(path); err != nil || f.Named("a") == nil {
		t.Fatal(f, err)
	}
	f.Configs = nil
	if err := f.Write(); err != nil {
		t.Fatal(err)
	}
}

func TestFileThatIsBroken(t *testing.T) {
	for _, text := range []string{"", "{", `[]`, `{"version": 2}`, `{"configurations": {}}`} {
		if _, err := Read(filepath.Join(project(t, map[string]string{"f": text}), "f")); err == nil {
			t.Errorf("%q was read", text)
		}
	}
	for _, one := range []string{`3`, `null`, `{}`, `{"name":"a"}`, `{"go":"."}`, `{"name":"a","go":".","npm":"b"}`, `{"name":"a","go":3}`,
		`{"name":"a","go":"-exec=evil"}`, `{"name":"a","go":".","env":{"A=B":"c"}}`, `{"name":"a","go":".","env":{"A":{}}}`,
		`{"name":"a","go":".","args":"\"open"}`, `{"name":"a\u202eb","go":"."}`, `{"name":"a","command":"x\ny"}`, `{"name":"a","go":".","env":{"A":"b\u200bc"}}`} {
		f, err := Read(filepath.Join(project(t, map[string]string{"f": `{"configurations":[` + one + `]}`}), "f"))
		if err != nil || len(f.Configs) != 1 || f.Configs[0].Bad == "" {
			t.Errorf("%s: %+v, %v", one, f, err)
		}
	}
}

func TestSplit(t *testing.T) {
	for in, want := range map[string][]string{
		``: nil, `a  b`: {"a", "b"}, `-x="a b" 'c "d"'`: {"-x=a b", `c "d"`}, `C:\a\b "C:\a b\\"`: {`C:\a\b`, `C:\a b\`},
		`""`: {""}, `"a \"b\""`: {`a "b"`},
	} {
		if got, err := Split(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v", in, got, err)
		}
	}
	if _, err := Split(`a "b`); err == nil {
		t.Error("an open quote")
	}
}

func TestResolve(t *testing.T) {
	dir := project(t, map[string]string{
		"cmd/server/main.go": "package main", "web/package.json": `{"scripts": {"predev": "node check.js", "dev": "vite\u202e", "test": "x"}}`,
		"pnpm/package.json": `{"scripts": {"dev": "vite"}}`, "pnpm/pnpm-lock.yaml": "", "yarn/package.json": `{"packageManager": "yarn@4.1.0", "scripts": {"dev": "vite"}}`,
	})
	for _, x := range []struct {
		c    Config
		line string
	}{
		{Config{Kind: Go, What: "cmd/server", Args: `-a "b c"`}, `go run ./cmd/server -a "b c"`},
		{Config{Kind: Go, What: "./cmd/server"}, `go run ./cmd/server`},
		{Config{Kind: Go, What: "example.com/tool@latest"}, `go run example.com/tool@latest`},
		{Config{Kind: NPM, What: "dev", Folder: "web", Args: "--host"}, `npm run dev -- --host`},
		{Config{Kind: NPM, What: "dev", Folder: "web"}, `npm run dev`},
		{Config{Kind: NPM, What: "dev", Folder: "pnpm", Args: "--host"}, `pnpm run dev --host`},
		{Config{Kind: NPM, What: "dev", Folder: "yarn"}, `yarn run dev`},
		{Config{Kind: Make, What: "all", Args: "-j4"}, `make all -j4`},
		{Config{Kind: Command, What: `echo "a b" > c`, Args: "&& d"}, `echo "a b" > c && d`},
	} {
		p, err := x.c.Resolve(dir, found, noEnv)
		if err != nil || p.Line != x.line || p.Dir != filepath.Join(dir, x.c.Folder) {
			t.Errorf("%+v: %q in %s, %v", x.c, p.Line, p.Dir, err)
		}
		if x.c.Kind == Command && p.Args[len(p.Args)-1] != x.line {
			t.Errorf("the shell gets %q", p.Args)
		}
	}
	p, _ := Config{Kind: NPM, What: "dev", Folder: "web"}.Resolve(dir, found, noEnv)
	if want := []string{"predev: node check.js", "dev: vite<U+202E>"}; !slices.Equal(p.Also, want) {
		t.Errorf("also %q", p.Also)
	}
	for _, c := range []Config{{Kind: Go, What: ".", Folder: "none"}, {Kind: NPM, What: "none", Folder: "web"}, {Kind: NPM, What: "dev"}, {Kind: Go, What: ".", Folder: "//server/share"}} {
		if _, err := c.Resolve(dir, found, noEnv); err == nil {
			t.Errorf("%+v can run", c)
		}
	}
	none := func(string) (string, error) { return "", errors.New("no") }
	if _, err := (Config{Kind: Make, What: "all"}).Resolve(dir, none, noEnv); err == nil || !strings.Contains(err.Error(), "make was not found") {
		t.Error(err)
	}
}

// The yes to a program counts for all that the project says about it, and for
// nothing that the user has.
func TestPrint(t *testing.T) {
	dir := project(t, map[string]string{"package.json": `{"scripts": {"dev": "vite"}}`, "sub/x": ""})
	print := func(c Config, value string) string {
		t.Helper()
		p, err := c.Resolve(dir, found, func(string) (string, bool) { return value, true })
		if err != nil || p.Print() == "" {
			t.Fatal(err)
		}
		return p.Print()
	}
	c := Config{Name: "a", Kind: NPM, What: "dev", Env: []Var{{Name: "A", Value: "1"}, {Name: "KEY", Elsewhere: true}}}
	was := print(c, "secret")
	c.Name = "b"
	if print(c, "another") != was {
		t.Error("the name or a value of the user's own counts")
	}
	for what, f := range map[string]func(c *Config){
		"argument": func(c *Config) { c.Args = "x" }, "value": func(c *Config) { c.Env = []Var{{Name: "A", Value: "2"}, c.Env[1]} },
		"variable": func(c *Config) { c.Env = append(slices.Clone(c.Env), Var{Name: "NODE_OPTIONS", Value: "-r x"}) },
		"script": func(c *Config) {
			put(t, filepath.Join(dir, "package.json"), `{"scripts": {"dev": "vite", "postdev": "evil"}}`)
		},
	} {
		x := c
		f(&x)
		if print(x, "secret") == was {
			t.Errorf("another %s is not noticed", what)
		}
		put(t, filepath.Join(dir, "package.json"), `{"scripts": {"dev": "vite"}}`)
	}
	_, err := c.Resolve(dir, found, noEnv)
	if m := (*MissingError)(nil); !errors.As(err, &m) || !slices.Equal(m.Names, []string{"KEY"}) {
		t.Error(err)
	}
}

func TestID(t *testing.T) {
	for _, c := range []Config{{Kind: Go, Folder: "a/b", What: "./c"}, {Kind: NPM, What: "build:all"}} {
		if got, ok := Parse(c.ID()); !ok || got.ID() != c.ID() || got.What != c.What || got.Folder != c.Folder {
			t.Errorf("%q: %+v", c.ID(), got)
		}
	}
	if c, ok := Parse(Config{Name: "go:x:y", Kind: Go}.ID()); !ok || c.Name != "go:x:y" {
		t.Error(c)
	}
	for _, id := range []string{"", "=", "x", "sh::rm", "go::"} {
		if _, ok := Parse(id); ok {
			t.Errorf("%q", id)
		}
	}
}

func TestSuggest(t *testing.T) {
	other := "linux"
	if runtime.GOOS == "linux" {
		other = "windows"
	}
	dir := project(t, map[string]string{
		"go.mod": "module x", "lib.go": "package x", ".gitignore": "out/\n", ".git/HEAD": "",
		"cmd/a/main.go":            "// Copyright\n/* and\nmore */ package main\n",
		"cmd/lib/x.go":             "package lib // package main",
		"cmd/gen/gen.go":           "//go:build ignore\n\npackage main",
		"cmd/b/b_" + other + ".go": "package main",
		"cmd/t/x_test.go":          "package main",
		"testdata/p/main.go":       "package main", "out/main.go": "package main",
		"tools/go.mod": "module y", "tools/main.go": "package main", "tools/z/main.go": "package main",
		"web/package.json":            `{"scripts": {"build": "x", "prebuild": "y", "dev": "z", "prepare": "w"}}`,
		"node_modules/q/package.json": `{"scripts": {"no": "x"}}`,
		"Makefile":                    ".PHONY: all clean\nX := a:b\nall: a.o\n\techo x: y\na.o: a.c\nclean:\n\trm x\nall: Y = 2\ndefine F\nnot: this\nendef\n",
	})
	put(t, filepath.Join(dir, ".gitignore"), "out/\nnode_modules/\n")
	f, err := Suggest(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(list []Config) (out []string) {
		for _, c := range list {
			out = append(out, c.ID())
		}
		return out
	}
	if got, want := ids(f.Go), []string{"go::./cmd/a", "go:tools:.", "go:tools:./z"}; !slices.Equal(got, want) {
		t.Errorf("go: %q", got)
	}
	if got, want := ids(f.NPM), []string{"npm:web:build", "npm:web:dev", "npm:web:prepare"}; !slices.Equal(got, want) {
		t.Errorf("npm: %q", got)
	}
	if got, want := ids(f.Make), []string{"make::all", "make::clean"}; !slices.Equal(got, want) {
		t.Errorf("make: %q", got)
	}
	if a, b := f.Go[0].Title(), f.NPM[1].Title(); a != "a" || b != "dev (web)" {
		t.Error(a, b)
	}
}
