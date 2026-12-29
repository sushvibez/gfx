package pdf

// Limits. A PDF comes from anywhere, and a small one can ask for any amount
// of memory or time: streams that unpack without end, objects that contain
// themselves, tables with a count nobody checked. Everything the reader
// makes from a file is counted here.

import (
	"context"
	"errors"
	"fmt"
	"math"
)

// What Read and Load refuse a file for.
var (
	ErrNot       = errors.New("pdf: not a PDF file")
	ErrDamaged   = errors.New("pdf: no pages can be found")
	ErrEncrypted = errors.New("pdf: encrypted in a way that is not known here")
	ErrPassword  = errors.New("pdf: it needs a password")
	ErrLarge     = errors.New("pdf: too large")
)

const (
	maxDepth    = 64        // arrays and dictionaries in each other
	maxFilters  = 8         // on one stream
	maxStream   = 256 << 20 // bytes of one stream, unpacked
	maxUnpacked = 1 << 30   // bytes of all streams, while reading or for one page
	maxWork     = 256 << 20 // see spend
	maxObjects  = 2 << 20
	maxPages    = 50_000
	maxNodes    = 200_000 // of the page tree
	maxNumber   = 1e9     // larger numbers count as this
)

// Damaged reports whether anything read so far was damaged: objects that are
// not there, streams that end early or fail their checksum. What was read
// around it is used, and can be wrong.
func (d *Document) Damaged() bool { return d.damaged }

func (d *Document) harm() {
	if d != nil {
		d.damaged = true
	}
}

// catching is off in tests, which want to see a panic.
var catching = true

// caught turns a panic over a file into an error: whoever shows files from
// anywhere should lose the file and not the program.
func caught(err *error) {
	if !catching {
		return
	}
	if r := recover(); r != nil {
		*err = fmt.Errorf("%w (%v)", ErrDamaged, r)
	}
}

// spend counts work in about bytes of memory or of input, and reports
// whether there is some left. It is false once the reading is cancelled.
func (d *Document) spend(n int) bool {
	if d == nil {
		return true
	}
	before := d.work
	d.work += n
	if d.work > maxWork {
		d.large = true
		return false
	}
	if before>>20 != d.work>>20 && d.stopped() {
		return false
	}
	return !d.stop
}

// unpack counts n bytes that came out of a stream.
func (d *Document) unpack(n int) error {
	if d == nil {
		return nil
	}
	d.unpacked += n + 64
	if n > maxStream || d.unpacked > maxUnpacked {
		d.large = true
		return ErrLarge
	}
	if d.stopped() {
		return context.Canceled
	}
	return nil
}

// room is how many bytes the next stream may unpack to.
func (d *Document) room() int {
	if d == nil {
		return maxStream
	}
	return max(min(maxStream, maxUnpacked-d.unpacked), 0)
}

func (d *Document) stopped() bool {
	if d != nil && !d.stop && d.ctx != nil && d.ctx.Err() != nil {
		d.stop = true
	}
	return d != nil && d.stop
}

// begin starts counting anew, for one reading or one page.
func (d *Document) begin(ctx context.Context) {
	d.ctx, d.stop, d.large = ctx, false, false
	d.kept += d.work
	d.work, d.unpacked = 0, 0
	if d.kept > maxWork { // what has been read can be read again
		d.kept = 0
		clear(d.cache)
		clear(d.strms)
	}
}

// number is v made safe to calculate with.
func number(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return max(-maxNumber, min(v, maxNumber))
}
