// Package drafts keeps copies of texts that are not saved yet, so that they
// are there after the program has crashed. It never touches the files that
// the texts are from.
//
// The copies of one owner (a project, say) are in a folder of their own, and
// each Session in one of its own below that. A session holds a lock for as
// long as its program runs, however that ends: Left finds the copies of those
// that are gone, and leaves the others alone.
package drafts

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sushvibez/gfx/core/files"
)

// ErrDamaged says that a copy is not as it was written.
var ErrDamaged = errors.New("the copy is damaged")

// Copy is a text that was not saved, and what is needed to go on with it.
type Copy struct {
	Path string    `json:"path"` // the file it belongs to
	Time time.Time `json:"time"` // when the copy was made
	// How the file was that the text began with. Was is false when there was
	// none. Size and Mod may be zero, for not known.
	Was  bool      `json:"was"`
	Sum  files.Sum `json:"sum"`
	Size int64     `json:"size"`
	Mod  time.Time `json:"mod"`
	// Encoding and BOM are how the text is to be written.
	Encoding uint8 `json:"encoding"`
	BOM      bool  `json:"bom"`
	// Tool says whose work it is when it is not the text of a file, and Base
	// names what it goes with: see PutOn.
	Tool string `json:"tool,omitempty"`
	Base string `json:"base,omitempty"`

	Text string `json:"-"`
}

const (
	lockName   = "lock"
	ending     = ".draft"
	baseEnding = ".base"
	saveEnding = ".saving"
	half       = ".half" // being written
)

// A copy is a line with the checksum of all that follows, a line of JSON and
// the text.
func (c Copy) encode() ([]byte, error) {
	head, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	rest := append(append(head, '\n'), c.Text...)
	sum := sha256.Sum256(rest)
	return append([]byte(hex.EncodeToString(sum[:])+"\n"), rest...), nil
}

// decode reads a copy. Of a damaged one it gives the head, if that can be
// read.
func decode(b []byte) (Copy, error) {
	var c Copy
	sum, rest, _ := bytes.Cut(b, []byte{'\n'})
	head, text, ok := bytes.Cut(rest, []byte{'\n'})
	now := sha256.Sum256(rest)
	if err := json.Unmarshal(head, &c); err != nil {
		return Copy{}, ErrDamaged
	}
	if !ok || string(sum) != hex.EncodeToString(now[:]) {
		return c, ErrDamaged
	}
	c.Text = string(text)
	return c, nil
}

func folderOf(dir, owner string) string {
	sum := sha256.Sum256([]byte(owner))
	return filepath.Join(dir, hex.EncodeToString(sum[:8]))
}

// Session writes the copies of one owner for one window. Nothing is made on
// disk before the first Put. Its methods wait for the disk, and may be called
// from any goroutine.
type Session struct {
	root string

	mu     sync.Mutex
	dir    string
	lock   *os.File
	turn   map[string]uint64 // by key: the latest that was done
	held   map[string]string // the base of each key with a copy, "" for none
	bases  map[string]bool   // those that are written
	closed bool
}

// Open makes a session. Copies go below dir, which only this package uses.
func Open(dir, owner string) *Session {
	return &Session{root: folderOf(dir, owner), turn: map[string]uint64{}, held: map[string]string{}, bases: map[string]bool{}}
}

// Put writes a copy in place of the one with the same key, a plain word. A
// crash in between leaves that. turn rises with each Put and Drop of a key:
// what comes too late does nothing.
func (s *Session) Put(key string, turn uint64, c Copy) error {
	c.Base = ""
	return s.put(key, turn, c, nil)
}

// put writes a copy after what before writes.
func (s *Session) put(key string, turn uint64, c Copy, before func() error) error {
	data, err := c.encode()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || turn < s.turn[key] {
		return nil
	}
	if err := s.start(); err != nil {
		return err
	}
	if before != nil {
		if err := before(); err != nil {
			return err
		}
	}
	// Before the copy: this one may have more in it than what is being saved.
	err = remove(filepath.Join(s.dir, key+saveEnding))
	if err == nil {
		err = s.replace(key, ending, data)
	}
	if err != nil {
		s.tidyBases()
		return err
	}
	s.turn[key], s.held[key] = turn, c.Base
	s.tidyBases()
	return nil
}

// replace writes a file of the session in place of the one that is there.
func (s *Session) replace(name, ending string, data []byte) error {
	to := filepath.Join(s.dir, name)
	err := write(to+half, data)
	if err == nil {
		err = files.Replace(to+half, to+ending)
	}
	if err != nil {
		os.Remove(to + half)
	}
	return err
}

func write(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync() // before it takes the place of the older one
	}
	return errors.Join(err, f.Close())
}

// start makes the session's folder and takes its lock.
func (s *Session) start() error {
	if s.lock != nil {
		return nil
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		return err
	}
	var err error
	for range 5 { // Left of another window may tidy a new one away
		dir := filepath.Join(s.root, rand.Text())
		if err = os.Mkdir(dir, 0o700); err != nil {
			return err
		}
		var l *os.File
		if l, err = take(filepath.Join(dir, lockName)); err == nil {
			s.dir, s.lock = dir, l
			return nil
		}
	}
	return err
}

// Drop deletes a copy: its text is saved, or not wanted any more.
func (s *Session) Drop(key string, turn uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || turn < s.turn[key] {
		return nil
	}
	s.turn[key] = turn
	if _, ok := s.held[key]; !ok {
		return nil
	}
	err := remove(filepath.Join(s.dir, key+ending))
	if err == nil {
		delete(s.held, key)
		s.tidyBases()
		remove(filepath.Join(s.dir, key+saveEnding))
	}
	return err
}

// Saving notes that what is in a copy, and maybe more, is about to be written to
// its file, whose bytes then have this SumOf. If the program ends before Drop, that
// tells whether it got there: Found.Saving. The next Put takes the note back.
func (s *Session) Saving(key, sum string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.held[key]; !ok || s.closed {
		return nil
	}
	return s.replace(key, saveEnding, []byte(sum))
}

// Close ends the session. Copies that are still there stay, for Left.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.lock == nil {
		return nil
	}
	return leave(s.dir, &s.lock)
}

// leave gives a session's lock back, and tidies up where no copy is left.
func leave(dir string, lock **os.File) error {
	err := (*lock).Close()
	*lock = nil
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if strings.HasSuffix(e.Name(), ending) {
			return err
		}
	}
	for _, e := range list {
		if n := e.Name(); n == lockName || strings.HasSuffix(n, half) || strings.HasSuffix(n, baseEnding) || strings.HasSuffix(n, saveEnding) {
			os.Remove(filepath.Join(dir, n))
		}
	}
	os.Remove(dir) // if that was all
	os.Remove(filepath.Dir(dir))
	return err
}

func remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Found is a copy that a session has left behind. It is this program's until
// Release or Drop: no other finds it meanwhile.
type Found struct {
	Copy
	Err error // ErrDamaged, or why it can't be read; Copy may have a path even so
	// BaseSize is how long the base is.
	BaseSize int64
	// Saving is what Session.Saving noted, "" for nothing.
	Saving string

	path string
	from *left
}

type left struct {
	mu   sync.Mutex
	dir  string
	lock *os.File
	n    int // those not released or dropped
}

// Left gives the copies of an owner whose sessions have ended without
// deleting them: the program crashed, or was ended.
func Left(dir, owner string) ([]*Found, error) {
	root := folderOf(dir, owner)
	list, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []*Found
	for _, e := range list {
		if !e.IsDir() {
			continue
		}
		l := &left{dir: filepath.Join(root, e.Name())}
		var held error
		// A virus scanner may hold it for a moment too.
		for i := range 4 {
			if i > 0 {
				time.Sleep(50 * time.Millisecond)
			}
			if l.lock, held = take(filepath.Join(l.dir, lockName)); held == nil {
				break
			}
		}
		if held != nil {
			continue
		}
		inside, _ := os.ReadDir(l.dir)
		for _, x := range inside {
			if !strings.HasSuffix(x.Name(), ending) {
				continue
			}
			f := &Found{path: filepath.Join(l.dir, x.Name()), from: l}
			var b []byte
			if b, f.Err = os.ReadFile(f.path); f.Err == nil {
				f.Copy, f.Err = decode(b)
			}
			if f.Err == nil {
				f.Err = f.checkBase()
			}
			if b, err := os.ReadFile(strings.TrimSuffix(f.path, ending) + saveEnding); err == nil && aSum(string(b)) {
				f.Saving = string(b)
			}
			out = append(out, f)
			l.n++
		}
		if l.n == 0 {
			leave(l.dir, &l.lock)
		}
	}
	return out, err
}

// Release leaves the copy where it is, to be found again.
func (f *Found) Release() {
	l := f.from
	l.mu.Lock()
	defer l.mu.Unlock()
	if f.path == "" {
		return
	}
	f.path = ""
	if l.n--; l.n == 0 {
		leave(l.dir, &l.lock)
	}
}

// Drop deletes the copy.
func (f *Found) Drop() error {
	f.from.mu.Lock()
	path := f.path
	f.from.mu.Unlock()
	if path == "" {
		return nil
	}
	if err := remove(path); err != nil {
		return err
	}
	f.Release()
	return nil
}
