// Package runs has the programs that a project is run with: configurations
// kept in a file of the project, what else its files offer, and the command
// that comes out. It reads and writes files and starts nothing.
//
// A file of configurations comes with a project, so somebody else may have
// written it. A program that starts one shows the user the command before, and
// asks again when Program.Print has changed.
package runs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is what a configuration runs. It is also the name of the field that
// says so in the file.
type Kind string

const (
	Go      Kind = "go"      // What is a package or a file, for "go run"
	NPM     Kind = "npm"     // a script of package.json
	Make    Kind = "make"    // a target
	Command Kind = "command" // a line for the system's shell
)

// Kinds are all of them.
var Kinds = []Kind{Go, NPM, Make, Command}

// Config is something to run.
type Config struct {
	Name   string
	Kind   Kind
	What   string
	Args   string // split at spaces, with quotes
	Folder string // from the project's, with "/"; "" is the project's own
	Env    []Var
	// Bad says why it can't be used, "" if it can. It stays in the file as it
	// is.
	Bad string

	raw  []byte            // of a bad one
	rest map[string][]byte // fields that this package does not know
}

// Var is a variable of the environment.
type Var struct {
	Name, Value string
	// Elsewhere says that the file has only the name: the value is kept
	// outside the project.
	Elsewhere bool
}

// ID names what is run: a configuration by its name, what has none by all of
// it. Parse is the way back.
func (c Config) ID() string {
	if c.Name != "" {
		return "=" + c.Name
	}
	return string(c.Kind) + ":" + c.Folder + ":" + c.What
}

// Parse is the configuration that an ID stands for. Of one with a name there
// is only the name: the file has the rest.
func Parse(id string) (c Config, ok bool) {
	if name, is := strings.CutPrefix(id, "="); is {
		return Config{Name: name}, name != ""
	}
	p := strings.SplitN(id, ":", 3)
	if len(p) != 3 || !slices.Contains(Kinds, Kind(p[0])) || p[2] == "" {
		return c, false
	}
	return Config{Kind: Kind(p[0]), Folder: p[1], What: p[2]}, true
}

// Title is the name, or one made from what it runs.
func (c Config) Title() string {
	if c.Name != "" {
		return c.Name
	}
	t := c.What
	if c.Kind == Go {
		t = path.Base(path.Join("/", c.Folder, c.What))
		if t == "/" {
			t = "go run ."
		}
		return t
	}
	if c.Folder != "" {
		t += " (" + c.Folder + ")"
	}
	return t
}

// Program is what is started.
type Program struct {
	Command string // a full path
	Args    []string
	Dir     string
	Env     []Var // to be added to the environment, all with their values

	// Line is the command as somebody would type it.
	Line string
	// Also is what else will run, a line each: what an npm script says.
	Also []string

	print string
}

// Print stands for all that the project says about the program. Another
// command, folder, script or value from the file gives another Print; a value
// that is kept elsewhere does not count.
func (p Program) Print() string { return p.print }

// MissingError names variables that have no value.
type MissingError struct{ Names []string }

func (e *MissingError) Error() string {
	if len(e.Names) == 1 {
		return e.Names[0] + " has no value on this PC."
	}
	return strings.Join(e.Names, ", ") + " have no values on this PC."
}

// Hidden reports whether a text has something that can't be seen: signs that
// steer a terminal, that have no width or that turn the direction.
func Hidden(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r != ' ' && unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co) ||
			strings.ContainsRune("\u115f\u1160\u2800\u3164\uffa0", r) {
			return true
		}
	}
	return false
}

// Check says what is wrong with a configuration, "" if nothing is. It looks at
// no file.
func (c Config) Check() string {
	what := map[Kind]string{Go: "the package", NPM: "the script", Make: "the target", Command: "the command"}[c.Kind]
	for _, t := range []string{c.Name, c.What, c.Args, c.Folder} {
		if Hidden(t) {
			return "It has signs that can't be seen."
		}
	}
	switch {
	case what == "":
		return "It is not known what it runs."
	case strings.TrimSpace(c.What) == "":
		return "Say " + what + "."
	case c.Kind != Command && strings.HasPrefix(c.What, "-"):
		return "The name of " + what + " can't begin with \"-\"."
	}
	if _, err := Split(c.Args); err != nil && c.Kind != Command {
		return err.Error()
	}
	for i, v := range c.Env {
		switch {
		case v.Name == "" || strings.ContainsAny(v.Name, "= ") || Hidden(v.Name):
			return "\"" + strings.ToValidUTF8(v.Name, "?") + "\" can't be the name of a variable."
		case Hidden(v.Value):
			return "The value of " + v.Name + " has signs that can't be seen."
		case slices.ContainsFunc(c.Env[:i], func(o Var) bool { return sameVar(o.Name, v.Name) }):
			return v.Name + " is there twice."
		}
	}
	return ""
}

func sameVar(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// Split takes arguments apart at spaces. Quotes keep some together; within
// double ones \" is a quote, and \\" a backslash at the end.
func Split(s string) (out []string, err error) {
	var b strings.Builder
	quote, some := rune(0), false
	r := []rune(s)
	for i := 0; i < len(r); i++ {
		switch c := r[i]; {
		case quote == '"' && c == '\\':
			n := 1
			for i+n < len(r) && r[i+n] == '\\' {
				n++
			}
			i += n - 1
			if i+1 < len(r) && r[i+1] == '"' {
				if n%2 == 1 {
					b.WriteString(strings.Repeat(`\`, n/2) + `"`)
					i++
					break
				}
				n /= 2
			}
			b.WriteString(strings.Repeat(`\`, n))
		case quote != 0 && c == quote:
			quote = 0
		case quote == 0 && (c == '"' || c == '\''):
			quote, some = c, true
		case quote == 0 && c == ' ':
			if some {
				out = append(out, b.String())
				b.Reset()
				some = false
			}
		default:
			b.WriteRune(c)
			some = true
		}
	}
	if quote != 0 {
		return nil, errors.New("A quote in the arguments is not closed.")
	}
	if some {
		out = append(out, b.String())
	}
	return out, nil
}

// Dir is the folder that it runs in.
func (c Config) Dir(project string) string {
	f := filepath.FromSlash(c.Folder)
	if filepath.IsAbs(f) {
		return filepath.Clean(f)
	}
	return filepath.Join(project, f)
}

// Resolve makes the command. look finds a program by its name, as
// exec.LookPath does, and env has the values of the variables which are not in
// the file (value, and whether there is one). A *MissingError comes with the
// program all the same.
func (c Config) Resolve(project string, look func(string) (string, error), env func(name string) (string, bool)) (Program, error) {
	if c.Bad != "" {
		return Program{}, errors.New(c.Bad)
	}
	if why := c.Check(); why != "" {
		return Program{}, errors.New(why)
	}
	p := Program{Dir: c.Dir(project)}
	if remote(p.Dir) && !remote(project) {
		return p, errors.New("Its folder is on another computer: " + p.Dir)
	}
	if fi, err := os.Stat(p.Dir); err != nil || !fi.IsDir() {
		return p, errors.New("Its folder is not there: " + p.Dir)
	}
	args, _ := Split(c.Args)
	name := ""
	switch c.Kind {
	case Go:
		name = "go"
		p.Args = append([]string{"run", goPackage(p.Dir, c.What)}, args...)
	case NPM:
		pkg, err := readPackage(filepath.Join(p.Dir, packageFile))
		if err != nil {
			return p, err
		}
		if _, ok := pkg.script(c.What); !ok {
			return p, fmt.Errorf("There is no script %q in %s.", c.What, filepath.Join(p.Dir, packageFile))
		}
		for _, n := range []string{"pre" + c.What, c.What, "post" + c.What} {
			if text, ok := pkg.script(n); ok {
				p.Also = append(p.Also, n+": "+visible(text))
			}
		}
		name = manager(project, p.Dir)
		p.Args = []string{"run", c.What}
		if len(args) > 0 && name == "npm" {
			p.Args = append(p.Args, "--") // the others pass on what follows
		}
		p.Args = append(p.Args, args...)
	case Make:
		name = "make"
		p.Args = append([]string{c.What}, args...)
	case Command:
		p.Line = c.What
		if a := strings.TrimSpace(c.Args); a != "" {
			p.Line += " " + a
		}
		p.Command, p.Args = shell(p.Line)
	}
	if name != "" {
		p.Line = name
		for _, a := range p.Args {
			p.Line += " " + quoted(a)
		}
		var err error
		if p.Command, err = look(name); err != nil {
			return p, errors.New(name + " was not found on the PATH.")
		}
	}
	sum := []string{string(c.Kind), p.Line, c.Folder}
	sum = append(sum, p.Also...)
	var missing []string
	for _, v := range c.Env {
		if !v.Elsewhere {
			sum = append(sum, v.Name+"="+v.Value)
		} else {
			sum = append(sum, v.Name)
			value, ok := env(v.Name)
			if !ok {
				missing = append(missing, v.Name)
				continue
			}
			v.Value = value
		}
		p.Env = append(p.Env, v)
	}
	h := sha256.New()
	for _, t := range sum {
		fmt.Fprintf(h, "%d:%s", len(t), t)
	}
	p.print = hex.EncodeToString(h.Sum(nil))
	if len(missing) > 0 {
		return p, &MissingError{missing}
	}
	return p, nil
}

// shell is the system's, with a line for it. On Windows cmd takes what follows
// /c as it is: whoever starts it must not quote the line.
func shell(line string) (string, []string) {
	if runtime.GOOS == "windows" {
		root := os.Getenv("SystemRoot")
		if root == "" {
			root = `C:\Windows`
		}
		return filepath.Join(root, "System32", "cmd.exe"), []string{"/d", "/s", "/c", line}
	}
	return "/bin/sh", []string{"-c", line}
}

// goPackage is how go wants it: a folder without "./" is a package of the
// standard library for it.
func goPackage(dir, what string) string {
	if strings.HasPrefix(what, ".") || filepath.IsAbs(what) || strings.HasSuffix(what, ".go") {
		return what
	}
	if fi, err := os.Stat(filepath.Join(dir, filepath.FromSlash(what))); err == nil && fi.IsDir() {
		return "./" + what
	}
	return what
}

// remote: the path leads to another computer.
func remote(p string) bool { return strings.HasPrefix(filepath.ToSlash(p), "//") }

func quoted(a string) string {
	if a != "" && !strings.ContainsAny(a, " \"'&|<>;()$`*?") {
		return a
	}
	return `"` + strings.ReplaceAll(a, `"`, `\"`) + `"`
}

// visible is a text in one line, with what can't be seen written out.
func visible(s string) string {
	if !Hidden(s) {
		return s
	}
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\ufffd") {
		if Hidden(string(r)) {
			fmt.Fprintf(&b, "<U+%04X>", r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
