// Package threemf reads 3MF files, the packages that 3D printing programs
// exchange: what the file has built, each part in its place, with its name and
// colour. It follows the 3MF Core Specification, and of the extensions the
// Materials one as far as plain colours go, and the Production one, which keeps
// objects in other parts of the package.
package threemf

import (
	"context"
	"errors"
)

// Model is what a file has built.
type Model struct {
	// Origin is what all points are from, in millimetres as they are.
	Origin [3]float64
	Parts  []Part
	Unit   string // of the file, "millimeter" where it names none

	// Hidden are the objects that the file says are no part of what is made.
	Hidden []Hidden
	Helps  int // how many there are; Hidden has only the first

	// What the file has and the parts do not.
	Skipped     int // triangles with a corner that is not there or is nowhere
	Unplaced    int // objects that the file has and does not build
	Textures    bool
	Mixed       bool // colours mixed from several materials
	Transparent bool
	Beams       bool // lattices of beams
	Slices      bool // layers for the printer; the meshes beside them show, which can be mere boxes
	Lost        bool // colours that are referred to and can't be found, or are there twice
	StandIns    bool // meshes that the file calls coarse or altered, or that have alternatives
	Off         int  // items marked printable="0", which is no part of the format; they show
	// Required are extensions that the file says one has to know, and Recommended
	// ones without which it is not as it is meant; both as far as this package
	// does not read them.
	Required, Recommended []string
	// Broken says which objects were left out, and why: the first few.
	Broken []string
	// Left is how many were.
	Left int
}

// Part is one object in one place.
type Part struct {
	Name    string   // of the object or the nearest one around it, or empty
	In      []string // the names of the objects around it, from the outermost
	Number  string   // the object's part number
	Surface bool     // the file calls it a surface, not a solid
	// Role is what else than a part it may be: by a file that a slicer has put
	// into the package, for which there is no specification, or by a type of
	// object that the format does not have. So it is a part all the same.
	Role      Kind
	Points    [][3]float32
	Color     *[3]uint8  // sRGB, nil for none
	Colors    [][3]uint8 // one to each point where they differ, else nil
	Triangles [][3]uint32
}

// Hidden is an object that is not a part.
type Hidden struct {
	Name string
	Kind Kind
}

// Kind is what an object is for that is not, or may not be, a part.
type Kind string

const (
	Support  Kind = "support"  // made to hold a part while it is printed
	Modifier Kind = "modifier" // changes how a part is printed where it lies
	Negative Kind = "negative" // is taken away from a part
	Other    Kind = "other"    // the file does not say what for
	Unclear  Kind = "unclear"  // the file says it in a word that is not known
)

// Plain is the colour in Part.Colors of points that have none.
var Plain = [3]uint8{0xb4, 0xba, 0xc4}

var (
	// ErrNot is for what is no 3MF file.
	ErrNot = errors.New("threemf: this is no 3MF file")
	// ErrCut is for a package whose list of contents, at its end, is missing.
	ErrCut = errors.New("threemf: the end of the file is missing")
	// ErrLarge is for more than is read: triangles, parts or text.
	ErrLarge = errors.New("threemf: the model is too large")
	// ErrLocked is for a file whose model is encrypted.
	ErrLocked = errors.New("threemf: the model is encrypted")
	// ErrEmpty is for a file that builds nothing.
	ErrEmpty = errors.New("threemf: the file builds nothing")
)

const (
	maxEntries = 20_000  // in the package
	maxText    = 1 << 30 // bytes of all model files, unpacked
	maxSmall   = 16 << 20
	maxToken   = 4 << 20    // bytes of one tag or text
	maxDepth   = 64         // of tags in each other
	maxTags    = 10_000_000 // beside those of points and triangles
	maxLevels  = 64         // of objects in each other
	maxNodes   = 200_000    // uses of objects
	maxParts   = 100_000
	maxObjects = 200_000
	maxColors  = 1 << 20
	maxBroken  = 40
	farAway    = 1e12
)

// Read reads a file with at most so many triangles, counting those of an object
// for each place it is in.
func Read(ctx context.Context, data []byte, triangles int) (*Model, error) {
	p, err := open(ctx, data, 4*triangles+maxTags)
	if err != nil {
		return nil, err
	}
	r := &reader{ctx: ctx, pkg: p, most: triangles, out: &Model{}, files: map[string]*file{}}
	return r.run()
}
