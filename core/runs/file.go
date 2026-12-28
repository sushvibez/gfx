package runs

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/sushvibez/gfx/core/files"
)

// Version is the highest version of the file that is understood.
const Version = 1

// File is a project's file of configurations.
type File struct {
	Configs []Config

	path string
	was  []byte // nil: it was not there
	rest map[string][]byte
}

const mostBytes = 1 << 20

// small reads a file of the project that has settings, not one that is a link
// or would have to be fetched.
func small(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	switch {
	case files.Online(fi):
		return nil, errors.New(path + " is not on this PC: a sync client would have to fetch it.")
	case !files.Plain(fi):
		return nil, errors.New(path + " is a link or no file.")
	case fi.Size() > mostBytes:
		return nil, errors.New(path + " is too long.")
	}
	f, err := files.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, mostBytes+1))
}

// Read reads a file. One that is not there has nothing in it.
func Read(path string) (*File, error) {
	f := &File{path: path, rest: map[string][]byte{}}
	b, err := small(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	f.was = b
	bad := func(why string) (*File, error) { return nil, fmt.Errorf("%s can't be read: %s", path, why) }
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return bad(err.Error())
	}
	version := 1
	if v, ok := top["version"]; ok && json.Unmarshal(v, &version) != nil {
		return bad("its version is no number.")
	}
	if version > Version {
		return bad("it is from a newer version of this program.")
	}
	var list []json.RawMessage
	if v, ok := top["configurations"]; ok {
		if err := json.Unmarshal(v, &list); err != nil {
			return bad(err.Error())
		}
	}
	for k, v := range top {
		if k != "version" && k != "configurations" {
			f.rest[k] = v
		}
	}
	for _, raw := range list {
		c := read(raw)
		if c.Bad == "" && f.Named(c.Name) != nil {
			c.Bad = "Another one has this name."
		}
		if c.Bad != "" {
			c.raw = raw
			if Hidden(c.Name) || c.Name == "" {
				c.Name = visible(c.Name)
			}
		}
		f.Configs = append(f.Configs, c)
	}
	return f, nil
}

func read(raw []byte) (c Config) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		c.Bad = "It is no configuration."
		return c
	}
	text := func(k string) string {
		v, ok := m[k]
		delete(m, k)
		var s string
		if ok && json.Unmarshal(v, &s) != nil && c.Bad == "" {
			c.Bad = "Its \"" + k + "\" is no text."
		}
		return s
	}
	c.Name, c.Args, c.Folder = text("name"), text("args"), text("folder")
	for _, k := range Kinds {
		if _, ok := m[string(k)]; !ok {
			continue
		}
		if c.Kind != "" && c.Bad == "" {
			c.Bad = "It says two things to run."
		}
		c.Kind = k
		c.What = text(string(k))
	}
	if v, ok := m["env"]; ok {
		delete(m, "env")
		var env map[string]any
		d := json.NewDecoder(bytes.NewReader(v))
		d.UseNumber()
		if d.Decode(&env) != nil && c.Bad == "" {
			c.Bad = "Its \"env\" is no list of names and values."
		}
		for _, name := range slices.Sorted(maps.Keys(env)) {
			x := Var{Name: name}
			switch v := env[name].(type) {
			case nil:
				x.Elsewhere = true
			case string, json.Number, bool:
				x.Value = fmt.Sprint(v)
			default:
				if c.Bad == "" {
					c.Bad = "The value of a variable is no text."
				}
			}
			c.Env = append(c.Env, x)
		}
	}
	c.rest = map[string][]byte{}
	for k, v := range m {
		c.rest[k] = v
	}
	if c.Bad == "" {
		if c.Name == "" {
			c.Bad = "It has no name."
		} else {
			c.Bad = c.Check()
		}
	}
	return c
}

// Named is the configuration with that name, or nil.
func (f *File) Named(name string) *Config {
	for i := range f.Configs {
		if f.Configs[i].Name == name && f.Configs[i].Bad == "" {
			return &f.Configs[i]
		}
	}
	return nil
}

// Write writes the file, with everything in it that this package does not
// know. It refuses with files.ErrChanged when it is not as it was read any
// more.
func (f *File) Write() error {
	b, err := f.text()
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.path)
	if f.was == nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	// A link in the project would have something outside it written over.
	if fi, err := os.Lstat(dir); err != nil {
		return err
	} else if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return errors.New(dir + " is a link and is left alone.")
	}
	if f.was != nil {
		sum := files.Sum(sha256.Sum256(f.was))
		if _, err := small(f.path); err != nil {
			return err
		}
		if _, err := files.RewriteIf(f.path, b, &sum); err != nil {
			return err
		}
		f.was = b
		return nil
	}
	w, err := os.OpenFile(f.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return files.ErrChanged
	}
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	if err = errors.Join(err, w.Close()); err == nil {
		f.was = b
	}
	return err
}

// object writes the fields in the order they are added.
type object struct {
	b   bytes.Buffer
	err error
}

func (o *object) raw(name string, v []byte) {
	if o.b.Len() == 0 {
		o.b.WriteByte('{')
	} else {
		o.b.WriteByte(',')
	}
	o.b.Write(o.value(name))
	o.b.WriteByte(':')
	o.b.Write(v)
}

func (o *object) value(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false) // "a > b" stays so
	if err := e.Encode(v); err != nil && o.err == nil {
		o.err = err
	}
	return bytes.TrimSpace(b.Bytes())
}

func (o *object) add(name string, v any) { o.raw(name, o.value(v)) }

func (o *object) rest(m map[string][]byte) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		o.raw(k, m[k])
	}
}

func (f *File) text() ([]byte, error) {
	var list bytes.Buffer
	list.WriteByte('[')
	for i, c := range f.Configs {
		if i > 0 {
			list.WriteByte(',')
		}
		if c.raw != nil {
			list.Write(c.raw)
			continue
		}
		var o object
		o.add("name", c.Name)
		o.add(string(c.Kind), c.What)
		if c.Args != "" {
			o.add("args", c.Args)
		}
		if c.Folder != "" {
			o.add("folder", c.Folder)
		}
		if len(c.Env) > 0 {
			env := map[string]any{}
			for _, v := range c.Env {
				if v.Elsewhere {
					env[v.Name] = nil
				} else {
					env[v.Name] = v.Value
				}
			}
			o.add("env", env)
		}
		o.rest(c.rest)
		if o.err != nil {
			return nil, o.err
		}
		list.Write(o.b.Bytes())
		list.WriteByte('}')
	}
	list.WriteByte(']')
	var o object
	o.add("version", Version)
	o.raw("configurations", list.Bytes())
	o.rest(f.rest)
	if o.err != nil {
		return nil, o.err
	}
	o.b.WriteByte('}')
	var out bytes.Buffer
	if err := json.Indent(&out, o.b.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}
