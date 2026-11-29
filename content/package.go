package content

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Packages (roadmap G-14): a game's executable, its cooked content and
// its declared runtime libraries in one directory that runs anywhere it
// is copied, described by package.json.
//
//	package.json   the description below
//	bin/<name>     the executable
//	data/          a cook output (manifest.json and the cooked files)
//	lib/           runtime libraries (wgpu-native), only those declared
//
// The rules:
//
//   - Every file of the package is listed with its size and hash; the
//     build ID is the hash of that list, so two packages with the same ID
//     hold the same bytes.
//   - Every output the content manifest names must be in the file list:
//     the package command refuses to write a package with a missing
//     artifact.
//   - At launch, CheckLaunch verifies the package the running executable
//     sits in before the game loads anything: a missing, damaged or extra
//     executable file is an error naming it (and, for content, the asset
//     and source that need it), not a failure halfway through a level.

// PackageFormat is the package.json version this build writes and reads.
const PackageFormat = 1

// PackageInfo is package.json.
type PackageInfo struct {
	Format   int      `json:"format"`
	Name     string   `json:"name"`
	BuildID  Hash     `json:"buildID"`
	GOOS     string   `json:"goos"`
	GOARCH   string   `json:"goarch"`
	Exe      string   `json:"exe"`               // bin/<name>
	Content  string   `json:"content,omitempty"` // data (a cook output), if any
	Manifest Hash     `json:"contentManifest"`   // the hash of data/manifest.json
	Runtime  []string `json:"runtime,omitempty"` // lib/... the executable needs
	Files    []Output `json:"files"`             // every file but package.json, by path
}

// BuildIDOf is the build ID of a file list (sorted by path).
func BuildIDOf(files []Output) Hash {
	var b bytes.Buffer
	for _, f := range files {
		fmt.Fprintf(&b, "%s\x00%d\x00%s\n", f.Path, f.Size, f.Hash)
	}
	return HashBytes(b.Bytes())
}

// WritePackageInfo finishes a package directory whose bin/, data/ and lib/
// are in place: it lists and hashes every file, checks the content
// manifest's outputs are all there, and writes package.json.
func WritePackageInfo(dir string, info PackageInfo) (*PackageInfo, error) {
	info.Format = PackageFormat
	info.Files = nil
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == "package.json" {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		info.Files = append(info.Files, Output{Path: rel, Size: int64(len(b)), Hash: HashBytes(b)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(info.Files, func(i, j int) bool { return info.Files[i].Path < info.Files[j].Path })
	have := map[string]Output{}
	for _, f := range info.Files {
		have[f.Path] = f
	}
	if _, ok := have[info.Exe]; !ok {
		return nil, fmt.Errorf("%w: the package has no executable %s", ErrMissing, info.Exe)
	}
	for _, r := range info.Runtime {
		if _, ok := have[r]; !ok {
			return nil, fmt.Errorf("%w: declared runtime dependency %s is not in the package", ErrMissing, r)
		}
	}
	if info.Content != "" {
		m, mh, err := readPackageManifest(dir, info.Content)
		if err != nil {
			return nil, err
		}
		info.Manifest = mh
		for _, e := range m.Entries {
			for _, o := range e.Outputs {
				f, ok := have[info.Content+"/"+o.Path]
				if !ok || f.Size != o.Size || f.Hash != o.Hash {
					return nil, fmt.Errorf("%w: %s/%s (asset %s, %s) is missing or does not match the content manifest", ErrMissing, info.Content, o.Path, e.ID, e.Source)
				}
			}
		}
	}
	info.BuildID = BuildIDOf(info.Files)
	b, _ := json.MarshalIndent(info, "", " ")
	if err := os.WriteFile(filepath.Join(dir, "package.json"), append(b, '\n'), 0o644); err != nil {
		return nil, err
	}
	return &info, nil
}

func readPackageManifest(dir, content string) (*Manifest, Hash, error) {
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(content), "manifest.json"))
	if err != nil {
		return nil, Hash{}, fmt.Errorf("%w: no content manifest: %v", ErrMissing, err)
	}
	m, err := ReadManifest(bytes.NewReader(b))
	if err != nil {
		return nil, Hash{}, err
	}
	return m, HashBytes(b), nil
}

// VerifyPackage checks a package directory against its package.json:
// every listed file present with its size and hash, the build ID that of
// the list, the content manifest the one recorded and every output it
// names listed. It returns the description and, on any problem, an error
// wrapping ErrMissing that names every bad file.
func VerifyPackage(dir string) (*PackageInfo, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not a package: %v", ErrMissing, dir, err)
	}
	var info PackageInfo
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&info); err != nil {
		return nil, fmt.Errorf("content: %s/package.json: %w", dir, err)
	}
	if info.Format != PackageFormat {
		return nil, fmt.Errorf("content: package format %d (this build reads %d)", info.Format, PackageFormat)
	}
	// A content file is named with the asset and source it belongs to,
	// when the content manifest can say.
	owner := map[string]string{}
	if info.Content != "" {
		if m, _, err := readPackageManifest(dir, info.Content); err == nil {
			for _, e := range m.Entries {
				for _, o := range e.Outputs {
					owner[info.Content+"/"+o.Path] = fmt.Sprintf(" (asset %s, %s)", e.ID, e.Source)
				}
			}
		}
	}
	var bad []string
	listed := map[string]Output{}
	for _, f := range info.Files {
		listed[f.Path] = f
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.Path)))
		switch {
		case err != nil:
			bad = append(bad, f.Path+owner[f.Path]+" is missing")
		case int64(len(data)) != f.Size || HashBytes(data) != f.Hash:
			bad = append(bad, f.Path+owner[f.Path]+" is damaged (its hash differs from the package's)")
		}
	}
	if BuildIDOf(info.Files) != info.BuildID {
		bad = append(bad, "the file list does not match the build ID")
	}
	if info.Content != "" && len(bad) == 0 {
		m, mh, err := readPackageManifest(dir, info.Content)
		if err != nil {
			return nil, err
		}
		if mh != info.Manifest {
			bad = append(bad, "the content manifest is not the one packaged")
		}
		for _, e := range m.Entries {
			for _, o := range e.Outputs {
				if _, ok := listed[info.Content+"/"+o.Path]; !ok {
					bad = append(bad, fmt.Sprintf("%s/%s (asset %s, %s) is not in the package", info.Content, o.Path, e.ID, e.Source))
				}
			}
		}
	}
	if len(bad) > 0 {
		return &info, fmt.Errorf("%w: package %s (build %s): %s", ErrMissing, info.Name, info.BuildID.String()[:12], strings.Join(bad, "; "))
	}
	return &info, nil
}

// CheckLaunch verifies the package the running executable belongs to
// (bin/<exe> under a directory with package.json) and returns its
// directory and description. An executable that is not in a package (a
// development run) returns "" and no error.
func CheckLaunch() (string, *PackageInfo, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, nil
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	dir := filepath.Dir(filepath.Dir(exe))
	if _, err := os.Stat(filepath.Join(dir, "package.json")); err != nil {
		return "", nil, nil
	}
	info, err := VerifyPackage(dir)
	if err != nil {
		return dir, info, err
	}
	rel, _ := filepath.Rel(dir, exe)
	if filepath.ToSlash(rel) != info.Exe {
		return dir, info, fmt.Errorf("%w: running %s, but the package's executable is %s", ErrMissing, rel, info.Exe)
	}
	return dir, info, nil
}
