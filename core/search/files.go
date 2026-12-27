package search

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/core/files"
	"github.com/sushvibez/gfx/core/folder"
	"github.com/sushvibez/gfx/core/textbuf"
)

// Request is a search through the files of a folder.
type Request struct {
	Root    string
	Pattern *Pattern
	Files   folder.Options // which files

	// Replace, if set, is what to put in place of each match, as
	// Pattern.With takes it. Run only shows it; Apply writes it.
	Replace *string

	// Current, if set, gives the text of a file that is open and has unsaved
	// changes: that is searched, not the file. It gets the whole path and is
	// called on several goroutines.
	Current func(path string) (text string, ok bool)

	// Limits, with what they are if 0.
	MaxSize    int64 // the largest file: 16 MB
	MaxMatches int   // in all files: 10000
	MaxPerFile int   // listed of one file: 1000
	Workers    int   // files at a time: 2, and never more than 4
}

func (r Request) filled() Request {
	if r.MaxSize <= 0 {
		r.MaxSize = 16 << 20
	}
	if r.MaxMatches <= 0 {
		r.MaxMatches = 10_000
	}
	if r.MaxPerFile <= 0 {
		r.MaxPerFile = 1000
	}
	if r.Workers <= 0 {
		r.Workers = 2
	}
	r.Workers = min(r.Workers, 4)
	return r
}

func (r Request) path(rel string) string { return filepath.Join(r.Root, filepath.FromSlash(rel)) }

// File is a file in which something was found.
type File struct {
	Path    string // from Root, with "/"
	Open    bool   // its text came from Request.Current
	Matches []Match
	More    int // how many are not listed

	sum [sha256.Size]byte // of the text
}

// Match is a place that was found.
type Match struct {
	From, To     int // bytes of the text, as textbuf reads it
	Line, Column int // from 1; a column is a letter

	// Text is the line, or if it is long the part around the match, which is
	// at Mark. CutBefore and CutAfter say what is missing.
	Text                string
	Mark                [2]int
	CutBefore, CutAfter bool

	New  string // the start of what would replace it
	Skip bool   // Apply leaves it as it is
}

// Summary says how a search went, and what is missing in it.
type Summary struct {
	Walk folder.Report // the files there were

	Searched int // files read
	Files    int // files with something in them
	Matches  int // the listed ones
	Binary   int // files that are no text
	Large    int // files over MaxSize
	Failed   int // files that could not be read
	Err      error
	Limited  bool // it ended at MaxMatches, or a file has More
}

var errBinary = errors.New("not a text")

type job struct {
	path string
	done chan struct{}

	file File
	err  error
}

// Run looks through the files and calls found with each that has a match, in
// the order of a walk and as soon as it is known. It returns the error of ctx
// at once when that ends, and does not call found after it.
func Run(ctx context.Context, r Request, found func(File)) (Summary, error) {
	r = r.filled()
	parent := ctx
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var sum Summary
	jobs := make(chan *job)
	order := make(chan *job, 4*r.Workers) // so many may wait for one that is slow
	type end struct {
		report folder.Report
		err    error
	}
	walked := make(chan end, 1)
	go func() {
		files.Quietly()
		report, err := folder.Walk(ctx, r.Root, r.Files, func(p string) bool {
			j := &job{path: p, done: make(chan struct{})}
			for _, c := range []chan *job{order, jobs} {
				select {
				case c <- j:
				case <-ctx.Done():
					return false
				}
			}
			return true
		})
		walked <- end{report, err}
		close(jobs)
		close(order)
	}()
	for range r.Workers {
		go func() {
			files.Quietly()
			for j := range jobs {
				j.file, j.err = r.search(ctx, j.path)
				close(j.done)
			}
		}()
	}
	for {
		var j *job
		select {
		case j = <-order:
		case <-parent.Done():
			return sum, parent.Err()
		}
		if j == nil {
			break
		}
		select {
		case <-j.done:
		case <-parent.Done():
			return sum, parent.Err()
		}
		if parent.Err() != nil {
			return sum, parent.Err()
		}
		switch f := j.file; {
		case errors.Is(j.err, errBinary):
			sum.Binary++
		case errors.Is(j.err, textbuf.ErrTooLarge):
			sum.Large++
		case errors.Is(j.err, folder.ErrOnline):
			sum.Walk.Online++
		case j.err != nil:
			if sum.Failed++; sum.Err == nil {
				sum.Err = j.err
			}
		default:
			sum.Searched++
			if len(f.Matches) == 0 {
				continue
			}
			room := r.MaxMatches - sum.Matches
			if room < len(f.Matches) {
				f.More += len(f.Matches) - room
				f.Matches = f.Matches[:room]
			}
			sum.Limited = sum.Limited || f.More > 0
			if len(f.Matches) > 0 {
				sum.Files++
				sum.Matches += len(f.Matches)
				found(f)
			}
			if room = r.MaxMatches - sum.Matches; room == 0 && sum.Limited {
				return sum, nil // the walk's own numbers are not known
			}
		}
	}
	e := <-walked
	e.report.Online += sum.Walk.Online
	sum.Walk = e.report
	return sum, e.err
}

// read gives a file's text. It opens only what is a file on this PC.
func (r Request) read(rel string) (text string, open bool, err error) {
	path := r.path(rel)
	if r.Current != nil {
		if s, ok := r.Current(path); ok {
			return s, true, nil
		}
	}
	fi, err := os.Lstat(path)
	switch {
	case err != nil:
		return "", false, err
	case files.Online(fi):
		return "", false, folder.ErrOnline
	case !files.Plain(fi):
		return "", false, &os.PathError{Op: "read", Path: path, Err: errors.New("not a regular file")}
	case fi.Size() > r.MaxSize:
		return "", false, textbuf.ErrTooLarge
	}
	f, err := files.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	data := make([]byte, 0, fi.Size()+512)
	for {
		if len(data) == cap(data) {
			data = append(data, 0)[:len(data)]
		}
		// The start first: most of what is no text ends there.
		n, err := f.Read(data[len(data):min(cap(data), max(len(data)*8, 8192))])
		first := len(data) == 0
		data = data[:len(data)+n]
		if first && textbuf.Binary(data) {
			return "", false, errBinary
		}
		if int64(len(data)) > r.MaxSize { // it has grown
			return "", false, textbuf.ErrTooLarge
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false, err
		}
	}
	text, _ = textbuf.Decode(data)
	return text, false, nil
}

func (r Request) search(ctx context.Context, rel string) (File, error) {
	text, open, err := r.read(rel)
	if err != nil {
		return File{}, err
	}
	f := File{Path: rel, Open: open}
	br := breakOf(text)
	line, start := 1, 0  // the line of the last match, and where it begins
	seen, column := 0, 1 // how far that is counted, and the column there
	stop := func() bool { return ctx.Err() != nil }
	r.Pattern.lines(text, stop, func(s string, at []int, begin int) bool {
		if len(f.Matches) == r.MaxPerFile {
			f.More++
			return true
		}
		m := Match{From: begin + at[0], To: begin + at[1]}
		between := text[seen:m.From]
		if n := strings.Count(between, "\n"); n > 0 {
			line += n
			i := strings.LastIndexByte(between, '\n') + 1
			start, column, between = seen+i, 1, between[i:]
		}
		column += utf8.RuneCountInString(between)
		seen = m.From
		m.Line, m.Column = line, column
		m.around(text, start)
		if r.Replace != nil {
			m.New = clip(r.Pattern.With(*r.Replace, br, s, at))
		}
		f.Matches = append(f.Matches, m)
		return true
	})
	if len(f.Matches) > 0 {
		f.sum = sha256.Sum256([]byte(text))
	}
	return f, ctx.Err()
}

const (
	before  = 60  // bytes of a line that are kept before a match
	after   = 160 // and behind its start
	longest = 200
)

// around fills in the part of the line that a match is in.
func (m *Match) around(text string, start int) {
	end := len(text)
	if i := strings.IndexByte(text[m.From:min(len(text), m.From+after+utf8.UTFMax)], '\n'); i >= 0 {
		end = m.From + i
		if end > start && text[end-1] == '\r' && end > m.From {
			end--
		}
	}
	from, to := start, min(end, max(m.To, m.From+after), m.From+longest)
	if m.From-from > before {
		from = m.From - before
		for from < m.From && !utf8.RuneStart(text[from]) {
			from++
		}
		m.CutBefore = true
	} else {
		for from < m.From && (text[from] == ' ' || text[from] == '\t') {
			from++
		}
	}
	for to < end && to > m.From && !utf8.RuneStart(text[to]) {
		to--
	}
	m.CutAfter = to < end
	m.Text = strings.Clone(text[from:to]) // not the whole file with it
	m.Mark = [2]int{m.From - from, min(m.To, to) - from}
}

func clip(s string) string {
	if len(s) <= longest {
		return s
	}
	n := longest
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// breakOf is the line end that most lines of a text have.
func breakOf(text string) string {
	if crlf := strings.Count(text, "\r\n"); 2*crlf > strings.Count(text, "\n") {
		return "\r\n"
	}
	return "\n"
}
