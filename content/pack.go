package content

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Runtime resolution (roadmap G-09): a game opens the directory a cook
// wrote (or a package holding it) and finds its data by content ID, with
// nothing of the source tree around.
//
// The rules:
//
//   - An ID resolves through the manifest to its outputs; an output is
//     read from the pack and checked against the size and hash the
//     manifest recorded, so a damaged or swapped file is an error, never
//     silently used.
//   - Require checks an asset and everything it depends on, transitively,
//     before anything is loaded: a missing or damaged required dependency
//     fails with its ID and the chain that needs it.
//   - Optional data falls back: LoadOptional returns the caller's fallback
//     (and false) when the asset or output is missing or damaged.
//   - Ownership: Acquire returns a Handle holding the bytes and a
//     reference; the pack keeps one copy per output while any handle to it
//     is open, and drops it when the last is Released. Live reports what
//     is held, so a level change can check it released everything.

// ErrMissing is wrapped by every error about absent or damaged content.
var ErrMissing = errors.New("content: missing")

// Pack is an opened cook output.
type Pack struct {
	dir  string
	m    *Manifest
	byID map[ID]*Entry
	held map[string]*held
}

type held struct {
	data []byte
	refs int
}

// OpenPack opens the directory a cook wrote (its manifest.json).
func OpenPack(dir string) (*Pack, error) {
	f, err := os.Open(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("%w: no manifest in %s: %v", ErrMissing, dir, err)
	}
	defer f.Close()
	m, err := ReadManifest(f)
	if err != nil {
		return nil, err
	}
	p := &Pack{dir: dir, m: m, byID: map[ID]*Entry{}, held: map[string]*held{}}
	for i := range m.Entries {
		p.byID[m.Entries[i].ID] = &m.Entries[i]
	}
	return p, nil
}

// Manifest is the pack's manifest.
func (p *Pack) Manifest() *Manifest { return p.m }

// Entry returns an asset's manifest entry.
func (p *Pack) Entry(id ID) (*Entry, bool) {
	e, ok := p.byID[id]
	return e, ok
}

func (p *Pack) output(id ID, name string) (*Entry, Output, error) {
	e, ok := p.byID[id]
	if !ok {
		return nil, Output{}, fmt.Errorf("%w: asset %s is not in the pack", ErrMissing, id)
	}
	for _, o := range e.Outputs {
		if o.Path == id.String()+"/"+name || name == "" && len(e.Outputs) == 1 {
			return e, o, nil
		}
	}
	return e, Output{}, fmt.Errorf("%w: asset %s (%s) has no output %q", ErrMissing, id, e.Source, name)
}

// read loads and verifies one output.
func (p *Pack) read(e *Entry, o Output) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(p.dir, filepath.FromSlash(o.Path)))
	if err != nil {
		return nil, fmt.Errorf("%w: asset %s (%s): %v", ErrMissing, e.ID, e.Source, err)
	}
	if int64(len(b)) != o.Size || HashBytes(b) != o.Hash {
		return nil, fmt.Errorf("%w: asset %s (%s): %s does not match the manifest", ErrMissing, e.ID, e.Source, o.Path)
	}
	return b, nil
}

// Require checks that an asset and all it depends on are in the pack
// with every output intact.
func (p *Pack) Require(id ID) error {
	var visit func(id ID, chain []string) error
	seen := map[ID]bool{}
	visit = func(id ID, chain []string) error {
		if seen[id] {
			return nil
		}
		seen[id] = true
		e, ok := p.byID[id]
		if !ok {
			return fmt.Errorf("%w: required asset %s (needed by %s) is not in the pack", ErrMissing, id, strings.Join(chain, " <- "))
		}
		for _, o := range e.Outputs {
			if _, err := p.read(e, o); err != nil {
				if len(chain) > 0 {
					return fmt.Errorf("%w (needed by %s)", err, strings.Join(chain, " <- "))
				}
				return err
			}
		}
		for _, d := range e.Deps {
			if err := visit(d, chain2(chain, e)); err != nil {
				return err
			}
		}
		return nil
	}
	return visit(id, nil)
}

// chain2 is the chain with e in front: the nearest asset that needs the
// next one first.
func chain2(chain []string, e *Entry) []string {
	return append([]string{fmt.Sprintf("%s (%s)", e.ID, e.Source)}, chain...)
}

// Handle is a reference to a loaded output.
type Handle struct {
	p     *Pack
	key   string
	Data  []byte
	lease *lease // shared by copies of the handle, so a copy cannot release twice
}

// lease is one acquisition.
type lease struct{ done bool }

// Acquire loads an output of an asset (name "" for an asset with exactly
// one output) and holds it until the handle is released.
func (p *Pack) Acquire(id ID, name string) (*Handle, error) {
	e, o, err := p.output(id, name)
	if err != nil {
		return nil, err
	}
	h := p.held[o.Path]
	if h == nil {
		b, err := p.read(e, o)
		if err != nil {
			return nil, err
		}
		h = &held{data: b}
		p.held[o.Path] = h
	}
	h.refs++
	return &Handle{p: p, key: o.Path, Data: h.data, lease: &lease{}}, nil
}

// Release drops the handle's reference; releasing the same acquisition
// again — through the handle or a copy of it — is a no-op.
func (h *Handle) Release() {
	if h == nil || h.lease == nil || h.lease.done {
		return
	}
	h.lease.done = true
	if x := h.p.held[h.key]; x != nil {
		if x.refs--; x.refs <= 0 {
			delete(h.p.held, h.key)
		}
	}
	h.Data = nil
}

// LoadOptional reads an output, or returns fallback and false when the
// asset or output is missing or damaged. The bytes are not held.
func (p *Pack) LoadOptional(id ID, name string, fallback []byte) ([]byte, bool) {
	e, o, err := p.output(id, name)
	if err != nil {
		return fallback, false
	}
	b, err := p.read(e, o)
	if err != nil {
		return fallback, false
	}
	return b, true
}

// Read reads an output (name "" for an asset with exactly one) without
// holding it. Unlike the pack's other methods it may be called from any
// goroutine, so that streaming workers can read while the game uses the pack.
func (p *Pack) Read(id ID, name string) ([]byte, error) {
	e, o, err := p.output(id, name)
	if err != nil {
		return nil, err
	}
	return p.read(e, o)
}

// Live lists the outputs held by open handles, with their reference
// counts.
func (p *Pack) Live() map[string]int {
	out := map[string]int{}
	for k, h := range p.held {
		out[k] = h.refs
	}
	return out
}
