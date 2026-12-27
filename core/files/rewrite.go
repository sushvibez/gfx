package files

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Sum is the SHA-256 of a file's contents.
type Sum = [sha256.Size]byte

// ErrChanged says that a file is not as it was when it was last seen.
// Nothing was written.
var ErrChanged = errors.New("the file was changed by another program")

// Rewrite puts data in place of what is in a file, or makes the file: it is
// written beside it, to the disk, and then takes its place, so that there is
// always either the old file or the new one. The new one keeps what belongs to
// the old: its mode, its extended attributes and, where that is allowed, its
// owner on Unix; its access list, attributes, creation time, compression and
// further streams on Windows. A link stays one, and what it points to is
// written.
//
// A read-only file is refused with fs.ErrPermission, and one that would lose
// something is refused too: see Rewritable. Other names of the file (hard
// links) keep the old contents, and on Windows it belongs to whoever wrote it
// last.
func Rewrite(path string, data []byte) error {
	_, err := rewrite(path, data, true, nil)
	return err
}

// RewriteIf is Rewrite if the file still has the contents with that sum, nil
// for a file that is not there yet, and else ErrChanged. A file that has been
// deleted is made again. mod is the new file's time.
//
// The contents are compared before anything is written, again when all is
// written, and once more in what was taken away: when another program has
// changed the file in the last moment, its text is put back. On Linux nothing
// can come between; on Windows only a file that is moved there between two
// calls of the system. Elsewhere, and on drives without hard links, a change
// just before the last step is not noticed.
func RewriteIf(path string, data []byte, was *Sum) (mod time.Time, err error) {
	return rewrite(path, data, false, was)
}

// Rewritable says why a file can't be rewritten without losing something that
// belongs to it, nil if it can.
func Rewritable(fi fs.FileInfo) error { return losing(fi) }

var (
	errAgain      = errors.New("the file has come or gone meanwhile")
	errNoExchange = errors.New("files can't be exchanged here")
)

// For tests: atSwap is called just before a file takes the other's place,
// and swap does it.
var (
	atSwap = func() {}
	swap   = exchange
)

func rewrite(path string, data []byte, anyway bool, was *Sum) (mod time.Time, err error) {
	if path, err = behind(path); err != nil {
		return mod, err
	}
	for range 5 {
		if mod, err = rewriteOnce(path, data, anyway, was); err != errAgain {
			break
		}
	}
	if err == nil {
		sweep(path)
	}
	return mod, err
}

// behind is what a link points to, or the path itself.
func behind(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err == nil {
		return real, nil
	}
	to, e := os.Readlink(path)
	if e != nil {
		return path, nil
	}
	if !filepath.IsAbs(to) { // a link to nothing yet
		to = filepath.Join(filepath.Dir(path), to)
	}
	if _, e := os.Lstat(to); !errors.Is(e, fs.ErrNotExist) {
		return "", &fs.PathError{Op: "write", Path: path, Err: errors.New("it is a link to another link, which leads nowhere")}
	}
	return to, nil
}

func rewriteOnce(path string, data []byte, anyway bool, was *Sum) (mod time.Time, err error) {
	old, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		old = nil
	case err != nil:
		return mod, err
	case !Plain(old):
		return mod, &fs.PathError{Op: "write", Path: path, Err: errors.New("not a regular file")}
	case old.Mode()&0o200 == 0:
		return mod, &fs.PathError{Op: "write", Path: path, Err: fs.ErrPermission}
	default:
		if err := losing(old); err != nil {
			return mod, &fs.PathError{Op: "write", Path: path, Err: err}
		}
	}
	// look compares what is there now, by its contents: two changes may have
	// the same time.
	var seen Sum
	look := func() error {
		var err error
		seen, err = sumOf(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return errAgain
		case anyway:
			return nil
		case err != nil:
			return fmt.Errorf("can't tell whether it has changed: %w", err)
		case was == nil || seen != *was:
			return ErrChanged
		}
		return nil
	}
	if old != nil && !anyway {
		if err := look(); err != nil {
			return mod, err
		}
	}
	f, err := beside(path)
	if err != nil {
		return mod, err
	}
	if old != nil { // before there is anything in it that others may not read
		err = keep(path, f.Name(), old)
	}
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if err == nil {
		var st fs.FileInfo
		if st, err = f.Stat(); err == nil {
			mod = st.ModTime()
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && old != nil {
		err = look()
	}
	if err == nil {
		atSwap()
		if old == nil {
			if err = place(f.Name(), path); errors.Is(err, fs.ErrExist) {
				err = errAgain
			}
		} else {
			err = takeOver(f.Name(), path, seen, sha256.Sum256(data), anyway)
		}
	}
	if err != nil {
		remove(f.Name())
	}
	return mod, err
}

// takeOver puts a finished file in the place of another, which had the
// contents seen.
func takeOver(from, path string, seen, mine Sum, anyway bool) error {
	aside := asideName(path, seen, mine)
	err := swap(from, path, aside)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errAgain
	case err == errNoExchange:
		return Replace(from, path)
	case err != nil:
		return err
	}
	if !anyway {
		if got, err := settled(aside); err != nil || got != seen && got != mine {
			return bringBack(aside, path, mine)
		}
	}
	remove(aside)
	return nil
}

// bringBack undoes takeOver: aside has what another program wrote in the last
// moment. It may have written once more since, over what is here now; the
// latest stays.
func bringBack(aside, path string, here Sum) error {
	for range 5 {
		theirs, _ := sumOf(aside)
		next := asideName(path, here, here)
		err := swap(aside, path, next)
		if errors.Is(err, fs.ErrNotExist) || err == errNoExchange {
			err = place(aside, path)
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			if err == nil {
				return ErrChanged
			}
		}
		if err != nil {
			break
		}
		if got, err := settled(next); err == nil && got == here {
			remove(next)
			return ErrChanged
		}
		aside, here = next, theirs
	}
	return fmt.Errorf("another program changed it at the same moment; what it wrote is in %s", aside)
}

func sumOf(path string) (Sum, error) {
	f, err := Open(path)
	if err != nil {
		return Sum{}, err
	}
	defer f.Close()
	return sumFrom(f)
}

func sumFrom(f *os.File) (out Sum, err error) {
	h := sha256.New()
	if _, err = io.Copy(h, f); err == nil {
		h.Sum(out[:0])
	}
	return out, err
}

// remove deletes a file that a virus scanner may be reading.
func remove(path string) {
	for wait := time.Millisecond; wait < 100*time.Millisecond; wait *= 2 {
		if err := os.Remove(path); !busy(err) {
			return
		}
		time.Sleep(wait)
	}
}

// ---- names of the files beside ------------------------------------------------

// The files that are there for a moment have names of their own, short ones
// that any folder takes, and which nobody else makes: a part of them is worked
// out of the rest. When a program is killed while it saves they stay, and a
// later save takes them away.
//
//	~<random><check>.tmp              still being written
//	~<random><check>-<old>-<new>.tmp  the old file, or the new one, around the exchange
const tmpEnd = ".tmp"

func check(parts ...string) string {
	s := sha256.Sum256([]byte("files beside\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(s[:4])
}

func random() string {
	var b [5]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func short(s Sum) string { return hex.EncodeToString(s[:6]) }

func asideName(path string, old, now Sum) string {
	r, sums := random(), short(old)+"-"+short(now)
	return filepath.Join(filepath.Dir(path), "~"+r+check(r, strings.ToLower(filepath.Base(path)), sums)+"-"+sums+tmpEnd)
}

// beside makes a file in the same folder. Its mode is what any new file
// gets, which os.CreateTemp's is not.
func beside(path string) (*os.File, error) {
	for try := 0; ; try++ {
		r := random()
		f, err := os.OpenFile(filepath.Join(filepath.Dir(path), "~"+r+check(r)+tmpEnd), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
		if !os.IsExist(err) || try > 100 {
			return f, err
		}
	}
}

// ours reports whether a name is one of these. begun is a file that was
// still being written; the other kind belongs to the file called base, and
// sums are the beginnings of what may be in it.
func ours(name, base string) (begun bool, sums []string) {
	s, ok := strings.CutPrefix(name, "~")
	if !ok {
		return false, nil
	}
	if s, ok = strings.CutSuffix(s, tmpEnd); !ok || len(s) < 18 {
		return false, nil
	}
	r, sum, rest := s[:10], s[10:18], s[18:]
	if rest == "" {
		return sum == check(r), nil
	}
	rest = rest[1:]
	if old, now, ok := strings.Cut(rest, "-"); ok && len(old) == 12 && len(now) == 12 && sum == check(r, strings.ToLower(base), rest) {
		return false, []string{old, now}
	}
	return false, nil
}

// sweepAge is how old they have to be, by the clock of the drive.
const sweepAge = 10 * time.Minute

var swept sync.Map // the files beside which nothing is left

// sweep takes away what a killed program has left when it saved in this
// folder. A file of the exchange goes only if it was that of path, which is
// there, and has the contents that were known.
func sweep(path string) {
	if _, done := swept.Load(path); done {
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		return
	}
	dir, base := filepath.Split(path)
	list, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	young := false
	for _, d := range list {
		begun, sums := ours(d.Name(), base)
		if !begun && sums == nil {
			continue
		}
		fi, err := d.Info()
		if err != nil || !fi.Mode().IsRegular() || Online(fi) {
			continue
		}
		if st.ModTime().Sub(fi.ModTime()) < sweepAge {
			young = true
			continue
		}
		at := filepath.Join(dir, d.Name())
		if !begun {
			if got, err := sumOf(at); err != nil || short(got) != sums[0] && short(got) != sums[1] {
				continue
			}
		}
		os.Remove(at)
	}
	if !young {
		swept.Store(path, true)
	}
}
