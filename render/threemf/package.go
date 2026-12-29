package threemf

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"strings"
)

// pack is the ZIP file with its relationships. Its parts are only ever read into
// memory, by name, so that a name can lead nowhere.
type pack struct {
	ctx    context.Context
	files  map[string][]*zip.File // by their name in small letters, from the root
	text   int64                  // that may still be unpacked
	tags   int                    // that may still be read: ones that nobody knows take time, too
	main   string                 // the model
	locked map[string]bool        // parts that are encrypted
}

// clean makes the name of a part comparable: names differ in more than large and
// small letters, and begin at the package's root. "%20" is a blank, in the ZIP
// file as well as where a part is referred to; programs mix the two.
func clean(name string) string {
	if s, err := url.PathUnescape(name); err == nil {
		name = s
	}
	return strings.ToLower(path.Clean("/" + name))
}

func open(ctx context.Context, data []byte, tags int) (*pack, error) {
	if !bytes.HasPrefix(data, []byte("PK")) {
		return nil, ErrNot
	}
	// Each entry takes much more memory than its line in the list at the end,
	// and zip reads the list whole, whatever number it begins with.
	if bytes.Count(data, []byte("PK\x01\x02")) > maxEntries {
		return nil, ErrLarge
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		if bytes.HasPrefix(data, []byte("PK\x03\x04")) && !bytes.Contains(data, []byte("PK\x05\x06")) {
			return nil, ErrCut
		}
		return nil, fmt.Errorf("threemf: the package is damaged: %w", err)
	}
	p := &pack{ctx: ctx, files: map[string][]*zip.File{}, text: maxText, tags: tags, locked: map[string]bool{}}
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		name := clean(f.Name)
		p.files[name] = append(p.files[name], f)
	}
	if err := p.relations(); err != nil {
		return nil, err
	}
	return p, nil
}

const (
	relModel    = "http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel"
	relKeystore = "http://schemas.microsoft.com/3dmanufacturing/2019/04/keystore"
)

func (p *pack) relations() error {
	if len(p.files["/_rels/.rels"]) == 0 {
		return ErrNot
	}
	keys := ""
	err := p.scan("/_rels/.rels", maxSmall, func(s *scan, e xml.StartElement) error {
		if e.Name.Local != "Relationship" || attr(e, "TargetMode") == "External" {
			return nil
		}
		target := clean(attr(e, "Target"))
		switch attr(e, "Type") {
		case relModel:
			if p.main != "" && p.main != target {
				return errors.New("it names two main models")
			}
			p.main = target
		case relKeystore:
			keys = target
		}
		return nil
	}, nil)
	switch {
	case err != nil:
		return err
	case p.main == "":
		return ErrNot
	case keys == "":
		return nil
	}
	return p.scan(keys, maxSmall, func(s *scan, e xml.StartElement) error {
		if e.Name.Local == "resourcedata" {
			p.locked[clean(attr(e, "path"))] = true
		}
		return nil
	}, nil)
}

// attr is an attribute without a namespace.
func attr(e xml.StartElement, name string) string {
	for i := range e.Attr {
		if a := &e.Attr[i]; a.Name.Space == "" && a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// scan is an XML part while it is read.
type scan struct {
	*xml.Decoder
	in    io.Reader
	ctx   context.Context
	left  int64 // bytes that the part may still have
	since int64 // bytes read since the last tag
	total *int64
	err   error
}

func (s *scan) Read(b []byte) (int, error) {
	if s.err == nil {
		s.err = s.ctx.Err()
	}
	if s.err == nil && (s.left <= 0 || *s.total <= 0 || s.since > maxToken) {
		s.err = ErrLarge
	}
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.in.Read(b[:min(int64(len(b)), s.left, *s.total)])
	s.left -= int64(n)
	s.since += int64(n)
	*s.total -= int64(n)
	return n, err
}

// scan reads an XML part tag by tag. Tags of other kinds than are asked for go
// by unseen; end may be nil.
func (p *pack) scan(name string, most int64, start func(*scan, xml.StartElement) error, end func(xml.EndElement)) (err error) {
	shown := name
	defer func() {
		if err != nil && !errors.Is(err, ErrLarge) && !errors.Is(err, p.ctx.Err()) && !errors.Is(err, errStop) {
			err = fmt.Errorf("threemf: %s: %w", shown, err)
		}
	}()
	l := p.files[name]
	switch {
	case p.locked[name]:
		return ErrLocked
	case len(l) == 0:
		return errors.New("it is not in the package")
	case len(l) > 1:
		return errors.New("the package has two parts of this name")
	}
	shown = l[0].Name
	if l[0].Flags&1 != 0 {
		return ErrLocked
	}
	f, err := l[0].Open()
	if err != nil {
		return err
	}
	defer f.Close()
	s := &scan{in: f, ctx: p.ctx, left: most, total: &p.text}
	s.Decoder = xml.NewDecoder(s)
	depth, root := 0, false
	for {
		t, err := s.Token()
		if s.err != nil {
			return s.err
		}
		if err == io.EOF {
			if !root {
				return errors.New("there is nothing in it")
			}
			return nil
		}
		if err != nil {
			return err
		}
		s.since = 0
		switch t := t.(type) {
		case xml.Directive: // the format forbids them, for what they can grow to
			return errors.New("it has a document type")
		case xml.StartElement:
			if depth == 0 && root {
				return errors.New("it has several roots")
			}
			root = true
			if p.tags--; p.tags < 0 {
				return ErrLarge
			}
			if depth++; depth > maxDepth {
				return errors.New("its tags are nested too deep")
			}
			if err := start(s, t); err != nil {
				return err
			}
		case xml.EndElement:
			depth--
			if end != nil {
				end(t)
			}
		}
	}
}

// errStop ends a scan that has seen enough.
var errStop = errors.New("enough")
