package content

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ManifestVersion is the manifest format this package writes and reads.
const ManifestVersion = 1

// Manifest is the record of one cook.
type Manifest struct {
	Version int     `json:"version"`
	Profile string  `json:"profile"` // e.g. "desktop", "web"
	Entries []Entry `json:"entries"` // by source path
}

// Entry is one asset of a cook.
type Entry struct {
	ID         ID       `json:"id"`
	Kind       string   `json:"kind"`
	Source     string   `json:"source"` // relative to the content root, forward slashes
	SourceHash Hash     `json:"sourceHash"`
	Cooker     string   `json:"cooker"` // name@version
	Deps       []ID     `json:"deps,omitempty"`
	DepsHash   Hash     `json:"depsHash"`
	Outputs    []Output `json:"outputs"` // by path
}

// Output is one cooked file, relative to the output root.
type Output struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Hash Hash   `json:"hash"`
}

// Find returns the entry with the ID, or nil.
func (m *Manifest) Find(id ID) *Entry {
	for i := range m.Entries {
		if m.Entries[i].ID == id {
			return &m.Entries[i]
		}
	}
	return nil
}

// Encode writes the manifest deterministically.
func (m *Manifest) Encode() []byte {
	b, _ := json.MarshalIndent(m, "", " ")
	return append(b, '\n')
}

// ReadManifest decodes a manifest, refusing other format versions and
// unknown fields.
func ReadManifest(r io.Reader) (*Manifest, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("content: manifest: %w", err)
	}
	if m.Version != ManifestVersion {
		return nil, fmt.Errorf("content: manifest version %d, this build reads %d", m.Version, ManifestVersion)
	}
	return &m, nil
}

// Asset is a source asset as a Cooker sees it.
type Asset struct {
	ID     ID
	Source string // relative path
	Data   []byte
	// IDOf resolves a dependency's path (as Deps returned it) to its ID.
	IDOf func(rel string) ID
}

// Cooker turns one kind of source into cooked files.
type Cooker interface {
	Kind() string                            // the asset kind it makes ("image", "mesh")
	Name() string                            // stable name, recorded with Version in the manifest
	Version() int                            // bump when the output for the same input changes
	Match(rel string) bool                   // whether a source file is this cooker's
	Deps(a Asset) ([]string, error)          // the sources it reads besides its own, relative to the root
	Cook(a Asset) (map[string][]byte, error) // output name → bytes, stored under <id>/
}

// Options configures Cook.
type Options struct {
	Profile string
	Cookers []Cooker
	// NoMetaWrite leaves the source tree untouched: assets without a
	// .meta use their path IDs without recording them.
	NoMetaWrite bool
	// Full cooks everything; otherwise an asset whose entry in the
	// previous out/manifest.json has the same ID, cooker and dependency
	// hash, and whose outputs are still on disk with their recorded
	// hashes, is reused without cooking.
	Full bool
}

// Report says what a cook did, by source path.
type Report struct {
	Cooked, Reused []string
}

// DefaultCookers are the built-in cookers: images and glTF meshes.
func DefaultCookers() []Cooker {
	return []Cooker{ImageCooker{}, GLTFCooker{}, BlobCooker{}, DataCooker{}}
}

type srcAsset struct {
	Asset
	cooker  Cooker
	deps    []ID
	hash    Hash
	dhash   Hash
	state   int // 0 unvisited, 1 visiting, 2 done (dependency-hash walk)
	depRels []string
	// resolved is each reference as the cooker resolved it ("path\x00id"),
	// in the order the cooker named them.
	resolved []string
}

// Cook reads every source under root that a cooker matches, cooks it into
// out/<id>/, writes out/manifest.json and returns the manifest. Files no
// cooker matches are ignored. The output directory is created; files
// already in it are overwritten, others left alone.
//
// A cook is all or nothing for the output directory: every asset is
// cooked (or reused) and validated first, and only then are the changed
// outputs and the manifest written. A source that fails reports its path
// and leaves the previous outputs and manifest as they were.
func Cook(root, out string, o Options) (*Manifest, error) {
	m, _, err := CookReport(root, out, o)
	return m, err
}

// CookReport is Cook, also saying which assets were cooked and reused.
func CookReport(root, out string, o Options) (*Manifest, Report, error) {
	var rep Report
	m, err := cook(root, out, o, &rep)
	if err != nil {
		return nil, Report{}, err
	}
	return m, rep, nil
}

func cook(root, out string, o Options, rep *Report) (*Manifest, error) {
	if len(o.Cookers) == 0 {
		o.Cookers = DefaultCookers()
	}
	var rels []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || strings.HasSuffix(p, ".meta") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rels = append(rels, CleanPath(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(rels) // byte order of the slash form: the manifest's order

	assets := map[string]*srcAsset{}
	byID := map[ID]string{}
	var order []*srcAsset
	for _, rel := range rels {
		var c Cooker
		for _, k := range o.Cookers {
			if k.Match(rel) {
				c = k
				break
			}
		}
		if c == nil {
			continue
		}
		id, err := assetID(root, rel, !o.NoMetaWrite)
		if err != nil {
			return nil, err
		}
		if other, dup := byID[id]; dup {
			return nil, fmt.Errorf("content: %s and %s have the same content ID %s (a copied .meta?)", other, rel, id)
		}
		byID[id] = rel
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		a := &srcAsset{Asset: Asset{ID: id, Source: rel, Data: data}, cooker: c, hash: HashBytes(data)}
		assets[rel] = a
		order = append(order, a)
	}
	idOf := func(rel string) ID {
		if a := assets[CleanPath(rel)]; a != nil {
			return a.ID
		}
		return ID{}
	}
	for _, a := range order {
		a.IDOf = idOf
		rels, err := a.cooker.Deps(a.Asset)
		if err != nil {
			return nil, fmt.Errorf("content: %s: %w", a.Source, err)
		}
		for _, d := range rels {
			d = CleanPath(d)
			dep := assets[d]
			if dep == nil {
				return nil, fmt.Errorf("content: %s depends on %s, which is not a cookable source", a.Source, d)
			}
			// The resolution itself, in reference order: a cooker writes
			// "this path is that ID" into its output (a glTF's buffer URIs),
			// so two dependencies trading IDs must change the digest even
			// though the set of IDs does not.
			a.resolved = append(a.resolved, d+"\x00"+dep.ID.String())
			if !slices.Contains(a.deps, dep.ID) {
				a.deps = append(a.deps, dep.ID)
			}
		}
		slices.SortFunc(a.deps, func(x, y ID) int { return bytes.Compare(x[:], y[:]) })
	}
	byIDAsset := map[ID]*srcAsset{}
	for _, a := range order {
		byIDAsset[a.ID] = a
	}
	var depsHash func(a *srcAsset) error
	depsHash = func(a *srcAsset) error {
		switch a.state {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("content: dependency cycle through %s", a.Source)
		}
		a.state = 1
		h := sha256.New()
		fmt.Fprintf(h, "gfx-content %d\x00%s@%d\x00%s\x00%s\x00", ManifestVersion, a.cooker.Name(), a.cooker.Version(), o.Profile, a.cooker.Kind())
		// The asset's own ID and each dependency's: an output that names a
		// dependency by ID (a glTF's buffer URI) changes when only the ID
		// does — a source recreated at the same path, same bytes, new
		// sidecar — so the digest must change with it.
		h.Write(a.ID[:])
		h.Write(a.hash[:])
		for _, r := range a.resolved {
			h.Write([]byte(r))
			h.Write([]byte{0})
		}
		for _, d := range a.deps {
			dep := byIDAsset[d]
			if err := depsHash(dep); err != nil {
				return err
			}
			h.Write(d[:])
			h.Write(dep.dhash[:])
		}
		copy(a.dhash[:], h.Sum(nil))
		a.state = 2
		return nil
	}
	var prev *Manifest
	if !o.Full {
		if f, err := os.Open(filepath.Join(out, "manifest.json")); err == nil {
			prev, _ = ReadManifest(f) // an unreadable previous manifest cooks everything
			f.Close()
			if prev != nil && prev.Profile != o.Profile {
				prev = nil
			}
		}
	}
	type write struct {
		path string
		data []byte
	}
	var writes []write
	m := &Manifest{Version: ManifestVersion, Profile: o.Profile, Entries: []Entry{}}
	for _, a := range order {
		if err := depsHash(a); err != nil {
			return nil, err
		}
		cookerID := a.cooker.Name() + "@" + strconv.Itoa(a.cooker.Version())
		if prev != nil {
			if pe := prev.Find(a.ID); pe != nil && pe.DepsHash == a.dhash && pe.Cooker == cookerID && outputsIntact(out, pe.Outputs) {
				e := *pe
				e.Source, e.Deps = a.Source, a.deps // a renamed source keeps its outputs
				m.Entries = append(m.Entries, e)
				rep.Reused = append(rep.Reused, a.Source)
				continue
			}
		}
		files, err := a.cooker.Cook(a.Asset)
		if err != nil {
			return nil, fmt.Errorf("content: cooking %s: %w", a.Source, err)
		}
		rep.Cooked = append(rep.Cooked, a.Source)
		e := Entry{ID: a.ID, Kind: a.cooker.Kind(), Source: a.Source, SourceHash: a.hash,
			Cooker: cookerID, Deps: a.deps, DepsHash: a.dhash}
		names := make([]string, 0, len(files))
		for n := range files {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			if n == "" || strings.Contains(n, "/") || strings.Contains(n, `\`) || n == "." || n == ".." {
				return nil, fmt.Errorf("content: %s cooked an output named %q", a.Source, n)
			}
			p := path.Join(a.ID.String(), n)
			writes = append(writes, write{filepath.Join(out, filepath.FromSlash(p)), files[n]})
			e.Outputs = append(e.Outputs, Output{Path: p, Size: int64(len(files[n])), Hash: HashBytes(files[n])})
		}
		m.Entries = append(m.Entries, e)
	}
	// Everything cooked: now the outputs, then the manifest that names
	// them, so a manifest never points at outputs not yet written.
	for _, w := range writes {
		if err := writeFile(w.path, w.data); err != nil {
			return nil, err
		}
	}
	if err := writeFile(filepath.Join(out, "manifest.json"), m.Encode()); err != nil {
		return nil, err
	}
	return m, nil
}

// outputsIntact reports whether every output is on disk with its recorded
// size and hash.
func outputsIntact(out string, outs []Output) bool {
	for _, o := range outs {
		b, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(o.Path)))
		if err != nil || int64(len(b)) != o.Size || HashBytes(b) != o.Hash {
			return false
		}
	}
	return true
}

func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// meta is the sidecar's content.
type meta struct {
	Version int `json:"version"`
	ID      ID  `json:"id"`
}

// MetaPath is the sidecar of a source file.
func MetaPath(src string) string { return src + ".meta" }

// assetID reads the asset's .meta, or derives its path ID and (when
// write) records it.
func assetID(root, rel string, write bool) (ID, error) {
	p := MetaPath(filepath.Join(root, filepath.FromSlash(rel)))
	b, err := os.ReadFile(p)
	switch {
	case err == nil:
		var m meta
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil {
			return ID{}, fmt.Errorf("content: %s: %w", p, err)
		}
		if m.Version != 1 || m.ID.IsZero() {
			return ID{}, fmt.Errorf("content: %s: version %d, id %s", p, m.Version, m.ID)
		}
		return m.ID, nil
	case errors.Is(err, fs.ErrNotExist):
		id := PathID(rel)
		if write {
			b, _ := json.Marshal(meta{Version: 1, ID: id})
			if err := os.WriteFile(p, append(b, '\n'), 0o644); err != nil {
				return ID{}, err
			}
		}
		return id, nil
	default:
		return ID{}, err
	}
}
