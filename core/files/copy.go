package files

import (
	"errors"
	"io/fs"
	"time"
)

// ErrStopped is Copy's answer when moved said no.
var ErrStopped = errors.New("it was stopped")

// Copy copies one file with contents of its own (see Plain) to a name that
// nobody has; else it is fs.ErrExist. The copy has the time of the last change
// and, as far as the system has them, the attributes and what else the file
// holds beside its contents: on Windows the mark of a file from the internet
// among that. moved is told how many bytes are done, now and then, and stops
// it with false. What is there after an error is taken away again.
func Copy(from, to string, moved func(done int64) bool) error { return copyFile(from, to, moved) }

// Place gives a file or a folder another name in the same folder or drive, if
// nobody has that; else it is fs.ErrExist. Windows refuses for as long as a
// program looks at what has just been written, often a virus scanner: it tries
// again for two seconds.
func Place(from, to string) error {
	err := place(from, to)
	for wait := 10 * time.Millisecond; busy(err) && !errors.Is(err, fs.ErrExist) && wait < 1500*time.Millisecond; wait *= 2 {
		time.Sleep(wait)
		err = place(from, to)
	}
	return err
}

// Full reports whether an error says that there is no room left.
func Full(err error) bool { return full(err) }
