// Package builds a shippable package of a game (roadmap G-14): the
// executable, a cook output and the declared runtime libraries in one
// directory with a package.json that lists and hashes every file under a
// build ID (see content/package.go for the layout and rules).
//
//	go run ./script/cmd/package -name fps -pkg ./examples/fps -module examples \
//	    -cooked build/cooked -runtime build/wgpu/libwgpu_native.so -o build/pkg/fps
//	go run ./script/cmd/package verify build/pkg/fps
//
// A game calls content.CheckLaunch first thing, so a package with a file
// missing or damaged says which before it loads anything.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/sushvibez/gfx/content"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "package:", err)
		os.Exit(1)
	}
}

// options are the package command's inputs.
type options struct {
	Name, Pkg, Module, Cooked, Out string
	Runtime                        []string
	GOOS, GOARCH                   string
}

func run(args []string, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "verify" {
		if len(args) != 2 {
			return errors.New("usage: package verify DIR")
		}
		info, err := content.VerifyPackage(args[1])
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s: %s build %s, %d files, intact\n", args[1], info.Name, info.BuildID, len(info.Files))
		return nil
	}
	fs := flag.NewFlagSet("package", flag.ContinueOnError)
	var o options
	var rt string
	fs.StringVar(&o.Name, "name", "", "the package and executable name")
	fs.StringVar(&o.Pkg, "pkg", "", "the main package to build (a path relative to -module)")
	fs.StringVar(&o.Module, "module", ".", "the module directory to build in")
	fs.StringVar(&o.Cooked, "cooked", "", "a cook output directory to ship as data/ (optional)")
	fs.StringVar(&rt, "runtime", "", "comma-separated runtime libraries to ship in lib/")
	fs.StringVar(&o.Out, "o", "", "the package directory to write (must not exist, or be empty)")
	fs.StringVar(&o.GOOS, "goos", runtime.GOOS, "target OS")
	fs.StringVar(&o.GOARCH, "goarch", runtime.GOARCH, "target architecture")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if rt != "" {
		o.Runtime = strings.Split(rt, ",")
	}
	info, err := build(o)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: %s build %s, %d files\n", o.Out, info.Name, info.BuildID, len(info.Files))
	return nil
}

// build writes the package; on any error the output directory is removed.
func build(o options) (_ *content.PackageInfo, err error) {
	if o.Name == "" || o.Pkg == "" || o.Out == "" {
		return nil, errors.New("-name, -pkg and -o are required")
	}
	if ents, err := os.ReadDir(o.Out); err == nil && len(ents) > 0 {
		return nil, fmt.Errorf("%s exists and is not empty", o.Out)
	}
	defer func() {
		if err != nil {
			os.RemoveAll(o.Out)
		}
	}()
	exe := "bin/" + o.Name
	if o.GOOS == "windows" {
		exe += ".exe"
	} else if o.GOOS == "js" {
		exe += ".wasm"
	}
	out, err := filepath.Abs(o.Out)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(out, filepath.FromSlash(exe)), o.Pkg)
	cmd.Dir = o.Module
	cmd.Env = append(os.Environ(), "GOOS="+o.GOOS, "GOARCH="+o.GOARCH, "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("go build %s: %v\n%s", o.Pkg, err, b)
	}
	info := content.PackageInfo{Name: o.Name, GOOS: o.GOOS, GOARCH: o.GOARCH, Exe: exe}
	if o.Cooked != "" {
		if _, err := os.Stat(filepath.Join(o.Cooked, "manifest.json")); err != nil {
			return nil, fmt.Errorf("%s is not a cook output (no manifest.json)", o.Cooked)
		}
		if err := copyTree(o.Cooked, filepath.Join(out, "data")); err != nil {
			return nil, err
		}
		info.Content = "data"
	}
	for _, r := range o.Runtime {
		dst := "lib/" + filepath.Base(r)
		if err := copyFile(r, filepath.Join(out, filepath.FromSlash(dst))); err != nil {
			return nil, fmt.Errorf("runtime dependency: %w", err)
		}
		info.Runtime = append(info.Runtime, dst)
	}
	return content.WritePackageInfo(out, info)
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		return copyFile(p, filepath.Join(dst, rel))
	})
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(src); err == nil && st.Mode()&0o111 != 0 {
		mode = 0o755
	}
	return os.WriteFile(dst, b, mode)
}
