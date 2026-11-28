// Package content gives source assets stable identities and records what
// a cook made of them (roadmap G-07): the first layer of the
// source-to-package pipeline.
//
// # Identity
//
// Every source asset has a content ID, a 128-bit value written as 32 hex
// digits, kept in a sidecar file next to it: "brick.png" has
// "brick.png.meta" (the Godot .import / Unity .meta idea). The rules:
//
//   - The ID belongs to the asset, not its path. Moving or renaming the
//     source together with its .meta keeps the ID, so references to it
//     (scene files, other assets' dependencies) stay valid and its cooked
//     outputs keep their names.
//   - Editing the source keeps the ID and changes its source hash, which
//     invalidates its cooked outputs and those of every asset that depends
//     on it (see the dependency hash).
//   - An asset without a .meta gets the ID derived from its path at that
//     moment (SHA-256 of "gfx-content-id\x00" and the slash-separated path
//     relative to the root, first 16 bytes), and the .meta is written. A
//     clean checkout without metas therefore gets the same IDs every time.
//     Commit the .meta files: after a rename without its .meta, an asset
//     would get a new ID.
//   - Two assets with the same ID (a .meta copied along with its source)
//     are an error naming both paths.
//
// # Manifest
//
// A Manifest lists every asset of a cook in a deterministic order: by
// source path, compared byte-wise after converting to forward slashes,
// never by filesystem order. Each entry records the asset's ID, kind,
// source path and SHA-256, the IDs it depends on (sorted), its dependency
// hash and its outputs (sorted by path, each with size and SHA-256). The
// encoding has no timestamps or machine paths, so two clean cooks of the
// same sources with the same tool and profile are byte-for-byte equal.
//
// The dependency hash of an asset is the SHA-256 of: the manifest format
// version, the cooker's name and version for its kind, the profile, the
// asset's kind and source hash, and the dependency hashes of its
// dependencies in ID order. Equal dependency hashes mean the cooked
// outputs can be reused; any change below an asset changes it.
package content

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
)

// ID is a content ID.
type ID [16]byte

// String is the ID as 32 lowercase hex digits.
func (id ID) String() string { return hex.EncodeToString(id[:]) }

// IsZero reports whether id is unset.
func (id ID) IsZero() bool { return id == ID{} }

// ParseID reads an ID written by String.
func ParseID(s string) (ID, error) {
	var id ID
	b, err := hex.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != len(id) {
		return id, fmt.Errorf("content: %q is not a 32-digit hex content ID", s)
	}
	copy(id[:], b)
	if id.IsZero() {
		return id, errors.New("content: the zero content ID is reserved")
	}
	return id, nil
}

// MarshalText and UnmarshalText make an ID a JSON string.
func (id ID) MarshalText() ([]byte, error) { return []byte(id.String()), nil }

func (id *ID) UnmarshalText(b []byte) error {
	v, err := ParseID(string(b))
	if err != nil {
		return err
	}
	*id = v
	return nil
}

// PathID is the ID an asset at rel (relative to the content root) gets
// when it has no .meta yet.
func PathID(rel string) ID {
	sum := sha256.Sum256([]byte("gfx-content-id\x00" + CleanPath(rel)))
	var id ID
	copy(id[:], sum[:16])
	return id
}

// CleanPath is the form every path in a manifest takes: relative,
// forward slashes, cleaned. A path leaving the root is returned as is,
// for the caller to reject.
func CleanPath(rel string) string {
	return path.Clean(strings.ReplaceAll(rel, `\`, "/"))
}

// Hash is a SHA-256 digest, written as 64 hex digits.
type Hash [32]byte

func (h Hash) String() string { return hex.EncodeToString(h[:]) }

func (h Hash) MarshalText() ([]byte, error) { return []byte(h.String()), nil }

func (h *Hash) UnmarshalText(b []byte) error {
	v, err := hex.DecodeString(string(b))
	if err != nil || len(v) != len(h) {
		return fmt.Errorf("content: %q is not a SHA-256", b)
	}
	copy(h[:], v)
	return nil
}

// HashBytes is the SHA-256 of b.
func HashBytes(b []byte) Hash { return sha256.Sum256(b) }
