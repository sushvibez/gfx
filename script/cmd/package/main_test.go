package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
)

// fixture cooks one asset and writes a fake runtime library.
func fixture(t *testing.T) (cooked, lib string) {
	t.Helper()
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "greeting.bin"), []byte("hello, package"), 0o644)
	cooked = filepath.Join(tmp, "cooked")
	if _, err := content.Cook(src, cooked, content.Options{NoMetaWrite: true}); err != nil {
		t.Fatal(err)
	}
	lib = filepath.Join(tmp, "libfake.so")
	os.WriteFile(filepath.Join(tmp, "libfake.so"), []byte("fake runtime"), 0o644)
	return cooked, lib
}

func makePackage(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds a program")
	}
	cooked, lib := fixture(t)
	out := filepath.Join(t.TempDir(), "pkg")
	var log bytes.Buffer
	err := run([]string{"-name", "hello", "-pkg", "./script/cmd/package/testdata/hello", "-module", "../../..",
		"-cooked", cooked, "-runtime", lib, "-o", out}, &log)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// launch copies the package to a clean directory and runs it from yet
// another one with an empty environment: nothing of the source tree, the
// Go toolchain or the cook is reachable.
func launch(t *testing.T, pkg string) (string, int) {
	t.Helper()
	clean := filepath.Join(t.TempDir(), "shipped")
	if err := copyTree(pkg, clean); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(clean, "bin", "hello")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command(exe)
	cmd.Dir = t.TempDir()
	cmd.Env = []string{}
	var outb, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outb, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return outb.String() + errb.String(), code
}

// Roadmap G-14: the package runs from a clean directory with only its
// declared runtime dependencies.
func TestPackageLaunchesClean(t *testing.T) {
	pkg := makePackage(t)
	info, err := content.VerifyPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Runtime) != 1 || info.Runtime[0] != "lib/libfake.so" || info.Content != "data" {
		t.Fatalf("package.json: %+v", info)
	}
	out, code := launch(t, pkg)
	want := "hello, package | fake runtime | build " + info.BuildID.String()[:12]
	if code != 0 || strings.TrimSpace(out) != want {
		t.Fatalf("launch: exit %d, %q; want %q", code, out, want)
	}
	// The build ID is the file list's: the same inputs give the same ID.
	if info.BuildID != content.BuildIDOf(info.Files) {
		t.Fatal("build ID is not the file list's")
	}
}

// Roadmap G-14: a missing artifact is diagnosed before launch, naming it
// and the asset that needs it; a damaged one too.
func TestMissingArtifactDiagnosedPreLaunch(t *testing.T) {
	pkg := makePackage(t)
	info, _ := content.VerifyPackage(pkg)
	var asset string
	for _, f := range info.Files {
		if strings.HasPrefix(f.Path, "data/") && f.Path != "data/manifest.json" {
			asset = f.Path
		}
	}
	os.Remove(filepath.Join(pkg, filepath.FromSlash(asset)))
	var log bytes.Buffer
	err := run([]string{"verify", pkg}, &log)
	if !errors.Is(err, content.ErrMissing) || !strings.Contains(err.Error(), asset+" (asset ") || !strings.Contains(err.Error(), "greeting.bin) is missing") {
		t.Fatalf("verify: %v", err)
	}
	out, code := launch(t, pkg)
	if code != 3 || !strings.Contains(out, "pre-launch") || !strings.Contains(out, asset) {
		t.Fatalf("launch without %s: exit %d, %q", asset, code, out)
	}
	// A damaged runtime library is caught the same way.
	pkg2 := makePackage(t)
	os.WriteFile(filepath.Join(pkg2, "lib", "libfake.so"), []byte("tampered"), 0o644)
	out, code = launch(t, pkg2)
	if code != 3 || !strings.Contains(out, "lib/libfake.so is damaged") {
		t.Fatalf("damaged runtime: exit %d, %q", code, out)
	}
}

// The package command refuses a cook output with an artifact missing,
// naming the asset's source, and leaves no package behind.
func TestPackageRefusesIncompleteCook(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program")
	}
	cooked, lib := fixture(t)
	f, _ := os.Open(filepath.Join(cooked, "manifest.json"))
	m, err := content.ReadManifest(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(cooked, filepath.FromSlash(m.Entries[0].Outputs[0].Path)))
	out := filepath.Join(t.TempDir(), "pkg")
	var log bytes.Buffer
	err = run([]string{"-name", "hello", "-pkg", "./script/cmd/package/testdata/hello", "-module", "../../..",
		"-cooked", cooked, "-runtime", lib, "-o", out}, &log)
	if !errors.Is(err, content.ErrMissing) || !strings.Contains(err.Error(), "greeting.bin") {
		t.Fatalf("incomplete cook: %v", err)
	}
	if _, serr := os.Stat(out); !os.IsNotExist(serr) {
		t.Fatal("a refused package left its directory behind")
	}
}
